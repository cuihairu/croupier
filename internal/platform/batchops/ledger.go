package batchops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/platform/gameops"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Errors returned by the ledger. Code strings are stable machine identifiers.
var (
	// ErrFilterOnlyForbidden: a freeze must carry the concrete object list —
	// saving only filter conditions is forbidden (§2.2 binding ruling).
	ErrFilterOnlyForbidden = errors.New("filter_only_forbidden")
	// ErrObjectCapExceeded: the object list exceeds the policy cap; larger
	// lists decompose into multiple independently approved batches (review
	// D1 draft).
	ErrObjectCapExceeded = errors.New("object_cap_exceeded")
	// ErrDuplicateConflict: two selections share a dedup key but differ in
	// parameters — merging is only allowed with identical parameters (§2.3
	// rule 2).
	ErrDuplicateConflict = errors.New("duplicate_object_conflict")
	// ErrInvalidFreezeInput: structural validation failed.
	ErrInvalidFreezeInput = errors.New("invalid_freeze_input")
	// ErrBatchNotFound.
	ErrBatchNotFound = errors.New("batch_not_found")
	// ErrBatchState: the transition is invalid for the batch's current state.
	ErrBatchState = errors.New("invalid_batch_state")
	// ErrItemState: the transition is invalid for the item's current state.
	ErrItemState = errors.New("invalid_item_state")
	// ErrBatchPaused: dispatch refused because the batch is paused (pause
	// stops new dispatch only — dispatched requests still converge, §5.3).
	ErrBatchPaused = errors.New("batch_paused")
	// ErrBatchExpired: the batch's validity has ended; remaining objects
	// keep their states (§5.3).
	ErrBatchExpired = errors.New("batch_expired")
	// ErrSnapshotChanged: the frozen object list no longer matches the
	// approved snapshot hash — changes require a new batch + re-approval
	// (§2.2 scenario 2).
	ErrSnapshotChanged = errors.New("snapshot_changed")
	// ErrApprovalRequired: dispatch/resume without an approval reference.
	ErrApprovalRequired = errors.New("approval_required")
	// ErrSchedulingIncomplete: settle refused while objects are still
	// undispatched or in flight — scheduling has not ended (§5.1).
	ErrSchedulingIncomplete = errors.New("scheduling_incomplete")
)

// ObjectInput is one frozen object at freeze time (§2.2): stable identity +
// display info in TargetSnapshot, game-side target version, resolved
// execution parameters, and the §2.3 dedup key (canonicalized business
// target + parameters).
type ObjectInput struct {
	TargetSnapshot     string
	TargetVersion      string
	ParametersSnapshot string
	DedupKey           string
}

// FreezeInput is the batch definition frozen before approval submission
// (§3 freeze phase). Amounts inside ParametersSnapshot must already be
// resolved (integer minor units / decimal strings + currency — review §3);
// multipliers never survive freeze as multipliers.
type FreezeInput struct {
	GameID              string
	Env                 string
	Actor               string
	Approver            string
	BusinessDomain      string
	OperationType       string
	FunctionID          string
	ContractFingerprint string
	SelectionSnapshot   string
	BudgetSnapshot      string
	ApprovalRef         string
	// ValidUntil is the dry-run/snapshot validity expiry (review D3 draft:
	// 24h, config-gated). An expired batch dispatches nothing further.
	ValidUntil time.Time
	Objects    []ObjectInput
}

// Ledger is the batch object ledger over a SQL store. It owns freeze,
// per-object credentials, dispatch bookkeeping, thresholds, pause/resume/
// retry rules, and reconciliation. It never dispatches by itself — the
// Invoker seam (post-approval wiring) does.
type Ledger struct {
	db     *gorm.DB
	policy Policy
}

// NewLedger builds a ledger with the default draft policy.
func NewLedger(db *gorm.DB) *Ledger {
	return &Ledger{db: db, policy: DefaultPolicy()}
}

// NewLedgerWithPolicy builds a ledger with an explicit policy (the approved
// half decides the shipped numbers and their config surface).
func NewLedgerWithPolicy(db *gorm.DB, policy Policy) *Ledger {
	return &Ledger{db: db, policy: policy}
}

