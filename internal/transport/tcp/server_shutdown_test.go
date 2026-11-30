package tcp

// AUD-081 regression: Serve lifecycle is cancellable with plaintext or TLS, idle or in-flight conns,
// with bounded listener and worker shutdown. Previously the accept deadline was set only on the directly
// *net.TCPListener -- the crypto/tls wrapper listener does not implement SetDeadline,
// so TLS idle Accept blocked forever, ignoring ctx cancellation; ctx cancel also did not close in-flight
// conns, so idle conns without RecvTimeout hung serveConn + per-conn worker goroutines
// until process exit.

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"runtime"
	"testing"
	"time"

	tcptr "github.com/cuihairu/croupier/core/transport/tcp"
	transportcore "github.com/cuihairu/croupier/internal/transport"
	"github.com/cuihairu/croupier/pkg/protocol"
)

// newTLSServer starts a TLS echo server with a self-signed cert (Insecure=false takes the
// tls.Listen path) and returns a server whose Serve has not been started.
func newTLSServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	certPath, keyPath := genSelfSignedCert(t, dir)
	handler := transportcore.HandlerFunc(func(_ context.Context, _ uint32, _ uint32, body []byte) ([]byte, error) {
		return body, nil
	})
	srv, err := NewServer(&Config{
		Address:  "127.0.0.1:0",
		CertFile: certPath,
		KeyFile:  keyPath,
	}, handler)
	if err != nil {
		t.Fatalf("NewServer(tls) error = %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

// startServe runs Serve in the background and returns cancel and a result channel. Unlike serveAndStop,
// these tests cancel mid-test and observe return latency, so no teardown is preset.
func startServe(srv *Server) (context.CancelFunc, <-chan error) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	return cancel, done
}

// tlsEchoRoundtrip performs one TLS handshake + frame roundtrip and returns the still-open conn
// (proving the conn was established and entered the serving path).
func tlsEchoRoundtrip(t *testing.T, srv *Server, reqID uint32) net.Conn {
	t.Helper()
	conn, err := tls.Dial("tcp", srv.Addr(), &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // test self-signed cert
	if err != nil {
		t.Fatalf("tls dial: %v", err)
	}
	writeRequestFrame(t, conn, protocol.MsgHeartbeatRequest, reqID, []byte("ping"))
	msgID, respID, body := readResponseFrame(t, conn, 3*time.Second)
	if msgID != protocol.MsgHeartbeatResponse || respID != reqID || string(body) != "ping" {
		t.Fatalf("echo response = msg %s req %d body %q, want heartbeat req %d %q",
			protocol.MsgIDString(msgID), respID, body, reqID, "ping")
	}
	return conn
}

// awaitGoroutineSettle polls until the goroutine count falls back to baseline (+2 tolerance for test-framework
// jitter); on timeout it dumps stacks to help locate the leak path.
func awaitGoroutineSettle(t *testing.T, baseline int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if runtime.NumGoroutine() <= baseline+2 {
			return
		}
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<20)
			n := runtime.Stack(buf, true)
			stacks := string(buf[:n])
			if len(stacks) > 8000 {
				stacks = stacks[:8000] + "\n...truncated..."
			}
			t.Fatalf("goroutines did not settle after ctx cancel: baseline %d, now %d\n%s",
				baseline, runtime.NumGoroutine(), stacks)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// assertConnClosedByServer asserts the server has actively closed the conn: the read yields a close-type error
// (EOF/reset), not a read deadline expiry (which would mean the conn is still open).
func assertConnClosedByServer(t *testing.T, conn net.Conn) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, err := tcptr.ReadFrame(conn)
	if err == nil {
		t.Fatal("server did not close the in-flight connection after ctx cancel")
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		t.Fatalf("read deadline hit before server close: connection still open after ctx cancel (%v)", err)
	}
}

// (a) TLS idle: after ctx cancel, Serve must return within the accept deadline period (<=1s),
// rather than blocking forever on the wrapper listener's Accept.
func TestServer_Serve_TLSIdleCancelReturnsPromptly(t *testing.T) {
	srv := newTLSServer(t)
	cancel, done := startServe(srv)

	// Complete one roundtrip first to prove Accept is working (rules out startup-race false green).
	probe := tlsEchoRoundtrip(t, srv, 1)
	_ = probe.Close()

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Serve after cancel = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return within 2s of ctx cancel on idle TLS listener")
	}
}

