package batchops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/platform/gameops"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// newTestDB builds the mechanism's sqlite fixture. :memory: MUST pin a single
// connection (pool would hand out separate in-memory databases).
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&BatchOperationRow{}, &BatchItemRow{}, &BatchEventRow{}))
	return db
}

// amountParams builds resolved parameters in the review §3 shape: integer
// minor units + currency code, never floats.
func amountParams(amountMinor int, currency string) string {
	b, err := json.Marshal(map[string]string{
		"amountMinor": fmt.Sprintf("%d", amountMinor),
		"currency":    currency,
	})
	if err != nil {
		panic(err)
	}
	return string(b)
}

func objects(n int) []ObjectInput {
	out := make([]ObjectInput, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, ObjectInput{
			TargetSnapshot:     fmt.Sprintf(`{"accountId":"acc-%d","display":"player %d"}`, i, i),
			TargetVersion:      "v1",
			ParametersSnapshot: amountParams(1000, "CNY"),
			DedupKey:           fmt.Sprintf("acc-%d|amount=1000", i),
		})
	}
	return out
}

func freezeInput(n int) FreezeInput {
	return FreezeInput{
		GameID:              "demo-game",
		Env:                 "demo",
		Actor:               "ops-a",
		BusinessDomain:      "mail",
		OperationType:       "grant",
		FunctionID:          "mail.send",
		ContractFingerprint: "ct-fp-1",
		SelectionSnapshot:   `{"source":"demo","queryTime":"2026-12-05"}`,
		BudgetSnapshot:      `{"totalAmountMinor":"100000","currency":"CNY"}`,
		ValidUntil:          time.Now().Add(24 * time.Hour),
		Objects:             objects(n),
	}
}

func freezeAndStart(t *testing.T, l *Ledger, n int) *BatchOperationRow {
	t.Helper()
	batch, err := l.Freeze(context.Background(), freezeInput(n))
	require.NoError(t, err)
	require.NoError(t, l.Approve(context.Background(), batch.BatchID, "appr-001", "approver-a"))
	require.NoError(t, l.Start(context.Background(), batch.BatchID))
	return batch
}

// fakeInvoker is the seam stand-in. It asserts the exact-once property the
// mechanism exists for: an operationId is dispatched at most once; queries
// converge under the same operationId.
type fakeInvoker struct {
	dispatches map[string]int
	queries    map[string]int
	// outcomes and queryOutcomes override the default success by item index.
	outcomes      map[int]Outcome
	queryOutcomes map[int]Outcome
}

func newFakeInvoker() *fakeInvoker {
	return &fakeInvoker{
		dispatches:    map[string]int{},
		queries:       map[string]int{},
		outcomes:      map[int]Outcome{},
		queryOutcomes: map[int]Outcome{},
	}
}

func (f *fakeInvoker) Dispatch(_ context.Context, _ *BatchOperationRow, item *BatchItemRow) (Outcome, error) {
	f.dispatches[item.OperationID]++
	if o, ok := f.outcomes[item.ItemIndex]; ok {
		return o, nil
	}
	return Outcome{
		State:             ItemSucceeded,
		GameReceipt:       "rcpt-" + item.OperationID,
		ResultFingerprint: "fp-" + item.OperationID,
		RequestID:         "req-dispatch",
	}, nil
}

func (f *fakeInvoker) Query(_ context.Context, _ *BatchOperationRow, item *BatchItemRow) (Outcome, error) {
	f.queries[item.OperationID]++
	if o, ok := f.queryOutcomes[item.ItemIndex]; ok {
		return o, nil
	}
	return Outcome{
		State:             ItemSucceeded,
		GameReceipt:       "rcpt-" + item.OperationID,
		ResultFingerprint: "fp-" + item.OperationID,
		RequestID:         "req-query",
	}, nil
}

// runAll drives the claim→dispatch→record loop until exhausted.
func runAll(t *testing.T, l *Ledger, batchID string, inv *fakeInvoker) {
	t.Helper()
	ctx := context.Background()
	for {
		item, err := l.ClaimNext(ctx, batchID, "req-loop", "trace-loop")
		if errors.Is(err, ErrBatchPaused) {
			// The threshold paused the batch; stop dispatching (§5.3).
			return
		}
		require.NoError(t, err)
		if item == nil {
			return
		}
		outcome, err := inv.Dispatch(ctx, nil, item)
		require.NoError(t, err)
		_, err = l.RecordResult(ctx, batchID, item.ItemIndex, outcome)
		if errors.Is(err, ErrBatchPaused) {
			// The threshold paused the batch; stop dispatching (§5.3).
			return
		}
		require.NoError(t, err)
	}
}

