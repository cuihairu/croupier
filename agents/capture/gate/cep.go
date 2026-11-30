package gate

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/cuihairu/croupier/agents/capture/connector"
)

// Closed set of CEP rule IDs (design §4.4).
const (
	RuleOffHours   = "cep.off_hours"
	RuleBurstDelta = "cep.burst_delta"
	RuleProbing    = "cep.probing"
)

const (
	burstModeSingle = "single" // Single-event delta exceeds threshold
	burstModeWindow = "window" // Sliding-window cumulative |delta| exceeds threshold

	defaultBurstMaxEvents  = 10000 // Accumulation bucket cap (ring-window capacity)
	defaultProbeMaxTracked = 10000 // Maximum tracked keys
)

// OffHoursWindow is the daily allowed period (minute offset 0..1440; startMin > endMin means it crosses midnight).
type OffHoursWindow struct {
	StartMin int `yaml:"startMin" json:"startMin"`
	EndMin   int `yaml:"endMin" json:"endMin"`
}

// OffHoursRule is gate 2, off-allowlist hours (design §4.2): table/operation × allowed-period allowlist;
// a change outside the listed periods raises an alert.
type OffHoursRule struct {
	Name        string           `yaml:"name" json:"name"`
	Table       string           `yaml:"table" json:"table"`
	Ops         []string         `yaml:"ops" json:"ops"` // Empty = all changes
	Windows     []OffHoursWindow `yaml:"windows" json:"windows"`
	TzOffsetMin int              `yaml:"tzOffsetMin" json:"tzOffsetMin"` // 0 = UTC; UTC+8 is 480
	Severity    string           `yaml:"severity" json:"severity"`
}

// BurstRule is gate 2, volume spike (design §4.2): a single-event delta or sliding-window cumulative |delta|
// exceeding the threshold. The deltaField key spec follows the ReconcileRule.ItemKey shape (integer string = positional index).
//
// The percentage baseline mentioned in design §4.2 is not implemented in v1: a baseline needs a historical
// distribution source (analytics/dashboard side), which the event stream itself cannot provide — recorded as a C2 difference.
type BurstRule struct {
	Name       string   `yaml:"name" json:"name"`
	Table      string   `yaml:"table" json:"table"`
	Ops        []string `yaml:"ops" json:"ops"`
	DeltaField string   `yaml:"deltaField" json:"deltaField"`
	Threshold  float64  `yaml:"threshold" json:"threshold"`
	Mode       string   `yaml:"mode" json:"mode"`           // single | window
	WindowSec  int      `yaml:"windowSec" json:"windowSec"` // Required > 0 for mode=window
	MaxEvents  int      `yaml:"maxEvents" json:"maxEvents"` // 0 → defaultBurstMaxEvents
	Severity   string   `yaml:"severity" json:"severity"`
}

// ProbeRule is gate 2, consecutive probing (design §4.2): N small changes within a sliding window for the same (key, table)
// — a low-frequency, slow-trickle shape.
//
// Key downgrade: the design originally uses (account, table), but in C1 `account` is always empty (binlog/WAL carry no session
// account, §3.3), so the key is downgraded to (row key, table): repeated small changes to the same row are suspicious, while
// different rows are not accumulated together.
type ProbeRule struct {
	Name       string   `yaml:"name" json:"name"`
	Table      string   `yaml:"table" json:"table"`
	Ops        []string `yaml:"ops" json:"ops"`
	KeyField   string   `yaml:"keyField" json:"keyField"`
	DeltaField string   `yaml:"deltaField" json:"deltaField"`
	SmallBelow float64  `yaml:"smallBelow" json:"smallBelow"` // Single |delta| below this counts as a small change
	Count      int      `yaml:"count" json:"count"`
	WindowSec  int      `yaml:"windowSec" json:"windowSec"`
	MaxTracked int      `yaml:"maxTracked" json:"maxTracked"` // 0 → defaultProbeMaxTracked
	Severity   string   `yaml:"severity" json:"severity"`
}

