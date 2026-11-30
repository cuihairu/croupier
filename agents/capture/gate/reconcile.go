// Package gate is the gate layer (C2) of the capture-agent: the rule
// evaluation layer over the unified change event stream, decoupled from
// sources — every gate only sees connector.ChangeEvent (design §4).
// Rule templates are code; the rule bodies are pure data (design §5
// chooses the simplest option: no expression language, no DSL, no script
// injection surface).
//
// Concurrency contract: single-goroutine consumption (Evaluate inside the
// runner event loop, Sweep on the same loop serialized with the position
// tick); gate-internal state is lock-free.
//
// Hits (Hit) land in agent logs + counts; the alert-reporting chain
// (outlet kind capture.rule_hit, closed set prepared) will be wired with
// the gate layer's closing batch.
package gate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/cuihairu/croupier/agents/capture/connector"
)

// Rule ID closed set (design §4.4).
const (
	// RuleReconcileMissingLedger reconcile gate: item changes not matched
	// to business flows beyond the window.
	RuleReconcileMissingLedger = "reconcile.missing_ledger"
)

// Severity closed set (design §4.4).
const (
	SeverityWarn     = "warn"
	SeverityCritical = "critical"
)

const (
	defaultWindowSec   = 300           // design §4.1 default ±5 minutes
	defaultMaxPending  = 10000         // per-rule in-window entry cap (ring-window capacity)
	missingKeySentinel = "\x00missing" // never-match sentinel when the item side cannot resolve a key
)

// ReconcileRule reconcile rule (design §4.1, pure data): item-table changes
// must be matchable to business flows (orders / mail attachments / GM
// compensation tickets) within the time window; no flow = anomaly.
//
// Key lookup forms (C1 row images are positional-array JSON with no column
// mapping): integer strings (e.g. "3") = value by positional index; the
// field-name form is forward-compatible with column mappings / object row
// images, but yields no value on an array image — when the item side cannot
// resolve the key it enters the window as the never-match sentinel
// (window overflow alerts; prefers false positives over missed reports);
// when the ledger side cannot resolve the key it is skipped and counted
// (SkippedNoKey).
type ReconcileRule struct {
	Name        string   `yaml:"name" json:"name"`
	ItemTable   string   `yaml:"itemTable" json:"itemTable"`     // "db.table"
	LedgerTable string   `yaml:"ledgerTable" json:"ledgerTable"` // "db.table"
	ItemKey     string   `yaml:"itemKey" json:"itemKey"`         // item row-image key lookup spec
	LedgerKey   string   `yaml:"ledgerKey" json:"ledgerKey"`     // ledger row-image key lookup spec
	WindowSec   int      `yaml:"windowSec" json:"windowSec"`     // 0 → defaultWindowSec
	Severity    string   `yaml:"severity" json:"severity"`       // "" → warn
	ExemptKeys  []string `yaml:"exemptKeys" json:"exemptKeys"`   // exact related-key exemptions (batch flows etc.)
	MaxPending  int      `yaml:"maxPending" json:"maxPending"`   // per-rule in-window entry cap, 0 → defaultMaxPending
}

// Validate static rule validation (config.Load rejects at startup; would
// rather not start the process).
func (r ReconcileRule) Validate() error {
	if r.Name == "" {
		return fmt.Errorf("reconcile rule name is required")
	}
	if !isQualifiedTable(r.ItemTable) {
		return fmt.Errorf("reconcile rule %s: itemTable must be \"db.table\", got %q", r.Name, r.ItemTable)
	}
	if !isQualifiedTable(r.LedgerTable) {
		return fmt.Errorf("reconcile rule %s: ledgerTable must be \"db.table\", got %q", r.Name, r.LedgerTable)
	}
	if r.ItemTable == r.LedgerTable {
		return fmt.Errorf("reconcile rule %s: itemTable and ledgerTable must differ", r.Name)
	}
	if r.ItemKey == "" || r.LedgerKey == "" {
		return fmt.Errorf("reconcile rule %s: itemKey/ledgerKey are required", r.Name)
	}
	if r.WindowSec < 0 {
		return fmt.Errorf("reconcile rule %s: windowSec must be >= 0", r.Name)
	}
	switch r.Severity {
	case "", SeverityWarn, SeverityCritical:
	default:
		return fmt.Errorf("reconcile rule %s: severity must be warn|critical, got %q", r.Name, r.Severity)
	}
	if r.MaxPending < 0 {
		return fmt.Errorf("reconcile rule %s: maxPending must be >= 0", r.Name)
	}
	return nil
}