// hashItem is one canonical hash preimage element: the frozen identity of an
// object — ordinal, dedup key, parameter fingerprint, target version, and the
// per-object operationId. Display and timestamps are excluded (identity, not
// rendering).
type hashItem struct {
	ItemIndex         int    `json:"itemIndex"`
	DedupKey          string `json:"dedupKey"`
	ParamsFingerprint string `json:"paramsFingerprint"`
	TargetVersion     string `json:"targetVersion,omitempty"`
	OperationID       string `json:"operationId"`
}

// Freeze freezes the object list into the ledger and generates the
// per-object credentials. Rules:
//
//   - Objects must be non-empty: saving only filter conditions is forbidden
//     (§2.2 binding ruling — ErrFilterOnlyForbidden).
//   - The list must fit the policy cap (ErrObjectCapExceeded).
//   - Duplicate dedup keys merge only with identical parameters
//     (Occurrences records the merge, §2.3 rule 2); otherwise
//     ErrDuplicateConflict.
//   - Every item receives a real gameops operationId
//     `<gameId>:<env>:<domain>:<uuidv7>` — the credential the game's durable
//     store deduplicates on (§6.1).
//   - The snapshot hash binds the frozen list; any later drift surfaces
//     through SnapshotHashOf/Resume as ErrSnapshotChanged.
func (l *Ledger) Freeze(ctx context.Context, in FreezeInput) (*BatchOperationRow, error) {
	if strings.TrimSpace(in.GameID) == "" || strings.TrimSpace(in.Env) == "" {
		return nil, fmt.Errorf("%w: gameId and env are required", ErrInvalidFreezeInput)
	}
	if strings.TrimSpace(in.FunctionID) == "" {
		return nil, fmt.Errorf("%w: functionId is required", ErrInvalidFreezeInput)
	}
	if strings.TrimSpace(in.BusinessDomain) == "" {
		return nil, fmt.Errorf("%w: businessDomain is required", ErrInvalidFreezeInput)
	}
	if len(in.Objects) == 0 {
		// A condition-only "batch" (re-resolve at run time) is exactly what
		// §2.2 forbids: the freeze point must be the explicit object list.
		return nil, ErrFilterOnlyForbidden
	}
	if len(in.Objects) > l.policy.MaxObjects {
		return nil, fmt.Errorf("%w: %d objects > cap %d; decompose into multiple approved batches",
			ErrObjectCapExceeded, len(in.Objects), l.policy.MaxObjects)
	}

	now := time.Now()
	batch := &BatchOperationRow{
		BatchID:             newBatchID(),
		GameID:              in.GameID,
		Env:                 in.Env,
		Actor:               in.Actor,
		Approver:            in.Approver,
		BusinessDomain:      in.BusinessDomain,
		OperationType:       in.OperationType,
		FunctionID:          in.FunctionID,
		ContractFingerprint: in.ContractFingerprint,
		SelectionSnapshot:   in.SelectionSnapshot,
		BudgetSnapshot:      in.BudgetSnapshot,
		ApprovalRef:         in.ApprovalRef,
		State:               string(BatchDraft),
		CreatedAt:           now,
		FrozenAt:            now,
		ExpiresAt:           in.ValidUntil,
	}

	type draftItem struct {
		row  BatchItemRow
		hash hashItem
	}
	merged := make([]draftItem, 0, len(in.Objects))
	byDedup := make(map[string]int, len(in.Objects))
	for _, obj := range in.Objects {
		if strings.TrimSpace(obj.DedupKey) == "" {
			return nil, fmt.Errorf("%w: object dedupKey is required (§2.3: the key is the canonicalized business target + parameters)",
				ErrInvalidFreezeInput)
		}
		fingerprint := gameops.FingerprintParams(in.FunctionID, json.RawMessage(obj.ParametersSnapshot))
		if idx, seen := byDedup[obj.DedupKey]; seen {
			// Merge only with identical parameters; record the occurrence.
			if merged[idx].row.ParamsFingerprint != fingerprint || merged[idx].row.ParametersSnapshot != obj.ParametersSnapshot {
				return nil, fmt.Errorf("%w: dedup key %q appears with different parameters", ErrDuplicateConflict, obj.DedupKey)
			}
			merged[idx].row.Occurrences++
			continue
		}
		operationID, err := gameops.GenerateOperationID(in.GameID, in.Env, in.BusinessDomain)
		if err != nil {
			return nil, fmt.Errorf("generate per-object operationId: %w", err)
		}
		byDedup[obj.DedupKey] = len(merged)
		merged = append(merged, draftItem{
			row: BatchItemRow{
				BatchID:            batch.BatchID,
				OperationID:        operationID,
				TargetSnapshot:     obj.TargetSnapshot,
				TargetVersion:      obj.TargetVersion,
				ParametersSnapshot: obj.ParametersSnapshot,
				ParamsFingerprint:  fingerprint,
				DedupKey:           obj.DedupKey,
				Occurrences:        1,
				State:              string(ItemPending),
			},
			hash: hashItem{
				DedupKey:          obj.DedupKey,
				ParamsFingerprint: fingerprint,
				TargetVersion:     obj.TargetVersion,
				OperationID:       operationID,
			},
		})
	}
	// Assign stable ordinals first — the snapshot hash preimages include the
	// item index, so hashing must happen after numbering.
	rows := make([]BatchItemRow, 0, len(merged))
	hashes := make([]hashItem, 0, len(merged))
	for i := range merged {
		merged[i].row.ItemIndex = i
		merged[i].hash.ItemIndex = i
		rows = append(rows, merged[i].row)
		hashes = append(hashes, merged[i].hash)
	}
	batch.TotalItems = len(rows)

	hash, err := snapshotHashOf(batch.BatchID, hashes)
	if err != nil {
		return nil, err
	}
	batch.SnapshotHash = hash

	err = l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(batch).Error; err != nil {
			return err
		}
		for _, row := range rows {
			if err := appendEvent(tx, batch.BatchID, row.ItemIndex, "", string(ItemPending), "frozen", now, "", "", "", ""); err != nil {
				return err
			}
		}
		if len(rows) > 0 {
			return tx.Create(&rows).Error
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return batch, nil
}

// Approve records the approval-chain reference and moves draft → approved.
// The approval chain itself (SQLStore CAS workflow) stays the unchanged
// existing consumer; the ledger records the link (§2.1 approvalRef).
func (l *Ledger) Approve(ctx context.Context, batchID, approvalRef, approver string) error {
	if strings.TrimSpace(approvalRef) == "" {
		return ErrApprovalRequired
	}
	return l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		batch, err := batchForUpdate(tx, batchID)
		if err != nil {
			return err
		}
		if batch.State != string(BatchDraft) {
			return fmt.Errorf("%w: batch is %s, want draft", ErrBatchState, batch.State)
		}
		batch.ApprovalRef = approvalRef
		if strings.TrimSpace(approver) != "" {
			batch.Approver = approver
		}
		batch.State = string(BatchApproved)
		return tx.Save(batch).Error
	})
}

