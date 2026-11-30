package healthprobe

// Coverage for scattered branches: HTTP/TCP checker constructor defaults and failure paths, HeartbeatFile write
// failure branches, Manager nil guards and deterministic execution of Add after start, all ProbePolicy validation
// branches and EffectiveInterval layer-by-layer continue/fallback, Probe.Run/RunDynamic fallback
// branches, ProtocolChecker probe-time failure branches (stub conn + injected dialer).

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
)

func TestCheckerConstructorsDefaultTimeouts(t *testing.T) {
	assert.Equal(t, 5*time.Second, NewHTTPChecker("http://x", 0).Client.Timeout)
	assert.Equal(t, 3*time.Second, NewTCPChecker("127.0.0.1:1", 0).DialTimeout)

	// HTTP request assembly failure (bad URL, reported before the request is sent)
	err := NewHTTPChecker("://bad", time.Second).Check(context.Background())
	require.Error(t, err)

	// TCP dial failure
	err = NewTCPChecker("127.0.0.1:1", 50*time.Millisecond).Check(context.Background())
	require.Error(t, err)
}

func TestHeartbeatFileFailureBranches(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o644))

	// parent directory cannot be created
	err := NewHeartbeatFile(filepath.Join(blocker, "hb")).Beat()
	require.ErrorContains(t, err, "create heartbeat dir")

	// path is a directory -> write fails
	dir := filepath.Join(t.TempDir(), "as-dir")
	require.NoError(t, os.Mkdir(dir, 0o755))
	err = NewHeartbeatFile(dir).Beat()
	require.ErrorContains(t, err, "write heartbeat")

	// file does not exist -> LastBeat/Age are both unavailable
	hb := NewHeartbeatFile(filepath.Join(t.TempDir(), "never-beat"))
	_, ok := hb.LastBeat()
	assert.False(t, ok)
	_, ok = hb.Age()
	assert.False(t, ok)
}

func TestManagerNilGuardsAndConstructFailures(t *testing.T) {
	var nilManager *Manager
	require.ErrorContains(t, nilManager.Add(httpTarget("x")), "nil manager")
	require.ErrorContains(t, nilManager.Remove("x"), "nil manager")
	assert.Nil(t, nilManager.Probes())

	_, err := NewManager(nil, "", "", nil, nil)
	require.ErrorContains(t, err, "no targets configured")

	// target validation failure -> overall error, no partial assembly
	_, err = NewManager([]TargetConfig{{Name: "  ", Category: TargetCategoryGame, Type: TargetTypeTCP, Address: "x:1"}}, "", "", nil, nil)
	require.Error(t, err)
}

