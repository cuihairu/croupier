package gameops

// GAME-009 approval protocol D5 cancellation-confirmation boundary: the platform
// never marks a credential canceled on its own; it must call the game-side
// confirmation function declared by the contract's x-durable-idempotency.cancel,
// and the state may only transition after the game returns the authoritative
// envelope (canceled / cancel_failed). cancel_failed keeps the original result
// (the already-granted result is not erased); undo/compensation is always a new
// approval + a new operationId.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/cuihairu/croupier/internal/model"
)

// CancelInvoker is the invocation surface for the cancel confirmation function
// (a minimal interface dispatched internally by the platform, easy to swap in
// unit tests; in production the functioninvoke package injects a dispatcher
// call).
type CancelInvoker interface {
	InvokeCancel(ctx context.Context, functionID string, payload []byte, gameID, env, actor string) (json.RawMessage, error)
}

// ErrCancelNotSupported means the credential declares no cancelHint: the platform
// has no game-side confirmation capability and must not report canceled.
// ErrCancelNotApplicable means the credential already carries an authoritative
// terminal outcome (succeeded/failed/canceled/cancel_failed): the contract state
// machine says a terminal outcome can only be corrected by the game's query
// result, and undoing an existing result goes through compensation/undo (new
// approval + new operationId), never back into the cancel-confirmation flow.
var (
	ErrCancelNotSupported       = errors.New("credential has no cancel confirmation function (x-durable-idempotency.cancel)")
	ErrCancelNotApplicable      = errors.New("credential already has a terminal outcome; undo/compensation requires a new operationId")
	ErrCancelChannelUnavailable = errors.New("cancel confirmation channel unavailable")
)

// ConfirmCancellation calls the game-side cancelHint function and transitions
// the credential:
//   - envelope canceled → credential canceled (the only D5 path allowed to
//     report canceled);
//   - envelope cancel_failed → credential cancel_failed, original result kept;
//   - any other outcome / invalid envelope / dispatch failure → the credential
//     keeps its previous state and an error is returned; never invent a
//     successful cancel, and never misreport "dispatch failed" as cancel_failed
//     (the original result is still on the credential, so the caller can
//     confirm again).
func ConfirmCancellation(ctx context.Context, store *CredentialStore, invoker CancelInvoker, gameID, env, operationID, actor string) (*CredentialReconcile, error) {
	if store == nil || invoker == nil {
		return nil, ErrCancelChannelUnavailable
	}
	cred, err := store.Get(ctx, gameID, env, operationID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cred.CancelHint) == "" {
		return nil, ErrCancelNotSupported
	}
	switch cred.Outcome {
	case model.BizOpOutcomeSucceeded, model.BizOpOutcomeFailed, model.BizOpOutcomeCanceled, model.BizOpOutcomeCancelFailed:
		// Terminal outcomes are immutable (contract §5): do not dispatch the
		// cancel confirmation; point the caller to compensation/undo.
		return nil, ErrCancelNotApplicable
	}
	payload, err := json.Marshal(map[string]string{
		"operationId": operationID,
		"gameReceipt": cred.GameReceipt,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal cancel payload: %w", err)
	}
	response, invokeErr := invoker.InvokeCancel(ctx, cred.CancelHint, payload, gameID, env, actor)
	if invokeErr != nil {
		return nil, fmt.Errorf("cancel confirmation dispatch failed: %w", invokeErr)
	}
	envelope, parseErr := ParseEnvelope(operationID, cred.RequestFingerprint, response)
	if parseErr != nil {
		return nil, parseErr
	}
	if envelope.Outcome != EnvelopeOutcomeCanceled && envelope.Outcome != EnvelopeOutcomeCancelFailed {
		return nil, fmt.Errorf("cancel confirmation returned outcome %q (expected canceled/cancel_failed)", envelope.Outcome)
	}
	updated, _, applyErr := store.ApplyEnvelope(ctx, gameID, env, operationID, envelope)
	if applyErr != nil {
		return nil, applyErr
	}
	return &CredentialReconcile{
		OperationID: updated.OperationID,
		Outcome:     updated.Outcome,
		GameReceipt: updated.GameReceipt,
		Result:      json.RawMessage(updated.ResultJSON),
	}, nil
}

// CredentialReconcile is the external view for cancel confirmation / credential
// queries (same shape as the API DTO).
type CredentialReconcile struct {
	OperationID string          `json:"operationId"`
	Outcome     string          `json:"outcome"`
	GameReceipt string          `json:"gameReceipt,omitempty"`
	Result      json.RawMessage `json:"result,omitempty"`
}

// QueryCredential lets the API query the credential's reconciled outcome (D4
// clients query by operationId).
func QueryCredential(ctx context.Context, store *CredentialStore, gameID, env, operationID string) (*CredentialReconcile, error) {
	cred, err := store.Get(ctx, gameID, env, operationID)
	if err != nil {
		return nil, err
	}
	return &CredentialReconcile{
		OperationID: cred.OperationID,
		Outcome:     cred.Outcome,
		GameReceipt: cred.GameReceipt,
		Result:      json.RawMessage(cred.ResultJSON),
	}, nil
}
