package model

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/db/dbctx"
)

// FunctionContractModel wraps data access for function contracts.
type FunctionContractModel struct {
	db *gorm.DB
}

// NewFunctionContractModel creates the helper.
func NewFunctionContractModel(db *gorm.DB) *FunctionContractModel {
	return &FunctionContractModel{db: db}
}

// UpsertContract creates or updates a function contract.
func (m *FunctionContractModel) UpsertContract(ctx context.Context, contract *FunctionContract) error {
	// ExecutionState empty values are normalized to bound (spec.ExecutionStateBound): column default
	// default:'bound' makes a zero value persist as bound; without normalization, a zero-value re-registration and a
	// stored bound row are never equal in contractSemanticallyEqual (T6 includes it), breaking
	// "skip write on unchanged content". Explicit unbound (uploaded material) and flips
	// (T6 auto-bind) are unaffected.
	if strings.TrimSpace(contract.ExecutionState) == "" {
		contract.ExecutionState = "bound"
	}
	db := dbctx.Resolve(ctx, m.db).WithContext(ctx)
	var existing FunctionContract
	err := db.Unscoped().Where("game_id = ? AND env = ? AND function_id = ?",
		contract.GameID, contract.Env, contract.FunctionID).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return db.Create(contract).Error
	}
	if err != nil {
		return err
	}
	// Skip writes when content is unchanged: agent restart / SDK reconnect re-registration is routine;
	// blind Save overwrites the whole row and refreshes updated_at — downstream (proposal regeneration,
	// page freshness snapshots) is perturbed by ghosts, making published pages falsely stale.
	// Soft-deleted rows don't count as "unchanged" — re-registration is semantically a resurrection (with DeletedAt reset).
	if existing.DeletedAt.Time.IsZero() && contractSemanticallyEqual(&existing, contract) {
		return nil
	}
	contract.ID = existing.ID
	contract.CreatedAt = existing.CreatedAt
	contract.DeletedAt = gorm.DeletedAt{}
	return db.Save(contract).Error
}

// ContractSemanticallyEqual exposes UpsertContract's "content unchanged" criterion:
// the version-history write path (B2) reuses the same function so "skip write" and "skip history" never drift.
func ContractSemanticallyEqual(a, b *FunctionContract) bool {
	return contractSemanticallyEqual(a, b)
}

// contractSemanticallyEqual compares all contract fields (including display-layer Summary/
// Description/Tags — copy changes must be written; the e2e contract chain relies on the proposal
// reflecting new copy); schemas use canonical JSON (key order / whitespace differences don't count as
// changes — six-language SDKs serialize the same schema to different bytes); JSONMap uses
// zero-value normalization (nil == {required:false}). Diagnostics are a registration-time
// QA snapshot; rotation isn't a contract change and doesn't participate. ExecutionState participates
// (D2/T6): an execution-state flip (unbound->bound auto-bind) must be persisted and cannot be
// skipped as "unchanged" — but it is excluded from the digest by json:"-", so flips
// don't disturb downstream freshness/proposals.
func contractSemanticallyEqual(a, b *FunctionContract) bool {
	if a == nil || b == nil {
		return false
	}
	return a.Version == b.Version &&
		a.Enabled == b.Enabled &&
		a.Deprecated == b.Deprecated &&
		a.ExecutionState == b.ExecutionState &&
		a.ResourceKey == b.ResourceKey &&
		a.OperationKey == b.OperationKey &&
		a.Capability == b.Capability &&
		a.Execution == b.Execution &&
		a.TimeoutMs == b.TimeoutMs &&
		a.Risk == b.Risk &&
		strings.TrimSpace(a.Permission) == strings.TrimSpace(b.Permission) &&
		a.Source == b.Source &&
		jsonMapEqual(a.Approval, b.Approval) &&
		jsonMapEqual(a.Summary, b.Summary) &&
		jsonMapEqual(a.Description, b.Description) &&
		bytes.Equal(canonicalJSON(a.Tags), canonicalJSON(b.Tags)) &&
		bytes.Equal(canonicalJSON(a.InputSchema), canonicalJSON(b.InputSchema)) &&
		bytes.Equal(canonicalJSON(a.OutputSchema), canonicalJSON(b.OutputSchema))
}

