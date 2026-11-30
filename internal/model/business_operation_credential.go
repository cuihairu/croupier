package model

import "time"

// BusinessOperationCredential is the game-side execution credential for high-risk business operations (GAME-009
// approval protocol D2, user-decided on 2026-11-27): one operationId maps uniquely to one business intent,
// the credential row is the source of truth for query-based convergence (D4) after a lost response and for "cancel never falsely claims rollback" (D5).
// It does not replace taskId/page idempotency (platform transport layer): this table is the platform half
// of business exactly-once; game-side durable dedup is self-certified by the integrator per the declared durableIdempotency capability (D3).
type BusinessOperationCredential struct {
	ID uint `gorm:"primaryKey"`
	// Unique scope (game_id, env, operation_id): operationId itself already encodes
	// scope+domain (D1 composite identity), and the unique index is the physical criterion for duplicate execution of the same ID.
	GameID      string `gorm:"size:64;not null;uniqueIndex:idx_biz_op_cred_scope,priority:1"`
	Env         string `gorm:"size:64;not null;uniqueIndex:idx_biz_op_cred_scope,priority:2"`
	OperationID string `gorm:"size:128;not null;uniqueIndex:idx_biz_op_cred_scope,priority:3;index"`
	// Domain is the intent domain (player/mail/payment etc.), taken from the third segment of operationId.
	Domain string `gorm:"size:64;not null;index"`
	// FunctionID is the contract function that carries this business operation.
	FunctionID string `gorm:"size:128;not null;index"`
	// RequestFingerprint is the SHA-256 of "contract function + canonicalized parameter JSON":
	// a replay with the same operationId carrying different parameters (R5 parameter drift) is judged 409 here.
	RequestFingerprint string `gorm:"size:64;not null"`
	// RequestPayload is the parameter snapshot at first registration (D4 automatic retry must reuse the same operationId and
	// the same snapshot); a replay hitting an existing row does not overwrite the snapshot. The column was added by migration 0070.
	RequestPayload JSON `gorm:"type:json"`
	// Outcome values see Outcome* constants: pending (registered, side effect not settled) ->
	// succeeded/failed/retryable_failed/unknown -> canceled/cancel_failed.
	// unknown can only be rewritten via query-based convergence, never directly rewritten to succeeded (D4).
	Outcome string `gorm:"size:32;not null;index"`
	// GameReceipt is the raw game-side receipt (GameOperationResult.gameReceipt);
	// masked in list views, operators/auditors use the controlled full-read path.
	GameReceipt string `gorm:"size:512"`
	// ResultJSON is a JSON snapshot of the envelope result field.
	ResultJSON JSON `gorm:"type:json"`
	// QueryHint is the read-result function declared by the contract's durableIdempotency (D4 automatic query
	// calls the game side accordingly); empty means the integrator declared no query function and unknown can only be resolved manually.
	QueryHint string `gorm:"size:128"`
	// CancelHint is the cancel-confirmation function declared by the contract's durableIdempotency (D5);
	// canceling a high-risk function must obtain game-side confirmation through it before reporting canceled.
	CancelHint string `gorm:"size:128"`
	// QueryAttempts / RetryAttempts count D4 automatic queries (limit 10) and
	// automatic retries (limit 8, same operationId and same snapshot) respectively.
	QueryAttempts int `gorm:"not null;default:0"`
	RetryAttempts int `gorm:"not null;default:0"`
	// Actor is the subject that initiated the business intent (approval/operator ticket), referenced by the audit chain.
	Actor     string    `gorm:"size:128;index"`
	CreatedAt time.Time `gorm:"not null"`
	UpdatedAt time.Time `gorm:"not null"`
}

func (BusinessOperationCredential) TableName() string {
	return "business_operation_credentials"
}

// Credential outcome state machine (D4/D5). State transition rules:
// pending -> succeeded/failed/retryable_failed/unknown (execution receipt);
// retryable_failed/unknown -> (same-ID same-snapshot automatic retry, <=8 times) any terminal state;
// unknown -> (read-result function query, <=10 times) succeeded/failed, query exhaustion keeps unknown and alerts;
// pending/running -> (after cancel-confirmation function confirms) canceled; confirmation failure -> cancel_failed
// and the original result is kept -- cancellation never implies rollback.
const (
	BizOpOutcomePending         = "pending"
	BizOpOutcomeSucceeded       = "succeeded"
	BizOpOutcomeFailed          = "failed"
	BizOpOutcomeRetryableFailed = "retryable_failed"
	BizOpOutcomeUnknown         = "unknown"
	BizOpOutcomeCanceled        = "canceled"
	BizOpOutcomeCancelFailed    = "cancel_failed"
)

// D4 convergence limits: unknown-result automatic query 60s x10, automatic retry limit 8 (1s->60s backoff).
const (
	BizOpQueryAttemptsMax = 10
	BizOpRetryAttemptsMax = 8
)
