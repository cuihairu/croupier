package tcp

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	transportcore "github.com/cuihairu/croupier/core/transport"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"google.golang.org/protobuf/proto"
)

// Dual-lane dispatch test: when the business lane is saturated (fail-fast busy), the control lane
// (heartbeats etc.) remains reachable - session liveness is unaffected by business overload.

// muxTestPeer drives the peer side of MuxConn: reads and writes frames directly (net.Pipe synchronous semantics).
type muxTestPeer struct {
	conn net.Conn
	t    *testing.T
}

func (p *muxTestPeer) sendRequest(msgID uint32, reqID uint32, body []byte) {
	payload := protocol.NewMessageBody(msgID, reqID, body)
	frame := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(frame, uint32(len(payload)))
	copy(frame[4:], payload)
	if _, err := p.conn.Write(frame); err != nil {
		p.t.Fatalf("send request: %v", err)
	}
}

func (p *muxTestPeer) readFrame() (msgID uint32, reqID uint32, body []byte) {
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(p.conn, hdr); err != nil {
		p.t.Fatalf("read frame header: %v", err)
	}
	n := binary.BigEndian.Uint32(hdr)
	buf := make([]byte, n)
	if _, err := io.ReadFull(p.conn, buf); err != nil {
		p.t.Fatalf("read frame body: %v", err)
	}
	_, msgID, reqID, data, err := protocol.ParseMessageFromBody(buf)
	if err != nil {
		p.t.Fatalf("parse frame: %v", err)
	}
	return msgID, reqID, data
}

func TestMuxConn_DualLane_BusinessSaturation(t *testing.T) {
	c1, c2 := net.Pipe()
	defer func() { _ = c1.Close() }()
	defer func() { _ = c2.Close() }()

	// The business handler is slow (blocks until released); the control handler counts and returns immediately.
	var ctrlHandled atomic.Int64
	release := make(chan struct{})
	handler := transportcore.HandlerFunc(func(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
		if protocol.IsControlRequest(msgID) {
			ctrlHandled.Add(1)
			return body, nil
		}
		<-release // business request suspended
		return body, nil
	})

	cfg := &Config{DispatchWorkers: 1, BusinessQLen: 1, ControlQLen: 8}
	mc := NewMuxConn(c1, cfg, handler)
	go func() { _ = mc.Run(context.Background()) }()
	defer func() { _ = mc.Close() }()

	peer := &muxTestPeer{conn: c2, t: t}

	// Saturate the business lane: 1 worker suspended + 1 queue slot occupied = 2 in flight; the 3rd must saturate.
	peer.sendRequest(protocol.MsgInvokeRequest, 1, []byte(`{}`))
	time.Sleep(50 * time.Millisecond)                            // wait for the worker to pick up the 1st
	peer.sendRequest(protocol.MsgInvokeRequest, 2, []byte(`{}`)) // occupies the queue slot

	// The 3rd business request: expect an immediate busy error frame (fail-fast).
	peer.sendRequest(protocol.MsgInvokeRequest, 3, []byte(`{}`))
	done := make(chan struct{})
	var busyMsgID, busyReqID uint32
	var busyBody []byte
	go func() {
		defer close(done)
		busyMsgID, busyReqID, busyBody = peer.readFrame()
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("business saturation did not fail fast within 2s")
	}
	if busyReqID != 3 {
		t.Fatalf("busy frame reqID = %d, want 3", busyReqID)
	}
	if busyMsgID != protocol.MsgInvokeResponse {
		t.Fatalf("busy frame msgID = %#x, want InvokeResponse", busyMsgID)
	}
	if !bytes.Contains(busyBody, []byte("inbound queue full")) {
		t.Fatalf("busy frame body = %q, want queue-full error", busyBody)
	}

	// With the business lane saturated: the heartbeat (control lane) is still processed.
	peer.sendRequest(protocol.MsgHeartbeatRequest, 4, []byte(`{}`))
	hbMsgID, hbReqID, _ := peer.readFrame()
	// Note: the suspended business response has not been written (handler blocked), so the heartbeat response read
	// here proves the control request was not queued behind business traffic.
	if hbReqID != 4 || hbMsgID != protocol.MsgHeartbeatResponse {
		t.Fatalf("heartbeat frame = (%#x, %d), want HeartbeatResponse/4", hbMsgID, hbReqID)
	}
	if ctrlHandled.Load() != 1 {
		t.Fatalf("control handled = %d, want 1", ctrlHandled.Load())
	}

	// Release the business handler and clean up (drain suspended responses to avoid pipe leaks interfering).
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for i := 0; i < 2; i++ {
		_, _, _ = peer.readFrame()
		if time.Now().After(deadline) {
			t.Fatal("timed out draining business responses")
		}
	}
}

