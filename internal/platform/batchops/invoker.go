package batchops

import "context"

// Outcome is one invocation result as the ledger records it. The Invoker —
// not the ledger — decides the state: it is the only party that can tell a
// pre-dispatch failure (the request never reached the game) from a lost
// response (the game may have executed).
type Outcome struct {
	// State is the object state this outcome settles to: succeeded, failed,
	// retryable_failed, unknown, or blocked.
	State ItemState
	// GameReceipt is the game-side receipt / credential reference the durable
	// store returned (§6.1 correlation surface).
	GameReceipt string
	// ResultFingerprint is the business change digest for reconciliation
	// (§6.2/§6.4).
	ResultFingerprint string
	ErrorCode         string
	FailureReason     string
	// QueryHint is the query position recorded for unknown convergence (§6).
	QueryHint string
	// ResponseDigest is the game response summary persisted with the
	// transition event (§5.2).
	ResponseDigest string
	RequestID      string
	TraceID        string
	// BudgetExceeded marks a game response exceeding the approved budget
	// (§4.1): the ledger pauses dispatch immediately and the alert surface
	// includes the offending item and consumed budget (§4.3 row 6).
	BudgetExceeded bool
}

// Invoker is the seam between the ledger and the high-risk execution
// contract. After the GAME-011 review is approved, the wiring half attaches
// functioninvoke + gameops credentials here (one GAME-010 operationId per
// item, durable dedup on the game side). The mechanism face never dispatches
// by itself — tests and the future executor drive it explicitly.
//
// Error contract: a returned error means the invocation never started (local
// failure before send) — the ledger records retryable_failed and keeps the
// same operationId for the next attempt. If the invoker cannot prove the
// request never reached the game, it MUST return Outcome{State: unknown}
// instead of an error: a sent-but-lost request is exactly the case that
// converges by query under the same operationId, never a blind re-dispatch.
type Invoker interface {
	// Dispatch executes one frozen item under its per-object operationId.
	Dispatch(ctx context.Context, batch *BatchOperationRow, item *BatchItemRow) (Outcome, error)
	// Query converges a non-terminal item (dispatching/running/unknown) by
	// its operationId without re-executing (§5.2 recovery rule 3, §6.1): a
	// lost response converges to the original credential, never granted
	// twice.
	Query(ctx context.Context, batch *BatchOperationRow, item *BatchItemRow) (Outcome, error)
}
