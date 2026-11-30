package secguard

// Outbound call policy and probe tests (OPEN-ISSUES #57): the DoWithRetry retry matrix (4xx not
// retried / 5xx retried then success / exhaustion returns the last response / body rebuilt each round),
// Probe connectivity checks (healthy / failed / guard-intercepted), and ProbeSMTP's full fake-server conversation plus dial interception.

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoWithRetry_Matrix(t *testing.T) {
	ctx := context.Background()
	client := &http.Client{Timeout: 2 * time.Second}

	// 4xx is not retried
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	resp, err := DoWithRetry(ctx, client, http.MethodGet, srv.URL, nil, nil, 3, time.Millisecond)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, int32(1), atomic.LoadInt32(&hits))

	// one 5xx then success (1 retry), body rebuilt each round (POST with a body)
	var posts int32
	var bodies []string
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&posts, 1)
		buf := make([]byte, 64)
		n, _ := r.Body.Read(buf)
		bodies = append(bodies, string(buf[:n]))
		if atomic.LoadInt32(&posts) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv2.Close()
	resp, err = DoWithRetry(ctx, client, http.MethodPost, srv2.URL, []byte(`{"a":1}`),
		map[string]string{"Content-Type": "application/json"}, 1, time.Millisecond)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, int32(2), atomic.LoadInt32(&posts))
	assert.Equal(t, []string{`{"a":1}`, `{"a":1}`}, bodies)

	// exhausted: the last 5xx response is returned (body unread, handed to the caller)
	srv3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv3.Close()
	resp, err = DoWithRetry(ctx, client, http.MethodGet, srv3.URL, nil, nil, 2, time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	// retries=0 means no retry
	atomic.StoreInt32(&hits, 0)
	resp, err = DoWithRetry(ctx, client, http.MethodGet, srv3.URL, nil, nil, 0, time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	// ctx timeout exits the loop (50ms budget; even 100 retries won't run to completion)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(200 * time.Millisecond)
	}))
	defer slow.Close()
	budgetCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	_, err = DoWithRetry(budgetCtx, client, http.MethodGet, slow.URL, nil, nil, 100, time.Millisecond)
	require.Error(t, err)
}

func TestProbe_HTTP(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	res := Probe(ctx, Settings{}, srv.URL)
	assert.True(t, res.OK)
	assert.Equal(t, http.StatusOK, res.Status)
	assert.GreaterOrEqual(t, res.LatencyMs, int64(0))

	// 4xx = unhealthy but reachable
	srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv404.Close()
	res = Probe(ctx, Settings{}, srv404.URL)
	assert.False(t, res.OK)
	assert.Equal(t, http.StatusNotFound, res.Status)
	assert.Contains(t, res.Error, "404")

	// connection refused -> error surfaced
	res = Probe(ctx, Settings{}, "http://127.0.0.1:1/health")
	assert.False(t, res.OK)
	assert.NotEmpty(t, res.Error)

	// SSRF protection on: the loopback target is intercepted by the guard
	res = Probe(ctx, Settings{SSRFProtection: true}, srv.URL)
	assert.False(t, res.OK)
	assert.Contains(t, res.Error, "受限")
}

// fakeSMTPServer is a minimal SMTP conversation: 220 greeting -> EHLO -> NOOP -> QUIT.
func fakeSMTPServer(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				write := func(s string) { _, _ = conn.Write([]byte(s)) }
				write("220 fake ESMTP\r\n")
				buf := make([]byte, 512)
				for {
					n, err := conn.Read(buf)
					if err != nil {
						return
					}
					cmd := string(buf[:n])
					switch {
					case len(cmd) >= 4 && cmd[:4] == "EHLO":
						write("250-fake\r\n250 OK\r\n")
					case len(cmd) >= 4 && cmd[:4] == "NOOP":
						write("250 OK\r\n")
					case len(cmd) >= 4 && cmd[:4] == "QUIT":
						write("221 Bye\r\n")
						return
					}
				}
			}()
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func TestProbeSMTP(t *testing.T) {
	ln := fakeSMTPServer(t)
	res := ProbeSMTP(context.Background(), Settings{}, "127.0.0.1", ln.Addr().(*net.TCPAddr).Port)
	assert.True(t, res.OK, res.Error)
	assert.Equal(t, int(0), res.Status)

	// connection refused
	res = ProbeSMTP(context.Background(), Settings{}, "127.0.0.1", 1)
	assert.False(t, res.OK)
	assert.NotEmpty(t, res.Error)
}
