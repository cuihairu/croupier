package server

import (
	"sync"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// The probe event diagnostics surface is a short-lived on-scene cache beyond the persisted probe_events table.
// Window event -> Alert lifecycle is handled by probe_lifecycle; failure details do not trigger alerts.

// probeEventRingSize diagnostic ring capacity per agent (explicit default per section 13.1: same as the
// supervisor event ring precedent registry/metrics.go supervisorEventRingSize=500).
const probeEventRingSize = 500

// probeDetailRetention how long a per-agent detail ring is kept: past this the whole ring is dropped,
// guarding against long-running agents pinning memory with zero-frequency targets (explicit constant, not implicit).
const probeDetailRetention = 30 * time.Minute

// probeEventSink probe event diagnostic ring (per-agent bounded; no dedup of retransmits/out-of-order
// packets - details are on-scene facts, duplicates are easier to troubleshoot than gaps).
type probeEventSink struct {
	mu   sync.Mutex
	ring map[string][]probeEventEntry
	now  func() time.Time
}

type probeEventEntry struct {
	at   time.Time
	body *opsv1.AlertEvent
}

func newProbeEventSink() *probeEventSink {
	return &probeEventSink{ring: make(map[string][]probeEventEntry), now: time.Now}
}

// add collects one probe event (agent_id already validated).
func (p *probeEventSink) add(agentID string, ev *opsv1.AlertEvent) {
	if p == nil || agentID == "" || ev == nil {
		return
	}
	now := p.clock()
	p.mu.Lock()
	defer p.mu.Unlock()
	entries := append(p.ring[agentID], probeEventEntry{at: now, body: ev})
	if len(entries) > probeEventRingSize {
		entries = entries[len(entries)-probeEventRingSize:]
	}
	p.ring[agentID] = entries
}

// recent returns the agent's most recent limit entries (ascending time; limit<=0 returns all).
func (p *probeEventSink) recent(agentID string, limit int) []*opsv1.AlertEvent {
	if p == nil || agentID == "" {
		return nil
	}
	p.sweep(agentID)
	p.mu.Lock()
	defer p.mu.Unlock()
	entries := p.ring[agentID]
	if limit > 0 && len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}
	out := make([]*opsv1.AlertEvent, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.body)
	}
	return out
}

// sweep drops entries past the retention window (caller does not hold the lock).
func (p *probeEventSink) sweep(agentID string) {
	cutoff := p.clock().Add(-probeDetailRetention)
	p.mu.Lock()
	defer p.mu.Unlock()
	entries := p.ring[agentID]
	keep := 0
	for keep < len(entries) && entries[keep].at.Before(cutoff) {
		keep++
	}
	if keep > 0 {
		p.ring[agentID] = append([]probeEventEntry(nil), entries[keep:]...)
	}
}

// clock allows injecting a fixed clock in tests.
func (p *probeEventSink) clock() time.Time {
	if p != nil && p.now != nil {
		return p.now()
	}
	return time.Now()
}
