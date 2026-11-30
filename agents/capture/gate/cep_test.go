package gate

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/agents/capture/connector"
)

// amountRow builds a row image [ key, amount ]: key at index 0, amount at index 1 (contract positional-key map).
func amountRow(key string, amount int) map[string]json.RawMessage {
	return rowMap(key, amount)
}

func amountEvent(op connector.Operation, key string, before, after int, tsMs int64) connector.ChangeEvent {
	ev := connector.ChangeEvent{
		SourceID: "mysql", SourceType: "mysql", Database: "game", Table: "wallet", Operation: op,
		Position: connector.Position{Kind: "gtid",
			Value: "g-" + key + "-" + string(op) + "-" + strconv.FormatInt(tsMs, 10)},
		TsUnixMs: tsMs,
	}
	switch op {
	case connector.OpInsert:
		ev.After = amountRow(key, after)
	case connector.OpDelete:
		ev.Before = amountRow(key, before)
	default:
		ev.Before = amountRow(key, before)
		ev.After = amountRow(key, after)
	}
	return ev
}

// --- off_hours ---

func TestOffHoursInsideWindowNoHit(t *testing.T) {
	rule := OffHoursRule{
		Name: "wallet-night", Table: "game.wallet",
		Windows: []OffHoursWindow{{StartMin: 120, EndMin: 240}}, // 02:00-04:00 UTC
	}
	g, err := NewCEP([]OffHoursRule{rule}, nil, nil)
	if err != nil {
		t.Fatalf("NewCEP: %v", err)
	}
	// 03:00 UTC = 120+60=180 min, inside the window
	ev := amountEvent(connector.OpInsert, "a", 0, 100, tsOf(0, 3, 0))
	if hits := g.Evaluate(&ev); len(hits) != 0 {
		t.Fatalf("inside window should not hit: %+v", hits)
	}
}

func TestOffHoursOutsideWindowHits(t *testing.T) {
	rule := OffHoursRule{
		Name: "wallet-night", Table: "game.wallet",
		Windows: []OffHoursWindow{{StartMin: 120, EndMin: 240}},
	}
	g, _ := NewCEP([]OffHoursRule{rule}, nil, nil)
	// 12:00 UTC is outside the window
	ev := amountEvent(connector.OpUpdate, "a", 100, 500, tsOf(0, 12, 0))
	hits := g.Evaluate(&ev)
	if len(hits) != 1 {
		t.Fatalf("hits = %d, want 1", len(hits))
	}
	h := hits[0]
	if h.Rule != RuleOffHours || h.Severity != SeverityWarn || h.Table != "game.wallet" {
		t.Errorf("hit = %+v", h)
	}
	if !strings.Contains(h.Detail, "12:00:00") || !strings.Contains(h.Detail, "update") {
		t.Errorf("detail = %q", h.Detail)
	}
}

func TestOffHoursWrapWindowAndTz(t *testing.T) {
	// 22:00-04:00 (crossing midnight), UTC+8 (tzOffsetMin=480)
	rule := OffHoursRule{
		Name: "wallet-night", Table: "game.wallet", TzOffsetMin: 480,
		Windows: []OffHoursWindow{{StartMin: 22 * 60, EndMin: 4 * 60}},
	}
	g, _ := NewCEP([]OffHoursRule{rule}, nil, nil)
	// 18:00 UTC = 02:00 Beijing next day (inside the wrap-around window) -> no hit
	ev := amountEvent(connector.OpInsert, "a", 0, 1, tsOf(0, 18, 0))
	if hits := g.Evaluate(&ev); len(hits) != 0 {
		t.Fatalf("02:00 CST should be inside wrap window: %+v", hits)
	}
	// 20:00 UTC = 04:00 Beijing (exclusive end) -> hit
	ev2 := amountEvent(connector.OpInsert, "a", 0, 1, tsOf(0, 20, 0))
	hits := g.Evaluate(&ev2)
	if len(hits) != 1 {
		t.Fatalf("04:00 CST (exclusive end) should hit: %+v", hits)
	}
	if !strings.Contains(hits[0].Detail, "04:00:00") || !strings.Contains(hits[0].Detail, "tz+480min") {
		t.Errorf("detail = %q", hits[0].Detail)
	}
}