// Start moves approved → running.
func (l *Ledger) Start(ctx context.Context, batchID string) error {
	return l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		batch, err := batchForUpdate(tx, batchID)
		if err != nil {
			return err
		}
		if batch.State != string(BatchApproved) {
			return fmt.Errorf("%w: batch is %s, want approved", ErrBatchState, batch.State)
		}
		batch.State = string(BatchRunning)
		return tx.Save(batch).Error
	})
}

// ClaimNext atomically claims the first dispatchable object
// (pending/ready, lowest item index — §4.2 "continues from the first
// non-terminal object, completed items are never replayed from the start")
// and marks it dispatching. Returns (nil, nil) when nothing is dispatchable.
//
// Refusals: batch paused (ErrBatchPaused — pause stops new dispatch only),
// batch expired (ErrBatchExpired — remaining objects keep their states),
// approval reference missing (ErrApprovalRequired).
func (l *Ledger) ClaimNext(ctx context.Context, batchID, requestID, traceID string) (*BatchItemRow, error) {
	var claimed *BatchItemRow
	// The expiry transition must COMMIT (batch → expired, remaining objects
	// keep their states, §5.3) even though ClaimNext reports ErrBatchExpired
	// — returning the error from inside the transaction would roll the state
	// transition back.
	expired := false
	err := l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		batch, err := batchForUpdate(tx, batchID)
		if err != nil {
			return err
		}
		switch {
		case batch.State == string(BatchPaused):
			return fmt.Errorf("%w: %s", ErrBatchPaused, batch.PauseReason)
		case batch.State != string(BatchRunning):
			return fmt.Errorf("%w: batch is %s, want running", ErrBatchState, batch.State)
		}
		if !batch.ExpiresAt.IsZero() && time.Now().After(batch.ExpiresAt) {
			batch.State = string(BatchExpired)
			if err := tx.Save(batch).Error; err != nil {
				return err
			}
			if err := appendEvent(tx, batchID, -1, string(BatchRunning), string(BatchExpired), "validity_expired", time.Now(), requestID, traceID, "", ""); err != nil {
				return err
			}
			expired = true
			return nil
		}
		if strings.TrimSpace(batch.ApprovalRef) == "" {
			return ErrApprovalRequired
		}

		var item BatchItemRow
		err = tx.Where("batch_id = ? AND state IN ?", batchID,
			[]ItemState{ItemPending, ItemReady}).Order("item_index ASC").First(&item).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			claimed = nil
			return nil
		}
		if err != nil {
			return err
		}

		from := string(item.State)
		now := time.Now()
		item.State = string(ItemDispatching)
		item.Attempts++
		item.LastAttemptAt = now
		if err := tx.Save(&item).Error; err != nil {
			return err
		}
		if err := appendEvent(tx, batchID, item.ItemIndex, from, string(ItemDispatching), "claimed", now, requestID, traceID, "", ""); err != nil {
			return err
		}
		claimed = &item
		return nil
	})
	if err != nil {
		return nil, err
	}
	if expired {
		return nil, ErrBatchExpired
	}
	return claimed, nil
}

