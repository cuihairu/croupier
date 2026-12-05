package batchops

import "time"

// BatchState is the §5.1 batch state machine:
// draft → previewing → pending_approval → approved → queued → running →
// paused | stopping → completed | partially_completed | failed | canceled | expired.
// The mechanism drives the states the ledger itself owns; approval-chain
// states (previewing/pending_approval) and stopping belong to their owning
// surfaces and are defined for completeness only.
type BatchState string

const (
	BatchDraft             BatchState = "draft"
	BatchPreviewing        BatchState = "previewing"
	BatchPendingApproval   BatchState = "pending_approval"
	BatchApproved          BatchState = "approved"
	BatchQueued            BatchState = "queued"
	BatchRunning           BatchState = "running"
	BatchPaused            BatchState = "paused"
	BatchStopping          BatchState = "stopping"
	BatchCompleted         BatchState = "completed"
	BatchPartiallyComplete BatchState = "partially_completed"
	BatchFailed            BatchState = "failed"
	BatchCanceled          BatchState = "canceled"
	BatchExpired           BatchState = "expired"
)

// Terminal reports whether scheduling for the batch has ended. Terminal does
// NOT mean every object succeeded — the reconciliation report carries the
// per-outcome counts (§5.1).
func (s BatchState) Terminal() bool {
	switch s {
	case BatchCompleted, BatchPartiallyComplete, BatchFailed, BatchCanceled, BatchExpired:
		return true
	}
	return false
}

// ItemState is the §5.2 object state machine:
// pending → ready → dispatching → running → succeeded | failed |
// retryable_failed | unknown | blocked | skipped
// \→ cancel_requested → canceled | cancel_failed.
type ItemState string

const (
	ItemPending         ItemState = "pending"
	ItemReady           ItemState = "ready"
	ItemDispatching     ItemState = "dispatching"
	ItemRunning         ItemState = "running"
	ItemSucceeded       ItemState = "succeeded"
	ItemFailed          ItemState = "failed"
	ItemRetryableFailed ItemState = "retryable_failed"
	ItemUnknown         ItemState = "unknown"
	ItemBlocked         ItemState = "blocked"
	ItemSkipped         ItemState = "skipped"
	ItemCancelRequested ItemState = "cancel_requested"
	ItemCanceled        ItemState = "canceled"
	ItemCancelFailed    ItemState = "cancel_failed"
)

// Dispatchable reports whether the item may be dispatched: pending/ready only
// (§5.2 recovery rule 2). Everything else either converges by query
// (dispatching/running/unknown), is terminal (never replayed, rule 1), or is
// parked for human handling (rule 4).
func (s ItemState) Dispatchable() bool {
	return s == ItemPending || s == ItemReady
}

// TerminalObject reports whether the object must never be replayed (§5.2
// recovery rule 1; the design's "conflict" outcome is carried as failed with
// a conflict-class error code).
func (s ItemState) TerminalObject() bool {
	switch s {
	case ItemSucceeded, ItemFailed, ItemBlocked, ItemSkipped, ItemCanceled:
		return true
	}
	return false
}

// ConvergesByQuery reports whether the item's outcome must be resolved by
// querying the game under the same operationId — never assumed unexecuted
// (§5.2 recovery rule 3).
func (s ItemState) ConvergesByQuery() bool {
	switch s {
	case ItemDispatching, ItemRunning, ItemUnknown, ItemCancelRequested, ItemCancelFailed:
		return true
	}
	return false
}

// BatchOperationRow mirrors design §2.1 BatchOperation. Package-local draft
// (see package doc): lifts into internal/model with a numbered migration only
// after the GAME-011 review is approved.
type BatchOperationRow struct {
	ID      uint   `gorm:"column:id;primaryKey;autoIncrement"`
	BatchID string `gorm:"column:batch_id;uniqueIndex;size:64"`
	// ParentOperationID optionally links the upstream incident/cause.
	ParentOperationID string `gorm:"column:parent_operation_id;size:128"`
	GameID            string `gorm:"column:game_id;index:idx_batch_scope;size:64"`
	Env               string `gorm:"column:env;index:idx_batch_scope;size:32"`
	Actor             string `gorm:"column:actor;size:128"`
	Approver          string `gorm:"column:approver;size:128"`
	BusinessDomain    string `gorm:"column:business_domain;size:64"`
	OperationType     string `gorm:"column:operation_type;size:64"`
	// FunctionID + ContractFingerprint form functionRef (functionId + contract
	// version/fingerprint, §2.1).
	FunctionID          string `gorm:"column:function_id;size:128"`
	ContractFingerprint string `gorm:"column:contract_fingerprint;size:64"`
	// SelectionSnapshot is the frozen selection context (source, query time,
	// validity, multiplier provenance) as JSON. Only objects are execution
	// identity; this is audit context.
	SelectionSnapshot string `gorm:"column:selection_snapshot;type:text"`
	// BudgetSnapshot is the §4.1 budget digest as JSON (caps, actuals,
	// currency, counts by type, approval exception IDs).
	BudgetSnapshot string `gorm:"column:budget_snapshot;type:text"`
	// ApprovalRef links the approval-chain record (SQLStore CAS workflow —
	// the unchanged existing consumer).
	ApprovalRef string `gorm:"column:approval_ref;size:128"`
	State       string `gorm:"column:state;size:32;index"`
	TotalItems  int    `gorm:"column:total_items"`
	// Outcome counters (§5.1 terminal summary + §4.3 threshold numerators).
	// Denominator of the total-failure rate is SucceededCount + FailedCount +
	// BlockedCount — unknown outcomes are not failures (they are unresolved)
	// and canceled objects are human actions, so neither hides in nor pads
	// the failure statistics (§4.3: risk is never hidden inside success
	// statistics).
	SucceededCount      int `gorm:"column:succeeded_count"`
	FailedCount         int `gorm:"column:failed_count"`
	BlockedCount        int `gorm:"column:blocked_count"`
	UnknownCount        int `gorm:"column:unknown_count"`
	CanceledCount       int `gorm:"column:canceled_count"`
	ConsecutiveFailures int `gorm:"column:consecutive_failures"`
	// SnapshotHash binds the frozen object list: sha256 over the canonical
	// item list. Resume and pre-dispatch checks recompute and compare;
	// any drift means the list changed after approval → new batch +
	// re-approval (§2.2, §5.3).
	SnapshotHash string `gorm:"column:snapshot_hash;size:64"`
	// PauseReason records why dispatch stopped (threshold class, budget,
	// unknown-outcome convergence, operator action).
	PauseReason string `gorm:"column:pause_reason;size:255"`
	CreatedAt   time.Time
	FrozenAt    time.Time `gorm:"column:frozen_at"`
	ExpiresAt   time.Time `gorm:"column:expires_at"`
}

