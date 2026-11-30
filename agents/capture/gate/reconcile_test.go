package gate

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/agents/capture/connector"
)

// rowJSON builds a row image (the C1 reality: positional array JSON).
func rowJSON(vals ...interface{}) json.RawMessage {
	b, err := json.Marshal(vals)
	if err != nil {
		panic(err) // only basic-type inputs; construction cannot fail
	}
	return b
}

// rowMap builds a contract row image (map keyed by positional index, the
// ColumnsMapped=false semantics).
func rowMap(vals ...interface{}) map[string]json.RawMessage {
	var arr []json.RawMessage
	if err := json.Unmarshal(rowJSON(vals...), &arr); err != nil {
		panic(err) // rowJSON output is always an array
	}
	m := make(map[string]json.RawMessage, len(arr))
	for i, v := range arr {
		m[strconv.Itoa(i)] = v
	}
	return m
}

// itemEvent builds an item-table event: row image [ "junk", key ], key spec "1".
func itemEvent(op connector.Operation, key string, tsMs int64) connector.ChangeEvent {
	img := rowMap("junk", key)
	ev := connector.ChangeEvent{
		SourceID: "mysql", SourceType: "mysql", Database: "game", Table: "item", Operation: op,
		Position: connector.Position{Kind: "gtid", Value: "gtid-item-" + key + "-" + string(op)},
		TsUnixMs: tsMs,
	}
	if op == connector.OpDelete {
		ev.Before = img
	} else {
		ev.After = img
	}
	return ev
}

// ledgerEvent builds a ledger-table event: row image [ key, "memo" ], key spec "0".
func ledgerEvent(key string, tsMs int64) connector.ChangeEvent {
	return connector.ChangeEvent{
		SourceID: "mysql", SourceType: "mysql", Database: "game", Table: "ledger", Operation: connector.OpInsert,
		After:    rowMap(key, "memo"),
		Position: connector.Position{Kind: "gtid", Value: "gtid-ledger-" + key}, TsUnixMs: tsMs,
	}
}

func testRule() ReconcileRule {
	return ReconcileRule{
		Name: "item-ledger", ItemTable: "game.item", LedgerTable: "game.ledger",
		ItemKey: "1", LedgerKey: "0", WindowSec: 60,
	}
}

func newGate(t *testing.T, rules ...ReconcileRule) (*ReconcileGate, *int64) {
	t.Helper()
	g, err := NewReconcile(rules)
	if err != nil {
		t.Fatalf("NewReconcile: %v", err)
	}
	now := int64(1_000_000)
	g.SetNow(func() int64 { return now })
	return g, &now
}

func TestReconcileItemThenLedgerMatches(t *testing.T) {
	g, _ := newGate(t, testRule())
	if hits := g.Evaluate(mustPtr(itemEvent(connector.OpInsert, "100", 999_000))); len(hits) != 0 {
		t.Fatalf("item enqueue should not hit: %+v", hits)
	}
	if g.PendingCount() != 1 {
		t.Fatalf("pending = %d, want 1", g.PendingCount())
	}
	if hits := g.Evaluate(mustPtr(ledgerEvent("100", 999_500))); len(hits) != 0 {
		t.Fatalf("ledger match should not hit: %+v", hits)
	}
	if g.PendingCount() != 0 {
		t.Fatalf("pending after match = %d, want 0", g.PendingCount())
	}
	// sweep past the window: no residual hits
	if hits := g.Sweep(1_000_000 + 61_000); len(hits) != 0 {
		t.Fatalf("residual hits: %+v", hits)
	}
}

func TestReconcileLedgerFirstCreditConsumed(t *testing.T) {
	g, _ := newGate(t, testRule())
	if hits := g.Evaluate(mustPtr(ledgerEvent("200", 999_000))); len(hits) != 0 {
		t.Fatalf("credit enqueue should not hit: %+v", hits)
	}
	if g.PendingCount() != 1 {
		t.Fatalf("pending = %d, want 1", g.PendingCount())
	}
	if hits := g.Evaluate(mustPtr(itemEvent(connector.OpUpdate, "200", 999_500))); len(hits) != 0 {
		t.Fatalf("item consuming credit should not hit: %+v", hits)
	}
	if g.PendingCount() != 0 {
		t.Fatalf("pending = %d, want 0", g.PendingCount())
	}
}

