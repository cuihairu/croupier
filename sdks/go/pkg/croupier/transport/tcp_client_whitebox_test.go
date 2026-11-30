package transport

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/cuihairu/croupier/sdks/go/pkg/croupier/protocol"
)

// errorConn is a net.Conn stub that always fails writes: Read blocks until
// close, Write always errors.
type errorConn struct {
	closed chan struct{}
}

func newErrorConn() *errorConn { return &errorConn{closed: make(chan struct{})} }

func (c *errorConn) Read(b []byte) (int, error) {
	<-c.closed
	return 0, io.EOF
}

func (c *errorConn) Write(b []byte) (int, error) {
	return 0, errors.New("connection is write-broken")
}

func (c *errorConn) Close() error {
	select {
	case <-c.closed:
	default:
		close(c.closed)
	}
	return nil
}

func (c *errorConn) LocalAddr() net.Addr                { return nil }
func (c *errorConn) RemoteAddr() net.Addr               { return nil }
func (c *errorConn) SetDeadline(t time.Time) error      { return nil }
func (c *errorConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *errorConn) SetWriteDeadline(t time.Time) error { return nil }

// A hand-built TCPClient (no read loop started) verifies Call's send-failure
// branch.
func TestCallWriteFailureReturnsSendError(t *testing.T) {
	c := &TCPClient{
		conn:        newErrorConn(),
		config:      &Config{},
		pending:     make(map[uint32]chan responseTuple),
		nextReqID:   1,
		closing:     make(chan struct{}),
		negotiation: protocol.NewNegotiation(),
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _, err := c.Call(ctx, protocol.MsgInvokeRequest, []byte(`{}`))
	if err == nil {
		t.Fatal("expected send error")
	}
	if want := "send:"; len(err.Error()) < len(want) || err.Error()[:len(want)] != want {
		t.Fatalf("error should wrap send failure, got %v", err)
	}
}

// C-013: a writeResponseFrame write failure is no longer silently discarded —
// the error is returned and failAllPending runs (dead=true; in-flight Calls
// fail with errConnectionClosed).
func TestWriteResponseFrameFailureFailsPending(t *testing.T) {
	respCh := make(chan responseTuple, 1)
	c := &TCPClient{
		conn:        newErrorConn(),
		config:      &Config{},
		pending:     map[uint32]chan responseTuple{42: respCh},
		nextReqID:   1,
		closing:     make(chan struct{}),
		negotiation: protocol.NewNegotiation(),
	}

	err := c.writeResponseFrame(protocol.MsgInvokeRequest, 42, []byte(`{}`))
	if err == nil {
		t.Fatal("expected write response frame error")
	}
	if want := "write response frame:"; len(err.Error()) < len(want) || err.Error()[:len(want)] != want {
		t.Fatalf("error should wrap write failure, got %v", err)
	}

	c.mu.RLock()
	dead := c.dead
	c.mu.RUnlock()
	if !dead {
		t.Fatal("write failure must mark connection dead (failAllPending)")
	}

	select {
	case resp := <-respCh:
		if !errors.Is(resp.err, errConnectionClosed) {
			t.Fatalf("pending call should fail with errConnectionClosed, got %v", resp.err)
		}
	default:
		t.Fatal("pending call was not failed after write failure")
	}
}

// When a response has nowhere to be delivered (the pending channel is full and
// has no reader — the waiter already cancelled/timed out), receiveLoop must
// drop that response and keep processing later frames; it must not block the
// delivery and wedge the receive loop of the whole connection (otherwise all
// later requests on the same connection go unanswered).
func TestReceiveLoopDropsUndeliverableResponseAndContinues(t *testing.T) {
	serverSide, clientSide := net.Pipe()
	defer func() { _ = serverSide.Close() }()
	defer func() { _ = clientSide.Close() }()

	respMsgID := protocol.GetResponseMsgID(protocol.MsgInvokeRequest)
	makeNormalFrame := func(reqID uint32) []byte {
		body := protocol.NewMessageBody(respMsgID, reqID, []byte(`{}`))
		frame := make([]byte, 4+len(body))
		binary.BigEndian.PutUint32(frame[:4], uint32(len(body)))
		copy(frame[4:], body)
		return frame
	}
	// Response frame with an incompatible version (0x7F): hand-written payload header (8-byte header + 1 byte of data).
	makeBadVersionFrame := func(reqID uint32) []byte {
		body := make([]byte, protocol.HeaderSize+1)
		body[0] = 0x7F
		protocol.PutMsgID(body[1:4], respMsgID)
		binary.BigEndian.PutUint32(body[4:8], reqID)
		body[protocol.HeaderSize] = '{'
		frame := make([]byte, 4+len(body))
		binary.BigEndian.PutUint32(frame[:4], uint32(len(body)))
		copy(frame[4:], body)
		return frame
	}
	writeFrame := func(frame []byte, label string) {
		t.Helper()
		writeDone := make(chan error, 1)
		go func() {
			_, err := serverSide.Write(frame)
			writeDone <- err
		}()
		select {
		case err := <-writeDone:
			if err != nil {
				t.Fatalf("write %s frame: %v", label, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("write of %s frame timed out: receiveLoop stalled on delivery", label)
		}
	}

	// reqID=7: the waiter already cancelled; the capacity-1 pending channel is
	// occupied by the stale response with no reader — reproducing the real
	// shape of cancellation interleaved with duplicate responses.
	stale := make(chan responseTuple, 1)
	stale <- responseTuple{msgID: respMsgID, body: []byte(`stale`)}
	// reqID=8: a live waiter.
	live := make(chan responseTuple, 1)
	c := &TCPClient{
		conn:        clientSide,
		config:      &Config{},
		pending:     map[uint32]chan responseTuple{7: stale, 8: live},
		nextReqID:   9,
		closing:     make(chan struct{}),
		negotiation: protocol.NewNegotiation(),
	}
	c.readLoopWg.Add(1)
	go c.receiveLoop()

	// Both undeliverable responses (incompatible version + normal-version duplicate frame) must be dropped.
	writeFrame(makeBadVersionFrame(7), "bad-version reqID=7")
	writeFrame(makeNormalFrame(7), "duplicate reqID=7")
	// The response to the live request afterwards must still be delivered — proving the receive loop was not wedged by the first two.
	writeFrame(makeNormalFrame(8), "live reqID=8")

	select {
	case resp := <-live:
		if resp.msgID != respMsgID {
			t.Fatalf("live call got unexpected msgID %d, want %d", resp.msgID, respMsgID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("receiveLoop stalled: live call never received response")
	}

	// Both dead responses were dropped rather than enqueued: the reqID=7 channel still holds only the stale one.
	if len(stale) != 1 {
		t.Fatalf("stale channel should hold exactly 1 tuple after drops, got %d", len(stale))
	}

	// Wrap-up: after the connection drops, the read loop exits without hanging.
	_ = clientSide.Close()
	done := make(chan struct{})
	go func() {
		c.readLoopWg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("receiveLoop did not exit after conn close")
	}
}