func (BatchOperationRow) TableName() string { return "batch_operations" }

// BatchItemRow mirrors design §2.1 BatchItem (plus the §2.3 duplicate
// occurrence count). Package-local draft — same boundary as above.
type BatchItemRow struct {
	ID      uint   `gorm:"column:id;primaryKey;autoIncrement"`
	BatchID string `gorm:"column:batch_id;uniqueIndex:idx_batch_item"`
	// ItemIndex is the stable ordinal within the frozen list.
	ItemIndex int `gorm:"column:item_index;uniqueIndex:idx_batch_item"`
	// OperationID is the per-object business operation ID — the GAME-010
	// credential the game's durable store deduplicates on. It never changes
	// across retries, recovery, or task restarts (§2.1).
	OperationID string `gorm:"column:operation_id;uniqueIndex;size:128"`
	// TargetSnapshot is the frozen §2.2 object snapshot as JSON: stable
	// identity, display info (approver recognition only), target versions.
	TargetSnapshot string `gorm:"column:target_snapshot;type:text"`
	TargetVersion  string `gorm:"column:target_version;size:64"`
	// ParametersSnapshot is the frozen per-object execution parameters as
	// JSON — resolved amounts (integer minor units + currency), items,
	// durations, reasons. Multipliers are resolved BEFORE freeze; the
	// executor never multiplies at dispatch time (review §3).
	ParametersSnapshot string `gorm:"column:parameters_snapshot;type:text"`
	ParamsFingerprint  string `gorm:"column:params_fingerprint;size:64"`
	// DedupKey is the canonicalized business target + execution parameters
	// (§2.3 rule 1) — never nickname or row number.
	DedupKey string `gorm:"column:dedup_key;size:255;index:idx_batch_dedup"`
	// Occurrences records how many raw selections merged into this item
	// (§2.3 rule 2; merges keep parameters identical).
	Occurrences       int       `gorm:"column:occurrences"`
	State             string    `gorm:"column:state;size:32;index"`
	Attempts          int       `gorm:"column:attempts"`
	LastAttemptAt     time.Time `gorm:"column:last_attempt_at"`
	GameReceipt       string    `gorm:"column:game_receipt;size:255"`
	ResultFingerprint string    `gorm:"column:result_fingerprint;size:64"`
	ErrorCode         string    `gorm:"column:error_code;size:64"`
	FailureReason     string    `gorm:"column:failure_reason;type:text"`
	// QueryHint carries the query position for unknown convergence (§6).
	QueryHint string `gorm:"column:query_hint;size:255"`
}

func (BatchItemRow) TableName() string { return "batch_items" }

// BatchEventRow is the per-object event stream (review D2: a batch event
// table keyed by (batchId, itemIndex, seq), NOT TaskEvent — different states,
// query shapes, and retention; task pages never read it).
type BatchEventRow struct {
	ID        uint   `gorm:"column:id;primaryKey;autoIncrement"`
	BatchID   string `gorm:"column:batch_id;uniqueIndex:idx_batch_event"`
	ItemIndex int    `gorm:"column:item_index;uniqueIndex:idx_batch_event"`
	Seq       int    `gorm:"column:seq;uniqueIndex:idx_batch_event"`
	// FromState/ToState record the transition; pre-freeze events use
	// itemIndex -1 and empty FromState.
	FromState string `gorm:"column:from_state;size:32"`
	ToState   string `gorm:"column:to_state;size:32"`
	Reason    string `gorm:"column:reason;size:255"`
	// RequestID/TraceID/ErrorCode/ResponseDigest satisfy §5.2: every object
	// state transition persists time, requestId, traceId, error code, and
	// the game response.
	RequestID      string    `gorm:"column:request_id;size:128"`
	TraceID        string    `gorm:"column:trace_id;size:128"`
	ErrorCode      string    `gorm:"column:error_code;size:64"`
	ResponseDigest string    `gorm:"column:response_digest;size:255"`
	OccurredAt     time.Time `gorm:"column:occurred_at"`
}

func (BatchEventRow) TableName() string { return "batch_events" }
