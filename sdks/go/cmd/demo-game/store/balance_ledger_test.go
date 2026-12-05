package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/fault"
	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/store"
)

// DGR-003: the append-only balance ledger. Invariant under test: a player's
// current BalanceGold equals SUM(change) over its ledger rows, every row
// carries the post-change balance (so a top-down replay rebuilds the wallet),
// and rows survive restarts through demo_balance_ledger.

func invokeRecharge(t *testing.T, s *store.Store, playerID string, amount int64, opID string) map[string]any {
	t.Helper()
	payload := map[string]any{"playerId": playerID, "amount": amount}
	if opID != "" {
		payload["operationId"] = opID
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.PlayerRecharge(context.Background(), raw)
	if err != nil {
		t.Fatalf("player.recharge: %v", err)
	}
	var receipt map[string]any
	if err := json.Unmarshal(out, &receipt); err != nil {
		t.Fatalf("decode recharge receipt: %v (%s)", err, out)
	}
	return receipt
}

func invokeBalanceHistory(t *testing.T, s *store.Store, payload map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.BalanceHistory(context.Background(), raw)
	if err != nil {
		t.Fatalf("player.balance_history: %v", err)
	}
	var page map[string]any
	if err := json.Unmarshal(out, &page); err != nil {
		t.Fatalf("decode history page: %v (%s)", err, out)
	}
	return page
}

func historyOf(t *testing.T, s *store.Store, playerID string, extra map[string]any) []map[string]any {
	t.Helper()
	payload := map[string]any{"playerId": playerID}
	for k, v := range extra {
		payload[k] = v
	}
	page := invokeBalanceHistory(t, s, payload)
	items, ok := page["items"].([]any)
	if !ok {
		t.Fatalf("history page lacks items: %v", page)
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			t.Fatalf("history item not an object: %v", it)
		}
		out = append(out, m)
	}
	return out
}

func entryInt64(t *testing.T, e map[string]any, key string) int64 {
	t.Helper()
	v, ok := e[key].(float64)
	if !ok {
		t.Fatalf("entry %s missing or not numeric: %v", key, e)
	}
	return int64(v)
}

func entryString(t *testing.T, e map[string]any, key string) string {
	t.Helper()
	v, ok := e[key].(string)
	if !ok || v == "" {
		t.Fatalf("entry %s missing: %v", key, e)
	}
	return v
}

// assertLedgerReplay checks the core invariant for one player: newest-first
// entries, chronological balanceAfter chain, SUM(change) == current balance.
func assertLedgerReplay(t *testing.T, s *store.Store, playerID string) {
	t.Helper()
	entries := historyOf(t, s, playerID, nil)
	sum := int64(0)
	// Chronological order = reverse of the newest-first page.
	for i := len(entries) - 1; i >= 0; i-- {
		sum += entryInt64(t, entries[i], "change")
		if got := entryInt64(t, entries[i], "balanceAfter"); got != sum {
			t.Fatalf("player %s ledger chain broken at entry %v: balanceAfter %d, replay %d",
				playerID, entries[i], got, sum)
		}
	}
	if bal := playerBalance(t, s, playerID); bal != sum {
		t.Fatalf("player %s SUM(change)=%d but balanceGold=%d", playerID, sum, bal)
	}
}

func allSeededPlayerIDs(t *testing.T, s *store.Store) []string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"current": 1, "pageSize": 100})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.PlayerList(context.Background(), raw)
	if err != nil {
		t.Fatalf("player.list: %v", err)
	}
	var page map[string]any
	if err := json.Unmarshal(out, &page); err != nil {
		t.Fatal(err)
	}
	items, ok := page["items"].([]any)
	if !ok || len(items) == 0 {
		t.Fatalf("seeded player list empty: %v", page["total"])
	}
	ids := make([]string, 0, len(items))
	for _, it := range items {
		m := it.(map[string]any)
		ids = append(ids, m["id"].(string))
	}
	return ids
}

func TestBalanceLedgerReplaysSeedBalances(t *testing.T) {
	s := seededStore(t)
	for _, id := range allSeededPlayerIDs(t, s) {
		entries := historyOf(t, s, id, nil)
		if len(entries) != 1 {
			t.Fatalf("freshly seeded player %s must have exactly one opening row, got %d", id, len(entries))
		}
		opening := entries[0]
		if entryString(t, opening, "reason") != "seed.opening" {
			t.Fatalf("opening row reason wrong: %v", opening)
		}
		if entryString(t, opening, "currency") != "gold" {
			t.Fatalf("opening row currency wrong: %v", opening)
		}
		if entryInt64(t, opening, "change") != entryInt64(t, opening, "balanceAfter") {
			t.Fatalf("opening row must move the wallet from zero: %v", opening)
		}
		assertLedgerReplay(t, s, id)
	}
}

