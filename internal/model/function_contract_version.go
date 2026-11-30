package model

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/db/dbctx"
)

// FunctionContractVersionRetention is the per-function retained version-history limit (user-defined:
// at most N entries per function). Beyond that, evict the oldest by seq; history is an audit convenience rather than a compliance archive,
// and bounded growth prevents unbounded expansion in high-frequency re-registration scenarios.
const FunctionContractVersionRetention = 50

// FunctionContractVersion records the content-change history of function contracts (B2): keyed
// primarily by (game_id, env, function_id), each content change (same criterion as
// contractSemanticallyEqual; repeated registration of identical content is not written) appends a snapshot.
//
// seq is a per-function monotonically increasing sequence number (max+1, no unique index -- in multi-instance HA against the same DB,
// concurrent registration would make the unique constraint conflict poison the registration transaction; out-of-order races only produce tied seqs, and reads
// stably sort by seq DESC, id DESC). Snapshot is the post-change spec.FunctionSpec projection
// (the last version before deletion when removed). Diff is the field-level change summary + schema compatibility hit
// result (schemadiff Finding array).
type FunctionContractVersion struct {
	gorm.Model
	GameID       string `gorm:"size:64;index:idx_function_contract_versions_function"`
	Env          string `gorm:"size:64;index:idx_function_contract_versions_function"`
	FunctionID   string `gorm:"size:128;index:idx_function_contract_versions_function"`
	Seq          int64  `gorm:"index:idx_function_contract_versions_function"`
	Version      string `gorm:"size:32"`
	Source       string `gorm:"size:32"` // sdk|openapi|catalog
	SourceDigest string `gorm:"size:64"` // post-change contract content digest (same source as the contract row)
	ChangeType   string `gorm:"size:16"` // created|updated|removed
	Breaking     bool   // input/output schema breaking change
	Actor        string `gorm:"size:64"`   // system|username (registration path is always system)
	Snapshot     JSON   `gorm:"type:json"` // post-change FunctionSpec projection
	Diff         JSON   `gorm:"type:json"` // change-summary array
}

// FunctionContractVersionModel wraps data access for contract version history.
type FunctionContractVersionModel struct {
	db        *gorm.DB
	retention int
}

// NewFunctionContractVersionModel creates the helper.
func NewFunctionContractVersionModel(db *gorm.DB) *FunctionContractVersionModel {
	return &FunctionContractVersionModel{db: db, retention: FunctionContractVersionRetention}
}

// AppendVersion appends a history entry (seq=max+1) and trims that function's history to the retention limit.
// Shares the same ctx/db as the contract write (dbctx resolution) -- the registration path is often inside the caller's transaction,
// and sharing the same transaction handle ensures contract rows and history rows are atomically visible.
func (m *FunctionContractVersionModel) AppendVersion(ctx context.Context, ver *FunctionContractVersion) error {
	if ver == nil {
		return nil
	}
	db := dbctx.Resolve(ctx, m.db).WithContext(ctx)
	var maxSeq *int64
	if err := db.Model(&FunctionContractVersion{}).
		Where("game_id = ? AND env = ? AND function_id = ?", ver.GameID, ver.Env, ver.FunctionID).
		Select("MAX(seq)").Scan(&maxSeq).Error; err != nil {
		return err
	}
	if maxSeq != nil {
		ver.Seq = *maxSeq + 1
	} else {
		ver.Seq = 1
	}
	if err := db.Create(ver).Error; err != nil {
		return err
	}
	return m.trim(db, ver.GameID, ver.Env, ver.FunctionID)
}

// trim deletes the oldest history beyond the retention limit (keep the newest N by seq, id descending).
func (m *FunctionContractVersionModel) trim(db *gorm.DB, gameID, env, functionID string) error {
	retention := m.retention
	if retention <= 0 {
		retention = FunctionContractVersionRetention
	}
	var keepIDs []uint
	if err := db.Unscoped().Model(&FunctionContractVersion{}).
		Where("game_id = ? AND env = ? AND function_id = ?", gameID, env, functionID).
		Order("seq DESC, id DESC").
		Limit(retention).
		Pluck("id", &keepIDs).Error; err != nil {
		return err
	}
	if len(keepIDs) < retention {
		return nil
	}
	return db.Unscoped().
		Where("game_id = ? AND env = ? AND function_id = ? AND id NOT IN ?", gameID, env, functionID, keepIDs).
		Delete(&FunctionContractVersion{}).Error
}

// ListByFunctionPaged returns the history page for that function, newest first (excluding Snapshot, payload slimmed).
func (m *FunctionContractVersionModel) ListByFunctionPaged(ctx context.Context, gameID, env, functionID string, limit, offset int) ([]*FunctionContractVersion, int64, error) {
	db := dbctx.Resolve(ctx, m.db).WithContext(ctx)
	var total int64
	if err := db.Model(&FunctionContractVersion{}).
		Where("game_id = ? AND env = ? AND function_id = ?", gameID, env, functionID).
		Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var vers []*FunctionContractVersion
	if err := db.Where("game_id = ? AND env = ? AND function_id = ?", gameID, env, functionID).
		Order("seq DESC, id DESC").
		Limit(limit).
		Offset(offset).
		Find(&vers).Error; err != nil {
		return nil, 0, err
	}
	for _, ver := range vers {
		ver.Snapshot = nil
	}
	return vers, total, nil
}

// FindBySeq returns a single history entry (including Snapshot).
func (m *FunctionContractVersionModel) FindBySeq(ctx context.Context, gameID, env, functionID string, seq int64) (*FunctionContractVersion, error) {
	var ver FunctionContractVersion
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND function_id = ? AND seq = ?", gameID, env, functionID, seq).
		Order("id DESC").
		First(&ver).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gorm.ErrRecordNotFound
		}
		return nil, err
	}
	return &ver, nil
}

// FunctionVersionIndexRow is the row shape of ListDistinctVersions (function -> a contract version
// that has appeared).
type FunctionVersionIndexRow struct {
	FunctionID string
	Version    string
}

// ListDistinctVersions aggregates the contract versions that have appeared in history for each function within the scope
// (OPEN-ISSUES #26: the version gate only allows versions that have appeared in history). Rows with an empty version
// (old data with no semver at creation) are excluded; dedup is left to GROUP BY and ordering is left to
// the consumer (the API layer sorts semver descending).
func (m *FunctionContractVersionModel) ListDistinctVersions(ctx context.Context, gameID, env string) ([]FunctionVersionIndexRow, error) {
	var rows []FunctionVersionIndexRow
	err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&FunctionContractVersion{}).
		Select("function_id, version").
		Where("game_id = ? AND env = ? AND version <> ''", gameID, env).
		Group("function_id, version").
		Scan(&rows).Error
	return rows, err
}