func TestReconcileMissingLedgerSweepHit(t *testing.T) {
	g, now := newGate(t, testRule())
	g.Evaluate(mustPtr(itemEvent(connector.OpInsert, "300", *now)))
	*now += 61_000
	hits := g.Sweep(*now)
	if len(hits) != 1 {
		t.Fatalf("hits = %d, want 1: %+v", len(hits), hits)
	}
	h := hits[0]
	if h.Rule != RuleReconcileMissingLedger {
		t.Errorf("rule = %q", h.Rule)
	}
	if h.Severity != SeverityWarn {
		t.Errorf("default severity = %q, want warn", h.Severity)
	}
	if h.Table != "game.item" || h.Key != "300" {
		t.Errorf("table/key = %q/%q, want game.item/300", h.Table, h.Key)
	}
	if h.Event.Position.Value != "gtid-item-300-insert" {
		t.Errorf("event snapshot position = %q", h.Event.Position.Value)
	}
	if g.PendingCount() != 0 {
		t.Errorf("pending after sweep = %d, want 0", g.PendingCount())
	}
}

func TestReconcileWithinWindowNoHit(t *testing.T) {
	g, now := newGate(t, testRule())
	g.Evaluate(mustPtr(itemEvent(connector.OpInsert, "400", *now)))
	// exactly window-1ms: no hit
	hits := g.Sweep(*now + 59_999)
	if len(hits) != 0 {
		t.Fatalf("hits before window: %+v", hits)
	}
	// exactly window: hit
	if hits := g.Sweep(*now + 60_000); len(hits) != 1 {
		t.Fatalf("hits at window = %d, want 1", len(hits))
	}
}

func TestReconcileExemptKeySkipped(t *testing.T) {
	rule := testRule()
	rule.ExemptKeys = []string{"777"}
	g, now := newGate(t, rule)
	g.Evaluate(mustPtr(itemEvent(connector.OpInsert, "777", *now)))
	if g.PendingCount() != 0 {
		t.Fatalf("exempt item should not enqueue, pending = %d", g.PendingCount())
	}
	*now += 61_000
	if hits := g.Sweep(*now); len(hits) != 0 {
		t.Fatalf("exempt item hit: %+v", hits)
	}
}

func TestReconcileMissingKeySentinelAlert(t *testing.T) {
	g, now := newGate(t, testRule())
	// key spec out of range: the item side cannot extract a key → sentinel
	// enters the window (better a false positive than a miss)
	ev := itemEvent(connector.OpInsert, "500", *now)
	ev.After = rowMap("only-one-column")
	g.Evaluate(mustPtr(ev))
	if g.PendingCount() != 1 {
		t.Fatalf("sentinel should enqueue, pending = %d", g.PendingCount())
	}
	// ledger events can never match the sentinel key (real keys are non-empty)
	g.Evaluate(mustPtr(ledgerEvent("500", *now)))
	if g.PendingCount() != 2 {
		t.Fatalf("ledger should not consume sentinel, pending = %d", g.PendingCount())
	}
	*now += 61_000
	hits := g.Sweep(*now)
	if len(hits) != 1 {
		t.Fatalf("hits = %d, want 1 (sentinel only): %+v", len(hits), hits)
	}
	if hits[0].Key != "" {
		t.Errorf("sentinel hit key = %q, want empty", hits[0].Key)
	}
}

func TestReconcileLedgerNoKeySkipped(t *testing.T) {
	g, _ := newGate(t, testRule())
	// ledger row image is an empty array: key spec "0" out of range → skip and count (not enqueued)
	ev := ledgerEvent("600", 999_000)
	ev.After = rowMap()
	g.Evaluate(mustPtr(ev))
	if g.SkippedNoKey() != 1 {
		t.Fatalf("SkippedNoKey = %d, want 1", g.SkippedNoKey())
	}
	if g.PendingCount() != 0 {
		t.Fatalf("skipped ledger should not enqueue, pending = %d", g.PendingCount())
	}
}