func TestManagerAddAfterStartDeterministic(t *testing.T) {
	// Wait for the first target to actually run, then add the second -- the startNow branch (immediate start)
	// and the "skip already-started entries" branch are exercised deterministically (the old test raced goroutines, causing coverage drift).
	var probes atomic.Int32
	m := NewDynamicManager("", "", nil, func(Result) { probes.Add(1) })
	m.Add(httpTarget("first"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { m.StartDynamic(ctx, nil); close(done) }()

	require.Eventually(t, func() bool { return probes.Load() >= 1 },
		2*time.Second, 10*time.Millisecond)
	require.NoError(t, m.Add(httpTarget("second")))
	require.Eventually(t, func() bool { return probes.Load() >= 2 },
		2*time.Second, 10*time.Millisecond, "post-start add must run")
	assert.Len(t, m.Probes(), 2)

	// Remove misses existing entries -> takes the continue branch, then not found
	require.ErrorContains(t, m.Remove("ghost"), "not found")

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("manager start did not exit after ctx cancel")
	}
}

func TestProbePolicyValidateAllBranches(t *testing.T) {
	// nil policy passes validation
	var nilPolicy *ProbePolicy
	require.NoError(t, nilPolicy.Validate())
	assert.Equal(t, DefaultInterval, nilPolicy.BaseInterval())
	assert.Equal(t, DefaultInterval, nilPolicy.EffectiveInterval("t", time.Now()))
	assert.True(t, nilPolicy.AutoBoostEnabled())

	p := &ProbePolicy{Interval: "5x"}
	require.ErrorContains(t, p.Validate(), "probe policy interval")

	p = &ProbePolicy{Targets: []ProbePolicyTarget{{Target: "  "}}}
	require.ErrorContains(t, p.Validate(), "target name is required")

	p = &ProbePolicy{Targets: []ProbePolicyTarget{
		{Target: "a", Interval: "30s"}, {Target: "a", Interval: "30s"},
	}}
	require.ErrorContains(t, p.Validate(), `duplicate target "a"`)

	p = &ProbePolicy{Targets: []ProbePolicyTarget{{Target: "a", Interval: "bad"}}}
	require.ErrorContains(t, p.Validate(), "probe policy targets[a] interval")

	p = &ProbePolicy{Windows: []ProbePolicyWindow{{Start: "25:00", End: "26:00"}}}
	require.ErrorContains(t, p.Validate(), "windows[0] start")

	p = &ProbePolicy{Windows: []ProbePolicyWindow{{Start: "08:00", End: "bad"}}}
	require.ErrorContains(t, p.Validate(), "windows[0] end")

	p = &ProbePolicy{Windows: []ProbePolicyWindow{{Start: "09:00", End: "08:00"}}}
	require.ErrorContains(t, p.Validate(), "end must be after start")

	p = &ProbePolicy{Windows: []ProbePolicyWindow{{Start: "08:00", End: "09:00", Interval: "xx"}}}
	require.ErrorContains(t, p.Validate(), "windows[0] interval")

	p = &ProbePolicy{Events: []ProbePolicyEvent{{At: "not-rfc3339"}}}
	require.ErrorContains(t, p.Validate(), "must be RFC3339")

	p = &ProbePolicy{Events: []ProbePolicyEvent{{At: "2026-01-01T00:00:00Z", Duration: "bad"}}}
	require.ErrorContains(t, p.Validate(), "events[0] duration")

	p = &ProbePolicy{Events: []ProbePolicyEvent{{At: "2026-01-01T00:00:00Z", Duration: "1h", Interval: "bad"}}}
	require.ErrorContains(t, p.Validate(), "events[0] interval")
}

func TestProbePolicyEffectiveIntervalLayers(t *testing.T) {
	now := time.Date(2026, 11, 9, 10, 30, 0, 0, time.UTC)
	inWindowAt := "2026-11-09T10:00:00Z"

	// event layer hit (duration covers now)
	p := &ProbePolicy{Events: []ProbePolicyEvent{{At: inWindowAt, Duration: "1h", Interval: "2s"}}}
	assert.Equal(t, 2*time.Second, p.EffectiveInterval("t", now))

	// bad event At -> continue to the window layer
	p = &ProbePolicy{
		Events:  []ProbePolicyEvent{{At: "bad", Duration: "1h", Interval: "2s"}},
		Windows: []ProbePolicyWindow{{Start: "10:00", End: "11:00", Interval: "4s"}},
	}
	assert.Equal(t, 4*time.Second, p.EffectiveInterval("t", now))

	// bad event duration -> continue to the window layer
	p = &ProbePolicy{
		Events:  []ProbePolicyEvent{{At: inWindowAt, Duration: "bad", Interval: "2s"}},
		Windows: []ProbePolicyWindow{{Start: "10:00", End: "11:00", Interval: "6s"}},
	}
	assert.Equal(t, 6*time.Second, p.EffectiveInterval("t", now))

	// bad event interval -> policyDurationOr falls back to DefaultInterval
	p = &ProbePolicy{Events: []ProbePolicyEvent{{At: inWindowAt, Duration: "1h", Interval: "nope"}}}
	assert.Equal(t, DefaultInterval, p.EffectiveInterval("t", now))

	// bad window start -> continue -> base
	p = &ProbePolicy{Windows: []ProbePolicyWindow{{Start: "bad", End: "11:00", Interval: "4s"}}}
	assert.Equal(t, DefaultInterval, p.EffectiveInterval("t", now))

	// bad window end -> continue -> base
	p = &ProbePolicy{Windows: []ProbePolicyWindow{{Start: "10:00", End: "bad", Interval: "4s"}}}
	assert.Equal(t, DefaultInterval, p.EffectiveInterval("t", now))

	// window hit but does not cover now -> base; bad BaseInterval -> defensive fallback
	p = &ProbePolicy{Interval: "broken"}
	assert.Equal(t, DefaultInterval, p.BaseInterval())
}

func TestProbeTargetGetterAndFallbackLoops(t *testing.T) {
	pr := New("db-primary", SemanticsReadiness, CheckerFunc(func(context.Context) error { return nil }))
	assert.Equal(t, "db-primary", pr.Target())

	// no window available -> CurrentWindow miss branch
	_, open := pr.CurrentWindow()
	assert.False(t, open)

	// probe failure -> Result.Err carries the value
	p := New("x", SemanticsLiveness, CheckerFunc(func(context.Context) error {
		return errors.New("boom")
	}))
	res := p.ProbeOnce(context.Background())
	require.False(t, res.OK)
	assert.Contains(t, res.Err, "boom")
}

func TestProbeRunAndDynamicFallbacks(t *testing.T) {
	var runs atomic.Int32
	p := New("run-x", SemanticsLiveness, CheckerFunc(func(context.Context) error {
		runs.Add(1)
		return nil
	}))

	// Run (fixed interval closure) -> first probe runs immediately, cancel exits
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.Run(ctx, time.Hour); close(done) }()
	require.Eventually(t, func() bool { return runs.Load() >= 1 }, 2*time.Second, 5*time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not exit after cancel")
	}

	// RunDynamic: nil intervalFn / returning <=0 both fall back to DefaultInterval
	var runs2 atomic.Int32
	p2 := New("run-y", SemanticsLiveness, CheckerFunc(func(context.Context) error {
		runs2.Add(1)
		return nil
	}))
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan struct{})
	go func() { p2.RunDynamic(ctx2, func(time.Time) time.Duration { return 0 }); close(done2) }()
	require.Eventually(t, func() bool { return runs2.Load() >= 1 }, 2*time.Second, 5*time.Millisecond)
	cancel2()
	select {
	case <-done2:
	case <-time.After(2 * time.Second):
		t.Fatal("RunDynamic did not exit after cancel")
	}
}

