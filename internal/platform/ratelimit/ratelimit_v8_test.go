// Coverage targets: Allow errors from WaitWithTimeout (closed limiter), empty-
// window reclamation in cleanup, local errors / store fallback / Reset errors
// in Distributed AllowN, and the TokenBucket minimal burst plus the full-bucket
// default branch.
package ratelimit

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestV8SlidingWindow_WaitWithTimeout_AllowError(t *testing.T) {
	sw := NewSlidingWindowLimiter(10, time.Minute)
	if err := sw.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	err := sw.WaitWithTimeout(context.Background(), "k", time.Second)
	if !errors.Is(err, ErrLimiterClosed) {
		t.Fatalf("expected ErrLimiterClosed, got %v", err)
	}
}

func TestV8SlidingWindow_CleanupRemovesEmptyWindow(t *testing.T) {
	sw := NewSlidingWindowLimiter(5, 20*time.Millisecond)
	defer func() { _ = sw.Close() }()

	// n=0 appends no timestamp, creating an empty window; cleanupInterval=40ms,
	// wait for reclamation.
	if _, err := sw.AllowN(context.Background(), "empty-key", 0); err != nil {
		t.Fatalf("AllowN(n=0): %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sw.mu.RLock()
		_, exists := sw.windows["empty-key"]
		sw.mu.RUnlock()
		if !exists {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("empty window was not cleaned up")
}

// v8ClosedLimiter implements AdvancedLimiter; every call returns ErrLimiterClosed.
type v8ClosedLimiter struct{}

func (v8ClosedLimiter) Allow(ctx context.Context, key string) (*RateLimitResult, error) {
	return nil, ErrLimiterClosed
}
func (v8ClosedLimiter) AllowN(ctx context.Context, key string, n int) (*RateLimitResult, error) {
	return nil, ErrLimiterClosed
}
func (v8ClosedLimiter) Wait(ctx context.Context, key string) error { return ErrLimiterClosed }
func (v8ClosedLimiter) WaitWithTimeout(ctx context.Context, key string, timeout time.Duration) error {
	return ErrLimiterClosed
}
func (v8ClosedLimiter) Reset(ctx context.Context, key string) error { return nil }
func (v8ClosedLimiter) GetStats(key string) *RateLimitStats         { return nil }

func TestV8Distributed_AllowN_LocalError(t *testing.T) {
	d := NewDistributedRateLimiter(newMemStore(), 5, time.Minute)
	d.local = v8ClosedLimiter{}
	_, err := d.AllowN(context.Background(), "k", 1)
	if err == nil {
		t.Fatal("expected local limiter error to propagate")
	}
}

func TestV8Distributed_AllowN_StoreErrorFallsBackLocal(t *testing.T) {
	store := newMemStore()
	store.err = errors.New("store down")
	d := NewDistributedRateLimiter(store, 5, time.Minute)

	res, err := d.AllowN(context.Background(), "k", 1)
	if err != nil {
		t.Fatalf("AllowN: %v", err)
	}
	if !res.Allowed {
		t.Fatal("expected local decision fallback to allow")
	}
}

func TestV8Distributed_Reset_StoreError(t *testing.T) {
	store := newMemStore()
	store.err = errors.New("store down")
	d := NewDistributedRateLimiter(store, 5, time.Minute)
	err := d.Reset(context.Background(), "k")
	if err == nil {
		t.Fatal("expected store reset error to propagate")
	}
}

func TestV8Distributed_AllowN_DistributedDenySetsRetryAfter(t *testing.T) {
	store := newMemStore()
	store.inc["k"] = 10 // distributed count already over the limit
	d := NewDistributedRateLimiter(store, 5, time.Minute)

	res, err := d.AllowN(context.Background(), "k", 1)
	if err != nil {
		t.Fatalf("AllowN: %v", err)
	}
	if res.Allowed {
		t.Fatal("expected distributed count to deny the request")
	}
	if res.RetryAfter <= 0 {
		t.Fatalf("expected positive RetryAfter, got %v", res.RetryAfter)
	}
}

func TestV8SlidingWindow_CleanupRemovesExpiredWindow(t *testing.T) {
	sw := NewSlidingWindowLimiter(5, 20*time.Millisecond)
	defer func() { _ = sw.Close() }()

	if _, err := sw.Allow(context.Background(), "stale-key"); err != nil {
		t.Fatalf("Allow: %v", err)
	}

	// Wait for the timestamp to expire (>20ms), then cleanup (40ms interval)
	// reclaims it via the allOld branch.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sw.mu.RLock()
		_, exists := sw.windows["stale-key"]
		sw.mu.RUnlock()
		if !exists {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("expired window was not cleaned up")
}

func TestV8TokenBucket_MinimalBurst(t *testing.T) {
	tb := NewTokenBucket(30, 0)
	// burst normalization: 0 → max(rpm/60,1)=1 (same semantics as the old
	// channel bucket capacity).
	if tb.lim.Burst() != 1 {
		t.Fatalf("expected minimal burst capacity 1, got %d", tb.lim.Burst())
	}
	// The bucket starts with one token, so it can be taken immediately.
	if err := tb.Wait(context.Background()); err != nil {
		t.Fatalf("Wait: %v", err)
	}
}

func TestV8TokenBucket_LimitAndBurstMapping(t *testing.T) {
	// The old implementation capped bucket capacity via the refill goroutine's
	// default drop branch; x/time/rate caps hard with the burst parameter and
	// accounts continuously by limit, mapping to rpm/60 requests per second.
	tb := NewTokenBucket(60000, 5)
	if got := tb.lim.Limit(); got != 1000 {
		t.Fatalf("expected limit 1000/s (60000rpm), got %v", got)
	}
	if tb.lim.Burst() != 5 {
		t.Fatalf("unexpected burst capacity %d", tb.lim.Burst())
	}
}
