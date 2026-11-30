package healthprobe

import (
	"context"
	"log/slog"
	"time"
)

// ProbeOnce runs one probe and advances the state machine; window open/close happens here
// (events fire after unlock, so listener calls to Probe queries do not deadlock).
func (p *Probe) ProbeOnce(ctx context.Context) Result {
	start := time.Now()
	err := p.check.Check(ctx)
	latency := time.Since(start).Milliseconds()
	now := time.Now()

	p.mu.Lock()
	var events []WindowEvent
	if err != nil {
		p.failStreak++
		p.okStreak = 0
		if p.available && p.failStreak >= p.failThr {
			p.available = false
			p.current = &Window{
				Target:     p.target,
				Semantics:  string(p.sem),
				Category:   p.category,
				StartTS:    now.UnixMilli(),
				LastReason: err.Error(),
				GameID:     p.scopeGame,
				Env:        p.scopeEnv,
			}
			events = append(events, WindowEvent{Kind: EventUnavailable, Window: *p.current})
		} else if p.current != nil {
			p.current.LastReason = err.Error()
		}
	} else {
		p.okStreak++
		p.failStreak = 0
		if !p.available && p.current != nil && p.okStreak >= p.okThr {
			w := p.current
			w.EndTS = now.UnixMilli()
			w.DurationMS = w.EndTS - w.StartTS
			p.appendHistoryLocked(*w)
			p.current = nil
			p.available = true
			events = append(events, WindowEvent{Kind: EventRecovered, Window: *w})
		}
	}
	res := Result{
		OK:                  err == nil,
		At:                  now,
		Target:              p.target,
		Category:            p.category,
		Available:           p.available,
		WindowOpen:          p.current != nil,
		ConsecutiveFailures: p.failStreak,
		LatencyMS:           latency,
	}
	if err != nil {
		res.Err = err.Error()
	}
	if d, ok := p.check.(Detailing); ok {
		res.Details = d.Details()
	}
	p.mu.Unlock()

	if p.listener != nil {
		for _, ev := range events {
			p.listener(ev)
		}
	}
	if p.resultFn != nil {
		p.resultFn(res)
	}
	if p.timeline != nil {
		for _, ev := range events {
			if terr := p.timeline.AppendWindow(ev); terr != nil {
				slog.Warn("healthprobe timeline append failed", "target", p.target, "error", terr)
			}
		}
	}
	return res
}

// Run probes periodically: immediately once, then every interval until ctx is canceled.
func (p *Probe) Run(ctx context.Context, interval time.Duration) {
	p.RunDynamic(ctx, func(time.Time) time.Duration { return interval })
}

// RunDynamic probes periodically with a dynamic interval: after each probe it asks intervalFn
// for the next interval. Sampling policy hot reload (probe.policy configsync) and faster checks
// in anomalous states take effect here with no push channel or ticker rebuild (the fn reads the
// latest value). A result <=0 uses DefaultInterval. intervalFn runs in the probe loop goroutine
// and may call Available() there, since ProbeOnce has already unlocked.
func (p *Probe) RunDynamic(ctx context.Context, intervalFn func(now time.Time) time.Duration) {
	if intervalFn == nil {
		intervalFn = func(time.Time) time.Duration { return DefaultInterval }
	}
	for {
		p.ProbeOnce(ctx)
		next := intervalFn(time.Now())
		if next <= 0 {
			next = DefaultInterval
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(next):
		}
	}
}

// Available reports whether it is available right now (two-state machine result, not a single probe result).
func (p *Probe) Available() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.available
}

// CurrentWindow returns the ongoing fault window (false if none).
func (p *Probe) CurrentWindow() (Window, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.current == nil {
		return Window{}, false
	}
	return *p.current, true
}

// History returns a snapshot of closed windows (a copy; not sorted by time, appended in close order).
func (p *Probe) History() []Window {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Window, len(p.history))
	copy(out, p.history)
	return out
}

// appendHistoryLocked appends to history and truncates to maxHistory (caller holds the lock).
func (p *Probe) appendHistoryLocked(w Window) {
	p.history = append(p.history, w)
	if len(p.history) > p.maxHistory {
		p.history = p.history[len(p.history)-p.maxHistory:]
	}
}