// Validate performs static validation of an off-hours rule.
func (r OffHoursRule) Validate() error {
	if r.Name == "" {
		return fmt.Errorf("offHours rule name is required")
	}
	if !isQualifiedTable(r.Table) {
		return fmt.Errorf("offHours rule %s: table must be \"db.table\", got %q", r.Name, r.Table)
	}
	if err := checkOps(r.Ops); err != nil {
		return fmt.Errorf("offHours rule %s: %w", r.Name, err)
	}
	if len(r.Windows) == 0 {
		return fmt.Errorf("offHours rule %s: windows must not be empty", r.Name)
	}
	for i, w := range r.Windows {
		if w.StartMin < 0 || w.StartMin >= 1440 || w.EndMin <= 0 || w.EndMin > 1440 {
			return fmt.Errorf("offHours rule %s: windows[%d] needs startMin in [0,1439] and endMin in [1,1440]", r.Name, i)
		}
	}
	if r.TzOffsetMin < -720 || r.TzOffsetMin > 840 {
		return fmt.Errorf("offHours rule %s: tzOffsetMin must be in [-720,840], got %d", r.Name, r.TzOffsetMin)
	}
	return checkSeverity(r.Severity)
}

// Validate performs static validation of a burst rule.
func (r BurstRule) Validate() error {
	if r.Name == "" {
		return fmt.Errorf("burst rule name is required")
	}
	if !isQualifiedTable(r.Table) {
		return fmt.Errorf("burst rule %s: table must be \"db.table\", got %q", r.Name, r.Table)
	}
	if err := checkOps(r.Ops); err != nil {
		return fmt.Errorf("burst rule %s: %w", r.Name, err)
	}
	if r.DeltaField == "" {
		return fmt.Errorf("burst rule %s: deltaField is required", r.Name)
	}
	if r.Threshold <= 0 {
		return fmt.Errorf("burst rule %s: threshold must be > 0", r.Name)
	}
	switch r.Mode {
	case burstModeSingle:
	case burstModeWindow:
		if r.WindowSec <= 0 {
			return fmt.Errorf("burst rule %s: windowSec is required for mode=window", r.Name)
		}
	default:
		return fmt.Errorf("burst rule %s: mode must be single|window, got %q", r.Name, r.Mode)
	}
	if r.MaxEvents < 0 {
		return fmt.Errorf("burst rule %s: maxEvents must be >= 0", r.Name)
	}
	return checkSeverity(r.Severity)
}

// Validate performs static validation of a probing rule.
func (r ProbeRule) Validate() error {
	if r.Name == "" {
		return fmt.Errorf("probing rule name is required")
	}
	if !isQualifiedTable(r.Table) {
		return fmt.Errorf("probing rule %s: table must be \"db.table\", got %q", r.Name, r.Table)
	}
	if err := checkOps(r.Ops); err != nil {
		return fmt.Errorf("probing rule %s: %w", r.Name, err)
	}
	if r.KeyField == "" || r.DeltaField == "" {
		return fmt.Errorf("probing rule %s: keyField/deltaField are required", r.Name)
	}
	if r.SmallBelow <= 0 {
		return fmt.Errorf("probing rule %s: smallBelow must be > 0", r.Name)
	}
	if r.Count < 2 {
		return fmt.Errorf("probing rule %s: count must be >= 2", r.Name)
	}
	if r.WindowSec <= 0 {
		return fmt.Errorf("probing rule %s: windowSec must be > 0", r.Name)
	}
	if r.MaxTracked < 0 {
		return fmt.Errorf("probing rule %s: maxTracked must be >= 0", r.Name)
	}
	return checkSeverity(r.Severity)
}

// ValidateCEPRules validates all three templates (config.Load rejects at startup).
func ValidateCEPRules(offHours []OffHoursRule, burst []BurstRule, probing []ProbeRule) error {
	for i, r := range offHours {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("cep.offHours[%d]: %w", i, err)
		}
	}
	for i, r := range burst {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("cep.burst[%d]: %w", i, err)
		}
	}
	for i, r := range probing {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("cep.probing[%d]: %w", i, err)
		}
	}
	return nil
}

// burstState is the volume-spike accumulation bucket (sliding window, driven by event time).
type burstState struct {
	rule   BurstRule
	tss    []int64
	deltas []float64
	sum    float64
}