// RecordResult settles a claimed item to its outcome state, updates the §5.1
// outcome counters, and applies the §4.3 threshold table: unknown outcomes,
// budget guardrails, and immediate-pause error classes pause dispatch at
// once; the consecutive and total-failure-rate thresholds pause at their
// limits. Pausing stops new dispatch only — already dispatched requests
// still converge under the state machine (§5.3).
func (l *Ledger) RecordResult(ctx context.Context, batchID string, itemIndex int, outcome Outcome) (*BatchOperationRow, error) {
	var batch *BatchOperationRow
	err := l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		b, err := batchForUpdate(tx, batchID)
		if err != nil {
			return err
		}
		var item BatchItemRow
		if err := tx.Where("batch_id = ? AND item_index = ?", batchID, itemIndex).First(&item).Error; err != nil {
			return err
		}
		from := string(item.State)
		if ItemState(from) != ItemDispatching && ItemState(from) != ItemRunning {
			return fmt.Errorf("%w: item %d is %s, want dispatching/running", ErrItemState, itemIndex, from)
		}
		if !validSettlement(outcome.State) {
			return fmt.Errorf("%w: %s is not a settlement state", ErrItemState, outcome.State)
		}

		now := time.Now()
		item.State = string(outcome.State)
		item.GameReceipt = outcome.GameReceipt
		item.ResultFingerprint = outcome.ResultFingerprint
		item.ErrorCode = outcome.ErrorCode
		item.FailureReason = outcome.FailureReason
		item.QueryHint = outcome.QueryHint
		if err := tx.Save(&item).Error; err != nil {
			return err
		}
		if err := appendEvent(tx, batchID, itemIndex, from, string(outcome.State), "result", now, outcome.RequestID, outcome.TraceID, outcome.ErrorCode, outcome.ResponseDigest); err != nil {
			return err
		}

		switch outcome.State {
		case ItemSucceeded:
			b.SucceededCount++
			b.ConsecutiveFailures = 0
		case ItemFailed:
			b.FailedCount++
			b.ConsecutiveFailures++
		case ItemBlocked:
			b.BlockedCount++
			b.ConsecutiveFailures++
		case ItemUnknown:
			b.UnknownCount++
		case ItemCanceled:
			b.CanceledCount++
		}

		if reason, pause := thresholdDecision(l.policy, b, outcome); pause {
			b.State = string(BatchPaused)
			b.PauseReason = reason
			if err := appendEvent(tx, batchID, -1, string(BatchRunning), string(BatchPaused), reason, now, outcome.RequestID, outcome.TraceID, outcome.ErrorCode, outcome.ResponseDigest); err != nil {
				return err
			}
		}
		if err := tx.Save(b).Error; err != nil {
			return err
		}
		batch = b
		return nil
	})
	if err != nil {
		return nil, err
	}
	return batch, nil
}

