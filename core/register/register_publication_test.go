package register

// AUD-092 regression: business-facing connection and readiness (Conn/Connected) publish only after
// registration confirmation (server ack); registration failure/timeout, replacement (new conn replaces old),
// and disconnect revoke it synchronously. During reconnect windows, task event/metric and other extended
// sends observe a definite not-ready state (Conn()==nil or Connected()==false), never a stale ready
// pointing at an unconfirmed/closed connection.
//
// Scenarios: (a) business side not-ready before ack; (b) ready with a confirmed conn after ack;
// (c) revocation on registration failure/timeout; (d) replacement swaps exactly once (no unconfirmed new generation,
// no leftover closed old generation); (e) revocation on disconnect. Also covers SetConn injection (injection counts
// as a confirmed session; nil is equivalent to disconnect).

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// (a)+(b) business side not-ready before register ack; ready with a confirmed conn after ack; publish precedes
// OnConnected (ready is already observable in the callback).
func TestConnPublishedOnlyAfterRegisterAck(t *testing.T) {
	release := make(chan struct{})
	conn := newFakeConn()
	conn.registerRelease = release
	s := &dialerScript{conns: []*fakeConn{conn}}

	var c *Client
	var onConnectedSeen atomic.Bool
	var onConnectedReady atomic.Bool
	cfg := fastCfg(s, func() {
		onConnectedSeen.Store(true)
		onConnectedReady.Store(c.Connected())
	})
	c = New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Start(ctx)

	// Register has been called (necessarily after dialing and placing the working conn) but has not acked:
	// the business side must see not-ready and must not expose an unconfirmed conn.
	waitFor(t, time.Second, func() bool {
		conn.mu.Lock()
		defer conn.mu.Unlock()
		return conn.registerCalls >= 1
	})
	assert.Nil(t, c.Conn(), "dialed-but-unregistered conn must not be exposed to business consumers")
	assert.False(t, c.Connected(), "business readiness must stay false before register ack")

	close(release)
	waitFor(t, time.Second, func() bool { return c.Conn() == Conn(conn) })
	assert.True(t, c.Connected())
	waitFor(t, time.Second, func() bool { return onConnectedSeen.Load() })
	assert.True(t, onConnectedReady.Load(),
		"OnConnected must fire after the business-facing publish (ready already observable)")
}

// (c)-failure arm: replacement registration fails; old generation closed, business side revoked to not-ready -- no stale
// ready pointing at closed gen1, and no exposure of unconfirmed gen2.
func TestRegisterFailureRevokesPublished(t *testing.T) {
	gen1 := newFakeConn()
	gen2 := newFakeConn()
	gen2.failNextRegister = 1
	s := &dialerScript{conns: []*fakeConn{gen1, gen2}}
	c := New(fastCfg(s, nil))
	ctx := context.Background()

	require.NoError(t, c.DialAndRegister(ctx))
	require.Equal(t, Conn(gen1), c.Conn())
	require.True(t, c.Connected())

	require.Error(t, c.DialAndRegister(ctx))
	assert.Nil(t, c.Conn(), "failed replacement must not leave any exposed conn")
	assert.False(t, c.Connected())
	assert.True(t, gen1.closed.Load(), "replaced conn must be closed")
	assert.True(t, gen2.closed.Load(), "unregisterable conn must be closed")
}

// (c)-timeout arm: hung replacement registration (no response) exits within the requestTimeout budget: during the hang
// window and after timeout, the business side stays definitely not-ready.
func TestRegisterTimeoutRevokesPublished(t *testing.T) {
	gen1 := newFakeConn()
	hang := newFakeConn()
	hang.registerRelease = make(chan struct{}) // never closed -> Register blocks until regCtx.Done
	s := &dialerScript{conns: []*fakeConn{gen1, hang}}
	cfg := fastCfg(s, nil)
	cfg.RequestTimeout = 60 * time.Millisecond
	c := New(cfg)
	ctx := context.Background()

	require.NoError(t, c.DialAndRegister(ctx))
	require.Equal(t, Conn(gen1), c.Conn())

	dialErr := make(chan error, 1)
	go func() { dialErr <- c.DialAndRegister(ctx) }()
	waitFor(t, time.Second, func() bool {
		hang.mu.Lock()
		defer hang.mu.Unlock()
		return hang.registerCalls >= 1
	})
	// Reconnect window: old generation revoked, new one unconfirmed -- business side definitely not-ready.
	assert.Nil(t, c.Conn(), "during reconnect window no stale or unconfirmed conn may be exposed")
	assert.False(t, c.Connected())

	require.Error(t, <-dialErr, "hanging register must exit within requestTimeout budget")
	assert.Nil(t, c.Conn())
	assert.False(t, c.Connected())
	assert.True(t, gen1.closed.Load())
	assert.True(t, hang.closed.Load())
}

