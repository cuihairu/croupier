package model

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// ProvisionRun is a cloud resource provisioning run record (OPS-001). Metadata domain table (single DB/meta).
// Sensitive fields (BootstrapToken) are not persisted - the input snapshot stores only non-sensitive parts.
type ProvisionRun struct {
	ID           uint   `gorm:"primaryKey"`
	RunID        string `gorm:"size:64;uniqueIndex;not null"`
	Provider     string `gorm:"size:32;index;not null"`
	Region       string `gorm:"size:64;index"`
	GameID       string `gorm:"size:64;index"`
	Env          string `gorm:"size:32;index"`
	Policy       string `gorm:"size:16"`
	Count        int
	SpecJSON     JSON   `gorm:"type:json"`
	State        string `gorm:"size:32;index"`
	OutputsJSON  JSON   `gorm:"type:json"`
	AgentIDsJSON JSON   `gorm:"type:json"`
	ApprovalID   string `gorm:"size:64"`
	// DestroyApprovalID is the approval record id for a workflow-mode destroy request (OPS-003
	// migration 0054 added the column; empty on existing rows = no destroy approval requested, behavior unchanged).
	DestroyApprovalID string `gorm:"size:64"`
	LabelsJSON        JSON   `gorm:"type:json"`
	// CloudInitExtra is a custom snippet appended to cloud-init (migration 0055 added the column;
	// empty on existing rows = not provided, behavior unchanged). Non-sensitive, safe to persist.
	CloudInitExtra string `gorm:"type:text"`
	ErrorMsg       string `gorm:"type:text"`
	RequestedBy    string `gorm:"size:64"`
	// DestroyProtected is the data-disk guardrail (OPS-002): true rejects automatic destruction (migration
	// 0053 added the column; existing rows default to false = no guardrail, behavior unchanged).
	DestroyProtected bool `gorm:"default:false"`
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// TableName returns the table name.
func (ProvisionRun) TableName() string { return "provision_runs" }

// ProvisionRunModel provides provisioning run CRUD.
type ProvisionRunModel struct {
	db *gorm.DB
}

// NewProvisionRunModel constructs a CRUD helper.
func NewProvisionRunModel(db *gorm.DB) *ProvisionRunModel {
	return &ProvisionRunModel{db: db}
}

// Create inserts a run record.
func (m *ProvisionRunModel) Create(ctx context.Context, run *ProvisionRun) error {
	return m.db.WithContext(ctx).Create(run).Error
}

// Update locates the existing row by business key run_id and writes back all fields (AUD-019).
//
// run is often remapped from provision.Run (see svc.runToModel), which has no numeric
// primary key field, so the converted ID is always zero - a direct Save would degenerate into INSERT and trigger a run_id
// unique key conflict. Resolve the existing row's primary key by run_id first, then write back; if the row does not exist, return
// gorm.ErrRecordNotFound (caller semantics: update an already created/read run, never an implicit insert).
func (m *ProvisionRunModel) Update(ctx context.Context, run *ProvisionRun) error {
	var existing ProvisionRun
	if err := m.db.WithContext(ctx).
		Select("id").
		Where("run_id = ?", run.RunID).
		First(&existing).Error; err != nil {
		return err
	}
	row := *run
	row.ID = existing.ID
	return m.db.WithContext(ctx).Save(&row).Error
}

// CompareAndSwapState atomically updates to to only when the current state == from (including a full row read-back).
// Returns (success, current row). Used for the pending→applying state gate (#661).
func (m *ProvisionRunModel) CompareAndSwapState(ctx context.Context, runID, from, to string) (bool, *ProvisionRun, error) {
	res := m.db.WithContext(ctx).Model(&ProvisionRun{}).
		Where("run_id = ? AND state = ?", runID, from).
		Update("state", to)
	if res.Error != nil {
		return false, nil, res.Error
	}
	if res.RowsAffected == 0 {
		// Concurrency already moved state: read back the current row for the caller to decide/report an error (with the latest state).
		cur, err := m.FindByRunID(ctx, runID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return false, nil, nil
			}
			return false, nil, err
		}
		return false, cur, nil
	}
	run, err := m.FindByRunID(ctx, runID)
	if err != nil {
		return false, nil, err
	}
	return true, run, nil
}

// FindByRunID queries by run id.
func (m *ProvisionRunModel) FindByRunID(ctx context.Context, runID string) (*ProvisionRun, error) {
	var run ProvisionRun
	if err := m.db.WithContext(ctx).Where("run_id = ?", runID).First(&run).Error; err != nil {
		return nil, err
	}
	return &run, nil
}

// List returns the most recent limit rows (ordered by CreatedAt desc).
func (m *ProvisionRunModel) List(ctx context.Context, limit int) ([]ProvisionRun, error) {
	var runs []ProvisionRun
	q := m.db.WithContext(ctx).Order("created_at DESC")
	if limit > 0 {
		q = q.Limit(limit)
	}
	if err := q.Find(&runs).Error; err != nil {
		return nil, err
	}
	return runs, nil
}

// ListAdoptedScope lists adopted runs for the given scope (ordered by CreatedAt desc).
// Scope conditions must be pushed down into SQL, to avoid filtering in memory after a full-table/global limit which can miss earlier target records.
func (m *ProvisionRunModel) ListAdoptedScope(ctx context.Context, gameID, env string, limit int) ([]ProvisionRun, error) {
	var runs []ProvisionRun
	q := m.db.WithContext(ctx).
		Where("state = ?", "adopted").
		Order("created_at DESC")
	if gameID != "" {
		q = q.Where("game_id = ?", gameID)
	}
	if env != "" {
		q = q.Where("env = ?", env)
	}
	if limit > 0 {
		q = q.Limit(limit)
	}
	if err := q.Find(&runs).Error; err != nil {
		return nil, err
	}
	return runs, nil
}
