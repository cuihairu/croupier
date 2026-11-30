package croupier

// GAME-009 approval protocol D3 game-side envelope (GAME-010 SDK half):
// high-risk functions must return their business result in a
// GameOperationResult envelope — operationId is echoed back as-is (identity
// anchor), and outcome is the game side's authoritative classification of the
// side effect (succeeded/failed/retryable_failed/unknown/conflict/canceled/
// cancel_failed), not transport-layer success or failure. The platform
// converges credentials based on it (D4 query/auto retry, D5 cancel
// confirmation); when the envelope is absent the platform can only record
// unknown and never invents a terminal state.
//
// operationId is carried by the platform at dispatch time via invoke metadata
// (the "operationId" key); the game side reads it with OperationIDFromContext
// and echoes it back as-is. requestFingerprint may be omitted (the platform
// pins same-ID same-parameter replays, so omitting it carries no drift risk).

import (
	"context"
	"encoding/json"
	"strings"
)

// MetadataOperationID is the invoke metadata key used when the platform
// dispatches a durable idempotent function.
const MetadataOperationID = "operationId"

// ctx propagation key for the durable operationId (injected via
// WithOperationID on the tcp invoke path).
type operationIDContextKey struct{}

// WithOperationID writes the platform-dispatched operationId into the handler
// ctx (invoked automatically on the tcp invoke path; ctx is returned unchanged
// when the operationId is empty).
func WithOperationID(ctx context.Context, operationID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(operationID) == "" {
		return ctx
	}
	return context.WithValue(ctx, operationIDContextKey{}, operationID)
}

// OperationIDFromContext returns the operationId registered by the platform
// for this invocation (GAME-009 D1 composite identifier); it returns the empty
// string for non-durable functions or when the operationId is not carried.
func OperationIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(operationIDContextKey{}).(string); ok {
		return v
	}
	return ""
}

// GameOperationResult is the business envelope that high-risk functions must
// return (GAME-009 D3). Its fields mirror the parsing surface of the
// platform's internal/platform/gameops (wire contract; key names are fixed
// lowerCamelCase, do not change).
type GameOperationResult struct {
	// OperationID must echo back the operationId carried by the request
	// (identity anchor).
	OperationID string `json:"operationId"`
	// RequestFingerprint is the platform-computed parameter fingerprint; it may
	// be omitted (the platform pins same-parameter replays by operationId) and
	// must match the request when echoed back.
	RequestFingerprint string `json:"requestFingerprint,omitempty"`
	// Outcome: see the EnvelopeOutcome* constants; an empty value is treated as
	// unknown (success is never claimed falsely).
	Outcome string `json:"outcome"`
	// GameReceipt is the game-side durable credential/receipt identifier
	// (reference anchor for query convergence and cancel confirmation).
	GameReceipt string `json:"gameReceipt,omitempty"`
	// Result is the verbatim business result payload.
	Result json.RawMessage `json:"result,omitempty"`
	// RetryableAfter is a number of seconds: the game side's suggested retry
	// cooldown (0 = no suggestion).
	RetryableAfter int `json:"retryableAfter,omitempty"`
	// QueryHint overrides the result-reading function declared in the contract
	// (specified dynamically within the response).
	QueryHint string `json:"queryHint,omitempty"`
}

// EnvelopeOutcome constants share the same vocabulary as the platform side.
const (
	EnvelopeOutcomeSucceeded       = "succeeded"
	EnvelopeOutcomeFailed          = "failed"
	EnvelopeOutcomeRetryableFailed = "retryable_failed"
	EnvelopeOutcomeUnknown         = "unknown"
	EnvelopeOutcomeConflict        = "conflict"
	EnvelopeOutcomeCanceled        = "canceled"
	EnvelopeOutcomeCancelFailed    = "cancel_failed"
)

// NewOperationEnvelope builds an envelope bound to the current invocation:
// operationId comes from the handler ctx (injected by the platform at dispatch
// time). Non-durable invocations (no operationId) return an error — the
// envelope protocol must not be used in that case.
func NewOperationEnvelope(ctx context.Context, outcome string) (*GameOperationResult, error) {
	operationID := OperationIDFromContext(ctx)
	if strings.TrimSpace(operationID) == "" {
		return nil, ErrOperationIDMissing
	}
	return &GameOperationResult{
		OperationID: operationID,
		Outcome:     outcome,
	}, nil
}

// ErrOperationIDMissing means the invocation did not carry the platform
// operationId (a non-durable invocation).
var ErrOperationIDMissing = errorString("operationId missing from invoke context (not a durable invocation)")

// errorString is a minimal error implementation (the SDK side avoids
// errors-package boilerplate).
type errorString string

func (e errorString) Error() string { return string(e) }

// Marshal serializes the envelope into the handler return body.
func (e *GameOperationResult) Marshal() ([]byte, error) {
	if e == nil {
		return nil, errorString("nil envelope")
	}
	return json.Marshal(e)
}

// SucceededWith is a convenience constructor: success envelope + receipt +
// result payload.
func SucceededWith(ctx context.Context, gameReceipt string, result json.RawMessage) ([]byte, error) {
	envelope, err := NewOperationEnvelope(ctx, EnvelopeOutcomeSucceeded)
	if err != nil {
		return nil, err
	}
	envelope.GameReceipt = gameReceipt
	envelope.Result = result
	return envelope.Marshal()
}

// FailedWith is a convenience constructor: final-failure envelope (no side
// effect produced; a new operationId must go through approval again).
func FailedWith(ctx context.Context, reason string) ([]byte, error) {
	envelope, err := NewOperationEnvelope(ctx, EnvelopeOutcomeFailed)
	if err != nil {
		return nil, err
	}
	envelope.Result = json.RawMessage(`{"reason":` + mustJSONString(reason) + `}`)
	return envelope.Marshal()
}

// RetryableFailedWith is a convenience constructor: retryable-failure envelope
// (the platform auto-retries with the same operationId).
func RetryableFailedWith(ctx context.Context, reason string, retryableAfterSeconds int) ([]byte, error) {
	envelope, err := NewOperationEnvelope(ctx, EnvelopeOutcomeRetryableFailed)
	if err != nil {
		return nil, err
	}
	envelope.RetryableAfter = retryableAfterSeconds
	envelope.Result = json.RawMessage(`{"reason":` + mustJSONString(reason) + `}`)
	return envelope.Marshal()
}

// CanceledWith / CancelFailedWith are convenience constructors: cancel
// confirmation envelopes (D5). On cancel_failed, result points at the already
// granted result (the platform keeps the original credential and does not
// erase it because cancellation failed).
func CanceledWith(ctx context.Context, gameReceipt string) ([]byte, error) {
	envelope, err := NewOperationEnvelope(ctx, EnvelopeOutcomeCanceled)
	if err != nil {
		return nil, err
	}
	envelope.GameReceipt = gameReceipt
	return envelope.Marshal()
}

func CancelFailedWith(ctx context.Context, reason string) ([]byte, error) {
	envelope, err := NewOperationEnvelope(ctx, EnvelopeOutcomeCancelFailed)
	if err != nil {
		return nil, err
	}
	envelope.Result = json.RawMessage(`{"reason":` + mustJSONString(reason) + `}`)
	return envelope.Marshal()
}

func mustJSONString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(b)
}
