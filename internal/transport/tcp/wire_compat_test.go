package tcp

import (
	"context"
	"net"
	"testing"
	"time"

	coretcp "github.com/cuihairu/croupier/core/transport/tcp"
	transportcore "github.com/cuihairu/croupier/internal/transport"
	"github.com/cuihairu/croupier/pkg/protocol"
)

// Mixed-version compatibility regression (agent-core: after the transport base was
// consolidated into core/transport, the existing wire must not drift). internal/transport/tcp
// is core's shim, and production uses one path on each side: server side (cluster/interconnect
// listener) and client side (agent register channel). This file pins byte compatibility via cross-stack pairing: any drift in frame format or request-pairing semantics on either side turns the tests red.

// startEchoServer starts an internal shim server (echo handler) and returns the dial address.
func startEchoServer(t *testing.T) string {
	t.Helper()
	handler := transportcore.HandlerFunc(func(_ context.Context, _ uint32, _ uint32, body []byte) ([]byte, error) {
		return body, nil
	})
	srv, err := NewServer(&Config{Address: "127.0.0.1:0", Insecure: true}, handler)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
		_ = srv.Close()
	})
	return srv.Addr()
}

// TestWireCompat_FrameConstantsParity shim and core frame header/size-limit constants must
// match, so the same TCP stream is recognizable when old and new binaries are mixed.
func TestWireCompat_FrameConstantsParity(t *testing.T) {
	if FrameHeaderBytes != coretcp.FrameHeaderBytes {
		t.Fatalf("FrameHeaderBytes drift: shim=%d core=%d", FrameHeaderBytes, coretcp.FrameHeaderBytes)
	}
	if MaxFrameBytes != coretcp.MaxFrameBytes {
		t.Fatalf("MaxFrameBytes drift: shim=%d core=%d", MaxFrameBytes, coretcp.MaxFrameBytes)
	}
}

// TestWireCompat_CoreClientShimServer round-trips the new-base client (the path exercised
// by agent registration) with the production server (shim, same as the cluster/interconnect
// listener): frames, request pairing and response msgID mapping are consistent end to end.
func TestWireCompat_CoreClientShimServer(t *testing.T) {
	addr := startEchoServer(t)
	client, err := coretcp.NewClient(&coretcp.Config{
		Address:     addr,
		Insecure:    true,
		RecvTimeout: 5 * time.Second,
		SendTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("core NewClient: %v", err)
	}
	defer func() { _ = client.Close() }()

	respMsgID, respBody, err := client.Call(context.Background(), protocol.MsgHeartbeatRequest, []byte("ping-core"))
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if respMsgID != protocol.MsgHeartbeatResponse {
		t.Fatalf("resp msgID = %d, want %d", respMsgID, protocol.MsgHeartbeatResponse)
	}
	if string(respBody) != "ping-core" {
		t.Fatalf("payload echo mismatch: %q", respBody)
	}
}

// TestWireCompat_ShimClientCoreMuxConn round-trips the legacy-path client (shim) with the
// consolidated MuxConn (the exercised server-side path, same wiring as
// internal/server/tcp_listener): bidirectional multiplexing answers are recognized by a legacy single-frame requester.
func TestWireCompat_ShimClientCoreMuxConn(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	handler := transportcore.HandlerFunc(func(_ context.Context, _ uint32, _ uint32, body []byte) ([]byte, error) {
		return body, nil
	})
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		mux := coretcp.NewMuxConn(conn, &coretcp.Config{RecvTimeout: 5 * time.Second, SendTimeout: 5 * time.Second}, handler)
		ctx, cancel := context.WithCancel(context.Background())
		_ = mux.Run(ctx)
		cancel()
		_ = mux.Close()
		mux.Wait()
	}()

	client, err := NewClient(&Config{
		Address:     ln.Addr().String(),
		Insecure:    true,
		RecvTimeout: 5 * time.Second,
		SendTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("shim NewClient: %v", err)
	}
	defer func() { _ = client.Close() }()

	respMsgID, respBody, err := client.Call(context.Background(), protocol.MsgRegisterRequest, []byte("hello-mux"))
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if respMsgID != protocol.MsgRegisterResponse {
		t.Fatalf("resp msgID = %d, want %d", respMsgID, protocol.MsgRegisterResponse)
	}
	if string(respBody) != "hello-mux" {
		t.Fatalf("payload echo mismatch: %q", respBody)
	}
}