func TestDBCheckerOpenUnknownDriverFails(t *testing.T) {
	// unknown driver -> sql.Open reports immediately (lazy-connection driver families do not report
	// at Open; this takes the early-failure branch of the Open path)
	c := &DBChecker{Driver: "no-such-driver", DSN: "x"}
	err := c.CheckWith(context.Background(), nil)
	require.ErrorContains(t, err, "db open")
}

func TestCheckerContextDeadlineTightens(t *testing.T) {
	// upper-level ctx deadline is earlier -> the tighter one wins (same semantics on the TCP side and the protocol step side)
	deadlined, cancel := context.WithDeadline(context.Background(), time.Now().Add(time.Nanosecond))
	defer cancel()
	require.Error(t, NewTCPChecker("127.0.0.1:1", time.Second).Check(deadlined))

	// protocol step side: ctx deadline is tighter than the step timeout, a normal reply passes immediately (no waiting)
	conn := &stubProtoConn{reads: [][]byte{[]byte("ok")}}
	c := handBuiltProtocol(conn, StepSpec{Name: "a"})
	require.NoError(t, c.Check(deadlined))
}

func TestICMPPingOnceWithoutContextDeadline(t *testing.T) {
	// drive pingOnce directly (no ctx deadline -> falls back to the checker timeout branch)
	c := NewICMPChecker("127.0.0.1", 200*time.Millisecond, 1)
	c.open = func(string, string) (net.PacketConn, error) {
		return &fakeICMPConn{
			reply: func(req []byte) ([]byte, error) {
				return echoReplyOf(t, icmpProtocolIPv4, req, nil, ipv4ReplyType()), nil
			},
		}, nil
	}
	ip, err := net.ResolveIPAddr("ip", "127.0.0.1")
	require.NoError(t, err)
	require.NoError(t, c.pingOnce(context.Background(), ip))
}

// ipv4ReplyType answer echo type (a small helper inside the test file, avoiding scattered conversions).
func ipv4ReplyType() icmp.Type { return ipv4.ICMPTypeEchoReply }

// failTimeline a timeline double that always fails AppendWindow (a metric failure does not blow up the probe chain).
type failTimeline struct{}

func (failTimeline) AppendWindow(WindowEvent) error { return errors.New("disk full") }

func TestProbeTimelineAppendFailureWarnsOnly(t *testing.T) {
	var runs atomic.Int32
	p := New("tl-x", SemanticsReadiness, CheckerFunc(func(context.Context) error {
		if runs.Add(1) == 1 {
			return errors.New("down")
		}
		return nil
	}), WithThresholds(1, 1), WithTimeline(failTimeline{}))

	res := p.ProbeOnce(context.Background())
	require.False(t, res.OK) // window opens
	res = p.ProbeOnce(context.Background())
	require.True(t, res.OK) // window closes; both window events go through the append-failure branch
	assert.GreaterOrEqual(t, runs.Load(), int32(2))
}

func TestProbeRunClosureAndNilIntervalFallback(t *testing.T) {
	// internal checker cancel: guarantees intervalFn runs after ProbeOnce (no race)
	ctx, cancel := context.WithCancel(context.Background())
	var runs atomic.Int32
	p := New("run-z", SemanticsLiveness, CheckerFunc(func(context.Context) error {
		if runs.Add(1) == 1 {
			cancel()
		}
		return nil
	}))
	p.Run(ctx, time.Hour) // the fixed interval closure runs at least once, then exits

	// RunDynamic nil intervalFn -> DefaultInterval fallback closure
	ctx2, cancel2 := context.WithCancel(context.Background())
	var runs2 atomic.Int32
	p2 := New("run-w", SemanticsLiveness, CheckerFunc(func(context.Context) error {
		if runs2.Add(1) == 1 {
			cancel2()
		}
		return nil
	}))
	p2.RunDynamic(ctx2, nil)
}