// thresholdDecision applies the §4.3 table to the fresh counters and the
// current outcome. Order matters: the immediate classes (unknown, budget,
// error-class conflict) win over the counting thresholds.
func thresholdDecision(p Policy, b *BatchOperationRow, outcome Outcome) (string, bool) {
	switch {
	case outcome.State == ItemUnknown:
		// §4.3 row 5: stop new dispatch; converge by query first.
		return "unknown_outcome_converge_first", true
	case outcome.BudgetExceeded:
		// §4.3 row 6 / §4.1: pause immediately and alert.
		return "budget_guardrail_exceeded", true
	case p.immediatePause(outcome.ErrorCode):
		// §4.3 row 1: parameter/permission/contract conflict.
		return "error_class_" + outcome.ErrorCode, true
	}
	if p.ConsecutiveFailuresPause > 0 && b.ConsecutiveFailures >= p.ConsecutiveFailuresPause {
		return "consecutive_failure_threshold", true
	}
	denominator := b.SucceededCount + b.FailedCount + b.BlockedCount
	if p.TotalFailureRatePause > 0 && p.RateMinDenominator > 0 && denominator >= p.RateMinDenominator {
		numerator := b.FailedCount + b.BlockedCount
		if float64(numerator)/float64(denominator) >= p.TotalFailureRatePause {
			return "total_failure_rate_threshold", true
		}
	}
	return "", false
}

// Pause stops new dispatch without interrupting dispatched requests (§5.3).
func (l *Ledger) Pause(ctx context.Context, batchID, reason string) error {
	return l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		batch, err := batchForUpdate(tx, batchID)
		if err != nil {
			return err
		}
		if batch.State != string(BatchRunning) {
			return fmt.Errorf("%w: batch is %s, want running", ErrBatchState, batch.State)
		}
		batch.State = string(BatchPaused)
		batch.PauseReason = reason
		if err := appendEvent(tx, batchID, -1, string(BatchRunning), string(BatchPaused), reason, time.Now(), "", "", "", ""); err != nil {
			return err
		}
		return tx.Save(batch).Error
	})
}

// Resume continues a paused batch after re-checking, in order: the frozen
// list still matches the approved snapshot hash (list/parameter changes
// require a new batch + re-approval, §5.3), the approval reference is
// present, and the batch has not expired. On expiry the batch moves to
// expired; remaining objects keep their states with a hint toward a new
// approval.
func (l *Ledger) Resume(ctx context.Context, batchID string) error {
	return l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		batch, err := batchForUpdate(tx, batchID)
		if err != nil {
			return err
		}
		if batch.State != string(BatchPaused) {
			return fmt.Errorf("%w: batch is %s, want paused", ErrBatchState, batch.State)
		}
		current, err := computeSnapshotHash(tx, batchID)
		if err != nil {
			return err
		}
		if current != batch.SnapshotHash {
			// Scenario 2: any post-approval list/parameter change blocks
			// execution; the batch stays paused for human handling.
			return ErrSnapshotChanged
		}
		if strings.TrimSpace(batch.ApprovalRef) == "" {
			return ErrApprovalRequired
		}
		if !batch.ExpiresAt.IsZero() && time.Now().After(batch.ExpiresAt) {
			batch.State = string(BatchExpired)
			return tx.Save(batch).Error
		}
		batch.State = string(BatchRunning)
		batch.PauseReason = ""
		if err := appendEvent(tx, batchID, -1, string(BatchPaused), string(BatchRunning), "resumed", time.Now(), "", "", "", ""); err != nil {
			return err
		}
		return tx.Save(batch).Error
	})
}

// RetryNonTerminal re-arms the batch's retryable_failed objects → ready with
// the SAME operationId (§2.1: neither batchId nor operationId changes across
// retries). succeeded/failed/blocked/skipped/canceled are never replayed
// (§5.2 rule 1); unknown objects are NOT auto-retried — they converge by
// query first (§5.2 rule 3). Returns the number of re-armed objects.
func (l *Ledger) RetryNonTerminal(ctx context.Context, batchID string) (int, error) {
	var requeued int64
	err := l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&BatchItemRow{}).
			Where("batch_id = ? AND state = ?", batchID, ItemRetryableFailed).
			Update("state", string(ItemReady))
		if res.Error != nil {
			return res.Error
		}
		requeued = res.RowsAffected
		return nil
	})
	if err != nil {
		return 0, err
	}
	return int(requeued), nil
}

