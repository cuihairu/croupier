package register

// Additional tests for registration.go / loops.go: SyncAttempts attempts<=0 normalization, pre-ctx
// cancellation exit and backoff interrupted by ctx (sleepBackoff false) branches; Sync's nil
// receiver branch; SetConn / SetOwnerInstance / SetHeartbeatInterval /
// SetRequestTimeout assignment and ignored (<=0 / nil) branches; Stop's early exit without a lifecycle;
// Start's nil and already-stopped early exits; DialAndRegister's nil receiver branch;
// lifecycleContext lazy init; RunReconnectLoop's backoff-interrupted exit and
// continue-retry branch; RunHeartbeatLoop's default interval tier, active reconnect on disconnect (success and
// failure branches), continue after threshold reconnect failure, and re-register failure after recovery; plus
// heartbeatTimeout / maxHeartbeatFailures default tiers.
//
// Honestly skipped: Start's DialAndRegister success branch (covered by TestStartRegistersAnd
// ReportsOwner) and RunReconnectLoop's successful exit branch (covered by TestStartInitial
// FailureReconnectsInBackground); the branch where the threshold reconnect resets the counter and
// succeeds again (covered by TestHeartbeatFailureThresholdTriggersReconnect);
// the re-register success branch after recovery (covered by TestHeartbeatRecoveryReregisters). This file only
// adds error/guard branches from the above list not reached by existing tests.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	corebackoff "github.com/cuihairu/croupier/core/backoff"
)

func TestSyncAttemptsGuards(t *testing.T) {
	ctx := context.Background()

	// attempts<=0 -> treated as 1 attempt (returns on success)
	conn := newFakeConn()
	c := New(fastCfg(&dialerScript{conns: []*fakeConn{conn}}, nil))
	c.setConn(conn)
	require.NoError(t, c.SyncAttempts(ctx, 0))
	conn.mu.Lock()
	require.Equal(t, 1, conn.registerCalls)
	conn.mu.Unlock()

	// pre-ctx cancellation -> exit immediately
	c2 := New(fastCfg(&dialerScript{}, nil))
	c2.setConn(newFakeConn())
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, c2.SyncAttempts(cctx, 3), context.Canceled)

	// ctx canceled during backoff -> interrupt the wait and return ctx.Err()
	failing := newFakeConn()
	failing.failNextRegister = 1
	cfg := fastCfg(&dialerScript{}, nil)
	cfg.NewSyncBackoff = func() corebackoff.BackOff {
		return corebackoff.Exponential(10*time.Second, 10*time.Second, 1)
	}
	c3 := New(cfg)
	c3.setConn(failing)
	bctx, bcancel := context.WithCancel(ctx)
	time.AfterFunc(30*time.Millisecond, bcancel)
	require.ErrorIs(t, c3.SyncAttempts(bctx, 2), context.Canceled)
}

func TestConfigSettersAndTrivialAccessors(t *testing.T) {
	cfg := fastCfg(&dialerScript{}, nil)
	c := New(cfg)

	// SetConn injects a snapshot
	conn := newFakeConn()
	c.SetConn(conn)
	require.Equal(t, Conn(conn), c.Conn())

	// SetOwnerInstance records directly
	c.SetOwnerInstance("inst-9")
	require.Equal(t, "inst-9", c.OwnerInstance())

	// SetHeartbeatInterval: positive values take effect, <=0 and nil receiver are ignored
	c.SetHeartbeatInterval(9 * time.Second)
	require.Equal(t, 9*time.Second, c.cfg.HeartbeatInterval)
	c.SetHeartbeatInterval(0)
	require.Equal(t, 9*time.Second, c.cfg.HeartbeatInterval)
	c.SetHeartbeatInterval(-time.Second)
	require.Equal(t, 9*time.Second, c.cfg.HeartbeatInterval)
	var nilC *Client
	nilC.SetHeartbeatInterval(time.Second)

	// SetRequestTimeout behaves the same
	c.SetRequestTimeout(12 * time.Second)
	require.Equal(t, 12*time.Second, c.cfg.RequestTimeout)
	c.SetRequestTimeout(0)
	require.Equal(t, 12*time.Second, c.cfg.RequestTimeout)
	nilC.SetRequestTimeout(time.Second)

	// Stop exits early without a lifecycle (zero-value Client never went through New)
	var zero Client
	zero.Stop()

	// lifecycleContext lazy init
	lazy := &Client{}
	require.NotNil(t, lazy.lifecycleContext())

	// heartbeatTimeout / maxHeartbeatFailures default tiers
	require.Equal(t, 3*time.Second, c.heartbeatTimeout())
	require.Equal(t, 2, c.maxHeartbeatFailures())
	cfg.HeartbeatTimeout = 5 * time.Second
	cfg.MaxHeartbeatFailures = 7
	c2 := New(cfg)
	require.Equal(t, 5*time.Second, c2.heartbeatTimeout())
	require.Equal(t, 7, c2.maxHeartbeatFailures())
}

