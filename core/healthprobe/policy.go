package healthprobe

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Sampling policy (review brief §13.3 C): the interval is a policy pushed by the server, not hardcoded in the agent.
// JSON form (config_versions key probe.policy, namespace=ops; the agent pulls it via
// configsync for hot reload, and both the panel and the agent share this package for parsing/validation):
//
//	{
//	  "interval": "30s",   // (1) base sampling interval (default 30s)
//	  "autoBoost": true,   // boost on unhealthy state (default on)
//	  "targets": [ { "target": "db-primary", "interval": "10s" } ],
//	  "windows": [ { "start": "19:00", "end": "23:00", "interval": "10s" } ],
//	  "events":  [ { "at": "2026-10-20T09:00:00+08:00", "duration": "30m", "interval": "5s" } ]
//	}
//
// Override precedence (C#2 "unset = inherit the base interval, no hidden layers"): special-point event >
// time window > per-target interval > base interval. Windows use server local-time clock hours
// (no overnight spans; split them into two declarations); events use RFC3339 with an explicit offset (no timezone ambiguity).
// Window slowdown only affects the cadence of successful samples; while the target is in an
// open window (unavailable), unhealthy-state boosting overrides the window policy (C#5), see EffectiveIntervalFor.

// PolicyBoostFloor unhealthy-state boost lower bound (C#5: interval/2, floor 5s to avoid flooding the intranet).
const PolicyBoostFloor = 5 * time.Second

// ProbePolicy top-level probe.policy policy (window/point granularity fully explicit; unset means inherit).
type ProbePolicy struct {
	Interval  string              `json:"interval,omitempty"`
	AutoBoost *bool               `json:"autoBoost,omitempty"`
	Targets   []ProbePolicyTarget `json:"targets,omitempty"`
	Windows   []ProbePolicyWindow `json:"windows,omitempty"`
	Events    []ProbePolicyEvent  `json:"events,omitempty"`
}

// ProbePolicyTarget per-target sampling interval override (target name must match the probe.targets declaration).
type ProbePolicyTarget struct {
	Target   string `json:"target"`
	Interval string `json:"interval"`
}

// ProbePolicyWindow per-time-window override (server local-time clock hours, start<end within one day).
type ProbePolicyWindow struct {
	Start    string `json:"start"`
	End      string `json:"end"`
	Interval string `json:"interval"`
}

// ProbePolicyEvent special point in time (one-shot; RFC3339 with explicit offset, e.g. before a launch event).
type ProbePolicyEvent struct {
	At       string `json:"at"`
	Duration string `json:"duration"`
	Interval string `json:"interval"`
}

