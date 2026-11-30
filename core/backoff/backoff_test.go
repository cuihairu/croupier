package backoff

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExponentialKnobs(t *testing.T) {
	b := Exponential(5*time.Second, 60*time.Second, 1.5)
	assert.Equal(t, 5*time.Second, b.InitialInterval)
	assert.Equal(t, 60*time.Second, b.MaxInterval)
	assert.Equal(t, 1.5, b.Multiplier)

	// multiplier<=0 uses the cenkalti default 1.5; setting 0 would spin in place.
	d := Exponential(200*time.Millisecond, 2*time.Second, 0)
	assert.Equal(t, 1.5, d.Multiplier)
	assert.Equal(t, 200*time.Millisecond, d.InitialInterval)
	assert.Equal(t, 2*time.Second, d.MaxInterval)
}

// Capability matrix #1 (Batch A) regression, migrated from internal/app/agent: backoff
// parameters are pinned at injection points, avoiding real timing waits (prefer-injection-over-timing-tests).
// Jitter window [d*(1-r), d*(1+r)] with r=0.5: no value leaves [Initial/2, Max*1.5];
// with Multiplier=1.5, 40 samples must reach MaxInterval (max sample >= Max/2).
func TestExponentialSequenceGrowsWithinBounds(t *testing.T) {
	b := Exponential(5*time.Second, 60*time.Second, 1.5)
	lo := 5 * time.Second / 2
	hi := 60 * time.Second * 3 / 2
	maxSeen := time.Duration(0)
	for i := 0; i < 40; i++ {
		d := b.NextBackOff()
		require.GreaterOrEqual(t, d, lo)
		require.LessOrEqual(t, d, hi)
		if d > maxSeen {
			maxSeen = d
		}
	}
	require.GreaterOrEqual(t, maxSeen, 60*time.Second/2)
}

func TestConstant(t *testing.T) {
	b := Constant(time.Second)
	for range 3 {
		assert.Equal(t, time.Second, b.NextBackOff())
	}
}

func TestSleepCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	assert.False(t, Sleep(ctx, time.Hour))
	// backoff.Stop (-1) has the same semantics as zero: no waiting, only checks ctx liveness.
	assert.True(t, Sleep(context.Background(), Stop))
	assert.False(t, Sleep(ctx, 0))
}

func TestSleepZeroWithLiveContext(t *testing.T) {
	assert.True(t, Sleep(context.Background(), 0))
}

func TestSleepElapsed(t *testing.T) {
	start := time.Now()
	assert.True(t, Sleep(context.Background(), 5*time.Millisecond))
	assert.Less(t, time.Since(start), time.Second)
}