func TestOffHoursOpsFilter(t *testing.T) {
	rule := OffHoursRule{
		Name: "insert-only", Table: "game.wallet", Ops: []string{"insert"},
		Windows: []OffHoursWindow{{StartMin: 600, EndMin: 610}},
	}
	g, _ := NewCEP([]OffHoursRule{rule}, nil, nil)
	// update not in the ops list -> passes through
	ev := amountEvent(connector.OpUpdate, "a", 1, 2, tsOf(0, 23, 0))
	if hits := g.Evaluate(&ev); len(hits) != 0 {
		t.Fatalf("filtered op should not hit: %+v", hits)
	}
	// insert outside the window -> hit
	ev2 := amountEvent(connector.OpInsert, "a", 0, 2, tsOf(0, 23, 0))
	if hits := g.Evaluate(&ev2); len(hits) != 1 {
		t.Fatalf("insert outside window should hit: %+v", hits)
	}
}

func TestOffHoursCriticalSeverity(t *testing.T) {
	rule := OffHoursRule{
		Name: "wallet-night", Table: "game.wallet", Severity: SeverityCritical,
		Windows: []OffHoursWindow{{StartMin: 600, EndMin: 610}},
	}
	g, _ := NewCEP([]OffHoursRule{rule}, nil, nil)
	ev := amountEvent(connector.OpInsert, "a", 0, 1, tsOf(0, 23, 0))
	if hits := g.Evaluate(&ev); len(hits) != 1 || hits[0].Severity != SeverityCritical {
		t.Fatalf("hits = %+v", hits)
	}
}

// --- burst_delta ---

func TestBurstSingleOverThreshold(t *testing.T) {
	rule := BurstRule{
		Name: "wallet-drain", Table: "game.wallet", DeltaField: "1",
		Threshold: 1000, Mode: "single",
	}
	g, _ := NewCEP(nil, []BurstRule{rule}, nil)
	// delta 400+500=900 < 1000: no hit
	ev := amountEvent(connector.OpUpdate, "a", 100, 500, tsOf(0, 1, 0))
	if hits := g.Evaluate(&ev); len(hits) != 0 {
		t.Fatalf("below threshold should not hit: %+v", hits)
	}
	// delta -5000: |delta| exceeds the threshold -> hit (spike in either direction)
	ev2 := amountEvent(connector.OpUpdate, "a", 5000, 0, tsOf(0, 1, 1))
	hits := g.Evaluate(&ev2)
	if len(hits) != 1 || hits[0].Rule != RuleBurstDelta {
		t.Fatalf("hits = %+v", hits)
	}
	if !strings.Contains(hits[0].Detail, "single delta -5000") {
		t.Errorf("detail = %q", hits[0].Detail)
	}
}

func TestBurstInsertDeleteFullAmount(t *testing.T) {
	rule := BurstRule{
		Name: "wallet-drain", Table: "game.wallet", DeltaField: "1",
		Threshold: 1000, Mode: "single",
	}
	g, _ := NewCEP(nil, []BurstRule{rule}, nil)
	// insert: the after image is the delta
	ev := amountEvent(connector.OpInsert, "a", 0, 2000, tsOf(0, 1, 0))
	if hits := g.Evaluate(&ev); len(hits) != 1 {
		t.Fatalf("insert delta = after image, want hit: %+v", hits)
	}
	// delete: the before image is the delta
	ev2 := amountEvent(connector.OpDelete, "a", 3000, 0, tsOf(0, 1, 1))
	if hits := g.Evaluate(&ev2); len(hits) != 1 {
		t.Fatalf("delete delta = before image, want hit: %+v", hits)
	}
}