func TestMuxConn_UnsupportedVersionRejectsRequestAndKeepsSession(t *testing.T) {
	c1, c2 := net.Pipe()
	defer func() { _ = c2.Close() }()
	mc := NewMuxConn(c1, nil, transportcore.HandlerFunc(func(_ context.Context, msgID uint32, _ uint32, body []byte) ([]byte, error) {
		return body, nil
	}))
	defer func() { _ = mc.Close() }()

	errCh := make(chan error, 1)
	go func() { errCh <- mc.Run(context.Background()) }()
	peer := &muxTestPeer{conn: c2, t: t}

	// Unsupported version: request is rejected with an error frame, session kept.
	unsupported := protocol.NewMessageBody(protocol.MsgInvokeRequest, 0x11111111, []byte(`{}`))
	unsupported[0] = protocol.Version1 + 1
	frame := make([]byte, 4+len(unsupported))
	binary.BigEndian.PutUint32(frame, uint32(len(unsupported)))
	copy(frame[4:], unsupported)
	if _, err := c2.Write(frame); err != nil {
		t.Fatalf("write unsupported frame: %v", err)
	}
	msgID, reqID, body := peer.readFrame()
	if msgID != protocol.MsgInvokeResponse || reqID != 0x11111111 {
		t.Fatalf("rejection = msg %s req %d, want InvokeResponse/0x11111111", protocol.MsgIDString(msgID), reqID)
	}
	var rejection sdkv1.InvokeResponse
	if err := proto.Unmarshal(body, &rejection); err != nil {
		t.Fatalf("unmarshal rejection: %v", err)
	}
	if !bytes.Contains(rejection.GetPayload(), []byte("unsupported protocol version: 2")) {
		t.Fatalf("rejection payload = %q", rejection.GetPayload())
	}

	// Session still alive: a supported heartbeat gets a response.
	peer.sendRequest(protocol.MsgHeartbeatRequest, 0x22222222, nil)
	msgID, reqID, _ = peer.readFrame()
	if msgID != protocol.MsgHeartbeatResponse || reqID != 0x22222222 {
		t.Fatalf("heartbeat = msg %s req %d, want HeartbeatResponse/0x22222222", protocol.MsgIDString(msgID), reqID)
	}
	select {
	case err := <-errCh:
		t.Fatalf("Run exited unexpectedly: %v", err)
	default:
	}
}

func TestMuxConn_DualLane_ControlNeverRejected(t *testing.T) {
	c1, c2 := net.Pipe()
	defer func() { _ = c1.Close() }()
	defer func() { _ = c2.Close() }()

	// After the control lane is full (ControlQLen=1 + 1 worker occupied), submit another control request:
	// the read loop should block and wait (natural backpressure) rather than reject; after release all complete.
	release := make(chan struct{})
	var handled atomic.Int64
	handler := transportcore.HandlerFunc(func(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
		<-release
		handled.Add(1)
		return body, nil
	})

	mc := NewMuxConn(c1, &Config{DispatchWorkers: 1, BusinessQLen: 1, ControlQLen: 1}, handler)
	go func() { _ = mc.Run(context.Background()) }()
	defer func() { _ = mc.Close() }()

	peer := &muxTestPeer{conn: c2, t: t}

	// Worker occupied + queue full.
	peer.sendRequest(protocol.MsgHeartbeatRequest, 1, nil)
	time.Sleep(50 * time.Millisecond)
	peer.sendRequest(protocol.MsgHeartbeatRequest, 2, nil)
	// The 3rd control request: the read loop blocks (no reject, no disconnect).
	peer.sendRequest(protocol.MsgHeartbeatRequest, 3, nil)
	time.Sleep(100 * time.Millisecond)

	// Release: all three heartbeats are answered (1 from the worker, 1 from the queue, 1 from the blocked read loop).
	close(release)
	for i := 0; i < 3; i++ {
		if _, reqID, _ := func() (uint32, uint32, []byte) {
			m, r, b := peer.readFrame()
			return m, r, b
		}(); reqID < 1 || reqID > 3 {
			t.Fatalf("unexpected reqID %d", reqID)
		}
	}
	if handled.Load() != 3 {
		t.Fatalf("handled = %d, want 3", handled.Load())
	}
}

func TestMuxConn_DualLane_ConcurrentWritesSafe(t *testing.T) {
	c1, c2 := net.Pipe()
	defer func() { _ = c1.Close() }()
	defer func() { _ = c2.Close() }()

	var wg sync.WaitGroup
	handler := transportcore.HandlerFunc(func(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
		wg.Done()
		return body, nil
	})

	mc := NewMuxConn(c1, &Config{DispatchWorkers: 4, BusinessQLen: 64, ControlQLen: 8}, handler)
	go func() { _ = mc.Run(context.Background()) }()
	defer func() { _ = mc.Close() }()

	peer := &muxTestPeer{conn: c2, t: t}

	const total = 32
	wg.Add(total)
	for i := 1; i <= total; i++ {
		peer.sendRequest(protocol.MsgInvokeRequest, uint32(i), []byte(`{}`))
	}

	// All responses received with no lost reqIDs (the write lock prevents frame interleaving).
	got := make(map[uint32]bool, total)
	for i := 0; i < total; i++ {
		_, reqID, _ := peer.readFrame()
		got[reqID] = true
	}
	wg.Wait()
	for i := 1; i <= total; i++ {
		if !got[uint32(i)] {
			t.Fatalf("missing response for reqID %d", i)
		}
	}
}
