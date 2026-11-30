package ratelimit

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// C-026: GetStats on a window with empty timestamps must return zero values
// instead of panicking with index -1. Empty windows are genuinely reachable:
// AllowN over the limit (n>maxRequests) creates the window but writes no
// timestamps (the rejection path has no append), or the limit is hit after all
// window timestamps have been pruned; GetStats on such a window triggers it
// before cleanup deletes the empty window.
func TestSlidingWindowGetStats_EmptyWindow(t *testing.T) {
	sw := NewSlidingWindowLimiter(1, time.Minute)
	defer func() { _ = sw.Close() }()

	// maxRequests=1 with n=2 over the limit: the window is created (the map
	// entry exists) but timestamps stays empty.
	res, err := sw.AllowN(context.Background(), "empty-key", 2)
	require.NoError(t, err)
	assert.False(t, res.Allowed)

	// Before the fix: len(timestamps)-1 = -1 → index out of range panic.
	require.NotPanics(t, func() {
		stats := sw.GetStats("empty-key")
		require.NotNil(t, stats)
		assert.Equal(t, "empty-key", stats.Key)
		assert.Equal(t, 1, stats.CurrentTokens) // maxRequests(1) - 0
		assert.True(t, stats.LastRequest.IsZero(), "空窗口 LastRequest 应为零值")
	})
}