func TestBurstWindowCumulative(t *testing.T) {
	rule := BurstRule{
		Name: "wallet-churn", Table: "game.wallet", DeltaField: "1",
		Threshold: 1000, Mode: "window", WindowSec: 60,
	}
	g, _ := NewCEP(nil, []BurstRule{rule}, nil)
	base := tsOf(0, 1, 0)
	// 600+500 = 1100 >= 1000: the second event hits
	ev1 := amountEvent(connector.OpUpdate, "a", 0, 600, base)
	ev2 := amountEvent(connector.OpUpdate, "b", 0, 500, base+1000)
	if hits := g.Evaluate(&ev1); len(hits) != 0 {
		t.Fatalf("first event should not hit: %+v", hits)
	}
	hits := g.Evaluate(&ev2)
	if len(hits) != 1 {
		t.Fatalf("cumulative over threshold should hit: %+v", hits)
	}
	if !strings.Contains(hits[0].Detail, "sum") || !strings.Contains(hits[0].Detail, "60s window") {
		t.Errorf("detail = %q", hits[0].Detail)
	}
	// a hit clears the count and restarts timing: the third event (400) does not hit
	ev3 := amountEvent(connector.OpUpdate, "c", 0, 400, base+2000)
	if hits := g.Evaluate(&ev3); len(hits) != 0 {
		t.Fatalf("after reset should not hit: %+v", hits)
	}
	// expired bucket entries no longer accumulate: another 500 after 60s does not hit
	ev4 := amountEvent(connector.OpUpdate, "d", 0, 500, base+61_000)
	if hits := g.Evaluate(&ev4); len(hits) != 0 {
		t.Fatalf("expired bucket should not accumulate: %+v", hits)
	}
}

func TestBurstNoDeltaSkipped(t *testing.T) {
	rule := BurstRule{
		Name: "wallet-drain", Table: "game.wallet", DeltaField: "9", // out-of-range column
		Threshold: 1, Mode: "single",
	}
	g, _ := NewCEP(nil, []BurstRule{rule}, nil)
	ev := amountEvent(connector.OpUpdate, "a", 100, 500, tsOf(0, 1, 0))
	if hits := g.Evaluate(&ev); len(hits) != 0 {
		t.Fatalf("no-delta should not hit: %+v", hits)
	}
	if g.SkippedNoDelta() != 1 {
		t.Fatalf("SkippedNoDelta = %d, want 1", g.SkippedNoDelta())
	}
}

// --- probing ---

func TestProbingCountAndRearm(t *testing.T) {
	rule := ProbeRule{
		Name: "slow-scrape", Table: "game.wallet", KeyField: "0", DeltaField: "1",
		SmallBelow: 10, Count: 3, WindowSec: 60,
	}
	g, _ := NewCEP(nil, nil, []ProbeRule{rule})
	base := tsOf(0, 1, 0)
	// two small changes: no hit
	for i := int64(0); i < 2; i++ {
		ev := amountEvent(connector.OpUpdate, "p1", 0, 5, base+i*1000)
		if hits := g.Evaluate(&ev); len(hits) != 0 {
			t.Fatalf("before count reached should not hit: %+v", hits)
		}
	}
	// third change: hit, Key = row key
	ev3 := amountEvent(connector.OpUpdate, "p1", 0, 5, base+2000)
	hits := g.Evaluate(&ev3)
	if len(hits) != 1 || hits[0].Rule != RuleProbing || hits[0].Key != "p1" {
		t.Fatalf("hits = %+v", hits)
	}
	if !strings.Contains(hits[0].Detail, "3 small changes") {
		t.Errorf("detail = %q", hits[0].Detail)
	}
	// a hit resets: three more small changes are needed for the same key
	for i := int64(0); i < 2; i++ {
		ev := amountEvent(connector.OpUpdate, "p1", 0, 5, base+3000+i*1000)
		if hits := g.Evaluate(&ev); len(hits) != 0 {
			t.Fatalf("re-arming should not hit: %+v", hits)
		}
	}
	evR := amountEvent(connector.OpUpdate, "p1", 0, 5, base+5000)
	if hits := g.Evaluate(&evR); len(hits) != 1 {
		t.Fatalf("re-armed count should hit: %+v", hits)
	}
}