func TestBalanceLedgerTracksRechargeAndDebit(t *testing.T) {
	s := seededStore(t)
	id := "20001"
	before := playerBalance(t, s, id)

	invokeRecharge(t, s, id, 250, "op-ledger-credit")
	invokeRecharge(t, s, id, -100, "op-ledger-debit")

	entries := historyOf(t, s, id, nil)
	if len(entries) != 3 {
		t.Fatalf("want 3 ledger rows (opening + credit + debit), got %d: %v", len(entries), entries)
	}
	// Newest first: debit, credit, opening.
	if entryInt64(t, entries[0], "change") != -100 || entryString(t, entries[0], "reason") != "player.recharge" {
		t.Fatalf("debit row wrong: %v", entries[0])
	}
	if entryInt64(t, entries[1], "change") != 250 {
		t.Fatalf("credit row wrong: %v", entries[1])
	}
	if entryString(t, entries[0], "operationId") != "op-ledger-debit" ||
		entryString(t, entries[1], "operationId") != "op-ledger-credit" {
		t.Fatalf("operationId references wrong: %v / %v", entries[0], entries[1])
	}
	if entryString(t, entries[0], "id") != "bal-op-ledger-debit-"+id {
		t.Fatalf("entry id must embed operation and player: %v", entries[0])
	}
	if got := playerBalance(t, s, id); got != before+150 {
		t.Fatalf("balance must be before+150, got %d (before %d)", got, before)
	}
	assertLedgerReplay(t, s, id)

	// Replay with the same operationId must not duplicate rows.
	invokeRecharge(t, s, id, 250, "op-ledger-credit")
	entries = historyOf(t, s, id, nil)
	if len(entries) != 3 {
		t.Fatalf("replayed operation must not append a second row, got %d", len(entries))
	}
}

func TestBalanceLedgerAutoOperationIdRecorded(t *testing.T) {
	s := seededStore(t)
	id := "20002"
	invokeRecharge(t, s, id, 10, "")
	entries := historyOf(t, s, id, nil)
	if len(entries) != 2 {
		t.Fatalf("want opening + recharge rows, got %d", len(entries))
	}
	// The write chain resolves auto ids before the handler runs, so even an
	// auto-keyed operation references a concrete operationId in the ledger.
	if entryString(t, entries[0], "operationId") == "" {
		t.Fatalf("auto-generated operationId must still be recorded: %v", entries[0])
	}
}

func TestBalanceLedgerSkipsFaultedBatchItems(t *testing.T) {
	mb, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.NewStore("demo-game", "demo", mb)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ids := make([]string, 0, 6)
	for i := 0; i < 6; i++ {
		ids = append(ids, mustPlayerCreate(t, s, fmt.Sprintf("ledger-p%d", i)))
	}
	ctrl := fault.NewController()
	s.SetFaults(ctrl)
	if err := ctrl.SetRules([]fault.Rule{{
		ID: "ledger-drill", FunctionID: "player.batchrecharge",
		Mode: fault.ModePartialSuccess, ItemEveryN: 3, ErrorCode: "simulated_credit_failure",
	}}); err != nil {
		t.Fatal(err)
	}

	receipt := invokeBatchRecharge(t, s, ids, 100)
	if asInt(t, receipt, "succeeded") != 4 || asInt(t, receipt, "failedCount") != 2 {
		t.Fatalf("partial receipt wrong: %v", receipt)
	}
	skipped := map[string]bool{ids[2]: true, ids[5]: true} // positions 3 and 6
	for i, id := range ids {
		entries := historyOf(t, s, id, nil)
		if skipped[id] {
			if len(entries) != 0 {
				t.Fatalf("skipped player %s (position %d) must have no ledger rows, got %v", id, i+1, entries)
			}
			continue
		}
		if len(entries) != 1 {
			t.Fatalf("credited player %s must have exactly one row, got %v", id, entries)
		}
		if entryInt64(t, entries[0], "change") != 100 ||
			entryString(t, entries[0], "reason") != "player.batchrecharge" {
			t.Fatalf("credited row wrong: %v", entries[0])
		}
	}
	// Whole-store invariant still holds, seeded players included.
	for _, id := range allSeededPlayerIDs(t, s) {
		assertLedgerReplay(t, s, id)
	}
}