func itemState(t *testing.T, l *Ledger, batchID string, index int) ItemState {
	t.Helper()
	items, err := l.LoadItems(context.Background(), batchID)
	require.NoError(t, err)
	require.Greater(t, len(items), index)
	return ItemState(items[index].State)
}

// --- Freeze contract (§2.2/§2.3) -------------------------------------------

func TestFreezeRefusesFilterOnlyAndMissingFields(t *testing.T) {
	l := NewLedger(newTestDB(t))
	ctx := context.Background()

	_, err := l.Freeze(ctx, FreezeInput{GameID: "demo-game", Env: "demo", FunctionID: "mail.send", BusinessDomain: "mail"})
	require.ErrorIs(t, err, ErrFilterOnlyForbidden, "condition-only freeze is forbidden (§2.2)")

	in := freezeInput(1)
	in.GameID = ""
	_, err = l.Freeze(ctx, in)
	require.ErrorIs(t, err, ErrInvalidFreezeInput)

	in = freezeInput(1)
	in.FunctionID = ""
	_, err = l.Freeze(ctx, in)
	require.ErrorIs(t, err, ErrInvalidFreezeInput)

	in = freezeInput(1)
	in.BusinessDomain = ""
	_, err = l.Freeze(ctx, in)
	require.ErrorIs(t, err, ErrInvalidFreezeInput)

	in = freezeInput(1)
	in.Objects[0].DedupKey = " "
	_, err = l.Freeze(ctx, in)
	require.ErrorIs(t, err, ErrInvalidFreezeInput)
}

func TestFreezeEnforcesObjectCap(t *testing.T) {
	db := newTestDB(t)
	l := NewLedgerWithPolicy(db, func() Policy {
		p := DefaultPolicy()
		p.MaxObjects = 3
		return p
	}())
	_, err := l.Freeze(context.Background(), freezeInput(4))
	require.ErrorIs(t, err, ErrObjectCapExceeded)
}

func TestFreezeGeneratesRealOperationIDs(t *testing.T) {
	// Per-object credentials are real GAME-010 operationIds: the composite
	// D1 shape demo-game's durable store deduplicates on.
	l := NewLedger(newTestDB(t))
	batch, err := l.Freeze(context.Background(), freezeInput(3))
	require.NoError(t, err)
	items, err := l.LoadItems(context.Background(), batch.BatchID)
	require.NoError(t, err)
	seen := map[string]bool{}
	for i, item := range items {
		require.NoError(t, gameops.ValidateOperationID(item.OperationID), "item %d", i)
		require.True(t, len(item.OperationID) > len("demo-game:demo:mail:") && item.OperationID[:len("demo-game:demo:mail:")] == "demo-game:demo:mail:")
		require.False(t, seen[item.OperationID], "operationIds must be unique")
		seen[item.OperationID] = true
		require.Equal(t, 1, item.Occurrences)
	}
}

func TestFreezeMergesDuplicatesOnlyWithIdenticalParams(t *testing.T) {
	// §2.3 rule 2: same dedup key + identical parameters merges (occurrence
	// recorded); differing parameters reject.
	l := NewLedger(newTestDB(t))
	in := freezeInput(2)
	in.Objects = append(in.Objects, ObjectInput{
		TargetSnapshot:     `{"accountId":"acc-0","display":"player 0 (dup)"}`,
		TargetVersion:      "v1",
		ParametersSnapshot: amountParams(1000, "CNY"),
		DedupKey:           "acc-0|amount=1000",
	})
	batch, err := l.Freeze(context.Background(), in)
	require.NoError(t, err)
	require.Equal(t, 2, batch.TotalItems, "duplicate merged into one item")
	items, err := l.LoadItems(context.Background(), batch.BatchID)
	require.NoError(t, err)
	require.Equal(t, 2, items[0].Occurrences)

	in.Objects[2].ParametersSnapshot = amountParams(9999, "CNY")
	_, err = l.Freeze(context.Background(), in)
	require.ErrorIs(t, err, ErrDuplicateConflict)
}

