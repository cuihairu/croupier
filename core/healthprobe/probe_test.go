package healthprobe

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProbeThresholdsOpenAndCloseWindow(t *testing.T) {
	fail := true
	var events []WindowEvent
	p := New("game-1", SemanticsReadiness, CheckerFunc(func(context.Context) error {
		if fail {
			return errors.New("conn refused")
		}
		return nil
	}),
		WithThresholds(2, 1),
		WithScope("demo", "prod"),
		OnWindow(func(ev WindowEvent) { events = append(events, ev) }),
	)
	ctx := context.Background()

	// Initially available; a single failure below the threshold: no state change, no window.
	r := p.ProbeOnce(ctx)
	assert.True(t, r.Available)
	assert.False(t, r.WindowOpen)
	assert.Equal(t, 1, r.ConsecutiveFailures)

	r = p.ProbeOnce(ctx)
	assert.False(t, r.Available)
	assert.True(t, r.WindowOpen)
	require.Len(t, events, 1)
	assert.Equal(t, EventUnavailable, events[0].Kind)
	assert.Equal(t, int64(0), events[0].Window.EndTS)
	assert.Equal(t, "conn refused", events[0].Window.LastReason)
	assert.Equal(t, "demo", events[0].Window.GameID)
	assert.Equal(t, "prod", events[0].Window.Env)
	assert.Equal(t, string(SemanticsReadiness), events[0].Window.Semantics)

	// Continued failures before recovery: still one window; last_reason keeps refreshing.
	p.ProbeOnce(ctx)
	_, open := p.CurrentWindow()
	require.True(t, open)
	cur, _ := p.CurrentWindow()
	assert.Equal(t, "conn refused", cur.LastReason)

	// Recovery reaches threshold: window closed + duration set + recovered event.
	fail = false
	time.Sleep(2 * time.Millisecond) // ensure duration > 0
	r = p.ProbeOnce(ctx)
	assert.True(t, r.Available)
	assert.False(t, r.WindowOpen)
	require.Len(t, events, 2)
	assert.Equal(t, EventRecovered, events[1].Kind)
	assert.Greater(t, events[1].Window.EndTS, events[1].Window.StartTS)
	assert.GreaterOrEqual(t, events[1].Window.DurationMS, int64(0))
	assert.Len(t, p.History(), 1)
}

func TestProbeRecoverThreshold(t *testing.T) {
	fail := true
	p := New("t", SemanticsLiveness, CheckerFunc(func(context.Context) error {
		if fail {
			return errors.New("down")
		}
		return nil
	}), WithThresholds(1, 2))
	ctx := context.Background()

	assert.True(t, p.ProbeOnce(ctx).WindowOpen) // fail=1 opens a window immediately
	fail = false
	assert.True(t, p.ProbeOnce(ctx).WindowOpen)  // one recovery below the threshold
	assert.False(t, p.ProbeOnce(ctx).WindowOpen) // two consecutive closes the window
}

func TestProbeHistoryLimit(t *testing.T) {
	n := 0
	p := New("t", SemanticsReadiness, CheckerFunc(func(context.Context) error {
		n++
		if n%2 == 1 {
			return errors.New("flap")
		}
		return nil
	}), WithThresholds(1, 1), WithHistoryLimit(3))
	ctx := context.Background()
	for range 10 {
		p.ProbeOnce(ctx)
	}
	assert.Len(t, p.History(), 3)
}

func TestProbeListenerNotDeadlockedByCallback(t *testing.T) {
	// Query methods from a callback inside the listener: verifies events fire after unlock.
	var p *Probe
	p = New("t", SemanticsLiveness, CheckerFunc(func(context.Context) error {
		return errors.New("down")
	}), WithThresholds(1, 1), OnWindow(func(WindowEvent) {
		assert.False(t, p.Available())
	}))
	p.ProbeOnce(context.Background())
}

func TestProbeRunStopsOnCancel(t *testing.T) {
	p := New("t", SemanticsLiveness, CheckerFunc(func(context.Context) error { return nil }), WithThresholds(1, 1))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.Run(ctx, time.Millisecond); close(done) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop on ctx cancel")
	}
}

type detailingChecker struct {
	err    error
	detail map[string]string
}

func (c *detailingChecker) Check(context.Context) error { return c.err }
func (c *detailingChecker) Details() map[string]string  { return c.detail }

func TestProbeOnceResultFields(t *testing.T) {
	// Detail-capable Checker: Details ride along with the result in both success and failure states.
	chk := &detailingChecker{err: errors.New("phase login failed"),
		detail: map[string]string{"probeType": "protocol", "phase": "login"}}
	var results []Result
	p := New("bot", SemanticsReadiness, chk,
		WithThresholds(1, 1),
		OnResult(func(r Result) { results = append(results, r) }))
	ctx := context.Background()

	r := p.ProbeOnce(ctx)
	assert.False(t, r.OK)
	assert.Equal(t, "phase login failed", r.Err)
	assert.Equal(t, map[string]string{"probeType": "protocol", "phase": "login"}, r.Details)
	assert.GreaterOrEqual(t, r.LatencyMS, int64(0))
	assert.False(t, r.Available)
	require.Len(t, results, 1) // failure details callback per probe, without waiting for window open/close

	chk.err = nil
	r = p.ProbeOnce(ctx)
	assert.Empty(t, r.Err)
	assert.True(t, r.OK)
	assert.True(t, r.Available)
	assert.Equal(t, 2, len(results))
}

func TestProbeOnceLatencyMeasured(t *testing.T) {
	p := New("t", SemanticsLiveness, CheckerFunc(func(context.Context) error {
		time.Sleep(15 * time.Millisecond)
		return nil
	}))
	r := p.ProbeOnce(context.Background())
	assert.GreaterOrEqual(t, r.LatencyMS, int64(10))
}

func TestProbeOnResultWithoutWindow(t *testing.T) {
	// OnResult fires on every probe (including failures that do not open a window); window events still only fire at the threshold.
	fail := true
	var windows []WindowEvent
	var results []Result
	p := New("t", SemanticsLiveness, CheckerFunc(func(context.Context) error {
		if fail {
			return errors.New("down")
		}
		return nil
	}), WithThresholds(3, 1),
		OnWindow(func(ev WindowEvent) { windows = append(windows, ev) }),
		OnResult(func(r Result) { results = append(results, r) }))
	ctx := context.Background()

	for range 2 { // two failures: 2 results, 0 windows
		p.ProbeOnce(ctx)
	}
	assert.Empty(t, windows)
	assert.Len(t, results, 2)

	fail = false
	p.ProbeOnce(ctx)
	assert.Empty(t, windows)
	assert.Len(t, results, 3)
}