// (d) replacement swaps exactly once: exposed state moves gen1 -> (nil window) -> gen2 in a single transition,
// no unconfirmed new generation exposed, no closed old generation left; publishes match confirmations 1:1 (OnConnected
// count), and sampling only ever sees confirmed connections appear as ready.
func TestReplacementSwapsExposedStateExactlyOnce(t *testing.T) {
	gen1 := newFakeConn()
	gen2 := newFakeConn()
	gen2Release := make(chan struct{})
	gen2.registerRelease = gen2Release
	s := &dialerScript{conns: []*fakeConn{gen1, gen2}}

	var c *Client
	var publishes atomic.Int64
	cfg := fastCfg(s, func() { publishes.Add(1) })
	c = New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	require.NoError(t, c.DialAndRegister(ctx))
	require.Equal(t, Conn(gen1), c.Conn())

	var pubMu sync.Mutex
	readySeen := map[Conn]bool{}
	var violation atomic.Bool
	stop := make(chan struct{})
	samplerDone := make(chan struct{})
	go func() {
		defer close(samplerDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if cur := c.Conn(); cur != nil && cur.Connected() {
				pubMu.Lock()
				readySeen[cur] = true
				pubMu.Unlock()
				// AUD-092 fix (also AUD-093): acked is set by fakeConn.Register at the instant
				// it produces ack -- before publish and paired with snapshot reads via c.mu, so sampling
				// observing gen2 ready always sees acked; no longer uses a test-goroutine marker set
				// only after <-dialErr (which had a window where publish preceded the marker,
				// causing ~1/200 false-positive failures).
				if cur == Conn(gen2) && !gen2.acked.Load() {
					violation.Store(true) // unconfirmed gen2 must not be exposed as ready
				}
			}
			time.Sleep(time.Millisecond)
		}
	}()
	waitFor(t, time.Second, func() bool {
		pubMu.Lock()
		defer pubMu.Unlock()
		return readySeen[Conn(gen1)]
	})

	dialErr := make(chan error, 1)
	go func() { dialErr <- c.DialAndRegister(ctx) }()
	waitFor(t, time.Second, func() bool {
		gen2.mu.Lock()
		defer gen2.mu.Unlock()
		return gen2.registerCalls >= 1
	})
	// Replacement window: gen1 closed and revoked, gen2 unconfirmed -- business side must see neither as ready.
	assert.Nil(t, c.Conn(), "replacement window must expose neither the closed gen1 nor the unconfirmed gen2")
	assert.False(t, c.Connected())
	assert.Equal(t, int64(1), publishes.Load(), "only gen1 ack may have published so far")

	close(gen2Release)
	require.NoError(t, <-dialErr)
	assert.Equal(t, Conn(gen2), c.Conn())
	assert.True(t, c.Connected())
	assert.True(t, gen1.closed.Load())

	waitFor(t, time.Second, func() bool {
		pubMu.Lock()
		defer pubMu.Unlock()
		return readySeen[Conn(gen2)]
	})
	close(stop)
	<-samplerDone

	pubMu.Lock()
	defer pubMu.Unlock()
	assert.Equal(t, map[Conn]bool{Conn(gen1): true, Conn(gen2): true}, readySeen,
		"only confirmed generations may ever be observed ready")
	assert.False(t, violation.Load(), "unconfirmed gen2 must never be observed ready")
	assert.Equal(t, int64(2), publishes.Load(), "each confirmed registration publishes exactly once")
}

// (e) disconnect revocation: a dead socket is observable as not-ready on the business side; failed self-heal dial
// (reconnect window) keeps the revocation -- no return to a stale ready pointing at the dead conn.
func TestDisconnectRevokesPublished(t *testing.T) {
	gen1 := newFakeConn()
	s := &dialerScript{conns: []*fakeConn{gen1}} // next dial exhausts the script (self-heal dial failure)
	c := New(fastCfg(s, nil))
	ctx := context.Background()

	require.NoError(t, c.DialAndRegister(ctx))
	require.True(t, c.Connected())

	require.NoError(t, gen1.Close())
	assert.False(t, c.Connected(), "dead socket must be observable as not-ready")

	require.Error(t, c.DialAndRegister(ctx), "reconnect dial failure")
	assert.Nil(t, c.Conn(), "disconnect must revoke the exposed conn, not keep a stale one")
	assert.False(t, c.Connected())
	assert.True(t, gen1.closed.Load())
}

// SetConn injection semantics: injection counts as a confirmed session (also lands in the business-facing snapshot;
// no registration handshake to wait for); passing nil is equivalent to disconnect (revokes both the working conn and snapshot).
func TestSetConnPublishSemantics(t *testing.T) {
	c := New(fastCfg(&dialerScript{}, nil))
	conn := newFakeConn()
	c.SetConn(conn)
	assert.Equal(t, Conn(conn), c.Conn())
	assert.True(t, c.Connected())

	c.SetConn(nil)
	assert.Nil(t, c.Conn())
	assert.False(t, c.Connected())
}
