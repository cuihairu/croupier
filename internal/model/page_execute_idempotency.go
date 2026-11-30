package model

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PageExecuteIdempotency records the server-side idempotency guarantee for page-bound execution (D4 safe retry):
// the browser marks "one execution intent" with the Idempotency-Key header; within the retention window one key
// corresponds to only one real execution — completed rows replay the stored result, in-progress ones are treated as
// unknown-result and rejected from dispatch, and expired leftovers can be reclaimed and rerun by a same-key request.
//
// Unlike approval/task IdempotencyKeys (source markers only, no uniqueness), this table's
// (game_id, env, page_key, binding_id, idempotency_key) is the unique index and the execution-dedup
// criterion; request_hash distinguishes key misuse with different request content.
type PageExecuteIdempotency struct {
	ID uint `gorm:"primaryKey"`
	// Unique key scope: (game_id, env, page_key, binding_id, idempotency_key).
	// The composite unique index physically guarantees idempotency (Begin's insert conflict means the key is claimed);
	// identically named keys in different games/pages don't affect one another.
	GameID         string `gorm:"size:64;not null;uniqueIndex:idx_page_execute_idem_scope_key,priority:1"`
	Env            string `gorm:"size:64;not null;uniqueIndex:idx_page_execute_idem_scope_key,priority:2"`
	PageKey        string `gorm:"size:255;not null;uniqueIndex:idx_page_execute_idem_scope_key,priority:3"`
	BindingID      string `gorm:"size:255;not null;uniqueIndex:idx_page_execute_idem_scope_key,priority:4"`
	IdempotencyKey string `gorm:"size:128;not null;uniqueIndex:idx_page_execute_idem_scope_key,priority:5"`
	// RequestHash is the SHA-256 of (pageKey, page version, bindingID, functionID, payload):
	// a 409 is decided when the same key is reused for different request content.
	RequestHash string `gorm:"size:64;not null"`
	// Status: running=slot claimed, side effects not confirmed; completed=result written back.
	Status string `gorm:"size:32;not null;index"`
	// Result is JSON of spec.PageExecutionResult (non-empty on completed rows).
	Result JSON `gorm:"type:json"`
	// StartedAt is when this slot was claimed; a running row older than idempotencyStaleWindow is
	// treated as leftover (process crash, connection loss) and can be reclaimed and rerun by a same-key request.
	StartedAt   time.Time  `gorm:"not null;index"`
	CompletedAt *time.Time `gorm:"index"`
	CreatedAt   time.Time  `gorm:"not null"`
	UpdatedAt   time.Time  `gorm:"not null"`
	Actor       string     `gorm:"size:128;index"`
	FunctionID  string     `gorm:"size:128;index"`
}

func (PageExecuteIdempotency) TableName() string {
	return "page_execute_idempotencies"
}

// Status constants and claim window. At retention expiry, Begin sweeps lazily and infrequently,
// avoiding a compensating background task; unfinished running rows are also counted by started_at.
const (
	PageExecuteIdempotencyRunning   = "running"
	PageExecuteIdempotencyCompleted = "completed"
	idempotencyStaleWindow          = 15 * time.Minute
	idempotencyRetentionWindow      = 24 * time.Hour
	idempotencyPurgeInterval        = 10 * time.Minute
)

// isStale reports whether a running row has exceeded the claim window (identifiable side-effect settle limit).
func (r *PageExecuteIdempotency) isStale(now time.Time) bool {
	return now.Sub(r.StartedAt) > idempotencyStaleWindow
}

// PageExecuteIdempotencyModel accesses the claim table (DB handle resolved from request context,
// routed to the corresponding physical DB in multiGame mode).
type PageExecuteIdempotencyModel struct {
	db *gorm.DB
}

func NewPageExecuteIdempotencyModel(db *gorm.DB) *PageExecuteIdempotencyModel {
	return &PageExecuteIdempotencyModel{db: db}
}

// Lazy sweep throttle: at most one physical delete per 10 minutes, avoiding a DELETE per execution.
var pageExecuteIdemPurgeAt atomic.Int64

// purgeOlderThan physically removes rows past retention (completed and leftover running both judged by
// started_at; a completed row's started_at is necessarily no later than completed_at).
// Idempotent and failure-tolerant — retention expiry is not a correctness prerequisite, only space cleanup.
func (m *PageExecuteIdempotencyModel) purgeOlderThan(ctx context.Context) {
	now := time.Now().UnixNano()
	last := pageExecuteIdemPurgeAt.Load()
	if now-last < int64(idempotencyPurgeInterval) {
		return
	}
	if !pageExecuteIdemPurgeAt.CompareAndSwap(last, now) {
		return
	}
	cutoff := time.Now().UTC().Add(-idempotencyRetentionWindow)
	_ = dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Table("page_execute_idempotencies").
		Where("started_at < ?", cutoff).
		Delete(nil).Error
}

