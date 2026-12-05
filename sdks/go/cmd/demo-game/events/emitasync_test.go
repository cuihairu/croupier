package events

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// DGR-008: the async path retries transient ingest failures a bounded
// number of times, then drops the event — it must never spin forever.

type countingServer struct {
	mu    sync.Mutex
	failN int
	hits  int
}

func (c *countingServer) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.hits++
		if c.failN > 0 {
			c.failN--
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"accepted":1,"rejected":0}`))
	}
}

func (c *countingServer) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits
}

func newEmitterAt(t *testing.T, url string) *Emitter {
	t.Helper()
	t.Setenv(EnvEndpoint, url)
	t.Setenv(EnvSecret, "emit-async-secret")
	return NewEmitter("demo-game", "demo")
}

func TestEmitAsyncRetriesUntilSuccess(t *testing.T) {
	c := &countingServer{failN: 2}
	server := httptest.NewServer(c.handler())
	defer server.Close()

	e := newEmitterAt(t, server.URL)
	e.EmitAsync("player_pay", map[string]any{"playerId": "20001", "amount": 88})

	// Attempts land at ~0ms, ~200ms, ~600ms (linear backoff 200ms × attempt).
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if c.count() >= 3 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := c.count(); got != 3 {
		t.Fatalf("bounded retry should succeed on attempt 3, requests = %d", got)
	}
	// Delivered — no further attempts may follow.
	time.Sleep(600 * time.Millisecond)
	if got := c.count(); got != 3 {
		t.Fatalf("retry continued after success, requests = %d", got)
	}
}

func TestEmitAsyncDropsAfterBoundedRetries(t *testing.T) {
	c := &countingServer{failN: 1 << 30} // always fails
	server := httptest.NewServer(c.handler())
	defer server.Close()

	e := newEmitterAt(t, server.URL)
	e.EmitAsync("activity_published", map[string]any{"activityId": "act-4001", "version": 1})

	// Exactly emitAttempts requests, then the event is dropped silently.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if c.count() >= emitAttempts {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(700 * time.Millisecond)
	if got := c.count(); got != emitAttempts {
		t.Fatalf("retries must stop at %d attempts, requests = %d", emitAttempts, got)
	}
}

func TestEmitAsyncNoopWhenDisabled(t *testing.T) {
	t.Setenv(EnvEndpoint, "") // disabled
	e := NewEmitter("demo-game", "demo")
	// Must return immediately without spawning anything.
	done := make(chan struct{})
	go func() {
		e.EmitAsync("player_login", map[string]any{"playerId": "20001"})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("EmitAsync blocked while disabled")
	}
}