// Window rule time window (seconds → duration; invalid values fall back
// to the default).
func (r ReconcileRule) Window() time.Duration {
	if r.WindowSec > 0 {
		return time.Duration(r.WindowSec) * time.Second
	}
	return defaultWindowSec * time.Second
}

// cap in-window entry limit (invalid values fall back to the default).
func (r ReconcileRule) cap() int {
	if r.MaxPending > 0 {
		return r.MaxPending
	}
	return defaultMaxPending
}

// ValidateReconcileRules validates all rules: static validation of each
// rule + unique table routing (the same table must not appear in two
// rules — role routing must be unambiguous).
func ValidateReconcileRules(rules []ReconcileRule) error {
	seen := map[string]string{} // "db.table" → rule name
	for i, r := range rules {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("reconcile rules[%d]: %w", i, err)
		}
		for _, t := range []string{r.ItemTable, r.LedgerTable} {
			if prev, dup := seen[t]; dup {
				return fmt.Errorf("reconcile rule %s: table %s already used by rule %s", r.Name, t, prev)
			}
			seen[t] = r.Name
		}
	}
	return nil
}

// Hit rule hit (the in-process form of the hit details in design §4.4;
// mapped to a capture.rule_hit payload when reporting an alert).
type Hit struct {
	Rule     string                // rule ID (reconcile.missing_ledger)
	Severity string                // warn | critical
	Table    string                // "db.table"
	Key      string                // related key value ("" = item-side key-missing sentinel)
	Detail   string                // human-readable detail (window / eviction reason)
	Event    connector.ChangeEvent // triggering event snapshot
}

// entryKind the role of an in-window entry.
type entryKind uint8

const (
	kindDebit  entryKind = iota // item-side pending settlement (unsettled beyond window = alert)
	kindCredit                  // ledger-side window holder (silently cleared beyond window: a flow without an item change is not an anomaly)
)

type entry struct {
	ruleIdx int
	key     string
	tsMs    int64 // entry time = max(event ts, now): binlog replay backfills do not immediately exceed the window
	kind    entryKind
	ev      connector.ChangeEvent
}

// pairQueue bidirectional pending-match queue for the same (rule, key)
// (design §4.1: bidirectional matching and settlement within the window,
// covering both item-first and ledger-first orderings).
type pairQueue struct {
	debits  []entry
	credits []entry
}

type pairKey struct {
	ruleIdx int
	key     string
}

// ReconcileGate reconciliation gate: bidirectional settlement of item
// changes ↔ business flows within a time window; item changes unsettled
// beyond the window = reconcile.missing_ledger alert. Ring window + map,
// no reconciliation engine pulled in.
type ReconcileGate struct {
	rules        []ReconcileRule
	itemIdx      map[string]int
	ledgerIdx    map[string]int
	exempt       map[int]map[string]bool
	queues       map[pairKey]*pairQueue
	order        [][]pairKey  // per-rule in-window FIFO (for capacity eviction; empty queues cleaned lazily)
	pending      []int        // per-rule in-window entry count
	now          func() int64 // milliseconds (injected in tests)
	skippedNoKey int64        // ledger-side key-unresolvable count (single-goroutine contract)
}