// ConvergeUnknown settles a non-terminal object (dispatching/running/unknown)
// from a query result under the SAME operationId — never a re-execution
// (§5.2 rule 3, §6.1). An outcome of unknown leaves the object unknown:
// unknown is never re-judged as failed when the query window closes (§6.5).
func (l *Ledger) ConvergeUnknown(ctx context.Context, batchID string, itemIndex int, outcome Outcome) (*BatchItemRow, error) {
	var settled *BatchItemRow
	err := l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		batch, err := batchForUpdate(tx, batchID)
		if err != nil {
			return err
		}
		var item BatchItemRow
		if err := tx.Where("batch_id = ? AND item_index = ?", batchID, itemIndex).First(&item).Error; err != nil {
			return err
		}
		from := string(item.State)
		if !ItemState(from).ConvergesByQuery() {
			return fmt.Errorf("%w: item %d is %s, not query-convergent", ErrItemState, itemIndex, from)
		}

		now := time.Now()
		if outcome.State == ItemUnknown {
			// Keep unknown, refresh the query hint (§6.5).
			item.QueryHint = outcome.QueryHint
			if err := tx.Save(&item).Error; err != nil {
				return err
			}
			if err := appendEvent(tx, batchID, itemIndex, from, string(ItemUnknown), "query_still_unknown", now, outcome.RequestID, outcome.TraceID, outcome.ErrorCode, outcome.ResponseDigest); err != nil {
				return err
			}
			settled = &item
			return nil
		}
		if !validSettlement(outcome.State) || outcome.State == ItemUnknown {
			return fmt.Errorf("%w: %s is not a query settlement", ErrItemState, outcome.State)
		}

		item.State = string(outcome.State)
		item.GameReceipt = outcome.GameReceipt
		item.ResultFingerprint = outcome.ResultFingerprint
		item.ErrorCode = outcome.ErrorCode
		item.FailureReason = outcome.FailureReason
		if err := tx.Save(&item).Error; err != nil {
			return err
		}
		if err := appendEvent(tx, batchID, itemIndex, from, string(outcome.State), "query_converged", now, outcome.RequestID, outcome.TraceID, outcome.ErrorCode, outcome.ResponseDigest); err != nil {
			return err
		}

		// Unknown settles to a definite outcome: adjust counters. A batch
		// paused for unknown-convergence resumes dispatching only through an
		// explicit Resume (the pause reason stays until then).
		switch outcome.State {
		case ItemSucceeded:
			batch.UnknownCount--
			batch.SucceededCount++
		case ItemFailed:
			batch.UnknownCount--
			batch.FailedCount++
			batch.ConsecutiveFailures++
		case ItemBlocked:
			batch.UnknownCount--
			batch.BlockedCount++
			batch.ConsecutiveFailures++
		default:
			return fmt.Errorf("%w: convergence to %s is not a terminal settlement", ErrItemState, outcome.State)
		}
		if err := tx.Save(batch).Error; err != nil {
			return err
		}
		settled = &item
		return nil
	})
	if err != nil {
		return nil, err
	}
	return settled, nil
}

// Reconciliation is the §6.3 final report: counts are kept separately —
// platform dispatches, game successes, explicit failures, unknowns — and
// never folded into one number.
type Reconciliation struct {
	BatchID    string
	BatchState BatchState
	TotalItems int
	Succeeded  int
	Failed     int
	Unknown    int
	Blocked    int
	Canceled   int
	Skipped    int
	// Undispatched counts objects never claimed (pending/ready).
	Undispatched int
	// InFlight counts objects claimed but not settled
	// (dispatching/running/cancel states).
	InFlight int
}