// canonicalJSON reorders keys lexicographically after parsing then re-serializes — semantically identical
// JSON with different byte shapes (each of six SDKs serializes differently) compares equal.
func canonicalJSON(raw JSON) []byte {
	if len(raw) == 0 {
		return nil
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		return []byte(raw)
	}
	// v comes from json.Unmarshal with only JSON primitives, so Marshal always succeeds; the err branch
	// (fallback to original bytes) was dead code and removed.
	out, _ := json.Marshal(v)
	return out
}

// jsonMapEqual compares datatypes.JSONMap: nil / empty / zero values (false, "") are equivalent.
// Registration produces nil and {required:false,policyKey:""} for Approval's zero value on different paths;
// the two shapes are semantically identical and shouldn't trigger a rewrite.
func jsonMapEqual(a, b datatypes.JSONMap) bool {
	na, nb := normalizeJSONMap(a), normalizeJSONMap(b)
	if len(na) != len(nb) {
		return false
	}
	if len(na) == 0 {
		return true
	}
	return bytes.Equal(canonicalJSON(mustMarshalMap(na)), canonicalJSON(mustMarshalMap(nb)))
}

// normalizeJSONMap drops zero-value entries (false/empty string); nil returns an empty map.
func normalizeJSONMap(m datatypes.JSONMap) datatypes.JSONMap {
	out := datatypes.JSONMap{}
	for k, v := range m {
		switch tv := v.(type) {
		case bool:
			if !tv {
				continue
			}
		case string:
			if strings.TrimSpace(tv) == "" {
				continue
			}
		}
		out[k] = v
	}
	return out
}

func mustMarshalMap(m datatypes.JSONMap) JSON {
	b, _ := json.Marshal(m)
	return JSON(b)
}

// FindByScopeAndFunctionID fetches a contract by scope and function ID.
func (m *FunctionContractModel) FindByScopeAndFunctionID(ctx context.Context, gameID, env, functionID string) (*FunctionContract, error) {
	var contract FunctionContract
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND TRIM(function_id) = ?", gameID, env, strings.TrimSpace(functionID)).
		First(&contract).Error; err != nil {
		return nil, err
	}
	return &contract, nil
}

// ListByScope lists all contracts in a scope.
func (m *FunctionContractModel) ListByScope(ctx context.Context, gameID, env string) ([]*FunctionContract, error) {
	var contracts []*FunctionContract
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ?", gameID, env).
		Order("function_id").
		Find(&contracts).Error; err != nil {
		return nil, err
	}
	return contracts, nil
}

// ListByResourceKey lists contracts for a resource.
func (m *FunctionContractModel) ListByResourceKey(ctx context.Context, gameID, env, resourceKey string) ([]*FunctionContract, error) {
	var contracts []*FunctionContract
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND resource_key = ?", gameID, env, resourceKey).
		Order("function_id").
		Find(&contracts).Error; err != nil {
		return nil, err
	}
	return contracts, nil
}

// DeleteByScopeAndFunctionID removes a contract.
func (m *FunctionContractModel) DeleteByScopeAndFunctionID(ctx context.Context, gameID, env, functionID string) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND function_id = ?", gameID, env, functionID).
		Delete(&FunctionContract{}).Error
}

// MarkRemovalPending marks the removal grace start (called when a function disappears from registration).
// Returns whether a row was marked — false when the row is gone (the caller takes the immediate-delete path
// with no object). Re-marking an already pending row refreshes the timestamp: consecutive absences count only as the
// latest one, and grace runs from the last disappearance. Uses UpdateColumn, not Update: gorm's Update
// automatically touches updated_at, while computeDigest serializes the whole row including
// updated_at — a touch would make the first proposal rebuild within grace misjudge "contract changed" and knock
// an accepted proposal back to pending (undercutting grace's "zero version noise" goal).
func (m *FunctionContractModel) MarkRemovalPending(ctx context.Context, gameID, env, functionID string) (bool, error) {
	res := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&FunctionContract{}).
		Where("game_id = ? AND env = ? AND function_id = ?", gameID, env, functionID).
		UpdateColumn("removal_pending_at", time.Now())
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ClearRemovalPending clears the mark (re-registration during grace). Without a pending row it's a zero-cost
// no-op (WHERE guards); the UpdateColumn rationale matches MarkRemovalPending.
func (m *FunctionContractModel) ClearRemovalPending(ctx context.Context, gameID, env, functionID string) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&FunctionContract{}).
		Where("game_id = ? AND env = ? AND function_id = ? AND removal_pending_at IS NOT NULL", gameID, env, functionID).
		UpdateColumn("removal_pending_at", nil).Error
}

