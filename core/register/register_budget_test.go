package register

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSyncOnce_BoundedByRequestTimeout verifies ARCH-022: a single SyncOnce registration
// also applies the requestTimeout bound — a hanging Register (no response) exits within budget, never blocking forever.
func TestSyncOnce_BoundedByRequestTimeout(t *testing.T) {
	hang := newFakeConn()
	hang.registerRelease = make(chan struct{}) // never closed -> Register blocks until ctx.Done
	s := &dialerScript{conns: []*fakeConn{hang}}
	cfg := fastCfg(s, nil)
	cfg.RequestTimeout = 60 * time.Millisecond
	c := New(cfg)
	c.setConn(hang)

	start := time.Now()
	err := c.SyncOnce(context.Background())
	elapsed := time.Since(start)
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled),
		"expected deadline/cancel error, got: %v", err)
	// exits within budget: a hanging Register must not block it long-term.
	assert.Less(t, elapsed, 2*time.Second, "SyncOnce should exit within budget, took %v", elapsed)
	assert.GreaterOrEqual(t, elapsed, 40*time.Millisecond, "should not exit before requestTimeout")
}

// TestDialAndRegister_RegisterBounded verifies ARCH-022: DialAndRegister's registration call
// applies the same requestTimeout bound — with no registration response it exits within budget and closes the half-open connection.
func TestDialAndRegister_RegisterBounded(t *testing.T) {
	hang := newFakeConn()
	hang.registerRelease = make(chan struct{}) // never closed -> Register blocks until ctx.Done
	s := &dialerScript{conns: []*fakeConn{hang}}
	cfg := fastCfg(s, nil)
	cfg.RequestTimeout = 60 * time.Millisecond
	c := New(cfg)

	start := time.Now()
	err := c.DialAndRegister(context.Background())
	elapsed := time.Since(start)
	require.Error(t, err)
	assert.Less(t, elapsed, 2*time.Second, "DialAndRegister should exit within budget, took %v", elapsed)
	// half-open connection must be closed and the connection snapshot cleared.
	assert.True(t, hang.closed.Load(), "half-open conn should be closed on register failure")
	assert.Nil(t, c.Conn())
}

// TestRegisterCtx_CallerDeadlinePriority verifies ARCH-022: when the caller's deadline is earlier than
// requestTimeout, the caller's wins (the earlier one), and requestTimeout never extends a hanging call.
func TestRegisterCtx_CallerDeadlinePriority(t *testing.T) {
	cfg := fastCfg(&dialerScript{}, nil)
	cfg.RequestTimeout = 10 * time.Second // default tier, far later than the caller
	c := New(cfg)

	callerCtx, callerCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer callerCancel()
	regCtx, cancel := c.registerCtx(callerCtx)
	defer cancel()

	deadline, ok := regCtx.Deadline()
	require.True(t, ok, "registerCtx should carry a deadline")
	// deadline should be ≈ the caller's deadline (50ms), not 10s.
	assert.Less(t, time.Until(deadline), 500*time.Millisecond,
		"caller deadline should win, remaining=%v", time.Until(deadline))
	assert.True(t, time.Until(deadline) > 0, "deadline should be in the future")
}

// TestRegisterCtx_NoCallerDeadlineUsesBudget verifies ARCH-022: with no caller deadline,
// the requestTimeout bound applies (default 10s tier).
func TestRegisterCtx_NoCallerDeadlineUsesBudget(t *testing.T) {
	cfg := fastCfg(&dialerScript{}, nil)
	cfg.RequestTimeout = 250 * time.Millisecond
	c := New(cfg)

	regCtx, cancel := c.registerCtx(context.Background())
	defer cancel()
	deadline, ok := regCtx.Deadline()
	require.True(t, ok)
	remaining := time.Until(deadline)
	assert.Greater(t, remaining, 100*time.Millisecond,
		"no caller deadline → use requestTimeout budget, remaining=%v", remaining)
	assert.Less(t, remaining, 400*time.Millisecond,
		"no caller deadline → use requestTimeout budget, remaining=%v", remaining)
}
