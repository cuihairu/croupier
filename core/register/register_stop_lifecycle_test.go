package register

// AUD-093 regression: Stop covers the lifecycle of both the Agent startup path and direct dialing. For in-flight dials
// (window after the pre-dial check, before the dial returns) and in-flight registration acks that return after Stop:
// (a) the connection must be closed; (b) the business-visible snapshot stays nil (no resurrection of Connected);
// (c) OnConnected is not fired; (d) reconnect/heartbeat loops do not restart.
//
// Scenario map: (a) direct dial returns after Stop -> connection closed, state dead, no callback;
// (a') the Start-driven first dial ignores cancellation and returns during Stop's teardown wait -> same teardown, no
// callback; (b) registration ack returns after Stop -> no publish, no callback; (c) loops settle after Stop
// (no more dials, Start must not restart loops); (d) normal Start/Stop cycle behavior is unchanged
// (including AUD-092 semantics: publish only after ack, publish before OnConnected).

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gatedDialer builds a dialer that ignores ctx cancellation (reproducing the window where a real dialer is unaware of cancellation):
// it reports started on entry (buffer 1, non-blocking), then hangs until release is closed.
func gatedDialer(started chan<- struct{}, release <-chan struct{}, conn Conn) Dialer {
	return func(context.Context) (Conn, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return conn, nil
	}
}

// (a) direct dial returns after Stop: connection closed, no install, no publish, no callback -- reproducing the
// "Stop returned, then a pending dial was released, client flipped back
// to Connected (and OnConnected fired)" dual-probe incident shape.
func TestDialLateReturnAfterStopStaysDead(t *testing.T) {
	conn := newFakeConn()
	dialStarted := make(chan struct{}, 1)
	release := make(chan struct{})
	var onConnected atomic.Bool
	cfg := fastCfg(&dialerScript{}, func() { onConnected.Store(true) })
	cfg.Dial = gatedDialer(dialStarted, release, conn)
	c := New(cfg)

	// direct dial (caller's own ctx, not governed by lifecycle) -- hangs after the pre-dial check passes.
	dialErr := make(chan error, 1)
	go func() { dialErr <- c.DialAndRegister(context.Background()) }()
	waitFor(t, time.Second, func() bool {
		select {
		case <-dialStarted:
			return true
		default:
			return false
		}
	})

	// Stop completes first (no connection to close at this point), then the dial is released.
	c.Stop()
	close(release)

	require.ErrorIs(t, <-dialErr, ErrClientStopped, "late dial must be rejected with ErrClientStopped")
	assert.True(t, conn.closed.Load(), "late-returned dial conn must be closed")
	assert.Nil(t, c.Conn(), "published snapshot must stay nil after stop")
	assert.False(t, c.Connected(), "client must not resurrect to Connected after stop")
	assert.False(t, onConnected.Load(), "OnConnected must not fire after stop")
	assert.ErrorIs(t, c.DialAndRegister(context.Background()), ErrClientStopped)
}

// (a') the Start-driven first dial ignores cancellation and returns during Stop's lifecycleWG.Wait:
// install/publish are rejected by the same stop guard, OnConnected not fired (Stop's teardown wait does not revive).
func TestStartDrivenLateDialReinedInAtStop(t *testing.T) {
	conn := newFakeConn()
	dialStarted := make(chan struct{}, 1)
	var onConnected atomic.Bool
	var c *Client
	cfg := fastCfg(&dialerScript{}, func() { onConnected.Store(true) })
	// A dialer that ignores ctx cancellation and returns only after lifecycle cancellation (later than the stop guard set) --
	// deterministically reproduces "dial returns during Stop's teardown wait", ruling out the unrelated race where
	// "the dial starts before Stop" (in that case install happens first and Stop's own cleanup covers it). The closure
	// references variable c, which must be declared before assignment: Config is copied by value, so Dial must be set before New.
	cfg.Dial = func(context.Context) (Conn, error) {
		select {
		case dialStarted <- struct{}{}:
		default:
		}
		<-c.lifecycleCtx.Done()
		return conn, nil
	}
	c = New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Start(ctx)
	waitFor(t, time.Second, func() bool {
		select {
		case <-dialStarted:
			return true
		default:
			return false
		}
	})

	// Stop blocks on the loop teardown wait; the dial returns during that wait (later than the stop guard set).
	stopped := make(chan struct{})
	go func() {
		c.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("Stop did not return after late dial settled")
	}

	assert.True(t, conn.closed.Load(), "late dial conn must be closed")
	assert.Nil(t, c.Conn())
	assert.False(t, c.Connected())
	assert.False(t, onConnected.Load(), "late dial must not fire OnConnected")
	assert.ErrorIs(t, c.DialAndRegister(context.Background()), ErrClientStopped)
}

