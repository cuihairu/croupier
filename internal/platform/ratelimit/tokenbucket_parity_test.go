package ratelimit

import (
	"context"
	"testing"
	"time"
)

// legacyTokenBucket is a verbatim copy of the channel-based token bucket that
// preceded the library switch, kept only as a parity baseline (capability
// matrix #2 Batch B acceptance item: parity of the new vs. old admission
// sequence). Production now uses x/time/rate (tokenbucket.go); this copy must
// never be moved back into production code.
type legacyTokenBucket struct {
	tokens     chan struct{}
	refillRate time.Duration
}

func newLegacyTokenBucket(requestsPerMinute, burstSize int) *legacyTokenBucket {
	if requestsPerMinute <= 0 {
		requestsPerMinute = 60
	}
	if burstSize <= 0 {
		burstSize = requestsPerMinute / 60
		if burstSize < 1 {
			burstSize = 1
		}
	}
	tb := &legacyTokenBucket{
		tokens:     make(chan struct{}, burstSize),
		refillRate: time.Minute / time.Duration(requestsPerMinute),
	}
	for i := 0; i < burstSize; i++ {
		tb.tokens <- struct{}{}
	}
	go tb.refill()
	return tb
}

func (tb *legacyTokenBucket) refill() {
	ticker := time.NewTicker(tb.refillRate)
	defer ticker.Stop()
	for range ticker.C {
		select {
		case tb.tokens <- struct{}{}:
		default:
			// Bucket is full, discard token
		}
	}
}

func (tb *legacyTokenBucket) tryAcquire() bool {
	select {
	case <-tb.tokens:
		return true
	default:
		return false
	}
}

// TestTokenBucketParity checks that at the same (rpm,burst) the new and old
// implementations agree semantically: an immediate burst of burst tokens → no
// admission for one refill interval after the burst is drained → at least one
// token restored once the interval has passed. Assertions only take the
// slow-machine-safe direction — elapsed time can only make "more tokens
// available", never refill a drained bucket early; the margin on the refusal
// side is the refill interval 1s minus the 50ms probe window (a 950ms
// scheduling-scale cushion).
func TestTokenBucketParity(t *testing.T) {
	legacy := newLegacyTokenBucket(60, 3)
	tb := NewTokenBucket(60, 3)
	ctx := context.Background()

	// Immediate burst: all burst=3 tokens admitted (identical in both).
	for i := 0; i < 3; i++ {
		if err := tb.Wait(ctx); err != nil {
			t.Fatalf("new bucket burst wait %d: %v", i, err)
		}
		if !legacy.tryAcquire() {
			t.Fatalf("legacy bucket burst token %d missing", i)
		}
	}

	// Within the 50ms probe window after the burst is drained, neither
	// implementation may refill (refill interval is 1s).
	ctx50, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := tb.Wait(ctx50); err == nil {
		t.Fatal("new bucket should not refill within 50ms at 60rpm")
	}
	if legacy.tryAcquire() {
		t.Fatal("legacy bucket should not refill within 50ms at 60rpm")
	}

	// After one refill interval (>=1.15s), both implementations restore >=1 token.
	time.Sleep(1150 * time.Millisecond)
	if !tb.Allow() {
		t.Fatal("new bucket should have a token after 1.15s at 60rpm")
	}
	if !legacy.tryAcquire() {
		t.Fatal("legacy bucket should have a token after 1.15s at 60rpm")
	}
}
