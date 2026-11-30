package model

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// DeployPackage is an ops deployment package repository entry (OPS-004). Metadata domain table (single DB/meta).
// Build artifacts live in object storage (ObjectKey); size and checksum are computed server-side at upload time.
type DeployPackage struct {
	ID          uint   `gorm:"primaryKey"`
	PackageID   string `gorm:"size:64;uniqueIndex;not null"`
	Name        string `gorm:"size:128;index"`
	Version     string `gorm:"size:64"`
	GameID      string `gorm:"size:64;index"`
	Env         string `gorm:"size:64;index"`
	Role        string `gorm:"size:64;index"` // target role (game-server|agent|...)
	ObjectKey   string `gorm:"size:512"`
	Size        int64
	Checksum    string `gorm:"size:64"` // sha256 hex
	ContentType string `gorm:"size:128"`
	CreatedBy   string `gorm:"size:64"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TableName returns the table name.
func (DeployPackage) TableName() string { return "deploy_packages" }

// Deployment is an ops release ticket (OPS-004).
type Deployment struct {
	ID            uint   `gorm:"primaryKey"`
	DeploymentID  string `gorm:"size:64;uniqueIndex;not null"`
	PackageID     string `gorm:"size:64;index;not null"`
	Name          string `gorm:"size:128"`
	GameID        string `gorm:"size:64;index"`
	Env           string `gorm:"size:64;index"`
	Role          string `gorm:"size:64;index"`
	ProcessName   string `gorm:"size:128"` // managed process name on the agent side
	BatchPercent  int    `gorm:"default:100"`
	BatchCount    int    `gorm:"default:1"`
	State         string `gorm:"size:32;index"`
	TargetIDsJSON JSON   `gorm:"type:json"` // []string target agent ids
	TargetsJSON   JSON   `gorm:"type:json"` // []DeploymentTarget batched snapshot
	PausedReason  string `gorm:"type:text"`
	CreatedBy     string `gorm:"size:64"`
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// TableName returns the table name.
func (Deployment) TableName() string { return "deployments" }

// DeploymentTarget is the execution state of a single target machine in a release ticket (stored in TargetIDsJSON/
// TargetsJSON).
type DeploymentTarget struct {
	AgentID        string `json:"agentId"`
	Batch          int    `json:"batch"`
	State          string `json:"state"` // pending|deploying|healthy|failed|skipped|rolled_back
	Message        string `json:"message,omitempty"`
	OldFingerprint string `json:"oldFingerprint,omitempty"`
	NewFingerprint string `json:"newFingerprint,omitempty"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
}

// Deployment state machine.
const (
	DeploymentStateDraft          = "draft"
	DeploymentStateDeploying      = "deploying"
	DeploymentStatePaused         = "paused"
	DeploymentStateComplete       = "complete"
	DeploymentStateFailed         = "failed"
	DeploymentStateRolledBack     = "rolled_back"
	DeploymentStateRollbackFailed = "rollback_failed"
)

// DeploymentTarget state machine.
const (
	DeploymentTargetPending    = "pending"
	DeploymentTargetDeploying  = "deploying"
	DeploymentTargetHealthy    = "healthy"
	DeploymentTargetFailed     = "failed"
	DeploymentTargetSkipped    = "skipped"
	DeploymentTargetRolledBack = "rolled_back"
)

// DeploymentModel provides release ticket CRUD.
type DeploymentModel struct {
	db *gorm.DB
}

// NewDeploymentModel constructs a DeploymentModel.
func NewDeploymentModel(db *gorm.DB) *DeploymentModel {
	return &DeploymentModel{db: db}
}

// Create inserts a row.
func (m *DeploymentModel) Create(ctx context.Context, d *Deployment) error {
	return m.db.WithContext(ctx).Create(d).Error
}

// Update writes back all fields.
func (m *DeploymentModel) Update(ctx context.Context, d *Deployment) error {
	return m.db.WithContext(ctx).Save(d).Error
}

// CompareAndSwapState atomically updates to to only when the current state == from (including a full row write-back).
// Returns (success, current row). Used by Start to guard against non-atomic read-modify-write races on draft→deploying.
func (m *DeploymentModel) CompareAndSwapState(ctx context.Context, id, from, to string) (bool, *Deployment, error) {
	var d Deployment
	err := m.db.WithContext(ctx).Where("deployment_id = ? AND state = ?", id, from).First(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	d.State = to
	d.UpdatedAt = time.Now()
	res := m.db.WithContext(ctx).Model(&d).Where("deployment_id = ? AND state = ?", id, from).
		Updates(map[string]any{"state": to, "updated_at": d.UpdatedAt})
	if res.Error != nil {
		return false, nil, res.Error
	}
	if res.RowsAffected == 0 {
		// A concurrent Start already moved state: CAS failed, no full row to read back.
		return false, nil, nil
	}
	// Read back the whole row (including targets etc.) so orchestration can continue.
	row, err := m.FindByID(ctx, id)
	if err != nil {
		return false, nil, err
	}
	return true, row, nil
}

// FindByID queries by deployment id.
func (m *DeploymentModel) FindByID(ctx context.Context, id string) (*Deployment, error) {
	var d Deployment
	if err := m.db.WithContext(ctx).Where("deployment_id = ?", id).First(&d).Error; err != nil {
		return nil, err
	}
	return &d, nil
}

// List returns the most recent limit rows.
func (m *DeploymentModel) List(ctx context.Context, limit int) ([]Deployment, error) {
	var ds []Deployment
	q := m.db.WithContext(ctx).Order("created_at DESC")
	if limit > 0 {
		q = q.Limit(limit)
	}
	if err := q.Find(&ds).Error; err != nil {
		return nil, err
	}
	return ds, nil
}

// DeployPackageModel provides package repository CRUD.
type DeployPackageModel struct {
	db *gorm.DB
}

// NewDeployPackageModel constructs a DeployPackageModel.
func NewDeployPackageModel(db *gorm.DB) *DeployPackageModel {
	return &DeployPackageModel{db: db}
}

// Create inserts a row.
func (m *DeployPackageModel) Create(ctx context.Context, p *DeployPackage) error {
	return m.db.WithContext(ctx).Create(p).Error
}

// FindByID queries by package id.
func (m *DeployPackageModel) FindByID(ctx context.Context, id string) (*DeployPackage, error) {
	var p DeployPackage
	if err := m.db.WithContext(ctx).Where("package_id = ?", id).First(&p).Error; err != nil {
		return nil, err
	}
	return &p, nil
}

// List returns the most recent limit rows.
func (m *DeployPackageModel) List(ctx context.Context, limit int) ([]DeployPackage, error) {
	var ps []DeployPackage
	q := m.db.WithContext(ctx).Order("created_at DESC")
	if limit > 0 {
		q = q.Limit(limit)
	}
	if err := q.Find(&ps).Error; err != nil {
		return nil, err
	}
	return ps, nil
}