// NewReconcile constructs the reconciliation gate (rules pass
// ValidateReconcileRules first; rechecked here defensively, with the
// caller deciding the degradation form on error).
func NewReconcile(rules []ReconcileRule) (*ReconcileGate, error) {
	if err := ValidateReconcileRules(rules); err != nil {
		return nil, err
	}
	g := &ReconcileGate{
		rules:     rules,
		itemIdx:   map[string]int{},
		ledgerIdx: map[string]int{},
		exempt:    map[int]map[string]bool{},
		queues:    map[pairKey]*pairQueue{},
		order:     make([][]pairKey, len(rules)),
		pending:   make([]int, len(rules)),
		now:       func() int64 { return time.Now().UnixMilli() },
	}
	for i, r := range rules {
		g.itemIdx[r.ItemTable] = i
		g.ledgerIdx[r.LedgerTable] = i
		if len(r.ExemptKeys) > 0 {
			m := make(map[string]bool, len(r.ExemptKeys))
			for _, k := range r.ExemptKeys {
				m[k] = true
			}
			g.exempt[i] = m
		}
	}
	return g, nil
}

// SetNow injects the clock (for tests).
func (g *ReconcileGate) SetNow(now func() int64) { g.now = now }

// SkippedNoKey cumulative count of ledger-side entries whose key could not
// be resolved (a signal of key-spec/row-image configuration mismatch).
func (g *ReconcileGate) SkippedNoKey() int64 { return g.skippedNoKey }

// PendingCount the current in-window entry count (debits + credits across
// all rules).
func (g *ReconcileGate) PendingCount() int {
	n := 0
	for _, p := range g.pending {
		n += p
	}
	return n
}

// Evaluate consumes one change event: settle expired entries first, then
// window/settle by role. Non-subscribed tables pass through at zero cost.
func (g *ReconcileGate) Evaluate(ev *connector.ChangeEvent) []Hit {
	table := ev.Database + "." + ev.Table
	nowMs := g.now()
	if idx, ok := g.itemIdx[table]; ok {
		hits := g.sweep(nowMs)
		hits = append(hits, g.onItem(idx, ev, nowMs)...)
		return hits
	}
	if idx, ok := g.ledgerIdx[table]; ok {
		hits := g.sweep(nowMs)
		g.onLedger(idx, ev, nowMs)
		return hits
	}
	return nil
}

// Sweep periodic settlement (called at the same frequency as the runner
// position tick): item changes unsettled beyond the window produce hits;
// credits beyond the window are silently cleared.
func (g *ReconcileGate) Sweep(nowMs int64) []Hit { return g.sweep(nowMs) }

// sweep settles expired entries across the whole window and lazily
// reclaims queues / the order list. Map traversal order is unspecified, so
// hits are sorted uniformly before leaving the function to guarantee
// determinism.
func (g *ReconcileGate) sweep(nowMs int64) []Hit {
	var hits []Hit
	for pk, q := range g.queues {
		windowMs := g.rules[pk.ruleIdx].Window().Milliseconds()
		for len(q.debits) > 0 && nowMs-q.debits[0].tsMs >= windowMs {
			hits = append(hits, g.hitFor(q.debits[0], noLedgerDetail(g.rules[pk.ruleIdx])))
			q.debits = q.debits[1:]
			g.pending[pk.ruleIdx]--
		}
		for len(q.credits) > 0 && nowMs-q.credits[0].tsMs >= windowMs {
			q.credits = q.credits[1:]
			g.pending[pk.ruleIdx]--
		}
		if len(q.debits) == 0 && len(q.credits) == 0 {
			delete(g.queues, pk)
		}
	}
	for ri := range g.order {
		kept := g.order[ri][:0]
		for _, pk := range g.order[ri] {
			if q, ok := g.queues[pk]; ok {
				kept = append(kept, pk)
				_ = q
			}
		}
		g.order[ri] = kept
	}
	sortHitOrder(hits)
	return hits
}