// --- Scenario 1: failure recovery -------------------------------------------

func TestScenario1RecoveryNeverReplaysTerminalObjects(t *testing.T) {
	db := newTestDB(t)
	l := NewLedger(db)
	ctx := context.Background()
	batch := freezeAndStart(t, l, 100)

	inv := newFakeInvoker()
	// Objects 0..35 credited; object 36's grant reached the game but its
	// response was lost (unknown — §4.3 row 5 pauses new dispatch), then the
	// process crashes.
	for i := 0; i <= 36; i++ {
		item, err := l.ClaimNext(ctx, batch.BatchID, fmt.Sprintf("req-%d", i), fmt.Sprintf("trace-%d", i))
		require.NoError(t, err)
		require.NotNil(t, item)
		require.Equal(t, i, item.ItemIndex)
		outcome, err := inv.Dispatch(ctx, nil, item)
		require.NoError(t, err)
		recorded := outcome
		if i == 36 {
			recorded = Outcome{State: ItemUnknown, ErrorCode: "response_lost", QueryHint: "q", RequestID: "req-36"}
		}
		_, err = l.RecordResult(ctx, batch.BatchID, i, recorded)
		require.NoError(t, err)
	}

	// Recovery: a NEW ledger over the same store.
	recovered := NewLedger(db)
	nonTerminal, err := recovered.NonTerminalItems(ctx, batch.BatchID)
	require.NoError(t, err)
	require.Len(t, nonTerminal, 1)
	require.Equal(t, 36, nonTerminal[0].ItemIndex)
	// The in-flight object converges by query under the SAME operationId —
	// never assumed unexecuted (§5.2 rule 3).
	res, err := recovered.ConvergeUnknown(ctx, batch.BatchID, 36, func() Outcome {
		o, err := inv.Query(ctx, nil, &nonTerminal[0])
		require.NoError(t, err)
		return o
	}())
	require.NoError(t, err)
	require.Equal(t, ItemSucceeded, ItemState(res.State))
	// The unknown-convergence pause lifts only through Resume (§5.3).
	require.NoError(t, recovered.Resume(ctx, batch.BatchID))

	// Dispatch continues from the first non-terminal object: exactly the
	// remaining 63, never the 37 settled ones (§4.2).
	claimed := 0
	for {
		item, err := recovered.ClaimNext(ctx, batch.BatchID, "req-recover", "trace-recover")
		require.NoError(t, err)
		if item == nil {
			break
		}
		require.Greater(t, item.ItemIndex, 36, "settled objects must never replay")
		outcome, err := inv.Dispatch(ctx, nil, item)
		require.NoError(t, err)
		_, err = recovered.RecordResult(ctx, batch.BatchID, item.ItemIndex, outcome)
		require.NoError(t, err)
		claimed++
	}
	require.Equal(t, 63, claimed)

	// Exactly-once: 100 objects, each operationId dispatched exactly once,
	// exactly 100 grants in total (scenario 1's bar).
	require.Len(t, inv.dispatches, 100)
	for opID, n := range inv.dispatches {
		require.Equal(t, 1, n, "operationId %s dispatched more than once", opID)
	}
	state, err := recovered.Settle(ctx, batch.BatchID)
	require.NoError(t, err)
	require.Equal(t, BatchCompleted, state)
}

// --- Scenario 2: list changes ------------------------------------------------

func TestScenario2PostApprovalListChangeBlocksExecution(t *testing.T) {
	db := newTestDB(t)
	l := NewLedger(db)
	ctx := context.Background()
	batch := freezeAndStart(t, l, 3)
	require.NoError(t, l.Pause(ctx, batch.BatchID, "ops hold"))

	// A parameter change after approval: the frozen list no longer matches
	// the approved snapshot hash — resume refuses, execution is blocked,
	// a new snapshot + re-approval is required (§2.2, §5.3).
	require.NoError(t, db.Model(&BatchItemRow{}).
		Where("batch_id = ? AND item_index = ?", batch.BatchID, 1).
		Update("parameters_snapshot", amountParams(99999, "CNY")).Error)
	require.ErrorIs(t, l.Resume(ctx, batch.BatchID), ErrSnapshotChanged)

	// The hash check must be observable for audit, not only as a refusal.
	stored, err := l.LoadBatch(ctx, batch.BatchID)
	require.NoError(t, err)
	recomputed, err := l.SnapshotHashOf(ctx, batch.BatchID)
	require.NoError(t, err)
	require.NotEqual(t, stored.SnapshotHash, recomputed)

	// Changes create a NEW batch (freeze is the only entry point; there is
	// no mutation API on a frozen list).
	batch2, err := l.Freeze(ctx, func() FreezeInput {
		in := freezeInput(3)
		in.Objects[1].ParametersSnapshot = amountParams(99999, "CNY")
		in.Objects[1].DedupKey = "acc-1|amount=99999"
		return in
	}())
	require.NoError(t, err)
	require.NotEqual(t, batch.BatchID, batch2.BatchID)
}

