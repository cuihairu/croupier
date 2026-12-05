package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/fault"
	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/store"
)

// DGR-001: batch item injection commits partial applications through the
// exactly-once write chain — skipped players keep their state, the receipt
// reports succeeded/failedCount/failedIds alongside the untouched keys, and
// clearing the rules restores full application.

func mustPlayerCreate(t *testing.T, s *store.Store, nickname string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"nickname": nickname})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.PlayerCreate(context.Background(), raw)
	if err != nil {
		t.Fatalf("player.create: %v", err)
	}
	var receipt map[string]any
	if err := json.Unmarshal(out, &receipt); err != nil {
		t.Fatal(err)
	}
	id, _ := receipt["id"].(string)
	if id == "" {
		t.Fatalf("player.create returned no id: %s", out)
	}
	return id
}

func playerBalance(t *testing.T, s *store.Store, id string) int64 {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"id": id})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.PlayerGet(context.Background(), raw)
	if err != nil {
		t.Fatalf("player.get: %v", err)
	}
	var p map[string]any
	if err := json.Unmarshal(out, &p); err != nil {
		t.Fatal(err)
	}
	bal, _ := p["balanceGold"].(float64)
	return int64(bal)
}

func invokeBatchRecharge(t *testing.T, s *store.Store, ids []string, amount int64) map[string]any {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"playerIds": ids, "amount": amount})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.PlayerBatchRecharge(context.Background(), raw)
	if err != nil {
		t.Fatalf("player.batchrecharge: %v", err)
	}
	var receipt map[string]any
	if err := json.Unmarshal(out, &receipt); err != nil {
		t.Fatal(err)
	}
	return receipt
}

func asInt(t *testing.T, m map[string]any, key string) int {
	t.Helper()
	v, ok := m[key].(float64)
	if !ok {
		t.Fatalf("receipt %s missing or not numeric: %v (%T)", key, m[key], m[key])
	}
	return int(v)
}

func TestFaultBatchRechargePartialInjection(t *testing.T) {
	mb, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.NewStore("demo-game", "demo", mb)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ids := make([]string, 0, 10)
	for i := 0; i < 10; i++ {
		ids = append(ids, mustPlayerCreate(t, s, fmt.Sprintf("fault-p%d", i)))
	}

	ctrl := fault.NewController()
	s.SetFaults(ctrl)
	if err := ctrl.SetRules([]fault.Rule{{
		ID:         "drill",
		FunctionID: "player.batchrecharge",
		Mode:       fault.ModePartialSuccess,
		ItemEveryN: 3,
		ErrorCode:  "simulated_credit_failure",
	}}); err != nil {
		t.Fatal(err)
	}

	receipt := invokeBatchRecharge(t, s, ids, 100)
	if asInt(t, receipt, "count") != 10 {
		t.Fatalf("count (attempted) must stay 10: %v", receipt)
	}
	if asInt(t, receipt, "succeeded") != 7 || asInt(t, receipt, "failedCount") != 3 {
		t.Fatalf("partial receipt wrong: %v", receipt)
	}
	failedRaw, ok := receipt["failedIds"].([]any)
	if !ok || len(failedRaw) != 3 {
		t.Fatalf("failedIds wrong: %v", receipt["failedIds"])
	}
	wantFailed := map[string]bool{ids[2]: true, ids[5]: true, ids[8]: true} // positions 3,6,9
	gotFailed := map[string]bool{}
	for _, v := range failedRaw {
		gotFailed[v.(string)] = true
	}
	for id := range wantFailed {
		if !gotFailed[id] {
			t.Fatalf("expected failed id %s, got %v", id, failedRaw)
		}
	}

	// Balances: skipped players unchanged, credited players +100.
	for i, id := range ids {
		bal := playerBalance(t, s, id)
		if wantFailed[id] && bal != 0 {
			t.Fatalf("player %s (position %d) must be skipped, balance %d", id, i+1, bal)
		}
		if !wantFailed[id] && bal != 100 {
			t.Fatalf("player %s must be credited +100, balance %d", id, bal)
		}
	}

	// Rule stats: one matched call, one faulted call.
	st := ctrl.Statuses()
	if len(st) != 1 || st[0].Matched != 1 || st[0].Faulted != 1 {
		t.Fatalf("rule stats wrong: %+v", st)
	}
}