func TestBalanceHistoryPaginationAndFilters(t *testing.T) {
	s := seededStore(t)
	id := "20003"
	invokeRecharge(t, s, id, 1, "op-h1")
	invokeRecharge(t, s, id, 2, "op-h2")
	invokeRecharge(t, s, id, 3, "op-h3")
	// 4 rows total: opening + three recharges.

	page := invokeBalanceHistory(t, s, map[string]any{"playerId": id, "current": 1, "pageSize": 2})
	if asInt(t, page, "total") != 4 || asInt(t, page, "page") != 1 || asInt(t, page, "pageSize") != 2 {
		t.Fatalf("page envelope wrong: %v", page)
	}
	items := page["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("pageSize 2 must cap items, got %d", len(items))
	}
	first := items[0].(map[string]any)
	if entryInt64(t, first, "change") != 3 || entryString(t, first, "operationId") != "op-h3" {
		t.Fatalf("page 1 must lead with the newest row: %v", first)
	}

	page2 := invokeBalanceHistory(t, s, map[string]any{"playerId": id, "current": 2, "pageSize": 2})
	items2 := page2["items"].([]any)
	if len(items2) != 2 || entryInt64(t, items2[0].(map[string]any), "change") != 1 {
		t.Fatalf("page 2 wrong: %v", items2)
	}

	page3 := invokeBalanceHistory(t, s, map[string]any{"playerId": id, "current": 3, "pageSize": 2})
	if items3 := page3["items"].([]any); len(items3) != 0 {
		t.Fatalf("past-the-end page must be empty: %v", items3)
	}

	// Currency filter: gold matches everything, anything else matches nothing.
	if got := len(historyOf(t, s, id, map[string]any{"currency": "gold"})); got != 4 {
		t.Fatalf("gold filter must return all rows, got %d", got)
	}
	if got := len(historyOf(t, s, id, map[string]any{"currency": "diamond"})); got != 0 {
		t.Fatalf("unknown currency must return no rows, got %d", got)
	}
	// Unknown player: empty page, not an error.
	if got := len(historyOf(t, s, "no-such-player", nil)); got != 0 {
		t.Fatalf("unknown player must return no rows, got %d", got)
	}
}

func TestBalanceLedgerSurvivesRestart(t *testing.T) {
	path := t.TempDir() + "/ledger-demo.db"
	sb, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.NewStore("demo-game", "demo", sb)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnsureSeed(1, store.DefaultSeedAnchor.UnixMilli(), false); err != nil {
		t.Fatal(err)
	}
	invokeRecharge(t, s, "20001", 777, "op-restart-ledger")
	_ = s.Close()

	sb2, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := store.NewStore("demo-game", "demo", sb2)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()

	entries := historyOf(t, s2, "20001", nil)
	if len(entries) != 2 {
		t.Fatalf("ledger lost across restart: %d rows", len(entries))
	}
	if entryInt64(t, entries[0], "change") != 777 || entryString(t, entries[0], "operationId") != "op-restart-ledger" {
		t.Fatalf("recharge row wrong after restart: %v", entries[0])
	}
	if entryString(t, entries[1], "reason") != "seed.opening" {
		t.Fatalf("opening row lost across restart: %v", entries[1])
	}
	assertLedgerReplay(t, s2, "20001")
}

// TestBalanceLedgerBackfillsLegacyDatabase reproduces the upgrade shape of a
// pre-DGR-003 database (seeded balances, no ledger rows): after erasing the
// ledger, reopening the store must synthesize one opening row per player and
// restore the SUM(change) == balance invariant — once, not on every boot.
func TestBalanceLedgerBackfillsLegacyDatabase(t *testing.T) {
	path := t.TempDir() + "/legacy-ledger-demo.db"
	sb, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.NewStore("demo-game", "demo", sb)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnsureSeed(7, store.DefaultSeedAnchor.UnixMilli(), false); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	// Erase every ledger row — the exact state a pre-DGR-003 database has
	// after the binary upgrade creates the empty table.
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("DELETE FROM demo_balance_ledger"); err != nil {
		t.Fatalf("erase ledger: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	sb2, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := store.NewStore("demo-game", "demo", sb2)
	if err != nil {
		t.Fatal(err)
	}
	ids := allSeededPlayerIDs(t, s2)
	for _, id := range ids {
		entries := historyOf(t, s2, id, nil)
		if len(entries) != 1 {
			t.Fatalf("backfilled player %s must carry exactly one opening row, got %d", id, len(entries))
		}
		if entryString(t, entries[0], "reason") != "seed.opening" ||
			entryString(t, entries[0], "operationId") != "seed-7" {
			t.Fatalf("backfilled row wrong: %v", entries[0])
		}
		assertLedgerReplay(t, s2, id)
	}
	_ = s2.Close()

	// Third boot: the backfill is committed once — reopening must not
	// duplicate rows.
	sb3, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s3, err := store.NewStore("demo-game", "demo", sb3)
	if err != nil {
		t.Fatal(err)
	}
	defer s3.Close()
	for _, id := range ids {
		if got := len(historyOf(t, s3, id, nil)); got != 1 {
			t.Fatalf("player %s row count changed on second reopen: %d", id, got)
		}
	}
}