// --- Scenario 3: per-object reconciliation -----------------------------------

func TestScenario3ReconciliationCountsOutcomesSeparately(t *testing.T) {
	l := NewLedger(newTestDB(t))
	ctx := context.Background()
	batch := freezeAndStart(t, l, 100)
	inv := newFakeInvoker()
	inv.outcomes[97] = Outcome{State: ItemFailed, ErrorCode: "game_final_failure", FailureReason: "mailbox full", RequestID: "req-97"}
	inv.outcomes[99] = Outcome{State: ItemUnknown, ErrorCode: "response_lost", QueryHint: "query-by-opId", RequestID: "req-99"}
	runAll(t, l, batch.BatchID, inv)

	// The unknown paused dispatch (§4.3 row 5); scheduling is over because
	// nothing is left — settle to partially_completed (§5.1 terminal
	// summary carries the unknown count; §6.5 keeps the object unknown).
	batchState, err := l.Settle(ctx, batch.BatchID)
	require.NoError(t, err)
	require.Equal(t, BatchPartiallyComplete, batchState)

	rec, err := l.FinalReconcile(ctx, batch.BatchID)
	require.NoError(t, err)
	require.Equal(t, 98, rec.Succeeded)
	require.Equal(t, 1, rec.Failed)
	require.Equal(t, 1, rec.Unknown)
	require.Equal(t, 0, rec.Undispatched)
	require.Equal(t, 0, rec.InFlight)
	require.Equal(t, BatchPartiallyComplete, rec.BatchState)

	// Per-object report carries receipt/error/query position (§6.2).
	items, err := l.LoadItems(ctx, batch.BatchID)
	require.NoError(t, err)
	require.Equal(t, "mailbox full", items[97].FailureReason)
	require.Empty(t, items[97].GameReceipt)
	require.Equal(t, "query-by-opId", items[99].QueryHint)
	// Unknown is never re-judged as failed (§6.5).
	require.Equal(t, ItemUnknown, ItemState(items[99].State))
}

// --- Scenario 4: lost response -----------------------------------------------

func TestScenario4LostResponseConvergesToOriginalCredential(t *testing.T) {
	l := NewLedger(newTestDB(t))
	ctx := context.Background()
	batch := freezeAndStart(t, l, 1)
	items, err := l.LoadItems(ctx, batch.BatchID)
	require.NoError(t, err)
	opID := items[0].OperationID

	inv := newFakeInvoker()
	item, err := l.ClaimNext(ctx, batch.BatchID, "req-50", "trace-50")
	require.NoError(t, err)
	// The game credited the amount but the response was lost: unknown.
	outcome, err := inv.Dispatch(ctx, nil, item)
	_ = outcome
	require.NoError(t, err)
	_, err = l.RecordResult(ctx, batch.BatchID, item.ItemIndex, Outcome{
		State: ItemUnknown, ErrorCode: "response_lost", QueryHint: "q1", RequestID: "req-50",
	})
	require.NoError(t, err)
	// §4.3 row 5: new dispatch stops; converge by query first.
	_, err = l.ClaimNext(ctx, batch.BatchID, "req-51", "trace-51")
	require.ErrorIs(t, err, ErrBatchPaused)

	// Same-operationId query returns the ORIGINAL credential and converges
	// to success — never granted twice (§6.1).
	item, err = l.ConvergeUnknown(ctx, batch.BatchID, 0, func() Outcome {
		items, err := l.LoadItems(ctx, batch.BatchID)
		require.NoError(t, err)
		o, err := inv.Query(ctx, nil, &items[0])
		require.NoError(t, err)
		return o
	}())
	require.NoError(t, err)
	require.Equal(t, ItemSucceeded, ItemState(item.State))
	require.Equal(t, "rcpt-"+opID, item.GameReceipt)
	require.Equal(t, opID, item.OperationID, "operationId never changes")
	require.Equal(t, 1, inv.dispatches[opID], "exactly one grant")
	require.Equal(t, 1, inv.queries[opID], "query under the same operationId")

	require.NoError(t, l.Resume(ctx, batch.BatchID))
	claimed, err := l.ClaimNext(ctx, batch.BatchID, "req-52", "trace-52")
	require.NoError(t, err)
	require.Nil(t, claimed, "nothing left to dispatch")
}

