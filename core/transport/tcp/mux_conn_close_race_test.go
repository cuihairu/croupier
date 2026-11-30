package tcp

import (
	"context"
	"net"
	"testing"
	"time"

	transportcore "github.com/cuihairu/croupier/core/transport"
	"github.com/cuihairu/croupier/pkg/protocol"
)

// blockingWriteConn blocks after the whole request frame has been written (triggered by
// MuxConn writeFrame's final SetWriteDeadline(zero)) until the peer has responded and MuxConn
// has observed the connection close, forcing a select race window where both "response queued" and "closed ready" are true.
type blockingWriteConn struct {
	net.Conn
	afterWrite func()
	afterOnce  bool
}

func (c *blockingWriteConn) SetWriteDeadline(t time.Time) error {
	err := c.Conn.SetWriteDeadline(t)
	if c.afterWrite != nil && !c.afterOnce && t.IsZero() {
		c.afterOnce = true
		c.afterWrite()
	}
	return err
}

// callRespondThenClose runs one Call where the peer writes the response and immediately closes the connection, returning an error description.
func callRespondThenClose(t *testing.T) string {
	t.Helper()
	raw1, raw2 := net.Pipe()
	defer func() { _ = raw2.Close() }()

	respDone := make(chan struct{})
	handler := transportcore.HandlerFunc(func(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
		return nil, nil
	})

	var mc *MuxConn
	wrapped := &blockingWriteConn{Conn: raw1, afterWrite: func() {
		<-respDone
		deadline := time.Now().Add(2 * time.Second)
		for !mc.IsClosed() && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
	}}
	mc = NewMuxConn(wrapped, &Config{SendTimeout: time.Second}, handler)
	defer func() { _ = mc.Close() }()

	runDone := make(chan error, 1)
	go func() { runDone <- mc.Run(context.Background()) }()

	go func() {
		defer close(respDone)
		payload, err := readFrame(raw2)
		if err != nil {
			return
		}
		_, msgID, reqID, _, err := protocol.ParseMessageFromBody(payload)
		if err != nil {
			return
		}
		_ = writeFrame(raw2, protocol.NewMessageBody(protocol.GetResponseMsgID(msgID), reqID, []byte("ok")))
		_ = raw2.Close()
	}()

	respID, body, err := mc.Call(context.Background(), protocol.MsgInvokeRequest, []byte(`{}`))
	if err != nil {
		return "Call error: " + err.Error()
	}
	if respID != protocol.MsgInvokeResponse {
		return "wrong respID"
	}
	if string(body) != "ok" {
		return "wrong body: " + string(body)
	}
	// Run should exit due to the peer close (cleaned up via Close).
	select {
	case <-runDone:
	case <-time.After(2 * time.Second):
		return "Run did not observe peer close"
	}
	return ""
}

// TestMuxConn_Call_PrefersDeliveredResponseOverClosed locks in Call's response-first semantics:
// when the peer writes the response and immediately closes, Run fulfills the response first and then triggers Close on EOF;
// if Call's select favored closed when both were ready, a delivered response would be misreported as connection closed
// (~15% in the e2e-agent-probe register case).
func TestMuxConn_Call_PrefersDeliveredResponseOverClosed(t *testing.T) {
	for i := 0; i < 20; i++ {
		if msg := callRespondThenClose(t); msg != "" {
			t.Fatalf("round %d: %s", i, msg)
		}
	}
}

// silentWriteConn swallows all writes and always succeeds, simulating the window where the connection
// is closed but writeFrame still returns success (a real connection would fail the write and return early).
type silentWriteConn struct {
	net.Conn
}

func (c *silentWriteConn) Write(b []byte) (int, error) { return len(b), nil }

// TestMuxConn_Call_ClosedBeforeMountEmptyQueue covers the final select's closed + empty queue
// branch: Close completes via the callPrecheckDone seam between the closed precheck and pending mount,
// so failPending never sees this request's channel and only closed is ready at the final select.
func TestMuxConn_Call_ClosedBeforeMountEmptyQueue(t *testing.T) {
	raw, peer := net.Pipe()
	defer func() { _ = peer.Close() }()
	mc := NewMuxConn(&silentWriteConn{Conn: raw}, nil, nil)
	defer func() { _ = mc.Close() }()

	old := callPrecheckDone
	callPrecheckDone = func() { _ = mc.Close() }
	defer func() { callPrecheckDone = old }()

	_, _, err := mc.Call(context.Background(), protocol.MsgInvokeRequest, []byte(`{}`))
	if err == nil || err.Error() != "connection closed" {
		t.Fatalf("Call() err = %v, want connection closed", err)
	}
}