// FinalReconcile builds the §6.3 report. Read-only; unknown objects stay
// unknown (§6.5) and are exported / cloned into compensation drafts by the
// approved half (review D5).
func (l *Ledger) FinalReconcile(ctx context.Context, batchID string) (*Reconciliation, error) {
	var batch BatchOperationRow
	if err := l.db.WithContext(ctx).Where("batch_id = ?", batchID).First(&batch).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrBatchNotFound
		}
		return nil, err
	}
	var items []BatchItemRow
	if err := l.db.WithContext(ctx).Where("batch_id = ?", batchID).Order("item_index ASC").Find(&items).Error; err != nil {
		return nil, err
	}
	return reconcile(batchID, BatchState(batch.State), items), nil
}

// Settle moves a finished batch to completed / partially_completed (§5.1:
// terminal means platform scheduling ended — not that every object
// succeeded). Refuses while objects remain undispatched or in flight.
// Unknown objects do NOT block settling: unknown stays unknown (§6.5 — never
// re-judged as failed) and the batch settles to partially_completed; the
// extended query / manual flow continues outside scheduling (§6.5, review
// D5's compensation drafts are cloned from exactly those objects).
func (l *Ledger) Settle(ctx context.Context, batchID string) (BatchState, error) {
	var settled BatchState
	err := l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		batch, err := batchForUpdate(tx, batchID)
		if err != nil {
			return err
		}
		if BatchState(batch.State).Terminal() {
			settled = BatchState(batch.State)
			return nil
		}
		var items []BatchItemRow
		if err := tx.Where("batch_id = ?", batchID).Order("item_index ASC").Find(&items).Error; err != nil {
			return err
		}
		rec := reconcile(batchID, BatchState(batch.State), items)
		if rec.Undispatched > 0 || rec.InFlight > 0 {
			return fmt.Errorf("%w: %d undispatched, %d in flight", ErrSchedulingIncomplete, rec.Undispatched, rec.InFlight)
		}
		if rec.Succeeded == rec.TotalItems {
			batch.State = string(BatchCompleted)
		} else {
			batch.State = string(BatchPartiallyComplete)
		}
		if err := appendEvent(tx, batchID, -1, string(rec.BatchState), batch.State, "settled", time.Now(), "", "", "", ""); err != nil {
			return err
		}
		if err := tx.Save(batch).Error; err != nil {
			return err
		}
		settled = BatchState(batch.State)
		return nil
	})
	return settled, err
}

// LoadBatch returns the batch row.
func (l *Ledger) LoadBatch(ctx context.Context, batchID string) (*BatchOperationRow, error) {
	var batch BatchOperationRow
	err := l.db.WithContext(ctx).Where("batch_id = ?", batchID).First(&batch).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrBatchNotFound
	}
	if err != nil {
		return nil, err
	}
	return &batch, nil
}

// LoadItems returns the frozen objects in stable ordinal order.
func (l *Ledger) LoadItems(ctx context.Context, batchID string) ([]BatchItemRow, error) {
	var items []BatchItemRow
	err := l.db.WithContext(ctx).Where("batch_id = ?", batchID).Order("item_index ASC").Find(&items).Error
	return items, err
}

// NonTerminalItems returns the objects a recovery pass must resolve before
// dispatching continues: dispatching/running/unknown/cancel states plus
// retryable_failed (§4.2 recovery: read per-object states and game query
// results first, then continue from the first non-terminal object).
func (l *Ledger) NonTerminalItems(ctx context.Context, batchID string) ([]BatchItemRow, error) {
	var items []BatchItemRow
	err := l.db.WithContext(ctx).Where("batch_id = ?", batchID).Order("item_index ASC").Find(&items).Error
	if err != nil {
		return nil, err
	}
	out := make([]BatchItemRow, 0, 1)
	for _, item := range items {
		if ItemState(item.State).ConvergesByQuery() || ItemState(item.State) == ItemRetryableFailed {
			out = append(out, item)
		}
	}
	return out, nil
}

// SnapshotHashOf recomputes the frozen list hash for audit and external
// verification (the same computation Resume re-checks).
func (l *Ledger) SnapshotHashOf(ctx context.Context, batchID string) (string, error) {
	return computeSnapshotHash(l.db.WithContext(ctx), batchID)
}