// --- Scenario 5: budget guardrail --------------------------------------------

func TestScenario5BudgetExceededPausesImmediately(t *testing.T) {
	l := NewLedger(newTestDB(t))
	ctx := context.Background()
	batch := freezeAndStart(t, l, 5)
	inv := newFakeInvoker()
	inv.outcomes[1] = Outcome{
		State: ItemSucceeded, GameReceipt: "rcpt-over",
		BudgetExceeded: true, // game granted beyond the approved budget
		RequestID:      "req-over",
	}
	runAll(t, l, batch.BatchID, inv)

	stored, err := l.LoadBatch(ctx, batch.BatchID)
	require.NoError(t, err)
	require.Equal(t, string(BatchPaused), stored.State)
	require.Equal(t, "budget_guardrail_exceeded", stored.PauseReason)

	// Later objects are undispatched (§4.1: stop dispatch and alert).
	_, err = l.ClaimNext(ctx, batch.BatchID, "req-after", "trace-after")
	require.ErrorIs(t, err, ErrBatchPaused)
	require.Equal(t, ItemPending, itemState(t, l, batch.BatchID, 3))

	rec, err := l.FinalReconcile(ctx, batch.BatchID)
	require.NoError(t, err)
	require.Equal(t, 2, rec.Succeeded) // item 0 + the over-budget item
	require.Equal(t, 3, rec.Undispatched)
}

// --- Scenario 6: pause and resume ---------------------------------------------

func TestScenario6PauseStopsNewDispatchOnly(t *testing.T) {
	l := NewLedger(newTestDB(t))
	ctx := context.Background()
	batch := freezeAndStart(t, l, 10)
	inv := newFakeInvoker()

	// Five objects dispatched (3 settled, 2 in flight), then pause.
	for i := 0; i < 3; i++ {
		item, err := l.ClaimNext(ctx, batch.BatchID, fmt.Sprintf("req-%d", i), "trace")
		require.NoError(t, err)
		outcome, err := inv.Dispatch(ctx, nil, item)
		require.NoError(t, err)
		_, err = l.RecordResult(ctx, batch.BatchID, item.ItemIndex, outcome)
		require.NoError(t, err)
	}
	for i := 0; i < 2; i++ {
		_, err := l.ClaimNext(ctx, batch.BatchID, "req-inflight", "trace")
		require.NoError(t, err)
	}
	require.NoError(t, l.Pause(ctx, batch.BatchID, "ops hold"))

	// New dispatch refuses...
	_, err := l.ClaimNext(ctx, batch.BatchID, "req-hold", "trace")
	require.ErrorIs(t, err, ErrBatchPaused)
	// ...but dispatched requests keep converging under the state machine
	// (§5.3: pause does not interrupt them).
	_, err = l.RecordResult(ctx, batch.BatchID, 3, Outcome{State: ItemSucceeded, GameReceipt: "rcpt-3", RequestID: "req-inflight"})
	require.NoError(t, err)
	_, err = l.RecordResult(ctx, batch.BatchID, 4, Outcome{State: ItemSucceeded, GameReceipt: "rcpt-4", RequestID: "req-inflight"})
	require.NoError(t, err)

	// Resume re-checks approval validity, snapshot hash, expiry (§5.3) and
	// continues from the first non-terminal object: index 5.
	require.NoError(t, l.Resume(ctx, batch.BatchID))
	item, err := l.ClaimNext(ctx, batch.BatchID, "req-resume", "trace")
	require.NoError(t, err)
	require.NotNil(t, item)
	require.Equal(t, 5, item.ItemIndex)
}

// --- Scenario 7: failure thresholds --------------------------------------------