func TestReconcileDeleteUsesBeforeImage(t *testing.T) {
	g, _ := newGate(t, testRule())
	g.Evaluate(mustPtr(itemEvent(connector.OpDelete, "700", 999_000)))
	if g.PendingCount() != 1 {
		t.Fatalf("delete should extract from before image, pending = %d", g.PendingCount())
	}
	g.Evaluate(mustPtr(ledgerEvent("700", 999_500)))
	if g.PendingCount() != 0 {
		t.Fatalf("delete key should match ledger, pending = %d", g.PendingCount())
	}
}

func TestReconcileUpdateUsesAfterImage(t *testing.T) {
	g, _ := newGate(t, testRule())
	// update: before-image key 800-old, after-image key 800; the spec reads the
	// after image → matches the 800 ledger entry
	ev := itemEvent(connector.OpUpdate, "800", 999_000)
	ev.Before = rowMap("junk", "800-old")
	g.Evaluate(mustPtr(ev))
	g.Evaluate(mustPtr(ledgerEvent("800", 999_500)))
	if g.PendingCount() != 0 {
		t.Fatalf("update after-image key should match, pending = %d", g.PendingCount())
	}
}

func TestReconcileReplayBackfillNoInstantExpire(t *testing.T) {
	g, now := newGate(t, testRule())
	// event ts far earlier than the window (binlog replay backfill): the window
	// start takes max(event ts, now)
	old := *now - 10_000_000
	g.Evaluate(mustPtr(itemEvent(connector.OpInsert, "900", old)))
	if hits := g.Sweep(*now + 1); len(hits) != 0 {
		t.Fatalf("backfilled entry must get fresh window: %+v", hits)
	}
	*now += 61_000
	if hits := g.Sweep(*now); len(hits) != 1 {
		t.Fatalf("hits after fresh window = %d, want 1", len(hits))
	}
}

func TestReconcileCapOverflowEviction(t *testing.T) {
	rule := testRule()
	rule.MaxPending = 2
	g, _ := newGate(t, rule)
	g.Evaluate(mustPtr(itemEvent(connector.OpInsert, "a", 999_000)))
	g.Evaluate(mustPtr(itemEvent(connector.OpInsert, "b", 999_001)))
	hits := g.Evaluate(mustPtr(itemEvent(connector.OpInsert, "c", 999_002)))
	if len(hits) != 1 {
		t.Fatalf("cap eviction hits = %d, want 1", len(hits))
	}
	if !strings.Contains(hits[0].Detail, "cap 2 exceeded") {
		t.Errorf("eviction detail = %q", hits[0].Detail)
	}
	if hits[0].Key != "a" {
		t.Errorf("evicted key = %q, want a (oldest)", hits[0].Key)
	}
	if g.PendingCount() != 2 {
		t.Errorf("pending = %d, want 2", g.PendingCount())
	}
	// evicted a no longer produces a second hit; b/c each hit once past the window
	hits = g.Sweep(1_000_000 + 61_000)
	if len(hits) != 2 {
		t.Fatalf("sweep hits = %d, want 2: %+v", len(hits), hits)
	}
}

func TestReconcileCreditEvictedSilently(t *testing.T) {
	rule := testRule()
	rule.MaxPending = 1
	g, _ := newGate(t, rule)
	// a credit fills capacity (key y); a debit of a different key entering the
	// window triggers eviction: the credit is silently dropped
	g.Evaluate(mustPtr(ledgerEvent("y", 999_000)))
	if hits := g.Evaluate(mustPtr(itemEvent(connector.OpInsert, "x", 999_001))); len(hits) != 0 {
		t.Fatalf("credit eviction must be silent: %+v", hits)
	}
	if g.PendingCount() != 1 {
		t.Fatalf("pending = %d, want 1 (only the debit)", g.PendingCount())
	}
}

