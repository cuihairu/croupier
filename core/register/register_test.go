package register

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	corebackoff "github.com/cuihairu/croupier/core/backoff"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
)

type fakeConn struct {
	mu               sync.Mutex
	connected        bool
	registerCalls    int
	heartbeatCalls   int
	failNextRegister int
	failNextHB       int
	warnings         []string
	instanceID       string
	registerRelease  chan struct{}
	closed           atomic.Bool
	// acked is set the moment Register returns a successful ack (before registerOnce
	// publishes), giving the AUD-092 publication-order probe a race-free marker:
	// publication (inside the mu critical section) happens-after the ack, so a sampler holding the same lock reads a true acked after reading the snapshot.
	acked atomic.Bool
}

func newFakeConn() *fakeConn { return &fakeConn{connected: true} }

func (f *fakeConn) Connected() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.connected && !f.closed.Load()
}

func (f *fakeConn) Close() error {
	f.closed.Store(true)
	return nil
}

func (f *fakeConn) Register(ctx context.Context, _ *agentv1.RegisterRequest) (*agentv1.RegisterResponse, error) {
	f.mu.Lock()
	f.registerCalls++
	fail := false
	if f.failNextRegister > 0 {
		f.failNextRegister--
		fail = true
	}
	f.mu.Unlock()
	if f.registerRelease != nil {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-f.registerRelease:
		}
	}
	if fail {
		return nil, errors.New("register rejected")
	}
	f.acked.Store(true)
	return &agentv1.RegisterResponse{InstanceId: f.instanceID, Warnings: f.warnings}, nil
}

func (f *fakeConn) Heartbeat(_ context.Context, _ *agentv1.HeartbeatRequest) (*agentv1.HeartbeatResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.heartbeatCalls++
	if f.failNextHB > 0 {
		f.failNextHB--
		return nil, errors.New("heartbeat timeout")
	}
	return &agentv1.HeartbeatResponse{}, nil
}

// dialerScript replays connections/errors per script: consumes errs first, then returns conns in order.
type dialerScript struct {
	mu       sync.Mutex
	conns    []*fakeConn
	errs     []error
	dialCnt  atomic.Int64
	payloadN atomic.Int64
}

func (s *dialerScript) dial(context.Context) (Conn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dialCnt.Add(1)
	if len(s.errs) > 0 {
		err := s.errs[0]
		s.errs = s.errs[1:]
		return nil, err
	}
	if len(s.conns) == 0 {
		return nil, errors.New("dial script exhausted")
	}
	c := s.conns[0]
	s.conns = s.conns[1:]
	return c, nil
}

func (s *dialerScript) count() int64 { return s.dialCnt.Load() }

func (s *dialerScript) payload(context.Context) (*agentv1.RegisterRequest, error) {
	s.payloadN.Add(1)
	return &agentv1.RegisterRequest{AgentId: "agent-1"}, nil
}

