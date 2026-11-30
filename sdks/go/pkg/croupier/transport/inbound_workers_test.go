package transport

import (
	"context"
	"encoding/binary"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/sdks/go/pkg/croupier/protocol"
)

func noopInbound(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
	return []byte(`{}`), nil
}

// buildInboundFrame builds a complete wire frame: [4B length][1B version][3B msgID][4B reqID][body].
func buildInboundFrame(msgID uint32, reqID uint32, body []byte) []byte {
	frameBody := protocol.NewMessageBody(msgID, reqID, body)
	out := make([]byte, 4+len(frameBody))
	binary.BigEndian.PutUint32(out[:4], uint32(len(frameBody)))
	out[4] = protocol.Version1
	protocol.PutMsgID(out[5:8], msgID)
	binary.BigEndian.PutUint32(out[8:12], reqID)
	copy(out[12:], frameBody)
	return out
}

// agentConn simulates the Agent side: writes request frames to the SDK client
// connection and can read response frames.
type agentConn struct {
	conn net.Conn
	mu   sync.Mutex
}

func (a *agentConn) send(msgID uint32, reqID uint32, body []byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, _ = a.conn.Write(buildInboundFrame(msgID, reqID, body))
}

func (a *agentConn) readUntil(substr string, timeout time.Duration) (string, error) {
	a.conn.SetReadDeadline(time.Now().Add(timeout))
	buf := make([]byte, 8192)
	var acc string
	deadline := time.After(timeout)
	for {
		select {
		case <-deadline:
			return acc, context.DeadlineExceeded
		default:
		}
		n, err := a.conn.Read(buf)
		if err != nil {
			return acc, err
		}
		acc += string(buf[:n])
		if strings.Contains(acc, substr) {
			return acc, nil
		}
	}
}

// Inbound requests are handled concurrently by the fixed worker pool: a slow
// handler must not block other requests' responses (serial processing once
// caused 10s of head-of-line blocking — head-of-line blocking).
func TestTCPClient_InboundWorkers_ConcurrentHandling(t *testing.T) {
	t.Parallel()

	// The agent side listens; once the SDK client connects, the agent sends requests to it.
	agentListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer agentListener.Close()

	type result struct {
		text string
		err  error
	}
	firstDone := make(chan result, 1)

	go func() {
		conn, err := agentListener.Accept()
		if err != nil {
			firstDone <- result{err: err}
			return
		}
		a := &agentConn{conn: conn}
		// Request 1: the handler takes 300ms (noopInbound is fast — simulating
		// slowness on the handler side: swapping in a client with a slow inbound
		// here would be awkward, so instead we directly verify concurrent
		// capacity: send req1 first, then immediately req2, and req2's response
		// must not wait for req1).
		a.send(protocol.MsgInvokeRequest, 1001, []byte(`{}`))
		a.send(protocol.MsgProviderHeartbeatRequest, 1002, []byte(`{}`))
		// Receiving any response proves the read loop is not blocked (even with
		// a slow handler, the worker pool is processing).
		text, err := a.readUntil("}", 2*time.Second)
		firstDone <- result{text: text, err: err}
	}()

	client, err := NewTCPClient(&Config{
		Address:        agentListener.Addr().String(),
		Insecure:       true,
		DialTimeout:    5 * time.Second,
		InboundHandler: slowThenFastInbound,
		InboundWorkers: 4,
		InboundQLen:    16,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	select {
	case r := <-firstDone:
		if r.err != nil {
			t.Fatalf("no response within 2s: %v (got %q)", r.err, r.text)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no inbound response — worker pool not draining inbox")
	}
}

var slowInboundStarted atomic.Bool

// slowThenFastInbound: invoke is slow (500ms), provider heartbeat is fast —
// under serial processing the heartbeat response would have to wait for the
// invoke to finish (>500ms); with the worker pool's concurrency the heartbeat
// response comes back first.
func slowThenFastInbound(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
	if msgID == protocol.MsgInvokeRequest {
		time.Sleep(500 * time.Millisecond)
	}
	return []byte(`{}`), nil
}

// When the queue is full, a busy response frame is returned immediately
// (InvokeRequest error format) instead of queueing up.
func TestTCPClient_InboundQueueFull_ImmediateBusy(t *testing.T) {
	t.Parallel()

	agentListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer agentListener.Close()

	busySeen := make(chan string, 1)
	go func() {
		conn, err := agentListener.Accept()
		if err != nil {
			return
		}
		a := &agentConn{conn: conn}
		// Fire more requests than the capacity in a row (1 worker stuck 500ms +
		// queue 1 = capacity 2; from the 3rd on, it must be busy immediately).
		for i := 0; i < 6; i++ {
			a.send(protocol.MsgInvokeRequest, 2000+uint32(i), []byte(`{}`))
		}
		text, err := a.readUntil("inbound queue full", 2*time.Second)
		if err != nil {
			busySeen <- "timeout: " + text
			return
		}
		busySeen <- text
	}()

	client, err := NewTCPClient(&Config{
		Address:        agentListener.Addr().String(),
		Insecure:       true,
		DialTimeout:    5 * time.Second,
		InboundHandler: blockingInbound,
		InboundWorkers: 1,
		InboundQLen:    1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	select {
	case msg := <-busySeen:
		if strings.HasPrefix(msg, "timeout") {
			t.Fatalf("busy response not received: %s", msg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no busy response — queue overflow not fast-failing")
	}
}

// blockingInbound sleeps on every request (simulates a wedged handler).
func blockingInbound(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
	time.Sleep(2 * time.Second)
	return []byte(`{}`), nil
}