func TestReconcileTwoRulesIndependent(t *testing.T) {
	ruleB := ReconcileRule{
		Name: "mail-ledger", ItemTable: "game.mail", LedgerTable: "game.mail_log",
		ItemKey: "0", LedgerKey: "1", WindowSec: 30, Severity: SeverityCritical,
	}
	g, now := newGate(t, testRule(), ruleB)
	// rule A's item enters the window; rule B's ledger arrives first (even the
	// same key value never matches across rules)
	g.Evaluate(mustPtr(itemEvent(connector.OpInsert, "100", *now)))
	g.Evaluate(mustPtr(connector.ChangeEvent{
		SourceType: "mysql", Database: "game", Table: "mail_log", Operation: connector.OpInsert,
		After: rowMap("memo", "100"), Position: connector.Position{Kind: "gtid", Value: "gtid-b"}, TsUnixMs: *now,
	}))
	if g.PendingCount() != 2 {
		t.Fatalf("cross-rule match detected, pending = %d, want 2", g.PendingCount())
	}
	// A hits past the window (warn); B's credit is silently dropped at the same time
	*now += 61_000
	hits := g.Sweep(*now)
	if len(hits) != 1 {
		t.Fatalf("hits = %d, want 1: %+v", len(hits), hits)
	}
	if hits[0].Severity != SeverityWarn || hits[0].Table != "game.item" {
		t.Errorf("hit = %+v", hits[0])
	}
}

func TestReconcileHitOrderDeterministic(t *testing.T) {
	g, now := newGate(t, testRule())
	for _, k := range []string{"b", "a", "c"} {
		g.Evaluate(mustPtr(itemEvent(connector.OpInsert, k, *now)))
	}
	hits := g.Sweep(*now + 61_000)
	if len(hits) != 3 {
		t.Fatalf("hits = %d, want 3", len(hits))
	}
	for i, want := range []string{"a", "b", "c"} {
		if hits[i].Key != want {
			t.Errorf("hits[%d].Key = %q, want %q", i, hits[i].Key, want)
		}
	}
}

func TestReconcileValidation(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*ReconcileRule)
		wantErr string
	}{
		{"ok", func(*ReconcileRule) {}, ""},
		{"no name", func(r *ReconcileRule) { r.Name = "" }, "name is required"},
		{"bad item table", func(r *ReconcileRule) { r.ItemTable = "noseparator" }, "itemTable"},
		{"bad ledger table", func(r *ReconcileRule) { r.LedgerTable = "" }, "ledgerTable"},
		{"same tables", func(r *ReconcileRule) { r.LedgerTable = r.ItemTable }, "must differ"},
		{"no item key", func(r *ReconcileRule) { r.ItemKey = "" }, "itemKey/ledgerKey"},
		{"negative window", func(r *ReconcileRule) { r.WindowSec = -1 }, "windowSec"},
		{"bad severity", func(r *ReconcileRule) { r.Severity = "info" }, "severity"},
		{"negative cap", func(r *ReconcileRule) { r.MaxPending = -5 }, "maxPending"},
	}
	for _, tc := range cases {
		rule := testRule()
		tc.mutate(&rule)
		err := rule.Validate()
		if tc.wantErr == "" {
			if err != nil {
				t.Errorf("%s: unexpected error %v", tc.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%s: error = %v, want contains %q", tc.name, err, tc.wantErr)
		}
	}

	// cross-rule reuse of the same table: role routing must be unambiguous
	// (r2's item table takes over r1's ledger table)
	dup := testRule()
	dup2 := testRule()
	dup2.Name = "r2"
	dup2.ItemTable = dup.LedgerTable
	dup2.LedgerTable = "game.mail_log"
	if err := ValidateReconcileRules([]ReconcileRule{dup, dup2}); err == nil ||
		!strings.Contains(err.Error(), "already used by rule") {
		t.Errorf("duplicate table error = %v", err)
	}
	if err := ValidateReconcileRules([]ReconcileRule{dup}); err != nil {
		t.Errorf("single rule error = %v", err)
	}
}

// mustPtr takes the address of ev for Evaluate.
func mustPtr(ev connector.ChangeEvent) *connector.ChangeEvent { return &ev }