// ParseProbePolicy parses and validates probe.policy JSON (panel publish precheck and agent apply
// share the same validation source of truth, following the capture gates precedent). Empty content is rejected --
// the "not published" semantics belong to the caller (an empty version is not pushed), not to silent acceptance of an empty string.
func ParseProbePolicy(content string) (*ProbePolicy, error) {
	if strings.TrimSpace(content) == "" {
		return nil, fmt.Errorf("probe policy content is empty")
	}
	var p ProbePolicy
	if err := json.Unmarshal([]byte(content), &p); err != nil {
		return nil, fmt.Errorf("probe policy is not a valid object: %w", err)
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

// Validate semantic validation: all durations parse and are positive; window clocks are valid with start<end (no
// overnight span); events are RFC3339 with offset and positive duration; target names are non-empty and unique.
func (p *ProbePolicy) Validate() error {
	if p == nil {
		return nil
	}
	if p.Interval != "" {
		if _, err := parsePolicyDuration(p.Interval); err != nil {
			return fmt.Errorf("probe policy interval: %w", err)
		}
	}
	seen := make(map[string]bool, len(p.Targets))
	for _, t := range p.Targets {
		if strings.TrimSpace(t.Target) == "" {
			return fmt.Errorf("probe policy targets: target name is required")
		}
		if seen[t.Target] {
			return fmt.Errorf("probe policy targets: duplicate target %q", t.Target)
		}
		seen[t.Target] = true
		if _, err := parsePolicyDuration(t.Interval); err != nil {
			return fmt.Errorf("probe policy targets[%s] interval: %w", t.Target, err)
		}
	}
	for i, w := range p.Windows {
		sh, sm, err := parseClock(w.Start)
		if err != nil {
			return fmt.Errorf("probe policy windows[%d] start: %w", i, err)
		}
		eh, em, err := parseClock(w.End)
		if err != nil {
			return fmt.Errorf("probe policy windows[%d] end: %w", i, err)
		}
		if eh*60+em <= sh*60+sm {
			return fmt.Errorf("probe policy windows[%d]: end must be after start (same day; split overnight windows)", i)
		}
		if _, err := parsePolicyDuration(w.Interval); err != nil {
			return fmt.Errorf("probe policy windows[%d] interval: %w", i, err)
		}
	}
	for i, e := range p.Events {
		if _, err := time.Parse(time.RFC3339, e.At); err != nil {
			return fmt.Errorf("probe policy events[%d] at: must be RFC3339 with explicit offset: %w", i, err)
		}
		if _, err := parsePolicyDuration(e.Duration); err != nil {
			return fmt.Errorf("probe policy events[%d] duration: %w", i, err)
		}
		if _, err := parsePolicyDuration(e.Interval); err != nil {
			return fmt.Errorf("probe policy events[%d] interval: %w", i, err)
		}
	}
	return nil
}

// BaseInterval base sampling interval (unset or parse failure falls back to DefaultInterval -- parse errors
// are already rejected by ParseProbePolicy; this is only a guard for in-memory construction).
func (p *ProbePolicy) BaseInterval() time.Duration {
	if p == nil {
		return DefaultInterval
	}
	if d, err := parsePolicyDuration(p.Interval); err == nil {
		return d
	}
	return DefaultInterval
}

// AutoBoostEnabled unhealthy-state boost switch (on by default).
func (p *ProbePolicy) AutoBoostEnabled() bool {
	return p == nil || p.AutoBoost == nil || *p.AutoBoost
}

// EffectiveInterval effective sampling interval for target t at now (excluding unhealthy-state boost):
// event > window > target > base; a miss inherits the next layer.
func (p *ProbePolicy) EffectiveInterval(target string, now time.Time) time.Duration {
	if p == nil {
		return DefaultInterval
	}
	for _, e := range p.Events {
		at, err := time.Parse(time.RFC3339, e.At)
		if err != nil {
			continue
		}
		dur, err := parsePolicyDuration(e.Duration)
		if err != nil {
			continue
		}
		if !now.Before(at) && now.Before(at.Add(dur)) {
			return policyDurationOr(e.Interval, DefaultInterval)
		}
	}
	h, m := now.Hour(), now.Minute()
	for _, w := range p.Windows {
		sh, sm, err := parseClock(w.Start)
		if err != nil {
			continue
		}
		eh, em, err2 := parseClock(w.End)
		if err2 != nil {
			continue
		}
		if h*60+m >= sh*60+sm && h*60+m < eh*60+em {
			return policyDurationOr(w.Interval, DefaultInterval)
		}
	}
	for _, t := range p.Targets {
		if t.Target == target {
			return policyDurationOr(t.Interval, DefaultInterval)
		}
	}
	return p.BaseInterval()
}

// EffectiveIntervalFor effective sampling interval for target t at now (including unhealthy-state boost, C#5):
// if the window is open (unavailable) and the switch is on -> interval/2, floor 5s, never slower than the original;
// this overrides the window policy (the boost branch returns directly, no stacking with window slowdown).
func (p *ProbePolicy) EffectiveIntervalFor(target string, now time.Time, unavailable bool) time.Duration {
	d := p.EffectiveInterval(target, now)
	if !unavailable || !p.AutoBoostEnabled() {
		return d
	}
	half := d / 2
	if half < PolicyBoostFloor {
		half = PolicyBoostFloor
	}
	if half > d {
		half = d
	}
	return half
}

// parsePolicyDuration parses a policy duration ("30s"/"10s"/"1m30s"; must be positive).
func parsePolicyDuration(s string) (time.Duration, error) {
	d, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q", s)
	}
	if d <= 0 {
		return 0, fmt.Errorf("duration %q must be positive", s)
	}
	return d, nil
}

// parseClock parses a "15:04" clock time (returns hour, minute).
func parseClock(s string) (hour, minute int, err error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, 0, fmt.Errorf("invalid clock time %q (expect HH:MM)", s)
	}
	return t.Hour(), t.Minute(), nil
}

func policyDurationOr(s string, fallback time.Duration) time.Duration {
	if d, err := parsePolicyDuration(s); err == nil {
		return d
	}
	return fallback
}
