package ratelimit

import (
	"context"
	"testing"
	"time"
)

// TestSlidingWindowCleanupKeepsWindowWithFutureTimestamp: when cleanup inspects
// a window that still has young timestamps, it must keep that window
// (the allOld=false branch). Construction: inject a future timestamp directly —
// it can never expire at any tick, so hitting the branch does not depend on
// precise scheduling.
func TestSlidingWindowCleanupKeepsWindowWithFutureTimestamp(t *testing.T) {
	sw := NewSlidingWindowLimiter(5, 40*time.Millisecond)
	defer func() { _ = sw.Close() }()

	// Create the window through the normal path first, then inject a future
	// timestamp so the window stays permanently young from cleanup's view.
	if _, err := sw.Allow(context.Background(), "keep-me"); err != nil {
		t.Fatalf("Allow: %v", err)
	}
	sw.mu.Lock()
	if w, ok := sw.windows["keep-me"]; ok {
		w.mu.Lock()
		w.timestamps = []time.Time{time.Now().Add(time.Hour)}
		w.mu.Unlock()
	}
	sw.mu.Unlock()

	// Wait for at least one cleanup tick (interval = windowSize*2 = 80ms),
	// leaving a 3x margin.
	time.Sleep(240 * time.Millisecond)

	if sw.GetStats("keep-me") == nil {
		t.Fatal("window with young timestamp must survive cleanup")
	}
}
