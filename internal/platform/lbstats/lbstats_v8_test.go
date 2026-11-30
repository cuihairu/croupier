// Coverage targets: branches in Query where http.NewRequestWithContext fails
// (invalid URL) and where reading the response body fails (server interrupts
// the connection).
package lbstats

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestQuery_NewRequestError_V8(t *testing.T) {
	// A URL containing an invalid character makes url.Parse inside
	// http.NewRequestWithContext fail.
	s := NewLBStatsService("http://127.0.0.1:9090/\x7f")
	if !s.Enabled() {
		t.Fatal("expected service enabled")
	}
	_, err := s.Query(context.Background(), "haproxy_server_status")
	if err == nil {
		t.Fatal("expected request build error for invalid prometheus url")
	}
}

func TestQuery_BodyReadError_V8(t *testing.T) {
	// Hijack the connection: first send 200 response headers (declaring a
	// large Content-Length), then send a partial body and disconnect
	// immediately — the client's io.ReadAll reports unexpected EOF.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Error("server does not support hijack")
			return
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 1024\r\n\r\npartial-body"))
		_ = conn.Close()
	}))
	t.Cleanup(srv.Close)

	s := NewLBStatsService(srv.URL)
	_, err := s.Query(context.Background(), "haproxy_server_status")
	if err == nil {
		t.Fatal("expected body read error from interrupted response")
	}
}