// probeState is the per-key counter for consecutive probing (sliding window, driven by event time).
type probeState struct {
	rule  ProbeRule
	seq   map[string][]int64 // Row key → sequence of small-change timestamps
	order []string           // Key registry FIFO (deterministic capacity eviction)
}

// CEPGate is gate 2 CEP: a set of parameterized instances of three fixed templates. Ring-bucket counting, no CEP engine.
type CEPGate struct {
	offHours        []*OffHoursRule
	burst           map[string][]*burstState
	probing         map[string][]*probeState
	skippedNoDelta  int64 // Count of non-numeric delta fields (signal of a misconfigured key spec)
	skippedProbeKey int64 // Count of unextractable probe row keys
}

// NewCEP constructs the CEP gate (rules are first validated by ValidateCEPRules; revalidated here defensively).
func NewCEP(offHours []OffHoursRule, burst []BurstRule, probing []ProbeRule) (*CEPGate, error) {
	if err := ValidateCEPRules(offHours, burst, probing); err != nil {
		return nil, err
	}
	g := &CEPGate{
		offHours: make([]*OffHoursRule, len(offHours)),
		burst:    map[string][]*burstState{},
		probing:  map[string][]*probeState{},
	}
	for i := range offHours {
		g.offHours[i] = &offHours[i]
	}
	for _, r := range burst {
		g.burst[r.Table] = append(g.burst[r.Table], &burstState{rule: r})
	}
	for _, r := range probing {
		g.probing[r.Table] = append(g.probing[r.Table], &probeState{rule: r, seq: map[string][]int64{}})
	}
	return g, nil
}

// Empty means no rules are configured (the runner need not attach the gate).
func (g *CEPGate) Empty() bool {
	return len(g.offHours) == 0 && len(g.burst) == 0 && len(g.probing) == 0
}

// SkippedNoDelta is the cumulative count of non-numeric delta fields.
func (g *CEPGate) SkippedNoDelta() int64 { return g.skippedNoDelta }

// SkippedProbeKey is the cumulative count of unextractable probe row keys.
func (g *CEPGate) SkippedProbeKey() int64 { return g.skippedProbeKey }

// Evaluate consumes one change event and evaluates the template instances matching that table. Non-subscribed tables pass through at zero cost.
func (g *CEPGate) Evaluate(ev *connector.ChangeEvent) []Hit {
	table := ev.Database + "." + ev.Table
	var hits []Hit
	for _, r := range g.offHours {
		if r.Table == table {
			hits = append(hits, evalOffHours(r, ev)...)
		}
	}
	for _, s := range g.burst[table] {
		hits = append(hits, g.evalBurst(s, ev)...)
	}
	for _, s := range g.probing[table] {
		hits = append(hits, g.evalProbe(s, ev)...)
	}
	sortHitOrder(hits)
	return hits
}

// Sweep periodically clears buckets (at the runner's bookmark tick frequency): discard out-of-window bucket entries and empty key sequences.
// CEP hits are emitted immediately when an event arrives; Sweep only performs memory hygiene.
func (g *CEPGate) Sweep(nowMs int64) {
	for _, states := range g.burst {
		for _, s := range states {
			if s.rule.Mode == burstModeWindow {
				trimBurst(s, nowMs-int64(s.rule.WindowSec)*1000)
			}
		}
	}
	for _, states := range g.probing {
		for _, s := range states {
			cutoff := nowMs - int64(s.rule.WindowSec)*1000
			for k, dq := range s.seq {
				dq = trimDeque(dq, cutoff)
				if len(dq) == 0 {
					delete(s.seq, k)
					continue
				}
				s.seq[k] = dq
			}
		}
	}
}