// Begin atomically claims an idempotency key:
//
//   - no same-key record -> insert running placeholder, return owner=true (execute this request);
//   - same key completed -> return existing (caller replays existing.Result);
//   - same key still running within window -> return existing (result unknown, caller rejects);
//   - same key running past window with same content -> conditionally update reclaim the row, owner=true;
//   - same key with different content (request_hash mismatch) -> return existing, caller rejects.
//
// Reclaim does a conditional update using the caller's request_hash (not the stored value): same key with
// different content must not take over another in-flight execution — otherwise it would rerun someone else's request.
// If the conditional update fails (key misuse or a competing claimer), re-read and re-judge.
func (m *PageExecuteIdempotencyModel) Begin(
	ctx context.Context,
	gameID, env, pageKey, bindingID, idemKey, requestHash, actor, functionID string,
) (*PageExecuteIdempotency, bool, error) {
	db := dbctx.Resolve(ctx, m.db)
	now := time.Now().UTC()

	rec := &PageExecuteIdempotency{
		GameID:         gameID,
		Env:            env,
		PageKey:        pageKey,
		BindingID:      bindingID,
		IdempotencyKey: idemKey,
		RequestHash:    requestHash,
		Status:         PageExecuteIdempotencyRunning,
		StartedAt:      now,
		CreatedAt:      now,
		UpdatedAt:      now,
		Actor:          actor,
		FunctionID:     functionID,
	}
	// Conflicts aren't errors: on a unique-index hit, read the existing record and then judge.
	if err := db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(rec).Error; err != nil {
		return nil, false, err
	}
	if rec.ID != 0 {
		// Insert succeeded: this request claimed the slot. The result carries no row ID — Complete writes back
		// by unique-key range and doesn't rely on dialect-specific primary-key backfill.
		m.purgeOlderThan(ctx)
		return nil, true, nil
	}

	existing, err := m.Find(ctx, gameID, env, pageKey, bindingID, idemKey)
	if err != nil {
		return nil, false, err
	}
	if existing == nil {
		// A unique-index conflict theoretically means the record exists; failing to read it means a concurrent sweep,
		return nil, false, errors.New("page execute idempotency: conflicting key not found")
	}
	if existing.Status == PageExecuteIdempotencyCompleted || !existing.isStale(now) {
		return existing, false, nil
	}

	tx := db.WithContext(ctx).Model(&PageExecuteIdempotency{}).
		Where("id = ? AND request_hash = ? AND status = ? AND started_at < ?",
			existing.ID, requestHash, PageExecuteIdempotencyRunning, now.Add(-idempotencyStaleWindow)).
		Updates(map[string]interface{}{
			"started_at": now,
			"updated_at": now,
		})
	if tx.Error != nil {
		return nil, false, tx.Error
	}
	if tx.RowsAffected == 1 {
		m.purgeOlderThan(ctx)
		return nil, true, nil
	}
	// Reclaim race lost (another process claimed concurrently): re-read and judge by the latest state.
	existing, err = m.Find(ctx, gameID, env, pageKey, bindingID, idemKey)
	return existing, false, err
}

// Complete writes back this execution's result and closes the claim by unique-key range (idempotent reruns should
// only follow an out-of-window reclaim). Range update, not by ID: the claim paths don't need a row ID.
func (m *PageExecuteIdempotencyModel) Complete(
	ctx context.Context,
	gameID, env, pageKey, bindingID, idemKey string,
	result JSON,
) error {
	if len(result) == 0 {
		return errors.New("page execute idempotency: empty result to complete")
	}
	db := dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&PageExecuteIdempotency{}).
		Where("game_id = ? AND env = ? AND page_key = ? AND binding_id = ? AND idempotency_key = ?",
			gameID, env, pageKey, bindingID, idemKey).
		UpdateColumns(map[string]interface{}{
			"status":       PageExecuteIdempotencyCompleted,
			"result":       result,
			"completed_at": time.Now().UTC(),
			"updated_at":   time.Now().UTC(),
		})
	if db.Error != nil {
		return db.Error
	}
	if db.RowsAffected == 0 {
		return errors.New("page execute idempotency: no claim row to complete")
	}
	return nil
}

// Find fetches a record by unique-key range; returns (nil, nil) when absent.
func (m *PageExecuteIdempotencyModel) Find(
	ctx context.Context,
	gameID, env, pageKey, bindingID, idemKey string,
) (*PageExecuteIdempotency, error) {
	var rec PageExecuteIdempotency
	err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND page_key = ? AND binding_id = ? AND idempotency_key = ?",
			gameID, env, pageKey, bindingID, idemKey).
		Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// DeleteForTest is only for tests to clear claim rows (avoiding cross-test pollution in a shared DB).
func (m *PageExecuteIdempotencyModel) DeleteForTest(ctx context.Context, key string) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("idempotency_key = ?", key).
		Delete(&PageExecuteIdempotency{}).Error
}
