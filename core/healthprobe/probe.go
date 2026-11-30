package healthprobe

import (
	"sync"
	"time"
)

// Binary status values and window event types.
const (
	StatusAvailable   = "available"
	StatusUnavailable = "unavailable"
	EventUnavailable  = "unavailable"
	EventRecovered    = "recovered"
)

// Window is a fault window: the complete period of one
// unavailable->recovered (modeled per the system role, user directive
// 2026-10-09). EndTS=0 means not recovered (in progress); this answers
// directly "during what period was the service unavailable". Two-channel
// retention: local timeline file (source of truth) + listener uplink
// (window open/close rides along as events).
type Window struct {
	Target     string `json:"target"`
	Semantics  string `json:"semantics"`
	Category   string `json:"category,omitempty"`
	StartTS    int64  `json:"start_ts_unix_ms"`
	EndTS      int64  `json:"end_ts_unix_ms,omitempty"` // 0 = not recovered
	DurationMS int64  `json:"duration_ms,omitempty"`
	LastReason string `json:"last_reason,omitempty"` // last failure reason when the threshold was reached
	GameID     string `json:"game_id,omitempty"`
	Env        string `json:"env,omitempty"`
}

// WindowEvent is a window open/close event; the herald exits
// (probe.unavailable/probe.recovered) and the server uplink attach here.
type WindowEvent struct {
	Kind   string `json:"kind"` // unavailable | recovered
	Window Window `json:"window"`
}

// WindowListener is a window event callback.
type WindowListener func(WindowEvent)

// ResultListener is a single-probe-result callback (fires for every probe,
// including ones that do not reach the threshold to open/close a window).
type ResultListener func(Result)

// Detailing is an optional capability: a Checker attaches details for the
// current probe (phase markers etc., e.g. phase=login for a protocol
// skeleton). When ProbeOnce detects this interface it writes the details into
// Result.Details; Details is empty for Checkers that do not implement it.
type Detailing interface {
	Details() map[string]string
}

// Result is the outcome of a single probe.
type Result struct {
	OK                  bool
	Err                 string
	At                  time.Time
	Target              string
	Category            string
	Available           bool
	ConsecutiveFailures int
	WindowOpen          bool
	LatencyMS           int64
	Details             map[string]string
}

// Probe is a single-target probe: a two-state machine driven by consecutive
// failure/recovery thresholds (available <-> unavailable). Initially treated
// as available; failThr consecutive failures open a window, okThr consecutive
// successes close it.
type Probe struct {
	target     string
	sem        Semantics
	check      Checker
	failThr    int
	okThr      int
	category   string
	scopeGame  string
	scopeEnv   string
	listener   WindowListener
	resultFn   ResultListener
	timeline   TimelineWriter
	maxHistory int

	mu         sync.Mutex
	available  bool
	failStreak int
	okStreak   int
	current    *Window
	history    []Window
}

// Option is an optional probe parameter.
type Option func(*Probe)

// Target returns the target name (used to frame the uplink bridge and to
// look up a probe by name for manual diagnostics).
func (p *Probe) Target() string {
	return p.target
}

// WithThresholds overrides the failure/recovery thresholds (default fail=3,
// recover=1, mirroring k8s failureThreshold=3 / successThreshold=1).
func WithThresholds(fail, recover int) Option {
	return func(p *Probe) {
		if fail > 0 {
			p.failThr = fail
		}
		if recover > 0 {
			p.okThr = recover
		}
	}
}

// WithScope attaches game_id/env (always recorded with the window, same
// source as the registration labels).
func WithScope(gameID, env string) Option {
	return func(p *Probe) { p.scopeGame, p.scopeEnv = gameID, env }
}

// WithCategory attaches the target's owning category (game|third_party),
// snapshotted with results and windows.
func WithCategory(category string) Option {
	return func(p *Probe) { p.category = category }
}

// OnWindow registers the window event callback (uplink/herald exit).
func OnWindow(fn WindowListener) Option {
	return func(p *Probe) { p.listener = fn }
}

// OnResult registers the single-probe-result callback: every probe outside
// window events calls back once (including failure detail uplink — an
// abnormal state must flow back on every probe, not wait for window
// open/close).
func OnResult(fn ResultListener) Option {
	return func(p *Probe) { p.resultFn = fn }
}

// WithTimeline attaches the local timeline file (source-of-truth channel).
func WithTimeline(w TimelineWriter) Option { return func(p *Probe) { p.timeline = w } }

// WithHistoryLimit overrides the in-memory history ring length (default 100).
func WithHistoryLimit(n int) Option {
	return func(p *Probe) {
		if n > 0 {
			p.maxHistory = n
		}
	}
}

// New constructs a probe (no initial probe is performed; use Run for
// periodic probing and ProbeOnce for a single probe).
func New(target string, sem Semantics, check Checker, opts ...Option) *Probe {
	p := &Probe{
		target:     target,
		sem:        sem,
		check:      check,
		failThr:    3,
		okThr:      1,
		maxHistory: 100,
		available:  true,
	}
	for _, o := range opts {
		o(p)
	}
	return p
}