// (b) registration ack returns after Stop: the ack does not publish business-visible state, does not fire OnConnected,
// and does not start a new dial.
func TestRegisterAckRacingStopDoesNotResurrect(t *testing.T) {
	release := make(chan struct{})
	conn := newFakeConn()
	conn.registerRelease = release
	s := &dialerScript{conns: []*fakeConn{conn}}
	var onConnected atomic.Bool
	cfg := fastCfg(s, func() { onConnected.Store(true) })
	c := New(cfg)

	// direct dial has installed the working connection; registration is in flight.
	dialErr := make(chan error, 1)
	go func() { dialErr <- c.DialAndRegister(context.Background()) }()
	waitFor(t, time.Second, func() bool {
		conn.mu.Lock()
		defer conn.mu.Unlock()
		return conn.registerCalls >= 1
	})

	// Stop fully tears down: closes the in-flight connection and clears the snapshot; only then is the ack released.
	c.Stop()
	require.True(t, conn.closed.Load(), "Stop must close the in-flight conn")
	require.Nil(t, c.Conn(), "Stop must clear the published snapshot")
	require.False(t, onConnected.Load())

	close(release)
	require.ErrorIs(t, <-dialErr, ErrClientStopped, "post-stop ack must be rejected")
	assert.Nil(t, c.Conn(), "post-stop ack must not publish business-visible state")
	assert.False(t, c.Connected())
	assert.False(t, onConnected.Load(), "post-stop ack must not fire OnConnected")
	assert.Equal(t, int64(1), s.count(), "no further dials after stop")
}

// (c) loops settle after Stop: the reconnect loop stops dialing (count frozen), Start must not restart
// any loop, and DialAndRegister is rejected outright.
func TestLoopsDoNotRestartAfterStop(t *testing.T) {
	s := &dialerScript{} // script exhausted -> dial fails -> reconnect loop keeps retrying with backoff
	var onConnected atomic.Bool
	c := New(fastCfg(s, func() { onConnected.Store(true) }))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Start(ctx)

	waitFor(t, 2*time.Second, func() bool { return s.count() >= 3 })
	c.Stop()
	settled := s.count()

	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, settled, s.count(), "no dial attempts may happen after Stop returns")
	assert.Nil(t, c.Conn())
	assert.False(t, c.Connected())
	assert.False(t, onConnected.Load())

	// Start on a stopped client returns early -- no loop restart, no dial.
	c.Start(ctx)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, settled, s.count(), "Start after Stop must not restart loops")
	assert.ErrorIs(t, c.DialAndRegister(context.Background()), ErrClientStopped)
	assert.Equal(t, settled, s.count())
}

// (d) normal Start/Stop cycles are unchanged: publish after ack (AUD-092 semantics preserved), OnConnected
// fires exactly once; Stop closes the connection, clears the snapshot, and fires no extra callback.
func TestStartStopCycleUnchanged(t *testing.T) {
	conn := newFakeConn()
	conn.instanceID = "inst-1"
	s := &dialerScript{conns: []*fakeConn{conn}}
	var onConnected atomic.Int64
	c := New(fastCfg(s, func() { onConnected.Add(1) }))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Start(ctx)

	waitFor(t, time.Second, func() bool { return c.Connected() })
	assert.Equal(t, Conn(conn), c.Conn())
	assert.Equal(t, "inst-1", c.OwnerInstance())
	assert.Equal(t, int64(1), onConnected.Load())

	c.Stop()
	assert.True(t, conn.closed.Load())
	assert.Nil(t, c.Conn())
	assert.False(t, c.Connected())
	assert.Equal(t, int64(1), onConnected.Load(), "no extra OnConnected after stop")
}