func TestScenario7ConsecutiveFailureThresholdPauses(t *testing.T) {
	policy := func() Policy {
		p := DefaultPolicy()
		p.ConsecutiveFailuresPause = 3
		return p
	}()
	l := NewLedgerWithPolicy(newTestDB(t), policy)
	ctx := context.Background()
	batch := freezeAndStart(t, l, 10)
	inv := newFakeInvoker()
	// succeeded, failed, blocked, failed → the third consecutive
	// failure-class terminal pauses the batch (§4.3: numerator failed+blocked).
	inv.outcomes[1] = Outcome{State: ItemFailed, ErrorCode: "game_final_failure"}
	inv.outcomes[2] = Outcome{State: ItemBlocked, ErrorCode: "eligibility_changed"}
	inv.outcomes[3] = Outcome{State: ItemFailed, ErrorCode: "game_final_failure"}
	runAll(t, l, batch.BatchID, inv)

	stored, err := l.LoadBatch(ctx, batch.BatchID)
	require.NoError(t, err)
	require.Equal(t, string(BatchPaused), stored.State)
	require.Equal(t, "consecutive_failure_threshold", stored.PauseReason)
	// Succeeded objects are not rolled back (scenario 7).
	require.Equal(t, ItemSucceeded, itemState(t, l, batch.BatchID, 0))
	// Blocked objects keep their state and are exportable (§4.3 row 2).
	require.Equal(t, ItemBlocked, itemState(t, l, batch.BatchID, 2))
}

func TestScenario7TotalFailureRateThresholdPauses(t *testing.T) {
	policy := func() Policy {
		p := DefaultPolicy()
		p.ConsecutiveFailuresPause = 100
		p.TotalFailureRatePause = 0.5
		p.RateMinDenominator = 4
		return p
	}()
	l := NewLedgerWithPolicy(newTestDB(t), policy)
	ctx := context.Background()
	batch := freezeAndStart(t, l, 10)
	inv := newFakeInvoker()
	// 2 failed / 4 evaluated = 50% ≥ 20%... at the test policy 50%.
	inv.outcomes[0] = Outcome{State: ItemFailed, ErrorCode: "game_final_failure"}
	inv.outcomes[2] = Outcome{State: ItemFailed, ErrorCode: "game_final_failure"}
	runAll(t, l, batch.BatchID, inv)

	stored, err := l.LoadBatch(ctx, batch.BatchID)
	require.NoError(t, err)
	require.Equal(t, string(BatchPaused), stored.State)
	require.Equal(t, "total_failure_rate_threshold", stored.PauseReason)
}

// --- Scenario 8: units and multipliers -----------------------------------------

func TestScenario8ResolvedAmountsAreFrozenAndHashBound(t *testing.T) {
	// Review §3: multipliers resolve BEFORE freeze — the snapshot stores
	// resolved amounts (a ×3 package of 1000 freezes as 3000 + provenance);
	// the executor never multiplies at dispatch time.
	l := NewLedger(newTestDB(t))
	ctx := context.Background()
	in := freezeInput(3)
	in.SelectionSnapshot = `{"source":"demo","queryTime":"2026-12-05","multiplier":{"value":3,"appliedAt":"freeze"}}`
	for i := range in.Objects {
		in.Objects[i].ParametersSnapshot = amountParams(3000, "CNY")
		in.Objects[i].DedupKey = fmt.Sprintf("acc-%d|amount=3000", i)
	}
	batch, err := l.Freeze(ctx, in)
	require.NoError(t, err)
	items, err := l.LoadItems(ctx, batch.BatchID)
	require.NoError(t, err)
	for _, item := range items {
		var params struct {
			AmountMinor string `json:"amountMinor"`
			Currency    string `json:"currency"`
		}
		require.NoError(t, json.Unmarshal([]byte(item.ParametersSnapshot), &params))
		require.Equal(t, "3000", params.AmountMinor, "resolved amount frozen")
		require.Equal(t, "CNY", params.Currency, "single-currency batch")
	}

	// Reconciliation total equals the sum of the resolved amounts.
	require.NoError(t, l.Approve(ctx, batch.BatchID, "appr-002", "approver-a"))
	require.NoError(t, l.Start(ctx, batch.BatchID))
	runAll(t, l, batch.BatchID, newFakeInvoker())
	_, err = l.Settle(ctx, batch.BatchID)
	require.NoError(t, err)
	rec, err := l.FinalReconcile(ctx, batch.BatchID)
	require.NoError(t, err)
	require.Equal(t, 3, rec.Succeeded)
	settled, err := l.LoadItems(ctx, batch.BatchID)
	require.NoError(t, err)
	sum := 0
	for _, item := range settled {
		require.Equal(t, ItemSucceeded, ItemState(item.State))
		var params struct {
			AmountMinor string `json:"amountMinor"`
			Currency    string `json:"currency"`
		}
		require.NoError(t, json.Unmarshal([]byte(item.ParametersSnapshot), &params))
		require.Equal(t, "CNY", params.Currency, "single-currency batch")
		amount, err := strconv.Atoi(params.AmountMinor)
		require.NoError(t, err)
		sum += amount
	}
	require.Equal(t, 9000, sum, "total equals the sum of resolved amounts")

	// A multiplier change after freeze is a parameter change: the params
	// fingerprint is part of the snapshot hash, so any post-freeze change
	// blocks execution and requires re-approval (review §3 → §2.2 rule).
	tampered := NewLedgerWithPolicy(l.db, l.policy)
	require.NoError(t, tampered.db.Model(&BatchItemRow{}).
		Where("batch_id = ? AND item_index = ?", batch.BatchID, 0).
		Update("parameters_snapshot", amountParams(9000, "CNY")).Error)
	changed, err := tampered.SnapshotHashOf(ctx, batch.BatchID)
	require.NoError(t, err)
	require.NotEqual(t, batch.SnapshotHash, changed)
}