// (b) TLS in-flight conn: after cancel, Serve returns in bounded time, the server actively closes the in-flight conn,
// and serveConn + per-conn worker shut down in bounded time (no goroutine leak).
func TestServer_Serve_TLSInFlightCancelBoundedShutdown(t *testing.T) {
	srv := newTLSServer(t)
	baseline := runtime.NumGoroutine()
	cancel, done := startServe(srv)

	conn := tlsEchoRoundtrip(t, srv, 2)
	defer func() { _ = conn.Close() }()

	cancel()
	start := time.Now()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Serve after cancel = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not return in bounded time after cancel with in-flight TLS connection")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("Serve took %v to return after cancel", elapsed)
	}

	assertConnClosedByServer(t, conn)
	awaitGoroutineSettle(t, baseline)
}

// (c) plaintext regression: existing <=1s periodic cancel semantics are unaffected, and in-flight conns also shut down in bounded time.
func TestServer_Serve_PlaintextCancelStillBounded(t *testing.T) {
	handler := transportcore.HandlerFunc(func(_ context.Context, _ uint32, _ uint32, body []byte) ([]byte, error) {
		return body, nil
	})
	srv, err := NewServer(&Config{Address: "127.0.0.1:0", Insecure: true}, handler)
	if err != nil {
		t.Fatalf("NewServer(plaintext) error = %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	baseline := runtime.NumGoroutine()
	cancel, done := startServe(srv)

	conn, err := net.DialTimeout("tcp", srv.Addr(), time.Second)
	if err != nil {
		t.Fatalf("dial server: %v", err)
	}
	defer func() { _ = conn.Close() }()
	writeRequestFrame(t, conn, protocol.MsgHeartbeatRequest, 3, []byte("ping"))
	msgID, respID, body := readResponseFrame(t, conn, 3*time.Second)
	if msgID != protocol.MsgHeartbeatResponse || respID != 3 || string(body) != "ping" {
		t.Fatalf("echo response = msg %s req %d body %q", protocol.MsgIDString(msgID), respID, body)
	}

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Serve after cancel = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return within 2s of ctx cancel on idle plaintext listener")
	}

	assertConnClosedByServer(t, conn)
	awaitGoroutineSettle(t, baseline)
}

// listen structure regression: the underlying *net.TCPListener is reachable after TLS wrapping -- the wrapper does not forward
// SetDeadline, so Serve must set the accept deadline on the unwrapped result (prerequisite for the AUD-081
// fix); on the plaintext path both are the same object.
func TestListen_UnderlyingTCPListenerWired(t *testing.T) {
	t.Run("tls wrapped", func(t *testing.T) {
		dir := t.TempDir()
		certPath, keyPath := genSelfSignedCert(t, dir)
		ln, tcpLn, err := listen(&Config{Address: "127.0.0.1:0", CertFile: certPath, KeyFile: keyPath})
		if err != nil {
			t.Fatalf("listen(tls) error = %v", err)
		}
		defer func() { _ = ln.Close() }()
		if tcpLn == nil {
			t.Fatal("TLS path must return the underlying *net.TCPListener for accept deadlines")
		}
		if _, ok := ln.(*net.TCPListener); ok {
			t.Fatal("TLS path must wrap the raw listener, not return it directly")
		}
	})

	t.Run("plaintext unwrapped", func(t *testing.T) {
		ln, tcpLn, err := listen(&Config{Address: "127.0.0.1:0", Insecure: true})
		if err != nil {
			t.Fatalf("listen(plaintext) error = %v", err)
		}
		defer func() { _ = ln.Close() }()
		if tcpLn == nil {
			t.Fatal("plaintext path must expose the *net.TCPListener")
		}
		if raw, ok := ln.(*net.TCPListener); !ok || raw != tcpLn {
			t.Fatal("plaintext path must return the raw *net.TCPListener itself")
		}
	})
}
