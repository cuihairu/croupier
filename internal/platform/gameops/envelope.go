package gameops

import (
	"encoding/json"
	"fmt"
	"strings"
)

// EnvelopeOutcome shares the vocabulary of model.BizOpOutcome*: the business
// outcome category self-reported by the game-side envelope. unknown can only
// be converged by queries; the platform never rewrites it into success (D4).
const (
	EnvelopeOutcomeSucceeded       = "succeeded"
	EnvelopeOutcomeFailed          = "failed"
	EnvelopeOutcomeRetryableFailed = "retryable_failed"
	EnvelopeOutcomeUnknown         = "unknown"
	EnvelopeOutcomeConflict        = "conflict"
	EnvelopeOutcomeCanceled        = "canceled"
	EnvelopeOutcomeCancelFailed    = "cancel_failed"
)

// GameOperationResult is the business envelope that high-risk functions must
// return (D3): the game SDK echoes operationId/requestFingerprint back
// verbatim, and the platform uses them to verify identity and snapshot
// consistency; outcome is the game side's authoritative classification of the
// side effect, not transport-level success.
type GameOperationResult struct {
	// OperationID must match the operationId carried by the request; a
	// mismatch is treated as a game-side breach and the whole envelope is
	// handled as unknown (no field is trusted).
	OperationID string `json:"operationId"`
	// RequestFingerprint must match the platform-computed fingerprint; a mismatch is R5 parameter drift.
	RequestFingerprint string `json:"requestFingerprint,omitempty"`
	// Outcome: see EnvelopeOutcome*; an empty value is handled as unknown (never claim success).
	Outcome string `json:"outcome"`
	// GameReceipt is the game-side durable credential/receipt identifier (the reference anchor for query convergence).
	GameReceipt string `json:"gameReceipt,omitempty"`
	// Result is the raw business result payload.
	Result json.RawMessage `json:"result,omitempty"`
	// RetryableAfter, in seconds: the game side's suggested retry cooldown (0 means no suggestion).
	RetryableAfter int `json:"retryableAfter,omitempty"`
	// QueryHint overrides the read-result function declared by the contract (the game side may set it dynamically).
	QueryHint string `json:"queryHint,omitempty"`
}

// ParseEnvelope validates and normalizes the game-side response: a missing
// envelope or identity mismatch is always normalized to unknown (R2: transport
// success does not mean business success; prefer unknown over false success).
func ParseEnvelope(operationID, fingerprint string, payload json.RawMessage) (*GameOperationResult, error) {
	if len(payload) == 0 {
		return &GameOperationResult{OperationID: operationID, Outcome: EnvelopeOutcomeUnknown},
			fmt.Errorf("empty response: game did not return a %s envelope", "GameOperationResult")
	}
	var envelope GameOperationResult
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return &GameOperationResult{OperationID: operationID, Outcome: EnvelopeOutcomeUnknown},
			fmt.Errorf("response is not a GameOperationResult envelope: %w", err)
	}
	if strings.TrimSpace(envelope.OperationID) != operationID {
		// Identity mismatch: the envelope cannot be attributed to this operation, so no field is trusted.
		return &GameOperationResult{OperationID: operationID, Outcome: EnvelopeOutcomeUnknown},
			fmt.Errorf("envelope operationId %q does not match request %q", envelope.OperationID, operationID)
	}
	if fingerprint != "" && strings.TrimSpace(envelope.RequestFingerprint) != "" &&
		envelope.RequestFingerprint != fingerprint {
		return &GameOperationResult{OperationID: operationID, Outcome: EnvelopeOutcomeUnknown},
			fmt.Errorf("envelope requestFingerprint mismatch: replay may be drifting parameters")
	}
	if strings.TrimSpace(envelope.Outcome) == "" {
		envelope.Outcome = EnvelopeOutcomeUnknown
	}
	return &envelope, nil
}

// IsTerminalOutcome reports whether the credential has reached a terminal
// state that needs no further automatic processing: succeeded/failed/canceled
// are terminal; retryable_failed/unknown take part in automatic retries and
// query convergence; cancel_failed keeps the original credential and only
// goes through compensation (new approval + new operationId).
func IsTerminalOutcome(outcome string) bool {
	switch outcome {
	case EnvelopeOutcomeSucceeded, EnvelopeOutcomeFailed, EnvelopeOutcomeCanceled:
		return true
	}
	return false
}
