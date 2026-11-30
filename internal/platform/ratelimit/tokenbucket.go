// Package ratelimit provides rate limiting utilities for platform providers.
package ratelimit

import (
	"context"

	"golang.org/x/time/rate"
)

// Limiter defines the rate limiting interface.
type Limiter interface {
	// Wait blocks until a token is available or context is canceled.
	Wait(ctx context.Context) error
}

// TokenBucket is a token-bucket rate limiter that delegates the bucket to
// golang.org/x/time/rate.Limiter (the official Go extended library, which does
// its accounting on a monotonic clock). It replaces the old hand-written channel
// bucket — the latter refilled tokens one ticker tick at a time, kept a
// goroutine resident per bucket, and its wait semantics were sensitive to slow
// machine timing (TestSlidingWindowWaitVariants flaking repeatedly is evidence
// of the same family). Capability matrix #2 (Batch B): replaced.
type TokenBucket struct {
	lim *rate.Limiter
}

// NewTokenBucket creates a new token bucket rate limiter.
// requestsPerMinute is the maximum requests allowed per minute.
// burstSize is the maximum burst size.
func NewTokenBucket(requestsPerMinute, burstSize int) *TokenBucket {
	if requestsPerMinute <= 0 {
		requestsPerMinute = 60
	}
	if burstSize <= 0 {
		burstSize = requestsPerMinute / 60
		if burstSize < 1 {
			burstSize = 1
		}
	}

	return &TokenBucket{
		lim: rate.NewLimiter(rate.Limit(requestsPerMinute)/60.0, burstSize),
	}
}

// Wait waits for a token to be available.
func (tb *TokenBucket) Wait(ctx context.Context) error {
	return tb.lim.Wait(ctx)
}

// Allow performs a non-blocking check: when a token is available it is taken
// immediately and true is returned; otherwise false is returned immediately.
func (tb *TokenBucket) Allow() bool {
	return tb.lim.Allow()
}