// --- Misc mechanism guarantees --------------------------------------------------

func TestResumeRejectsExpiredBatch(t *testing.T) {
	l := NewLedger(newTestDB(t))
	ctx := context.Background()
	in := freezeInput(1)
	in.ValidUntil = time.Now().Add(-time.Minute)
	batch, err := l.Freeze(ctx, in)
	require.NoError(t, err)
	require.NoError(t, l.Approve(ctx, batch.BatchID, "appr-001", "approver-a"))
	require.NoError(t, l.Start(ctx, batch.BatchID))
	_, err = l.ClaimNext(ctx, batch.BatchID, "req", "trace")
	require.ErrorIs(t, err, ErrBatchExpired)
	stored, err := l.LoadBatch(ctx, batch.BatchID)
	require.NoError(t, err)
	require.Equal(t, string(BatchExpired), stored.State)
	// Remaining objects keep their states (§5.3).
	require.Equal(t, ItemPending, itemState(t, l, batch.BatchID, 0))
}

func TestRetryRequeuesOnlyRetryableFailures(t *testing.T) {
	l := NewLedger(newTestDB(t))
	ctx := context.Background()
	batch := freezeAndStart(t, l, 4)
	inv := newFakeInvoker()
	inv.outcomes[0] = Outcome{State: ItemRetryableFailed, ErrorCode: "rate_limited"}
	inv.outcomes[1] = Outcome{State: ItemFailed, ErrorCode: "game_final_failure"}
	// The unknown comes last: everything before it settled, then §4.3 row 5
	// stops new dispatch for query-first convergence.
	inv.outcomes[3] = Outcome{State: ItemUnknown, ErrorCode: "response_lost"}
	runAll(t, l, batch.BatchID, inv)

	// Retry re-arms ONLY the retryable failure — terminal objects are never
	// replayed (§5.2 rule 1) and unknown is never auto-retried (§5.2 rule 3).
	requeued, err := l.RetryNonTerminal(ctx, batch.BatchID)
	require.NoError(t, err)
	require.Equal(t, 1, requeued)
	require.Equal(t, ItemReady, itemState(t, l, batch.BatchID, 0))
	require.Equal(t, ItemFailed, itemState(t, l, batch.BatchID, 1))
	require.Equal(t, ItemSucceeded, itemState(t, l, batch.BatchID, 2))
	require.Equal(t, ItemUnknown, itemState(t, l, batch.BatchID, 3))
}

func TestApproveRequiresApprovalRef(t *testing.T) {
	l := NewLedger(newTestDB(t))
	batch, err := l.Freeze(context.Background(), freezeInput(1))
	require.NoError(t, err)
	require.ErrorIs(t, l.Approve(context.Background(), batch.BatchID, " ", "approver-a"), ErrApprovalRequired)
	_, err = l.ClaimNext(context.Background(), batch.BatchID, "req", "trace")
	require.Error(t, err, "claim before approval must fail")
}