func TestProbingKeyIsolationAndBigBreak(t *testing.T) {
	rule := ProbeRule{
		Name: "slow-scrape", Table: "game.wallet", KeyField: "0", DeltaField: "1",
		SmallBelow: 10, Count: 3, WindowSec: 60,
	}
	g, _ := NewCEP(nil, nil, []ProbeRule{rule})
	base := tsOf(0, 1, 0)
	// different keys do not accumulate: p1 x2 + p2 x2 produce no hits
	for i := int64(0); i < 2; i++ {
		e1 := amountEvent(connector.OpUpdate, "p1", 0, 5, base+i*1000)
		e2 := amountEvent(connector.OpUpdate, "p2", 0, 5, base+i*1000)
		if hits := g.Evaluate(&e1); len(hits) != 0 {
			t.Fatalf("p1 should not hit: %+v", hits)
		}
		if hits := g.Evaluate(&e2); len(hits) != 0 {
			t.Fatalf("p2 should not hit: %+v", hits)
		}
	}
	// a large change breaks the sequence: p1 resets to zero
	big := amountEvent(connector.OpUpdate, "p1", 0, 999, base+3000)
	if hits := g.Evaluate(&big); len(hits) != 0 {
		t.Fatalf("big change should not hit probing: %+v", hits)
	}
	small := amountEvent(connector.OpUpdate, "p1", 0, 5, base+4000)
	if hits := g.Evaluate(&small); len(hits) != 0 {
		t.Fatalf("sequence broken, one small change should not hit: %+v", hits)
	}
	// p2 was not interrupted: the third change hits
	p2 := amountEvent(connector.OpUpdate, "p2", 0, 5, base+4000)
	if hits := g.Evaluate(&p2); len(hits) != 1 {
		t.Fatalf("p2 third small change should hit: %+v", hits)
	}
}

func TestProbingExpiredEntriesAndSweep(t *testing.T) {
	rule := ProbeRule{
		Name: "slow-scrape", Table: "game.wallet", KeyField: "0", DeltaField: "1",
		SmallBelow: 10, Count: 3, WindowSec: 60,
	}
	g, _ := NewCEP(nil, nil, []ProbeRule{rule})
	base := tsOf(0, 1, 0)
	// one event at t0 and one at t1; the window is empty at t+70s, so three fresh events are needed to hit
	for i := int64(0); i < 2; i++ {
		ev := amountEvent(connector.OpUpdate, "p1", 0, 5, base+i*1000)
		g.Evaluate(&ev)
	}
	g.Sweep(base + 70_000)
	for i := int64(0); i < 2; i++ {
		ev := amountEvent(connector.OpUpdate, "p1", 0, 5, base+70_000+i*1000)
		if hits := g.Evaluate(&ev); len(hits) != 0 {
			t.Fatalf("fresh window should not hit: %+v", hits)
		}
	}
	ev := amountEvent(connector.OpUpdate, "p1", 0, 5, base+72_000)
	if hits := g.Evaluate(&ev); len(hits) != 1 {
		t.Fatalf("third in fresh window should hit: %+v", hits)
	}
}

func TestProbingNoKeySkipped(t *testing.T) {
	rule := ProbeRule{
		Name: "slow-scrape", Table: "game.wallet", KeyField: "5", DeltaField: "1", // out-of-range key
		SmallBelow: 10, Count: 2, WindowSec: 60,
	}
	g, _ := NewCEP(nil, nil, []ProbeRule{rule})
	ev := amountEvent(connector.OpUpdate, "p1", 0, 5, tsOf(0, 1, 0))
	if hits := g.Evaluate(&ev); len(hits) != 0 {
		t.Fatalf("no-key should not hit: %+v", hits)
	}
	if g.SkippedProbeKey() != 1 {
		t.Fatalf("SkippedProbeKey = %d, want 1", g.SkippedProbeKey())
	}
}

