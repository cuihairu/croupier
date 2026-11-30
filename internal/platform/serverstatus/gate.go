package serverstatus

import (
	"context"
	"log/slog"
	"sync/atomic"
)

// Verdict is the outcome of a gate decision: whether to deliver, plus an event
// annotation bit (the landing spot for "event annotation" from design §5;
// written into AlertEvent metadata / envelope extension fields when S2 wires
// it up).
type Verdict struct {
	// Suppressed=true suppresses delivery (the whole outlet chain goes quiet;
	// alert/event persistence is unchanged).
	Suppressed bool
	// SourceUnknown=true means the status source was unreachable/unmapped —
	// still report (Suppressed must be false) and annotate the event with
	// source_unknown (false positives over missed alerts; the user's original
	// wording: "no silence").
	SourceUnknown bool
	// Source is the status source name that took part in the decision
	// ("atlas"…; empty for the unknown branch).
	Source string
}

// Gate maintains the status gate (S1: decision kernel; S2: wiring to the
// outlet chain entry). It passes through when provider is nil or ref cannot
// locate a server — the gate only applies to events with a locatable server
// and an enabled status source (false positives over missed alerts).
type Gate struct {
	provider Provider
	cache    *Cache
	logger   *slog.Logger

	suppressed atomic.Int64
	unknown    atomic.Int64
	queries    atomic.Int64
}

// NewGate creates a gate. A nil provider bypasses the gate entirely
// (equivalent to enabled=false); a nil cache creates a default-TTL cache.
func NewGate(provider Provider, cache *Cache, logger *slog.Logger) *Gate {
	if cache == nil {
		cache = NewCache(0)
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Gate{provider: provider, cache: cache, logger: logger}
}

// Enabled reports whether a status source is wired up (the svc assembly layer
// uses it to decide whether to attach the gate).
func (g *Gate) Enabled() bool { return g != nil && g.provider != nil }

// Evaluate makes a three-branch decision:
//  1. InMaintenance=true        → Suppressed (suppress delivery, with a
//     counter increment and log entry, never a silent drop)
//  2. InMaintenance=false       → deliver as usual
//  3. Query failure/timeout/unmapped/unlocatable → deliver as usual, with a
//     SourceUnknown annotation
//
// Only successful results are cached (error branches query the source every
// time); a hit within the TTL does not query the source.
func (g *Gate) Evaluate(ctx context.Context, ref ServerRef) Verdict {
	if !g.Enabled() || !ref.Valid() {
		return Verdict{}
	}
	if st, ok := g.cache.Get(ref); ok {
		return g.decide(st, nil)
	}
	g.queries.Add(1)
	st, err := g.provider.GetServerStatus(ctx, ref)
	if err == nil {
		g.cache.Set(ref, st)
	}
	return g.decide(st, err)
}

// decide is the pure decision step (shared by cache hits and source queries).
func (g *Gate) decide(st ServerStatus, err error) Verdict {
	if err != nil {
		g.unknown.Add(1)
		g.logger.Warn("serverstatus: provider query failed, fail-open to alerting",
			"source", st.Source, "error", err)
		return Verdict{SourceUnknown: true}
	}
	if st.InMaintenance {
		g.suppressed.Add(1)
		g.logger.Info("serverstatus: alert suppressed inside maintenance window",
			"source", st.Source)
		return Verdict{Suppressed: true, Source: st.Source}
	}
	return Verdict{Source: st.Source}
}

// Counters returns observability counters (suppressed/unknown/source-query
// counts; S2 will hook these into metrics, for now they follow the log
// convention — suppression is not a drop, and the counts are inspectable).
func (g *Gate) Counters() (suppressed, unknown, queries int64) {
	return g.suppressed.Load(), g.unknown.Load(), g.queries.Load()
}
