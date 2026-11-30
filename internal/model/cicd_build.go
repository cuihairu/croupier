package model

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// CicdBuild is a record of one external CI build (packaging) (OPEN-ISSUES #58).
// Rows come from two sources: (1) admin-triggered/fetched via a provider
// (triggered_by=api); (2) external system webhook status writeback
// (triggered_by=webhook). ExternalID is the provider-side build identifier
// (jenkins queue/build URL, gitlab pipeline id, gh run id, generic custom id),
// and (integration_id, external_id) is unique — making duplicate webhook
// deliveries idempotent.
type CicdBuild struct {
	gorm.Model
	GameID string `gorm:"size:64;index:idx_cicd_build_scope,priority:1"`
	Env    string `gorm:"size:64;index:idx_cicd_build_scope,priority:2"`

	IntegrationID uint   `gorm:"index;uniqueIndex:uniq_cicd_build_ext,priority:1"`
	ExternalID    string `gorm:"size:255;uniqueIndex:uniq_cicd_build_ext,priority:2"`
	Kind          string `gorm:"size:32;index"` // snapshot of provider type (still identifiable after integration deletion)

	// Pipeline identifier (jenkins job / gitlab ref name / gh workflow file / custom)
	Pipeline string `gorm:"size:255;index"`

	// queued|running|success|failed|cancelled|unknown (internal/cicd status closed set)
	Status      string `gorm:"size:32;index"`
	TriggeredBy string `gorm:"size:16"` // api|webhook
	Version     string `gorm:"size:64;index"`
	WebURL      string `gorm:"size:512"`

	ArtifactURL      string `gorm:"size:512"`
	ArtifactChecksum string `gorm:"size:128"`

	StartedAt  *time.Time
	FinishedAt *time.Time

	Raw datatypes.JSONMap `gorm:"type:json"` // raw webhook/provider fields retained for troubleshooting
}

func (CicdBuild) TableName() string { return "cicd_builds" }

// Build status closed set.
const (
	CicdBuildQueued    = "queued"
	CicdBuildRunning   = "running"
	CicdBuildSuccess   = "success"
	CicdBuildFailed    = "failed"
	CicdBuildCancelled = "cancelled"
	CicdBuildUnknown   = "unknown"
)

// NormalizeCicdBuildStatus normalizes any input to the status closed set (unrecognized -> unknown).
func NormalizeCicdBuildStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case CicdBuildQueued, "pending", "created", "waiting", "waiting_for_resource", "preparing", "queued_or_running":
		return CicdBuildQueued
	case CicdBuildRunning, "in_progress", "building":
		return CicdBuildRunning
	case CicdBuildSuccess, "succeeded", "ok", "passed", "done", "complete", "completed_ok":
		return CicdBuildSuccess
	case CicdBuildFailed, "failure", "error", "errored", "unstable":
		return CicdBuildFailed
	case CicdBuildCancelled, "canceled", "aborted", "skipped":
		return CicdBuildCancelled
	default:
		return CicdBuildUnknown
	}
}

// ValidateCicdWebhook validates webhook writeback requirements: externalId must
// be present (idempotency key), and status normalized must not be an
// unknown-only empty string.
func ValidateCicdWebhook(pipeline, externalID, status string) (string, error) {
	if strings.TrimSpace(externalID) == "" {
		return "", errors.New("externalId 不能为空")
	}
	if len(externalID) > 255 {
		return "", errors.New("externalId 过长（≤255）")
	}
	norm := NormalizeCicdBuildStatus(status)
	return norm, nil
}

type CicdBuildModel struct {
	db *gorm.DB
}

func NewCicdBuildModel(db *gorm.DB) *CicdBuildModel {
	return &CicdBuildModel{db: db}
}