func computeSnapshotHash(tx *gorm.DB, batchID string) (string, error) {
	var batch BatchOperationRow
	if err := tx.Where("batch_id = ?", batchID).First(&batch).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrBatchNotFound
		}
		return "", err
	}
	var items []BatchItemRow
	if err := tx.Where("batch_id = ?", batchID).Order("item_index ASC").Find(&items).Error; err != nil {
		return "", err
	}
	hashItems := make([]hashItem, 0, len(items))
	for _, item := range items {
		// The parameter fingerprint is re-derived from the FROZEN PARAMETER
		// TEXT, not read back from the stored column: this is what makes the
		// hash detect a post-freeze amount/parameter change (scenario 2 /
		// review §3 — a multiplier change after approval blocks execution).
		fingerprint := gameops.FingerprintParams(batch.FunctionID, json.RawMessage(item.ParametersSnapshot))
		hashItems = append(hashItems, hashItem{
			ItemIndex:         item.ItemIndex,
			DedupKey:          item.DedupKey,
			ParamsFingerprint: fingerprint,
			TargetVersion:     item.TargetVersion,
			OperationID:       item.OperationID,
		})
	}
	return snapshotHashOf(batchID, hashItems)
}

// snapshotHashOf hashes the frozen list: sha256 over the deterministic JSON
// of the canonical hash preimages under the batch id.
func snapshotHashOf(batchID string, items []hashItem) (string, error) {
	payload := struct {
		BatchID string     `json:"batchId"`
		Items   []hashItem `json:"items"`
	}{BatchID: batchID, Items: items}
	b, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("canonical snapshot encoding: %w", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// reconcile computes the §6.3 report from the item list.
func reconcile(batchID string, state BatchState, items []BatchItemRow) *Reconciliation {
	rec := &Reconciliation{BatchID: batchID, BatchState: state, TotalItems: len(items)}
	for _, item := range items {
		switch ItemState(item.State) {
		case ItemSucceeded:
			rec.Succeeded++
		case ItemFailed:
			rec.Failed++
		case ItemUnknown:
			rec.Unknown++
		case ItemBlocked:
			rec.Blocked++
		case ItemCanceled, ItemCancelFailed:
			rec.Canceled++
		case ItemSkipped:
			rec.Skipped++
		case ItemPending, ItemReady:
			rec.Undispatched++
		default:
			rec.InFlight++
		}
	}
	return rec
}

// validSettlement reports whether an outcome may settle a claimed object:
// succeeded, failed (game-explicit final failure), retryable_failed
// (temporary, backs off), blocked (target eligibility change, §4.3 row 2 —
// that object parks, others continue), canceled (human cancel flow), or
// unknown (sent-but-lost; §4.3 row 5).
func validSettlement(state ItemState) bool {
	switch state {
	case ItemSucceeded, ItemFailed, ItemRetryableFailed, ItemBlocked, ItemCanceled, ItemUnknown:
		return true
	}
	return false
}

func batchForUpdate(tx *gorm.DB, batchID string) (*BatchOperationRow, error) {
	var batch BatchOperationRow
	err := tx.Where("batch_id = ?", batchID).First(&batch).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrBatchNotFound
	}
	if err != nil {
		return nil, err
	}
	return &batch, nil
}

// appendEvent writes the next per-object event (seq is per
// (batchId, itemIndex); batch-level events use itemIndex -1).
func appendEvent(tx *gorm.DB, batchID string, itemIndex int, from, to, reason string, at time.Time, requestID, traceID, errorCode, responseDigest string) error {
	var last BatchEventRow
	err := tx.Where("batch_id = ? AND item_index = ?", batchID, itemIndex).
		Order("seq DESC").First(&last).Error
	seq := 0
	if err == nil {
		seq = last.Seq + 1
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return tx.Create(&BatchEventRow{
		BatchID:        batchID,
		ItemIndex:      itemIndex,
		Seq:            seq,
		FromState:      from,
		ToState:        to,
		Reason:         reason,
		RequestID:      requestID,
		TraceID:        traceID,
		ErrorCode:      errorCode,
		ResponseDigest: responseDigest,
		OccurredAt:     at,
	}).Error
}

// newBatchID generates the immutable platform batch identifier. Batch
// identity is distinct from per-object operation identity (review D2): the
// "batch-" prefix keeps the two visually apart in logs and audit.
func newBatchID() string {
	return "batch-" + uuid.NewString()
}