// ListExpiredPendingRemovals lists pending rows whose grace expired (sweeper candidates).
// With limit>0 it truncates oldest removal_pending_at first (the sweeper claims in batches; leftovers
// continue next round — not-yet-due rows shouldn't exhaust a round's budget); limit<=0 means unlimited.
func (m *FunctionContractModel) ListExpiredPendingRemovals(ctx context.Context, cutoff time.Time, limit int) ([]*FunctionContract, error) {
	q := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("removal_pending_at IS NOT NULL AND removal_pending_at < ?", cutoff).
		Order("removal_pending_at ASC")
	if limit > 0 {
		q = q.Limit(limit)
	}
	var rows []*FunctionContract
	err := q.Find(&rows).Error
	return rows, err
}

// DeleteIfRemovalPending deletes only if the row is still pending.
// This is atomic claiming for HA multi-instance cleanup: when two instances finalize the same row only one
// DELETE hits (the other skips with RowsAffected=0), so removed history isn't double-written;
// same as the re-registration race: re-registration within grace clears pending, so a conditional delete misses and a
// just-returned function isn't accidentally deleted.
func (m *FunctionContractModel) DeleteIfRemovalPending(ctx context.Context, gameID, env, functionID string) (bool, error) {
	res := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND function_id = ? AND removal_pending_at IS NOT NULL", gameID, env, functionID).
		Delete(&FunctionContract{})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ResourceCapabilityModel wraps data access for resource capabilities.
type ResourceCapabilityModel struct {
	db *gorm.DB
}

// NewResourceCapabilityModel creates the helper.
func NewResourceCapabilityModel(db *gorm.DB) *ResourceCapabilityModel {
	return &ResourceCapabilityModel{db: db}
}

// UpsertCapability creates or updates a resource capability.
func (m *ResourceCapabilityModel) UpsertCapability(ctx context.Context, cap *ResourceCapability) error {
	db := dbctx.Resolve(ctx, m.db).WithContext(ctx)
	var existing ResourceCapability
	err := db.Unscoped().Where("game_id = ? AND env = ? AND resource_key = ?",
		cap.GameID, cap.Env, cap.ResourceKey).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return db.Create(cap).Error
	}
	if err != nil {
		return err
	}
	cap.ID = existing.ID
	cap.CreatedAt = existing.CreatedAt
	cap.DeletedAt = gorm.DeletedAt{}
	return db.Save(cap).Error
}

// FindByScopeAndResourceKey fetches by scope and resource key.
func (m *ResourceCapabilityModel) FindByScopeAndResourceKey(ctx context.Context, gameID, env, resourceKey string) (*ResourceCapability, error) {
	var cap ResourceCapability
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND resource_key = ?", gameID, env, resourceKey).
		First(&cap).Error; err != nil {
		return nil, err
	}
	return &cap, nil
}

// ListByScope lists all resource capabilities in a scope.
func (m *ResourceCapabilityModel) ListByScope(ctx context.Context, gameID, env string) ([]*ResourceCapability, error) {
	var caps []*ResourceCapability
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ?", gameID, env).
		Order("resource_key").
		Find(&caps).Error; err != nil {
		return nil, err
	}
	return caps, nil
}

// DeleteByScopeAndResourceKey removes the derived capability when no
// executable contracts remain for the resource in this scope.
func (m *ResourceCapabilityModel) DeleteByScopeAndResourceKey(ctx context.Context, gameID, env, resourceKey string) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND resource_key = ?", gameID, env, resourceKey).
		Delete(&ResourceCapability{}).Error
}

// CapabilitySemanticsModel wraps data access for capability semantics.
type CapabilitySemanticsModel struct {
	db *gorm.DB
}

// NewCapabilitySemanticsModel creates the helper.
func NewCapabilitySemanticsModel(db *gorm.DB) *CapabilitySemanticsModel {
	return &CapabilitySemanticsModel{db: db}
}