// onItem item side: exempt entries pass through; an already-windowed
// credit with the same key is settled first (bidirectional ledger-first
// ordering — otherwise the debit would falsely alert by expiring over the
// credit); an unresolvable key enters the window as the sentinel (never
// matches, alerts on expiry — a NULL trace id is itself suspicious);
// capacity eviction hits, if any, are returned together.
func (g *ReconcileGate) onItem(idx int, ev *connector.ChangeEvent, nowMs int64) []Hit {
	rule := g.rules[idx]
	key, keyOK := extractKey(rowImage(ev), rule.ItemKey)
	if keyOK && g.exempt[idx][key] {
		return nil
	}
	if !keyOK {
		key = missingKeySentinel
	}
	pk := pairKey{ruleIdx: idx, key: key}
	if q := g.queues[pk]; q != nil && len(q.credits) > 0 {
		q.credits = q.credits[1:]
		g.pending[idx]--
		if len(q.debits) == 0 && len(q.credits) == 0 {
			delete(g.queues, pk)
		}
		return nil
	}
	return g.enqueue(entry{ruleIdx: idx, key: key, tsMs: maxInt64(ev.TsUnixMs, nowMs), kind: kindDebit, ev: *ev})
}

// onLedger ledger side: settle the earliest same-key debit first
// (bidirectional window), or window a credit if nothing is pending (the
// ledger-before-item-change ordering). An unresolvable key is skipped and
// counted (cannot locate the settlement target; usually itemKey/ledgerKey
// specs are misconfigured).
func (g *ReconcileGate) onLedger(idx int, ev *connector.ChangeEvent, nowMs int64) {
	key, ok := extractKey(rowImage(ev), g.rules[idx].LedgerKey)
	if !ok {
		g.skippedNoKey++
		return
	}
	pk := pairKey{ruleIdx: idx, key: key}
	if q := g.queues[pk]; q != nil && len(q.debits) > 0 {
		q.debits = q.debits[1:]
		g.pending[idx]--
		if len(q.debits) == 0 && len(q.credits) == 0 {
			delete(g.queues, pk)
		}
		return
	}
	g.enqueue(entry{ruleIdx: idx, key: key, tsMs: maxInt64(ev.TsUnixMs, nowMs), kind: kindCredit, ev: *ev})
}

// enqueue windows the entry and performs per-rule capacity eviction: when
// over cap, the rule's oldest entries are evicted in in-window FIFO order
// — debit evictions produce hits (prefers false positives over missed
// reports), credits are silently cleared.
func (g *ReconcileGate) enqueue(e entry) []Hit {
	pk := pairKey{ruleIdx: e.ruleIdx, key: e.key}
	q := g.queues[pk]
	if q == nil {
		q = &pairQueue{}
		g.queues[pk] = q
		g.order[e.ruleIdx] = append(g.order[e.ruleIdx], pk)
	}
	if e.kind == kindDebit {
		q.debits = append(q.debits, e)
	} else {
		q.credits = append(q.credits, e)
	}
	g.pending[e.ruleIdx]++

	var hits []Hit
	cap := g.rules[e.ruleIdx].cap()
	for g.pending[e.ruleIdx] > cap {
		front, fq := g.liveFront(e.ruleIdx)
		if fq == nil {
			break // defensive: no spinning when count and queues disagree
		}
		// evict the older side of that queue (on equal ts, prefer debit:
		// alert first, then silent clearing)
		if len(fq.debits) > 0 && (len(fq.credits) == 0 || fq.debits[0].tsMs <= fq.credits[0].tsMs) {
			hits = append(hits, g.hitFor(fq.debits[0], evictDetail(g.rules[e.ruleIdx])))
			fq.debits = fq.debits[1:]
		} else {
			fq.credits = fq.credits[1:]
		}
		g.pending[e.ruleIdx]--
		if len(fq.debits) == 0 && len(fq.credits) == 0 {
			delete(g.queues, front)
		}
	}
	return hits
}