// containsHex successful normalization path (send/prefix are covered by existing cases)
func TestProtocolCheckerContainsHexNormalize(t *testing.T) {
	chk, err := NewProtocolChecker("127.0.0.1:1", []StepSpec{
		{Name: "hs", Expect: StepExpect{ContainsHex: "4f4b"}},
	}, 0)
	require.NoError(t, err)
	assert.Equal(t, []byte("OK"), chk.Steps[0].Expect.Contains)
	assert.Empty(t, chk.Steps[0].Expect.ContainsHex)
}

func TestFileTimelineFailureBranches(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o644))

	// parent directory cannot be created
	_, err := OpenFileTimeline(filepath.Join(blocker, "tl.jsonl"))
	require.ErrorContains(t, err, "create timeline dir")

	// cannot open (target is a directory)
	dir := filepath.Join(t.TempDir(), "as-dir")
	require.NoError(t, os.Mkdir(dir, 0o755))
	_, err = OpenFileTimeline(dir)
	require.ErrorContains(t, err, "open timeline file")

	// happy path: write one entry -> Close -> second Close is idempotent -> Append reports closed
	path := filepath.Join(t.TempDir(), "tl.jsonl")
	tl, err := OpenFileTimeline(path)
	require.NoError(t, err)
	require.NoError(t, tl.AppendWindow(WindowEvent{Kind: EventUnavailable}))
	require.NoError(t, tl.Close())
	require.NoError(t, tl.Close())
	require.ErrorContains(t, tl.AppendWindow(WindowEvent{}), "timeline closed")

	// LoadTimeline: a bad line reports a decode error and keeps the parsed prefix; empty lines are skipped
	bad := filepath.Join(t.TempDir(), "bad.jsonl")
	require.NoError(t, os.WriteFile(bad, []byte("{\"kind\":\"unavailable\"}\n\n{bad}\n"), 0o644))
	events, err := LoadTimeline(bad)
	require.ErrorContains(t, err, "decode timeline line")
	require.Len(t, events, 1)
}

func TestProcessCheckerFindProcessFailure(t *testing.T) {
	// unix FindProcess succeeds even for a nonexistent pid; a negative pid takes the FindProcess error branch
	// (environments where it is unreachable skip).
	if _, err := os.FindProcess(-1); err != nil {
		err = NewProcessChecker(-1).Check(context.Background())
		require.ErrorContains(t, err, "find process")
	}
}

// ---- protocol.go ----

func TestProtocolCheckerNormalizeRestConflicts(t *testing.T) {
	// contains/prefix double-write conflict + bad hex + constructor-time bad regexp
	_, err := NewProtocolChecker("127.0.0.1:1", []StepSpec{
		{Name: "a", Expect: StepExpect{Contains: []byte("A"), ContainsHex: "41"}},
	}, 0)
	require.ErrorContains(t, err, "contains and containsHex are mutually exclusive")

	_, err = NewProtocolChecker("127.0.0.1:1", []StepSpec{
		{Name: "a", Expect: StepExpect{Prefix: []byte("A"), PrefixHex: "41"}},
	}, 0)
	require.ErrorContains(t, err, "prefix and prefixHex are mutually exclusive")

	_, err = NewProtocolChecker("127.0.0.1:1", []StepSpec{
		{Name: "a", Expect: StepExpect{ContainsHex: "zz"}},
	}, 0)
	require.ErrorContains(t, err, "invalid containsHex")

	_, err = NewProtocolChecker("127.0.0.1:1", []StepSpec{
		{Name: "a", Expect: StepExpect{PrefixHex: "zz"}},
	}, 0)
	require.ErrorContains(t, err, "invalid prefixHex")

	_, err = NewProtocolChecker("127.0.0.1:1", []StepSpec{
		{Name: "a", Expect: StepExpect{Regexp: "("}},
	}, 0)
	require.ErrorContains(t, err, "invalid regexp")
}

// stubProtoConn a net.Conn double: SetDeadline/Write can inject faults; Read returns the
// preset data in sequence, then blocks until the deadline.
type stubProtoConn struct {
	reads        [][]byte
	readErr      error // returned after reads are exhausted (non-timeout/EOF read errors take the "read:" branch)
	deadlineErr  error
	writeErr     error
	defaultDelay time.Duration
}