// UpsertSemantics creates or updates capability semantics.
//
// Returns changed indicating whether semantically stable content changed. Agent re-registration repeatedly upserts
// the same row with identical content (BUG-031 third symptom): unchanged content must not bump Version or touch
// the row (otherwise unconditional Version+1 feeds the downstream digest projection, pushing a
// fresh proposal snapshot on every reconnect). Only real content changes bump the version and persist.
func (m *CapabilitySemanticsModel) UpsertSemantics(ctx context.Context, sem *CapabilitySemantics) (bool, error) {
	db := dbctx.Resolve(ctx, m.db).WithContext(ctx)
	var existing CapabilitySemantics
	err := db.Unscoped().Where("game_id = ? AND env = ? AND resource_key = ?",
		sem.GameID, sem.Env, sem.ResourceKey).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		sem.Version = 1
		return true, db.Create(sem).Error
	}
	if err != nil {
		return false, err
	}
	if existing.StableContentDigest() == sem.StableContentDigest() {
		// Unchanged content: leave the row as-is (neither Version nor UpdatedAt touched) and backfill the row
		// identity so the caller sees the real persisted state.
		sem.ID = existing.ID
		sem.CreatedAt = existing.CreatedAt
		sem.DeletedAt = existing.DeletedAt
		sem.Version = existing.Version
		sem.UpdatedAt = existing.UpdatedAt
		return false, nil
	}
	sem.ID = existing.ID
	sem.CreatedAt = existing.CreatedAt
	sem.DeletedAt = gorm.DeletedAt{}
	sem.Version = existing.Version + 1
	return true, db.Save(sem).Error
}

// normalizeJSONContent normalizes JSON column content for comparison: byte-order/whitespace drift in jsonb
// read-back isn't a content change (BUG-031's family), so Unmarshal->Marshal yields a stable shape.
func normalizeJSONContent(raw JSON) interface{} {
	if len(raw) == 0 {
		return nil
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		// Invalid JSON (shouldn't occur): compare raw bytes, don't mask bad data.
		return string(raw)
	}
	return v
}

// stripVolatileKeys recursively strips lifecycle keys (updatedAt/updatedBy) from the JSON tree.
// Provenance entries refresh timestamps on each rebuild (normalizer/provenance.go:75/85/103/180
// `UpdatedAt: time.Now()`); these are "when written" row metadata, not semantic content, and must
// be stripped before comparison (BUG-031 fourth symptom: embedded timestamps keep digest unequal,
// pushing a version on every reconnect/rebuild).
func stripVolatileKeys(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		for k, child := range t {
			if k == "updatedAt" || k == "updatedBy" {
				delete(t, k)
				continue
			}
			t[k] = stripVolatileKeys(child)
		}
		return t
	case []interface{}:
		for i, child := range t {
			t[i] = stripVolatileKeys(child)
		}
		return t
	default:
		return v
	}
}

// normalizeProvenance = normalizeJSONContent + strip lifecycle keys inside Provenance; an entry's
// substantive content (field/value/source/status/confidence/sourceDigest)
// is fully retained for change detection.
func normalizeProvenance(raw JSON) interface{} {
	return stripVolatileKeys(normalizeJSONContent(raw))
}