// evalOffHours decides the allowed-period allowlist using event time (source truth; replay/rescan does not change the historical
// decision point, and duplicate alerts are handled by bookmark idempotency — rescanning is itself an exceptional path).
func evalOffHours(r *OffHoursRule, ev *connector.ChangeEvent) []Hit {
	if !opAllowed(r.Ops, ev.Operation) {
		return nil
	}
	ts := ev.TsUnixMs
	if ts == 0 {
		ts = time.Now().UnixMilli() // Use arrival time when a placeholder source carries no event time
	}
	// Seconds-of-day modulo (a timezone offset may cross a day boundary) → minute offset
	minOfDay := int(((ts/1000+int64(r.TzOffsetMin)*60)%86400 + 86400) % 86400 / 60)
	if inWindows(minOfDay, r.Windows) {
		return nil
	}
	wall := time.UnixMilli(ts).UTC().Add(time.Duration(r.TzOffsetMin) * time.Minute).Format("15:04:05")
	detail := fmt.Sprintf("%s at %s (tz%+dmin) outside allowed windows", ev.Operation, wall, r.TzOffsetMin)
	return []Hit{hitOf(RuleOffHours, r.Severity, r.Table, "", detail, *ev)}
}

func (g *CEPGate) evalBurst(s *burstState, ev *connector.ChangeEvent) []Hit {
	r := s.rule
	if !opAllowed(r.Ops, ev.Operation) {
		return nil
	}
	d, ok := deltaOf(ev, r.DeltaField)
	if !ok {
		g.skippedNoDelta++
		return nil
	}
	if r.Mode == burstModeSingle {
		if math.Abs(d) >= r.Threshold {
			detail := fmt.Sprintf("single delta %.6g exceeds threshold %.6g", d, r.Threshold)
			return []Hit{hitOf(RuleBurstDelta, r.Severity, r.Table, "", detail, *ev)}
		}
		return nil
	}
	abs := math.Abs(d)
	s.tss = append(s.tss, ev.TsUnixMs)
	s.deltas = append(s.deltas, abs)
	s.sum += abs
	trimBurst(s, ev.TsUnixMs-int64(r.WindowSec)*1000)
	if s.sum >= r.Threshold {
		detail := fmt.Sprintf("|delta| sum %.6g over %ds window exceeds threshold %.6g", s.sum, r.WindowSec, r.Threshold)
		hits := []Hit{hitOf(RuleBurstDelta, r.Severity, r.Table, "", detail, *ev)}
		s.tss, s.deltas, s.sum = s.tss[:0], s.deltas[:0], 0 // Reset on hit and start timing again, avoiding per-event flooding
		return hits
	}
	return nil
}

func (g *CEPGate) evalProbe(s *probeState, ev *connector.ChangeEvent) []Hit {
	r := s.rule
	if !opAllowed(r.Ops, ev.Operation) {
		return nil
	}
	d, ok := deltaOf(ev, r.DeltaField)
	if !ok {
		g.skippedNoDelta++
		return nil
	}
	key, keyOK := extractKey(rowImage(ev), r.KeyField)
	if !keyOK {
		g.skippedProbeKey++
		return nil
	}
	if math.Abs(d) >= r.SmallBelow {
		// A large change interrupts the probing sequence (large changes are judged by the volume-spike rule)
		if _, tracked := s.seq[key]; tracked {
			delete(s.seq, key)
		}
		return nil
	}
	if _, tracked := s.seq[key]; !tracked {
		if len(s.seq) >= capOf(r.MaxTracked, defaultProbeMaxTracked) {
			// Tracked-key cap reached: FIFO evicts the oldest key (deterministic eviction)
			oldest := s.order[0]
			s.order = s.order[1:]
			delete(s.seq, oldest)
		}
		s.order = append(s.order, key)
	}
	dq := trimDeque(s.seq[key], ev.TsUnixMs-int64(r.WindowSec)*1000)
	dq = append(dq, ev.TsUnixMs)
	s.seq[key] = dq
	if len(dq) >= r.Count {
		delete(s.seq, key) // Reset on hit: alert only once per key per window
		detail := fmt.Sprintf("%d small changes (< %.6g) within %ds", r.Count, r.SmallBelow, r.WindowSec)
		return []Hit{hitOf(RuleProbing, r.Severity, r.Table, key, detail, *ev)}
	}
	return nil
}