func fastCfg(s *dialerScript, onConnected func()) Config {
	return Config{
		AgentID:           "agent-1",
		Dial:              s.dial,
		Payload:           s.payload,
		OnConnected:       onConnected,
		HeartbeatInterval: 5 * time.Millisecond,
		NewDialBackoff:    func() corebackoff.BackOff { return corebackoff.Exponential(time.Millisecond, 2*time.Millisecond, 2) },
		NewSyncBackoff:    func() corebackoff.BackOff { return corebackoff.Exponential(time.Millisecond, 2*time.Millisecond, 2) },
	}
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func TestStartRegistersAndReportsOwner(t *testing.T) {
	conn := newFakeConn()
	conn.instanceID = "inst-1"
	conn.warnings = []string{"registration_materialize_failed"}
	s := &dialerScript{conns: []*fakeConn{conn}}

	var connected atomic.Int64
	c := New(fastCfg(s, func() { connected.Add(1) }))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Start(ctx)

	waitFor(t, time.Second, func() bool { return connected.Load() > 0 })
	assert.Equal(t, "inst-1", c.OwnerInstance())
	assert.True(t, c.Connected())
	assert.Equal(t, int64(1), s.payloadN.Load())
	conn.mu.Lock()
	assert.Equal(t, 1, conn.registerCalls)
	conn.mu.Unlock()

	// Conn() snapshot for extension sends; Stop closes the current connection.
	assert.NotNil(t, c.Conn())
	c.Stop()
	assert.True(t, conn.closed.Load())
	assert.False(t, c.Connected())
}

func TestStartInitialFailureReconnectsInBackground(t *testing.T) {
	good := newFakeConn()
	s := &dialerScript{errs: []error{errors.New("dial refused")}, conns: []*fakeConn{good}}
	c := New(fastCfg(s, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Start(ctx)

	waitFor(t, 2*time.Second, func() bool { return c.Connected() })
	assert.Equal(t, int64(2), s.count()) // first dial failed + reconnect succeeded
}

func TestConcurrentDialSkipsWhileInFlight(t *testing.T) {
	release := make(chan struct{})
	inflight := newFakeConn()
	inflight.registerRelease = release
	s := &dialerScript{conns: []*fakeConn{inflight}}
	c := New(fastCfg(s, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Start(ctx)

	waitFor(t, time.Second, func() bool { return s.count() == 1 })

	err := c.DialAndRegister(ctx)
	require.ErrorIs(t, err, ErrDialInProgress)
	assert.Equal(t, int64(1), s.count())

	close(release)
	waitFor(t, time.Second, func() bool { return c.Conn() == Conn(inflight) })
}

func TestStopCancelsInFlightRegister(t *testing.T) {
	release := make(chan struct{})
	inflight := newFakeConn()
	inflight.registerRelease = release
	s := &dialerScript{conns: []*fakeConn{inflight}}
	c := New(fastCfg(s, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Start(ctx)

	waitFor(t, time.Second, func() bool { return s.count() == 1 })

	done := make(chan struct{})
	go func() {
		c.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Stop did not wait for canceled register")
	}

	assert.ErrorIs(t, c.DialAndRegister(context.Background()), ErrClientStopped)
	assert.Equal(t, int64(1), s.count())
	assert.Nil(t, c.Conn())
}

func TestHeartbeatFailureThresholdTriggersReconnect(t *testing.T) {
	bad := newFakeConn()
	bad.failNextHB = 2 // 2 consecutive heartbeat failures = default threshold
	good := newFakeConn()
	s := &dialerScript{conns: []*fakeConn{bad, good}}

	c := New(fastCfg(s, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Start(ctx)

	// Heartbeat failures reach threshold -> reconnect to a new connection (which no longer fails).
	waitFor(t, 2*time.Second, func() bool { return c.Conn() == Conn(good) })
	assert.True(t, bad.closed.Load())
	assert.Equal(t, int64(2), s.count())
}

func TestHeartbeatRecoveryReregisters(t *testing.T) {
	conn := newFakeConn()
	conn.failNextHB = 1 // first heartbeat fails (below threshold), then recovers
	s := &dialerScript{conns: []*fakeConn{conn}}

	c := New(fastCfg(s, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Start(ctx)

	// Recovery path: re-register keeps the session fresh -> registerCalls reaches 2.
	waitFor(t, 2*time.Second, func() bool {
		conn.mu.Lock()
		defer conn.mu.Unlock()
		return conn.registerCalls >= 2
	})
	conn.mu.Lock()
	assert.GreaterOrEqual(t, conn.heartbeatCalls, 2)
	conn.mu.Unlock()
}

func TestSyncRetriesWithBackoff(t *testing.T) {
	conn := newFakeConn()
	conn.failNextRegister = 2
	s := &dialerScript{conns: []*fakeConn{conn}}
	c := New(fastCfg(s, nil))
	c.setConn(conn)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	assert.NoError(t, c.Sync(ctx)) // 3 attempts: fail, fail, success
	conn.mu.Lock()
	assert.Equal(t, 3, conn.registerCalls)
	conn.mu.Unlock()

	// Sync fails with no connection.
	c.setConn(nil)
	assert.Error(t, c.Sync(ctx))
}

func TestNilClientSafe(t *testing.T) {
	var c *Client
	assert.Empty(t, c.OwnerInstance())
	c.Stop()
	assert.Error(t, c.Sync(context.Background()))
}

func TestPayloadErrorPropagates(t *testing.T) {
	s := &dialerScript{}
	cfg := fastCfg(s, nil)
	cfg.Payload = func(context.Context) (*agentv1.RegisterRequest, error) {
		return nil, errors.New("no payload")
	}
	c := New(cfg)
	c.setConn(newFakeConn())
	err := c.registerOnce(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "build register payload")
}

// Default backoff settings regression (assertions moved from internal/app/agent during K2
// consolidation): reconnect 5s->60s x1.5 jitter 0.5; register sync 200ms->2s.
func TestDefaultBackoffKnobs(t *testing.T) {
	c := &Client{}
	d, ok := c.newDialBackoff().(*corebackoff.ExponentialBackOff)
	require.True(t, ok)
	require.Equal(t, 5*time.Second, d.InitialInterval)
	require.Equal(t, 1.5, d.Multiplier)
	require.Equal(t, 60*time.Second, d.MaxInterval)
	require.Equal(t, 0.5, d.RandomizationFactor)

	s, ok := c.newSyncBackoff().(*corebackoff.ExponentialBackOff)
	require.True(t, ok)
	require.Equal(t, 200*time.Millisecond, s.InitialInterval)
	require.Equal(t, 2*time.Second, s.MaxInterval)
}
