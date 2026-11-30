package gameops

import (
	"context"
	"errors"
	"time"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"github.com/cuihairu/croupier/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Legal transition table for the credential state machine. Terminal states
// (succeeded/failed/canceled/cancel_failed) no longer transition
// automatically: revoke/compensation always goes through a new approval plus
// a new operationId (D5), and a succeeded credential must not be rewritten
// by any later response (anti-forgery).
var allowedTransitions = map[string]map[string]bool{
	model.BizOpOutcomePending: {
		model.BizOpOutcomeSucceeded: true, model.BizOpOutcomeFailed: true,
		model.BizOpOutcomeRetryableFailed: true, model.BizOpOutcomeUnknown: true,
		model.BizOpOutcomeCanceled: true, model.BizOpOutcomeCancelFailed: true,
	},
	model.BizOpOutcomeUnknown: {
		model.BizOpOutcomeSucceeded: true, model.BizOpOutcomeFailed: true,
		model.BizOpOutcomeRetryableFailed: true,
		model.BizOpOutcomeCanceled:        true, model.BizOpOutcomeCancelFailed: true,
	},
	model.BizOpOutcomeRetryableFailed: {
		model.BizOpOutcomeSucceeded: true, model.BizOpOutcomeFailed: true,
		model.BizOpOutcomeUnknown:  true,
		model.BizOpOutcomeCanceled: true, model.BizOpOutcomeCancelFailed: true,
	},
	model.BizOpOutcomeSucceeded:    {},
	model.BizOpOutcomeFailed:       {},
	model.BizOpOutcomeCanceled:     {},
	model.BizOpOutcomeCancelFailed: {},
}

// ErrFingerprintConflict is the R5 parameter-drift verdict: a replay of the
// same operationId carrying different parameters (a different fingerprint)
// is rejected — an approved intent must not be silently rewritten.
var ErrFingerprintConflict = errors.New("operationId already registered with a different request fingerprint")

// ErrCredentialNotFound reports that the credential does not exist: a
// credential row must exist before query convergence/cancel confirmation.
var ErrCredentialNotFound = errors.New("business operation credential not found")

// CredentialStore is the access layer for business_operation_credentials
// (the DB handle resolves per request context; in multiGame mode it routes
// to the corresponding physical database).
type CredentialStore struct {
	db *gorm.DB
}

func NewCredentialStore(db *gorm.DB) *CredentialStore {
	return &CredentialStore{db: db}
}

// Register atomically records a business-intent credential (CreateOrGet):
//   - no row with this ID → insert a pending credential (carrying the
//     parameter snapshot payload, the basis for D4 auto-retry) and return
//     (credential, created=true);
//   - same ID and matching fingerprint → return the existing credential
//     (created=false) — a retry after a lost response carries the same
//     operationId and hits the same row, which the game side uses to dedupe
//     (R1/R3); the snapshot keeps its first-registered value, no overwrite;
//   - same ID but a different fingerprint → ErrFingerprintConflict (R5
//     parameter-drift rejection).
func (s *CredentialStore) Register(ctx context.Context, gameID, env, operationID, functionID, fingerprint string, payload []byte, actor, queryHint, cancelHint string) (*model.BusinessOperationCredential, bool, error) {
	if err := ValidateOperationID(operationID); err != nil {
		return nil, false, err
	}
	domain, _, err := ParseOperationID(operationID)
	if err != nil {
		return nil, false, err
	}
	db := dbctx.Resolve(ctx, s.db)
	now := time.Now().UTC()
	rec := &model.BusinessOperationCredential{
		GameID:             gameID,
		Env:                env,
		OperationID:        operationID,
		Domain:             domain,
		FunctionID:         functionID,
		RequestFingerprint: fingerprint,
		RequestPayload:     model.JSON(payload),
		Outcome:            model.BizOpOutcomePending,
		QueryHint:          queryHint,
		CancelHint:         cancelHint,
		Actor:              actor,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	// A unique-index hit is not an error: after OnConflict DoNothing the ID
	// is 0 → read the existing row and decide.
	if err := db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(rec).Error; err != nil {
		return nil, false, err
	}
	if rec.ID != 0 {
		return rec, true, nil
	}
	existing, err := s.Get(ctx, gameID, env, operationID)
	if err != nil {
		return nil, false, err
	}
	if existing.RequestFingerprint != fingerprint {
		return existing, false, ErrFingerprintConflict
	}
	return existing, false, nil
}

// Get reads a credential by scope + operationId.
func (s *CredentialStore) Get(ctx context.Context, gameID, env, operationID string) (*model.BusinessOperationCredential, error) {
	db := dbctx.Resolve(ctx, s.db)
	var rec model.BusinessOperationCredential
	err := db.WithContext(ctx).
		Where("game_id = ? AND env = ? AND operation_id = ?", gameID, env, operationID).
		First(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrCredentialNotFound
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// ApplyEnvelope drives credential state transitions from the game envelope
// (D3/D4): the outcome always comes from the game side's authoritative
// classification; the platform never invents states. An envelope whose
// identity mismatches the credential is rejected as an error without
// touching the row. Returns the post-transition credential; when the state
// machine rejects the transition, returns the existing row and false
// (terminal-state protection).
func (s *CredentialStore) ApplyEnvelope(ctx context.Context, gameID, env, operationID string, envelope *GameOperationResult) (*model.BusinessOperationCredential, bool, error) {
	if envelope == nil {
		return nil, false, errors.New("nil envelope")
	}
	if envelope.OperationID != operationID {
		return nil, false, errors.New("envelope operationId does not match credential")
	}
	existing, err := s.Get(ctx, gameID, env, operationID)
	if err != nil {
		return nil, false, err
	}
	next := envelope.Outcome
	if !allowedTransitions[existing.Outcome][next] {
		return existing, false, nil
	}
	db := dbctx.Resolve(ctx, s.db)
	updates := map[string]interface{}{
		"outcome":    next,
		"updated_at": time.Now().UTC(),
	}
	// Receipt/result are only overwritten with new content; cancel_failed
	// keeps the original result/receipt (D5: a cancellation must not pretend
	// it rolled back, and compensation references the original credential —
	// the cancel attempt's own receipt does not overwrite the business
	// result). When the credential has no result yet, the first snapshot is
	// allowed (the game-reported cancellation failure scene).
	preserveOriginal := next == model.BizOpOutcomeCancelFailed && len(existing.ResultJSON) > 0
	if !preserveOriginal {
		if envelope.GameReceipt != "" {
			updates["game_receipt"] = envelope.GameReceipt
		}
		if len(envelope.Result) > 0 {
			updates["result_json"] = envelope.Result
		}
	}
	if envelope.QueryHint != "" {
		updates["query_hint"] = envelope.QueryHint
	}
	result := db.WithContext(ctx).Model(&model.BusinessOperationCredential{}).
		Where("game_id = ? AND env = ? AND operation_id = ? AND outcome = ?", gameID, env, operationID, existing.Outcome).
		Updates(updates)
	if result.Error != nil {
		return nil, false, result.Error
	}
	if result.RowsAffected == 0 {
		// Concurrent transition: the conditional update missed (someone else
		// already changed the outcome); re-read the final value.
		latest, err := s.Get(ctx, gameID, env, operationID)
		return latest, false, err
	}
	updated, err := s.Get(ctx, gameID, env, operationID)
	if err != nil {
		return nil, false, err
	}
	return updated, true, nil
}

// MarkUnknownOnTransportFailure records unknown when the execution chain
// returned no authoritative envelope (transport failure/timeout) — never
// failed (R2: misjudging unknown as failed induces duplicate grants). When
// the credential does not exist, a placeholder credential is registered
// (the fingerprint must match the original registration).
func (s *CredentialStore) MarkUnknownOnTransportFailure(ctx context.Context, gameID, env, operationID, functionID, fingerprint string, payload []byte, actor string) (*model.BusinessOperationCredential, error) {
	rec, created, err := s.Register(ctx, gameID, env, operationID, functionID, fingerprint, payload, actor, "", "")
	if err != nil {
		return nil, err
	}
	if created && rec.Outcome == model.BizOpOutcomePending {
		// A freshly registered row lands directly on unknown; existing rows
		// go through the state machine.
		db := dbctx.Resolve(ctx, s.db)
		if err := db.WithContext(ctx).Model(&model.BusinessOperationCredential{}).
			Where("game_id = ? AND env = ? AND operation_id = ? AND outcome = ?", gameID, env, operationID, model.BizOpOutcomePending).
			Updates(map[string]interface{}{
				"outcome":    model.BizOpOutcomeUnknown,
				"updated_at": time.Now().UTC(),
			}).Error; err != nil {
			return nil, err
		}
		return s.Get(ctx, gameID, env, operationID)
	}
	if rec.Outcome == model.BizOpOutcomePending {
		return s.applyOutcome(ctx, gameID, env, operationID, rec.Outcome, model.BizOpOutcomeUnknown)
	}
	return rec, nil
}

// applyOutcome is the internal transition for envelope-less scenarios (same
// state-machine protection as ApplyEnvelope).
func (s *CredentialStore) applyOutcome(ctx context.Context, gameID, env, operationID, from, to string) (*model.BusinessOperationCredential, error) {
	db := dbctx.Resolve(ctx, s.db)
	result := db.WithContext(ctx).Model(&model.BusinessOperationCredential{}).
		Where("game_id = ? AND env = ? AND operation_id = ? AND outcome = ?", gameID, env, operationID, from).
		Updates(map[string]interface{}{"outcome": to, "updated_at": time.Now().UTC()})
	if result.Error != nil {
		return nil, result.Error
	}
	return s.Get(ctx, gameID, env, operationID)
}

// BumpQueryAttempts / BumpRetryAttempts meter D4 auto-query (≤10) and
// auto-retry (≤8); credentials that reach their limit are moved onto the
// alerting path by the scanner and are no longer handled automatically.
func (s *CredentialStore) BumpQueryAttempts(ctx context.Context, gameID, env, operationID string) (int, error) {
	return s.bumpAttempts(ctx, gameID, env, operationID, "query_attempts")
}

func (s *CredentialStore) BumpRetryAttempts(ctx context.Context, gameID, env, operationID string) (int, error) {
	return s.bumpAttempts(ctx, gameID, env, operationID, "retry_attempts")
}

func (s *CredentialStore) bumpAttempts(ctx context.Context, gameID, env, operationID, column string) (int, error) {
	db := dbctx.Resolve(ctx, s.db)
	result := db.WithContext(ctx).Model(&model.BusinessOperationCredential{}).
		Where("game_id = ? AND env = ? AND operation_id = ?", gameID, env, operationID).
		Updates(map[string]interface{}{
			column:       gorm.Expr(column + " + 1"),
			"updated_at": time.Now().UTC(),
		})
	if result.Error != nil {
		return 0, result.Error
	}
	if result.RowsAffected == 0 {
		return 0, ErrCredentialNotFound
	}
	rec, err := s.Get(ctx, gameID, env, operationID)
	if err != nil {
		return 0, err
	}
	if column == "query_attempts" {
		return rec.QueryAttempts, nil
	}
	return rec.RetryAttempts, nil
}

// ListConvergeable lists credentials still needing automatic convergence:
// unknown (query convergence) and retryable_failed (auto-retry), each below
// its attempt limit. The scanner processes them ordered by updated_at and is
// not responsible for rate limiting (concurrency caps/health gating are
// enforced by caller policy).
func (s *CredentialStore) ListConvergeable(ctx context.Context, gameID, env string, limit int) ([]model.BusinessOperationCredential, error) {
	db := dbctx.Resolve(ctx, s.db)
	var rows []model.BusinessOperationCredential
	query := db.WithContext(ctx).
		Where("(outcome = ? AND query_attempts < ?) OR (outcome = ? AND retry_attempts < ?)",
			model.BizOpOutcomeUnknown, model.BizOpQueryAttemptsMax,
			model.BizOpOutcomeRetryableFailed, model.BizOpRetryAttemptsMax)
	if gameID != "" {
		query = query.Where("game_id = ?", gameID)
	}
	if env != "" {
		query = query.Where("env = ?", env)
	}
	err := query.Order("updated_at ASC").Limit(limit).Find(&rows).Error
	return rows, err
}
