// ARCH-017: TCPListener shutdown primitives - semantic verification of the split between
// StopAccepting (does not wait for active sessions) / WaitConnections (bounded wait) / Close
// (join all). The old implementation coupled "stop accepting" with "wait for active sessions" in
// Close's wg.Wait; a long-lived Agent connection deadlocked HTTP shutdown and the root cancel.
package server

import (
	"context"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// startTestListener boots a TCPListener on a random loopback port and waits
// until the accept loop is running.
func startTestListener(t *testing.T) *TCPListener {
	t.Helper()
	cfg := &TCPListenerConfig{Address: "127.0.0.1:0", Insecure: true}
	l, err := NewTCPListener(cfg, NewAgentSessionStore(), nil, slog.Default())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = l.Serve(ctx) }()
	t.Cleanup(cancel)
	<-l.serveStarted // accept loop is running
	return l
}

// dialAccepted opens a TCP conn to l and waits until the server accepted it
// (activeConns == 1), so the WaitGroup counter is stable before the wait
// paths are exercised.
func dialAccepted(t *testing.T, l *TCPListener) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", l.Addr())
	require.NoError(t, err)
	require.Eventually(t, func() bool { return l.ActiveConnections() == 1 },
		2*time.Second, 10*time.Millisecond)
	return conn
}

func TestTCPListener_StopAcceptingDoesNotWaitActiveConn(t *testing.T) {
	l := startTestListener(t)
	conn := dialAccepted(t, l)
	defer conn.Close()

	// StopAccepting must return immediately while the active session is still open (no wg wait).
	done := make(chan struct{})
	go func() { _ = l.StopAccepting(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("StopAccepting blocked on an active connection")
	}
	// The session goroutine is still alive (connection not closed).
	require.EqualValues(t, 1, l.ActiveConnections())

	// After closing the connection the session joins; WaitConnections then returns.
	_ = conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	require.NoError(t, l.WaitConnections(ctx))
}

func TestTCPListener_WaitConnectionsBounded(t *testing.T) {
	l := startTestListener(t)
	conn := dialAccepted(t, l)
	defer conn.Close()

	require.NoError(t, l.StopAccepting())

	// Session still open: the bounded wait must time out, never hang.
	shortCtx, sc := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer sc()
	err := l.WaitConnections(shortCtx)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	// After the connection closes, a new wait returns nil.
	_ = conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	require.NoError(t, l.WaitConnections(ctx))
}

func TestTCPListener_CloseStillJoins(t *testing.T) {
	l := startTestListener(t)
	conn := dialAccepted(t, l)

	// Close must block until the connection closes (join-all semantics kept).
	closed := make(chan struct{})
	go func() { _ = l.Close(); close(closed) }()
	select {
	case <-closed:
		t.Fatal("Close returned while a connection was still open")
	case <-time.After(200 * time.Millisecond):
	}
	_ = conn.Close()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not join after the connection closed")
	}
	require.EqualValues(t, 0, l.ActiveConnections())
}

// A listener that never ran Serve: StopAccepting must not block on serveStarted.
func TestTCPListener_StopAcceptingBeforeServe(t *testing.T) {
	cfg := &TCPListenerConfig{Address: "127.0.0.1:0", Insecure: true}
	l, err := NewTCPListener(cfg, NewAgentSessionStore(), nil, slog.Default())
	require.NoError(t, err)
	require.NoError(t, l.StopAccepting())
	require.NoError(t, l.StopAccepting()) // idempotent
	require.True(t, l.IsClosed())
}