// UpsertByExternalKey writes idempotently by (integration_id, external_id):
// if the row exists it updates status/URL/artifact/timestamps and Raw,
// otherwise it creates the row. Returns the row ID.
func (m *CicdBuildModel) UpsertByExternalKey(ctx context.Context, in *CicdBuild) (uint, error) {
	db := dbctx.Resolve(ctx, m.db).WithContext(ctx)
	var existing CicdBuild
	err := db.Where("integration_id = ? AND external_id = ?", in.IntegrationID, in.ExternalID).
		First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if err := db.Create(in).Error; err != nil {
			return 0, err
		}
		return in.ID, nil
	}
	if err != nil {
		return 0, err
	}
	updates := map[string]interface{}{
		"status":            in.Status,
		"web_url":           in.WebURL,
		"artifact_url":      in.ArtifactURL,
		"artifact_checksum": in.ArtifactChecksum,
		"raw":               in.Raw,
	}
	if in.StartedAt != nil {
		updates["started_at"] = in.StartedAt
	}
	if in.FinishedAt != nil {
		updates["finished_at"] = in.FinishedAt
	}
	if err := db.Model(&existing).Updates(updates).Error; err != nil {
		return 0, err
	}
	return existing.ID, nil
}

type CicdBuildQueryOptions struct {
	GameID        string
	Env           string
	IntegrationID uint
	Kind          string
	Status        string
	Pipeline      string
	Version       string
	Limit         int
	Offset        int
}

// List queries by filter in descending order (newest builds first) with pagination,
// returning rows and total count.
func (m *CicdBuildModel) List(ctx context.Context, opts CicdBuildQueryOptions) ([]CicdBuild, int64, error) {
	db := dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&CicdBuild{})
	if opts.GameID = strings.TrimSpace(opts.GameID); opts.GameID != "" {
		db = db.Where("game_id = ?", opts.GameID)
	}
	if opts.Env = strings.TrimSpace(opts.Env); opts.Env != "" {
		db = db.Where("env = ?", opts.Env)
	}
	if opts.IntegrationID != 0 {
		db = db.Where("integration_id = ?", opts.IntegrationID)
	}
	if opts.Kind = strings.TrimSpace(opts.Kind); opts.Kind != "" {
		db = db.Where("kind = ?", opts.Kind)
	}
	if opts.Status = strings.TrimSpace(opts.Status); opts.Status != "" {
		db = db.Where("status = ?", opts.Status)
	}
	if opts.Pipeline = strings.TrimSpace(opts.Pipeline); opts.Pipeline != "" {
		db = db.Where("pipeline = ?", opts.Pipeline)
	}
	if opts.Version = strings.TrimSpace(opts.Version); opts.Version != "" {
		db = db.Where("version = ?", opts.Version)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	limit := opts.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := opts.Offset
	if offset < 0 {
		offset = 0
	}
	var rows []CicdBuild
	if err := db.Order("id DESC").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// GetByID retrieves a single build record.
func (m *CicdBuildModel) GetByID(ctx context.Context, id uint) (*CicdBuild, error) {
	var row CicdBuild
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).First(&row, id).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// UpdateStatus writes back status and URL/timestamps (shared by RefreshBuild and webhook).
func (m *CicdBuildModel) UpdateStatus(ctx context.Context, id uint, status, webURL string,
	startedAt, finishedAt *time.Time) (*CicdBuild, error) {
	db := dbctx.Resolve(ctx, m.db).WithContext(ctx)
	updates := map[string]interface{}{"status": status}
	if webURL != "" {
		updates["web_url"] = webURL
	}
	if startedAt != nil {
		updates["started_at"] = startedAt
	}
	if finishedAt != nil {
		updates["finished_at"] = finishedAt
	}
	if err := db.Model(&CicdBuild{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		return nil, err
	}
	return m.GetByID(ctx, id)
}

// DeleteByIntegration cascades build-record cleanup when deleting an integration (no foreign key; business-level cascade).
func (m *CicdBuildModel) DeleteByIntegration(ctx context.Context, integrationID uint) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("integration_id = ?", integrationID).Delete(&CicdBuild{}).Error
}