// liveFront the live queue at the head of a rule's order list (empty keys
// skipped lazily).
func (g *ReconcileGate) liveFront(ruleIdx int) (pairKey, *pairQueue) {
	ord := g.order[ruleIdx]
	for len(ord) > 0 {
		pk := ord[0]
		if q, ok := g.queues[pk]; ok && len(q.debits)+len(q.credits) > 0 {
			g.order[ruleIdx] = ord
			return pk, q
		}
		ord = ord[1:]
	}
	g.order[ruleIdx] = ord[:0]
	return pairKey{}, nil
}

func (g *ReconcileGate) hitFor(e entry, detail string) Hit {
	rule := g.rules[e.ruleIdx]
	sev := rule.Severity
	if sev == "" {
		sev = SeverityWarn
	}
	key := e.key
	if key == missingKeySentinel {
		key = "" // key-missing alert: the empty key is the signal itself
	}
	return Hit{
		Rule:     RuleReconcileMissingLedger,
		Severity: sev,
		Table:    rule.ItemTable,
		Key:      key,
		Detail:   detail,
		Event:    e.ev,
	}
}

func noLedgerDetail(rule ReconcileRule) string {
	return fmt.Sprintf("no ledger match within %ds window", int64(rule.Window()/time.Second))
}

func evictDetail(rule ReconcileRule) string {
	return fmt.Sprintf("pending cap %d exceeded, evicted oldest unmatched item", rule.cap())
}

// sortHitOrder deterministic hit ordering: event ts → table → key → GTID;
// hits with fully equal keys keep evaluation order (stable sort).
func sortHitOrder(hits []Hit) {
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.Event.TsUnixMs != b.Event.TsUnixMs {
			return a.Event.TsUnixMs < b.Event.TsUnixMs
		}
		if a.Table != b.Table {
			return a.Table < b.Table
		}
		if a.Key != b.Key {
			return a.Key < b.Key
		}
		return a.Event.Position.Value < b.Event.Position.Value
	})
}

// rowImage the row image used for key extraction: after-image for
// insert/update, before-image for delete (C1 UPDATE is a paired pair of
// before/after row images).
func rowImage(ev *connector.ChangeEvent) map[string]json.RawMessage {
	if ev.Operation == connector.OpDelete {
		return ev.Before
	}
	return ev.After
}

// extractKey row-image key lookup: the row image is a contract map (with
// ColumnsMapped=false the keys are decimal positional indices "0","1",…;
// after column mapping they are column names). Returns ("", false) when
// unresolvable.
func extractKey(img map[string]json.RawMessage, spec string) (string, bool) {
	if len(img) == 0 || spec == "" {
		return "", false
	}
	raw, ok := img[spec]
	if !ok {
		return "", false
	}
	return keyValue(raw)
}

// keyValue key-value stringification (values extracted from both sides'
// rules must be comparable): strings verbatim; numbers as the
// json.Number literal (avoids float reshuffling); null cannot be a key;
// objects/arrays as compact JSON.
func keyValue(raw json.RawMessage) (string, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return "", false
	}
	switch t := v.(type) {
	case nil:
		return "", false
	case string:
		return t, true
	case json.Number:
		return t.String(), true
	case bool:
		if t {
			return "true", true
		}
		return "false", true
	default:
		var buf bytes.Buffer
		if json.Compact(&buf, raw) != nil {
			return "", false
		}
		return buf.String(), true
	}
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// isQualifiedTable validates the "db.table" form (isomorphic with the
// ChangeEvent.Database+"."+Table routing key: two non-empty segments).
func isQualifiedTable(t string) bool {
	db, table, ok := strings.Cut(t, ".")
	return ok && db != "" && table != "" && !strings.Contains(table, ".")
}