// StableContentDigest returns a digest of semantically **stable content**, stripping row-lifecycle
// metadata like ID/timestamps/UpdatedBy/Version. Version is a row counter (older code incremented it even
// with no content change), not semantic content, and must never affect comparison; semantic changes are
// necessarily reflected in other projected fields. The service layer's semanticsComparableDigest delegates here.
func (sem *CapabilitySemantics) StableContentDigest() string {
	payload, err := json.Marshal(struct {
		IdentityField     string
		IdentityFieldType string
		IdentityPath      string
		CollectionQueryID uint
		CollectionPath    string
		PageFieldName     string
		PageSizeFieldName string
		ItemsFieldName    string
		TotalFieldName    string
		ItemQueryID       uint
		ItemPath          string
		CreateID          uint
		UpdateID          uint
		DeleteID          uint
		Actions           interface{}
		Tasks             interface{}
		Reports           interface{}
		Source            string
		SourceDigest      string
		Diagnostics       interface{}
		Provenance        interface{}
		Conflicts         interface{}
	}{
		IdentityField:     sem.IdentityField,
		IdentityFieldType: sem.IdentityFieldType,
		IdentityPath:      sem.IdentityPath,
		CollectionQueryID: sem.CollectionQueryID,
		CollectionPath:    sem.CollectionPath,
		PageFieldName:     sem.PageFieldName,
		PageSizeFieldName: sem.PageSizeFieldName,
		ItemsFieldName:    sem.ItemsFieldName,
		TotalFieldName:    sem.TotalFieldName,
		ItemQueryID:       sem.ItemQueryID,
		ItemPath:          sem.ItemPath,
		CreateID:          sem.CreateID,
		UpdateID:          sem.UpdateID,
		DeleteID:          sem.DeleteID,
		Actions:           normalizeJSONContent(sem.Actions),
		Tasks:             normalizeJSONContent(sem.Tasks),
		Reports:           normalizeJSONContent(sem.Reports),
		Source:            sem.Source,
		SourceDigest:      sem.SourceDigest,
		Diagnostics:       normalizeJSONContent(sem.Diagnostics),
		Provenance:        normalizeProvenance(sem.Provenance),
		Conflicts:         normalizeJSONContent(sem.Conflicts),
	})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// FindByScopeAndResourceKey fetches by scope and resource key.
func (m *CapabilitySemanticsModel) FindByScopeAndResourceKey(ctx context.Context, gameID, env, resourceKey string) (*CapabilitySemantics, error) {
	var sem CapabilitySemantics
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND resource_key = ?", gameID, env, resourceKey).
		First(&sem).Error; err != nil {
		return nil, err
	}
	return &sem, nil
}

// ListByScope lists all capability semantics in a scope.
func (m *CapabilitySemanticsModel) ListByScope(ctx context.Context, gameID, env string) ([]*CapabilitySemantics, error) {
	var sems []*CapabilitySemantics
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ?", gameID, env).
		Order("resource_key").
		Find(&sems).Error; err != nil {
		return nil, err
	}
	return sems, nil
}

// Update updates a capability semantics record.
func (m *CapabilitySemanticsModel) Update(ctx context.Context, sem *CapabilitySemantics) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Save(sem).Error
}

// DeleteByScopeAndResourceKey removes the current semantic aggregate when
// the resource has no remaining contracts. It keeps the aggregate row soft
// deleted so a subsequent rebuild restores the same ID and its version history.
func (m *CapabilitySemanticsModel) DeleteByScopeAndResourceKey(ctx context.Context, gameID, env, resourceKey string) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND resource_key = ?", gameID, env, resourceKey).
		Delete(&CapabilitySemantics{}).Error
}

// CapabilitySemanticVersionModel wraps data access for semantic versions.
type CapabilitySemanticVersionModel struct {
	db *gorm.DB
}

// NewCapabilitySemanticVersionModel creates the helper.
func NewCapabilitySemanticVersionModel(db *gorm.DB) *CapabilitySemanticVersionModel {
	return &CapabilitySemanticVersionModel{db: db}
}

// CreateVersion creates a new semantic version record.
func (m *CapabilitySemanticVersionModel) CreateVersion(ctx context.Context, ver *CapabilitySemanticVersion) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Create(ver).Error
}

// ListBySemanticsID lists versions for a semantics.
func (m *CapabilitySemanticVersionModel) ListBySemanticsID(ctx context.Context, semanticsID uint) ([]*CapabilitySemanticVersion, error) {
	var vers []*CapabilitySemanticVersion
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("semantics_id = ?", semanticsID).
		Order("version DESC").
		Find(&vers).Error; err != nil {
		return nil, err
	}
	return vers, nil
}

// ListBySemanticsIDPaged returns one newest-first page of semantic versions
// plus the total row count, so catalog detail views never materialize the
// full history (automated re-registrations can accumulate thousands of rows).
func (m *CapabilitySemanticVersionModel) ListBySemanticsIDPaged(ctx context.Context, semanticsID uint, limit, offset int) ([]*CapabilitySemanticVersion, int64, error) {
	db := dbctx.Resolve(ctx, m.db).WithContext(ctx)
	var total int64
	if err := db.Model(&CapabilitySemanticVersion{}).
		Where("semantics_id = ?", semanticsID).
		Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var vers []*CapabilitySemanticVersion
	if err := db.Where("semantics_id = ?", semanticsID).
		Order("version DESC").
		Limit(limit).
		Offset(offset).
		Find(&vers).Error; err != nil {
		return nil, 0, err
	}
	return vers, total, nil
}
