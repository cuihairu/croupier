package ratelimit

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// maxRequests=0: Allow always rejects, and an empty window has RetryAfter
// exactly 0, hitting WaitWithTimeout's waitTime<=0 -> 10ms fallback, finally
// returning ErrRateLimitExceeded due to deadline exceeded.
func TestSlidingWindowWaitWithTimeoutNonPositiveRetryAfter(t *testing.T) {
	sw := NewSlidingWindowLimiter(0, 200*time.Millisecond)
	defer func() { _ = sw.Close() }()

	start := time.Now()
	err := sw.WaitWithTimeout(context.Background(), "zero-limit", 120*time.Millisecond)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrRateLimitExceeded), "got %v", err)
	assert.Less(t, time.Since(start), 5*time.Second, "应在 deadline 附近返回而非长眠")
}