func TestStartAndDialNilGuards(t *testing.T) {
	// Start: nil receiver and already-stopped client both exit early
	(*Client)(nil).Start(context.Background())
	(&Client{}).Start(context.Background())

	// DialAndRegister: nil receiver
	require.ErrorContains(t, (*Client)(nil).DialAndRegister(context.Background()),
		"register client is nil")
}

func TestRunReconnectLoopInterruptedAndContinue(t *testing.T) {
	// backoff interrupted by ctx -> exit
	s := &dialerScript{errs: []error{errors.New("dial refused")}}
	cfg := fastCfg(s, nil)
	cfg.NewDialBackoff = func() corebackoff.BackOff {
		return corebackoff.Exponential(10*time.Second, 10*time.Second, 1)
	}
	c := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(30*time.Millisecond, cancel)
	c.RunReconnectLoop(ctx) // synchronous return means interrupted exit
	require.Equal(t, int64(1), s.count())

	// backoff succeeds -> keep retrying (short backoff, at least two rounds)
	s2 := &dialerScript{errs: []error{errors.New("dial refused")}}
	c2 := New(fastCfg(s2, nil))
	ctx2, cancel2 := context.WithCancel(context.Background())
	time.AfterFunc(80*time.Millisecond, cancel2)
	c2.RunReconnectLoop(ctx2)
	require.GreaterOrEqual(t, s2.count(), int64(2))
}

func TestHeartbeatLoopDefaultIntervalAndReconnect(t *testing.T) {
	// default interval tier (interval<=0 -> 3s): runs and returns, no panic
	cfg := fastCfg(&dialerScript{}, nil)
	cfg.HeartbeatInterval = 0
	c := New(cfg)
	c.setConn(newFakeConn())
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(40*time.Millisecond, cancel)
	c.RunHeartbeatLoop(ctx)

	// disconnect (no connection) -> active reconnect succeeds -> continue
	good := newFakeConn()
	s := &dialerScript{conns: []*fakeConn{good}}
	c2 := New(fastCfg(s, nil))
	ctx2, cancel2 := context.WithCancel(context.Background())
	time.AfterFunc(80*time.Millisecond, cancel2)
	c2.RunHeartbeatLoop(ctx2)
	require.GreaterOrEqual(t, s.count(), int64(1))
	require.Equal(t, Conn(good), c2.Conn())

	// heartbeat hits threshold -> reconnect fails -> log and continue (the later disconnect path reaches this too)
	bad := newFakeConn()
	bad.failNextHB = 2
	s3 := &dialerScript{errs: []error{errors.New("dial down")}}
	c3 := New(fastCfg(s3, nil))
	c3.setConn(bad)
	ctx3, cancel3 := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel3)
	c3.RunHeartbeatLoop(ctx3)
	require.GreaterOrEqual(t, s3.count(), int64(1))
	require.True(t, bad.closed.Load())
}

func TestHeartbeatRecoveryReregisterFailure(t *testing.T) {
	// recovery after heartbeat failure (below threshold) -> re-register fails -> log warning and continue
	conn := newFakeConn()
	conn.failNextHB = 1
	conn.failNextRegister = 1
	s := &dialerScript{conns: []*fakeConn{conn}}
	c := New(fastCfg(s, nil))
	c.setConn(conn)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(120*time.Millisecond, cancel)
	c.RunHeartbeatLoop(ctx)

	conn.mu.Lock()
	require.GreaterOrEqual(t, conn.registerCalls, 1, "recovery re-register must be attempted")
	conn.mu.Unlock()
}