func TestProbingMaxTrackedFIFOEviction(t *testing.T) {
	rule := ProbeRule{
		Name: "slow-scrape", Table: "game.wallet", KeyField: "0", DeltaField: "1",
		SmallBelow: 10, Count: 2, WindowSec: 600, MaxTracked: 2,
	}
	g, _ := NewCEP(nil, nil, []ProbeRule{rule})
	base := tsOf(0, 1, 0)
	for _, k := range []string{"a", "b"} {
		ev := amountEvent(connector.OpUpdate, k, 0, 5, base)
		g.Evaluate(&ev)
	}
	// the third key c evicts the oldest a -> tracked [b, c]
	evC := amountEvent(connector.OpUpdate, "c", 0, 5, base+1000)
	g.Evaluate(&evC)
	// a returns: evicts b -> tracked [c, a]; a restarts from zero and does not hit
	evA := amountEvent(connector.OpUpdate, "a", 0, 5, base+2000)
	if hits := g.Evaluate(&evA); len(hits) != 0 {
		t.Fatalf("evicted key must restart from zero: %+v", hits)
	}
	// b was already evicted: restarts from zero and does not hit (it evicts c -> tracked [a, b])
	evB := amountEvent(connector.OpUpdate, "b", 0, 5, base+3000)
	if hits := g.Evaluate(&evB); len(hits) != 0 {
		t.Fatalf("re-evicted key must restart from zero: %+v", hits)
	}
	// a already has 1 tracked event + this one = 2 -> hit
	evA2 := amountEvent(connector.OpUpdate, "a", 0, 5, base+4000)
	if hits := g.Evaluate(&evA2); len(hits) != 1 {
		t.Fatalf("tracked key should hit on second: %+v", hits)
	}
}

// --- validation ---

func TestCEPValidation(t *testing.T) {
	if err := (OffHoursRule{Name: "x", Table: "db.t", Windows: []OffHoursWindow{{StartMin: 1, EndMin: 2}}}).Validate(); err != nil {
		t.Errorf("valid offHours: %v", err)
	}
	if err := (OffHoursRule{Name: "x", Table: "bad", Windows: []OffHoursWindow{{StartMin: 1, EndMin: 2}}}).Validate(); err == nil {
		t.Error("bad table must fail")
	}
	if err := (OffHoursRule{Name: "x", Table: "db.t"}).Validate(); err == nil || !strings.Contains(err.Error(), "windows must not be empty") {
		t.Errorf("empty windows error = %v", err)
	}
	if err := (OffHoursRule{Name: "x", Table: "db.t", Windows: []OffHoursWindow{{StartMin: 1, EndMin: 1441}}}).Validate(); err == nil {
		t.Error("endMin 1441 must fail")
	}
	if err := (OffHoursRule{Name: "x", Table: "db.t", TzOffsetMin: 900, Windows: []OffHoursWindow{{StartMin: 1, EndMin: 2}}}).Validate(); err == nil {
		t.Error("tz 900 must fail")
	}
	if err := (OffHoursRule{Name: "x", Table: "db.t", Ops: []string{"drop"}, Windows: []OffHoursWindow{{StartMin: 1, EndMin: 2}}}).Validate(); err == nil || !strings.Contains(err.Error(), "insert|update|delete") {
		t.Errorf("bad op error = %v", err)
	}

	if err := (BurstRule{Name: "x", Table: "db.t", DeltaField: "1", Threshold: 1, Mode: "single"}).Validate(); err != nil {
		t.Errorf("valid burst: %v", err)
	}
	if err := (BurstRule{Name: "x", Table: "db.t", DeltaField: "1", Threshold: 0, Mode: "single"}).Validate(); err == nil {
		t.Error("threshold 0 must fail")
	}
	if err := (BurstRule{Name: "x", Table: "db.t", DeltaField: "1", Threshold: 1, Mode: "avg"}).Validate(); err == nil || !strings.Contains(err.Error(), "single|window") {
		t.Errorf("bad mode error = %v", err)
	}
	if err := (BurstRule{Name: "x", Table: "db.t", DeltaField: "1", Threshold: 1, Mode: "window"}).Validate(); err == nil || !strings.Contains(err.Error(), "windowSec") {
		t.Errorf("window without windowSec error = %v", err)
	}

	if err := (ProbeRule{Name: "x", Table: "db.t", KeyField: "0", DeltaField: "1", SmallBelow: 1, Count: 2, WindowSec: 1}).Validate(); err != nil {
		t.Errorf("valid probing: %v", err)
	}
	if err := (ProbeRule{Name: "x", Table: "db.t", KeyField: "0", DeltaField: "1", SmallBelow: 1, Count: 1, WindowSec: 1}).Validate(); err == nil {
		t.Error("count 1 must fail")
	}
	if err := (ProbeRule{Name: "x", Table: "db.t", KeyField: "", DeltaField: "1", SmallBelow: 1, Count: 2, WindowSec: 1}).Validate(); err == nil {
		t.Error("empty keyField must fail")
	}
	if err := ValidateCEPRules(nil, nil, nil); err != nil {
		t.Errorf("empty CEP config: %v", err)
	}
}