func (c *stubProtoConn) Read(p []byte) (int, error) {
	if len(c.reads) > 0 {
		r := c.reads[0]
		c.reads = c.reads[1:] // consumed: leftover data is replayed only once, otherwise the match loop spins forever
		return copy(p, r), nil
	}
	if c.readErr != nil {
		return 0, c.readErr
	}
	time.Sleep(c.defaultDelay)
	return 0, os.ErrDeadlineExceeded
}

func (c *stubProtoConn) Write(b []byte) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	return len(b), nil
}

func (c *stubProtoConn) SetDeadline(time.Time) error {
	return c.deadlineErr
}

func (c *stubProtoConn) SetReadDeadline(time.Time) error  { return nil }
func (c *stubProtoConn) SetWriteDeadline(time.Time) error { return nil }
func (c *stubProtoConn) Close() error                     { return nil }
func (c *stubProtoConn) LocalAddr() net.Addr              { return nil }
func (c *stubProtoConn) RemoteAddr() net.Addr             { return nil }

func handBuiltProtocol(conn net.Conn, steps ...StepSpec) *ProtocolChecker {
	return &ProtocolChecker{Address: "127.0.0.1:1", Steps: steps, dialer: func(context.Context, string, string) (net.Conn, error) {
		return conn, nil
	}}
}

func TestProtocolCheckerRunStepFaults(t *testing.T) {
	ctx := context.Background()

	// SetDeadline failure
	c := handBuiltProtocol(&stubProtoConn{deadlineErr: errors.New("bad fd")},
		StepSpec{Name: "a"})
	require.ErrorContains(t, c.Check(ctx), "set deadline")

	// Send write failure
	c = handBuiltProtocol(&stubProtoConn{writeErr: errors.New("broken pipe")},
		StepSpec{Name: "a", Send: []byte("ping")})
	require.ErrorContains(t, c.Check(ctx), "write 4 bytes")

	// invalid regexp at probe time (bypassing the constructor via the hand-built checker)
	c = handBuiltProtocol(&stubProtoConn{},
		StepSpec{Name: "a", Expect: StepExpect{Regexp: "["}})
	require.ErrorContains(t, c.Check(ctx), "invalid regexp")

	// Contains mismatch -> timeout; the failure-scene data is truncated to 64 bytes
	long := make([]byte, 100)
	for i := range long {
		long[i] = 'x'
	}
	c = handBuiltProtocol(&stubProtoConn{reads: [][]byte{long}, defaultDelay: time.Second},
		StepSpec{Name: "a", Expect: StepExpect{Contains: []byte("needle")}, Timeout: 80 * time.Millisecond})
	err := c.Check(ctx)
	require.ErrorContains(t, err, "timeout waiting for match")
	require.Contains(t, err.Error(), string(long[:64]))
	require.NotContains(t, err.Error(), string(long))

	// Prefix mismatch -> also waits until timeout
	c = handBuiltProtocol(&stubProtoConn{reads: [][]byte{[]byte("hello")}, defaultDelay: time.Second},
		StepSpec{Name: "a", Expect: StepExpect{Prefix: []byte("bye")}, Timeout: 80 * time.Millisecond})
	require.ErrorContains(t, c.Check(ctx), "timeout waiting for match")

	// non-timeout/EOF read error -> passed through the "read:" branch
	c = handBuiltProtocol(&stubProtoConn{reads: [][]byte{[]byte("x")}, readErr: errors.New("conn reset")},
		StepSpec{Name: "a", Expect: StepExpect{Contains: []byte("needle")}})
	require.ErrorContains(t, c.Check(ctx), "read: conn reset")
}

func TestProtocolCheckerDialTimeoutDefault(t *testing.T) {
	c := &ProtocolChecker{}
	assert.Equal(t, DefaultDialTimeout, c.dialTimeout())
	c.DialTimeout = time.Second
	assert.Equal(t, time.Second, c.dialTimeout())
}

func TestProtocolCheckerDialCancelledNoRetry(t *testing.T) {
	// upper-level cancellation is not a transient error: no retry after failure (retried=false)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	var calls int
	c := &ProtocolChecker{Address: "x", Steps: []StepSpec{{Name: "a"}},
		dialer: func(context.Context, string, string) (net.Conn, error) {
			calls++
			return nil, errors.New("refused")
		}}
	err := c.Check(cancelled)
	require.Error(t, err)
	require.Equal(t, 1, calls, "cancelled dial must not retry")
	require.Contains(t, c.Details()["phase"], "dial")
}
