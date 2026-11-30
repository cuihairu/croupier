// Package backoff unifies retry/backoff knobs (matrix batch A decision: cenkalti/backoff/v5).
// It only consolidates usage without a new implementation: call sites move from building their
// own NewExponentialBackOff with per-field assignment to a shared constructor, avoiding multiple styles.
package backoff

import (
	"context"
	"time"

	v5 "github.com/cenkalti/backoff/v5"
)

// ExponentialBackOff is an alias with the same name as the cenkalti implementation, so callers don't need the underlying package for return-type annotations.
type ExponentialBackOff = v5.ExponentialBackOff

// BackOff is an alias with the same name as the cenkalti interface.
type BackOff = v5.BackOff

// Stop is the backoff-termination signal (v5 semantics: NextBackOff returning Stop means giving up).
const Stop = v5.Stop

// Exponential returns exponential backoff: initial as the start, max as the cap, multiplier
// as the growth factor; multiplier<=0 uses the cenkalti default (1.5). Reset() then drives
// NextBackOff. v5 default has randomized jitter (0.5), naturally avoiding thundering herds.
func Exponential(initial, max time.Duration, multiplier float64) *ExponentialBackOff {
	b := v5.NewExponentialBackOff()
	b.InitialInterval = initial
	b.MaxInterval = max
	if multiplier > 0 {
		b.Multiplier = multiplier
	}
	b.Reset()
	return b
}

// Constant returns fixed-interval backoff.
func Constant(interval time.Duration) v5.BackOff {
	return v5.NewConstantBackOff(interval)
}

// Sleep waits for backoff duration d or ctx cancellation; returns false if ctx is cancelled
// and the caller should exit immediately (time.Sleep ignores cancellation; ctx checks during
// the wait only happen on the next round). d<=0 (Stop or zero) does not wait, returning ctx status.
func Sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