// trimBurst drops out-of-window bucket entries and enforces the bucket cap (FIFO drops the oldest), recycling oversized backing arrays.
func trimBurst(s *burstState, cutoff int64) {
	head := 0
	for head < len(s.tss) && s.tss[head] < cutoff {
		head++
	}
	drop := head
	if max := capOf(s.rule.MaxEvents, defaultBurstMaxEvents); len(s.tss)-drop > max {
		drop = len(s.tss) - max
	}
	if drop > 0 {
		s.sum -= sumOf(s.deltas[:drop])
		s.tss, s.deltas = s.tss[drop:], s.deltas[drop:]
	}
	if drop >= len(s.tss) && drop > 0 {
		s.tss, s.deltas = s.tss[:0], s.deltas[:0]
	} else if drop >= 1024 && drop >= len(s.tss)/2 {
		s.tss, s.deltas = compactTs(s.tss), compactOf(s.deltas)
	}
}

// trimDeque drops leading entries older than the cutoff.
func trimDeque(dq []int64, cutoff int64) []int64 {
	for len(dq) > 0 && dq[0] < cutoff {
		dq = dq[1:]
	}
	return dq
}

func capOf(v, fallback int) int {
	if v > 0 {
		return v
	}
	return fallback
}

func sumOf(v []float64) float64 {
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s
}

func compactOf(v []float64) []float64 {
	out := make([]float64, len(v))
	copy(out, v)
	return out
}

func compactTs(v []int64) []int64 {
	out := make([]int64, len(v))
	copy(out, v)
	return out
}

// hitOf assembles a hit (severity defaults to warn).
func hitOf(ruleID, severity, table, key, detail string, ev connector.ChangeEvent) Hit {
	sev := severity
	if sev == "" {
		sev = SeverityWarn
	}
	return Hit{Rule: ruleID, Severity: sev, Table: table, Key: key, Detail: detail, Event: ev}
}

// opAllowed filters operations: an empty allowlist means all changes.
func opAllowed(ops []string, op connector.Operation) bool {
	if len(ops) == 0 {
		return true
	}
	for _, o := range ops {
		if o == string(op) {
			return true
		}
	}
	return false
}

// checkOps validates the closed set of operations.
func checkOps(ops []string) error {
	for _, o := range ops {
		switch connector.Operation(o) {
		case connector.OpInsert, connector.OpUpdate, connector.OpDelete:
		default:
			return fmt.Errorf("ops must be insert|update|delete, got %q", o)
		}
	}
	return nil
}

// checkSeverity validates the closed set of severities (empty = warn).
func checkSeverity(s string) error {
	switch s {
	case "", SeverityWarn, SeverityCritical:
		return nil
	default:
		return fmt.Errorf("severity must be warn|critical, got %q", s)
	}
}

// inWindows checks whether a minute offset falls in any allowed period (start > end = crosses midnight; interval is [start, end)).
func inWindows(minOfDay int, windows []OffHoursWindow) bool {
	for _, w := range windows {
		if w.StartMin <= w.EndMin {
			if minOfDay >= w.StartMin && minOfDay < w.EndMin {
				return true
			}
			continue
		}
		if minOfDay >= w.StartMin || minOfDay < w.EndMin {
			return true
		}
	}
	return false
}

// deltaOf computes the change amount: insert = after-image value (full amount for an addition), delete = before-image value (full
// amount for a removal), update = after - before. A non-numeric field → not ok (the caller counts and skips).
func deltaOf(ev *connector.ChangeEvent, spec string) (float64, bool) {
	if ev.Operation == connector.OpInsert {
		return numericValue(ev.After, spec)
	}
	if ev.Operation == connector.OpDelete {
		return numericValue(ev.Before, spec)
	}
	after, aOK := numericValue(ev.After, spec)
	before, bOK := numericValue(ev.Before, spec)
	if !aOK || !bOK {
		return 0, false
	}
	return after - before, true
}

// numericValue reads a volume field (key spec shape follows extractKey; the value must be numeric).
// float64 precision boundary: integer amounts < 2^53 are safe (§8 difference record).
func numericValue(img map[string]json.RawMessage, spec string) (float64, bool) {
	key, ok := extractKey(img, spec)
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(key, 64)
	if err != nil {
		return 0, false
	}
	return f, true
}