func TestFaultInjectionClearRestoresFullApplication(t *testing.T) {
	mb, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.NewStore("demo-game", "demo", mb)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ids := make([]string, 0, 4)
	for i := 0; i < 4; i++ {
		ids = append(ids, mustPlayerCreate(t, s, fmt.Sprintf("clear-p%d", i)))
	}

	ctrl := fault.NewController()
	s.SetFaults(ctrl)
	_ = ctrl.SetRules([]fault.Rule{{FunctionID: "player.batchrecharge", Mode: fault.ModePartialSuccess, ItemEveryN: 2}})

	receipt := invokeBatchRecharge(t, s, ids, 50)
	if asInt(t, receipt, "succeeded") != 2 || asInt(t, receipt, "failedCount") != 2 {
		t.Fatalf("injected receipt wrong: %v", receipt)
	}

	// Clearing the rules restores the plain shape (no extra keys, all applied).
	ctrl.Clear()
	receipt = invokeBatchRecharge(t, s, ids, 50)
	if _, present := receipt["failedIds"]; present {
		t.Fatalf("cleared rules must not inject: %v", receipt)
	}
	if asInt(t, receipt, "count") != 4 {
		t.Fatalf("full receipt wrong: %v", receipt)
	}
	// First call (itemEveryN=2) skipped positions 2,4; the cleared second
	// call credits everyone. Positions 1,3 total +100, positions 2,4 +50.
	for i, id := range ids {
		want := int64(100)
		if (i+1)%2 == 0 {
			want = 50
		}
		if bal := playerBalance(t, s, id); bal != want {
			t.Fatalf("player %s (position %d) must total %d after both calls, balance %d", id, i+1, want, bal)
		}
	}
}

func TestFaultPrefixInjectionSurvivesShrunkenRetry(t *testing.T) {
	mb, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.NewStore("demo-game", "demo", mb)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	good1 := mustPlayerCreate(t, s, "prefix-good1")
	good2 := mustPlayerCreate(t, s, "prefix-good2")

	// Prefix rule: ids starting with "9" fail regardless of position — the
	// drill shape that survives a retry call carrying only the failed ids
	// (position-based selectors would not reproduce that).
	ctrl := fault.NewController()
	s.SetFaults(ctrl)
	_ = ctrl.SetRules([]fault.Rule{{
		FunctionID: "player.batchrecharge",
		Mode:       fault.ModePartialSuccess,
		ItemPrefix: "9",
		ErrorCode:  "simulated_credit_failure",
	}})

	// Synthetic ids exercise the prefix without depending on generated id
	// shapes: players that do not exist are no-ops for crediting either way,
	// so the response fields still report the skip pattern.
	receipt := invokeBatchRecharge(t, s, []string{"9001", "9002", good1}, 10)
	if asInt(t, receipt, "failedCount") != 2 {
		t.Fatalf("prefix must fail 9001/9002: %v", receipt)
	}
	if asInt(t, receipt, "succeeded") != 1 {
		t.Fatalf("only the good id is credited: %v", receipt)
	}
	if bal := playerBalance(t, s, good1); bal != 10 {
		t.Fatalf("good player balance: %d", bal)
	}

	// Retry call with only the previously failed (nonexistent) ids: prefix
	// selection still marks them — the drill stays stable across retries.
	receipt = invokeBatchRecharge(t, s, []string{"9001", "9002"}, 10)
	if asInt(t, receipt, "failedCount") != 2 {
		t.Fatalf("prefix must stay stable on retry: %v", receipt)
	}
	if bal := playerBalance(t, s, good2); bal != 0 {
		t.Fatalf("retry must not credit anyone: %d", bal)
	}
}

func TestStoreWithoutFaultsInjectsNothing(t *testing.T) {
	mb, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.NewStore("demo-game", "demo", mb)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if s.Faults() != nil {
		t.Fatal("fresh store must have no controller")
	}
	ids := make([]string, 0, 3)
	for i := 0; i < 3; i++ {
		ids = append(ids, mustPlayerCreate(t, s, fmt.Sprintf("plain-p%d", i)))
	}
	receipt := invokeBatchRecharge(t, s, ids, 25)
	if _, present := receipt["failedIds"]; present {
		t.Fatalf("store without controller must not inject: %v", receipt)
	}
	for _, id := range ids {
		if bal := playerBalance(t, s, id); bal != 25 {
			t.Fatalf("player %s balance: %d", id, bal)
		}
	}
}