func TestCEPMultiRuleSameTable(t *testing.T) {
	// multiple rules on the same table are allowed (off-hours and burst coexist), unlike the reconciliation gate's "one rule per table"
	off := OffHoursRule{Name: "oh", Table: "game.wallet", Windows: []OffHoursWindow{{StartMin: 600, EndMin: 610}}}
	burst := BurstRule{Name: "bd", Table: "game.wallet", DeltaField: "1", Threshold: 100, Mode: "single"}
	g, err := NewCEP([]OffHoursRule{off}, []BurstRule{burst}, nil)
	if err != nil {
		t.Fatalf("NewCEP: %v", err)
	}
	// large change + outside window: each rule yields one hit (evaluation order = offHours -> burst, preserved by stable sort)
	ev := amountEvent(connector.OpInsert, "a", 0, 5000, tsOf(0, 23, 0))
	hits := g.Evaluate(&ev)
	if len(hits) != 2 {
		t.Fatalf("hits = %d, want 2: %+v", len(hits), hits)
	}
	if hits[0].Rule != RuleOffHours || hits[1].Rule != RuleBurstDelta {
		t.Errorf("order = %s, %s", hits[0].Rule, hits[1].Rule)
	}
}

func TestCEPNonSubscribedTableDirect(t *testing.T) {
	g, _ := NewCEP([]OffHoursRule{{Name: "oh", Table: "game.wallet", Windows: []OffHoursWindow{{StartMin: 1, EndMin: 2}}}}, nil, nil)
	ev := amountEvent(connector.OpInsert, "a", 0, 1, tsOf(0, 23, 0))
	ev.Table = "other"
	if hits := g.Evaluate(&ev); len(hits) != 0 {
		t.Fatalf("non-subscribed table should not hit: %+v", hits)
	}
	empty, err := NewCEP(nil, nil, nil)
	if err != nil {
		t.Fatalf("NewCEP empty: %v", err)
	}
	if !empty.Empty() {
		t.Fatal("no-rule gate must be Empty")
	}
	if g.Empty() {
		t.Fatal("gate with offHours rule must not be Empty")
	}
}

// tsOf builds an event timestamp for the given UTC hour and minute.
func tsOf(_ int, hour, minute int) int64 {
	// fixed anchor date 2026-10-11T00:00:00Z = 1791676800s
	return int64(1791676800+hour*3600+minute*60) * 1000
}
