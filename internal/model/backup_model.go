package model

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

// BackupModel provides CRUD helpers for backups.
type BackupModel struct {
	db *gorm.DB
}

// NewBackupModel creates a new helper.
func NewBackupModel(db *gorm.DB) *BackupModel {
	return &BackupModel{db: db}
}

// ListBackupsOptions controls list filtering. When GameID/Env are set, filter by ownership columns per OPS-008
// (game-scope console sees only backups in its own scope; platform-level lists pass no scope and see everything).
type ListBackupsOptions struct {
	PaginationOptions
	Type   string
	GameID string
	Env    string
}

// Create inserts a new backup entry.
func (m *BackupModel) Create(ctx context.Context, backup *Backup) error {
	return m.db.WithContext(ctx).Create(backup).Error
}

// FindByID fetches a backup.
func (m *BackupModel) FindByID(ctx context.Context, id uint) (*Backup, error) {
	var backup Backup
	if err := m.db.WithContext(ctx).First(&backup, id).Error; err != nil {
		return nil, err
	}
	return &backup, nil
}

// FindByBackupID fetches a backup via its stable backup_id.
func (m *BackupModel) FindByBackupID(ctx context.Context, backupID string) (*Backup, error) {
	trimmed := strings.TrimSpace(backupID)
	if trimmed == "" {
		return nil, errors.New("backup id is required")
	}

	var backup Backup
	if err := m.db.WithContext(ctx).
		Where("backup_id = ?", trimmed).
		First(&backup).Error; err != nil {
		return nil, err
	}
	return &backup, nil
}

// UpdateByBackupID updates fields by backup_id.
func (m *BackupModel) UpdateByBackupID(ctx context.Context, backupID string, updates map[string]interface{}) error {
	return m.db.WithContext(ctx).
		Model(&Backup{}).
		Where("backup_id = ?", strings.TrimSpace(backupID)).
		Updates(updates).Error
}

// Delete removes a backup.
func (m *BackupModel) Delete(ctx context.Context, id uint) error {
	return m.db.WithContext(ctx).Delete(&Backup{}, id).Error
}

// DeleteByBackupID removes a backup using backup_id.
func (m *BackupModel) DeleteByBackupID(ctx context.Context, backupID string) error {
	trimmed := strings.TrimSpace(backupID)
	if trimmed == "" {
		return errors.New("backup id is required")
	}

	return m.db.WithContext(ctx).Where("backup_id = ?", trimmed).Delete(&Backup{}).Error
}

// FindActiveByIdempotencyKey fetches the active backup by idempotency key (AUD-053): pending/
// succeeded count as active (retries reuse it); failed does not (a retry after failure should create a new backup).
// At most one active row per key (guaranteed by the unique idempotency key index plus conflict fallback on Create).
func (m *BackupModel) FindActiveByIdempotencyKey(ctx context.Context, key string) (*Backup, error) {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return nil, errors.New("idempotency key is required")
	}
	var backup Backup
	if err := m.db.WithContext(ctx).
		Where("idempotency_key = ? AND status IN ?", trimmed, []string{"pending", "succeeded"}).
		Order("created_at DESC").
		First(&backup).Error; err != nil {
		return nil, err
	}
	return &backup, nil
}

// ReleaseIdempotencyKey frees the idempotency key of failed rows with the same key (AUD-053): after a failure,
// a retry with the same key must create a new row, so the unique index must not block it - release the old row's key before inserting.
// Only failed rows are touched; concurrent double releases are harmless (the second one is a no-op).
func (m *BackupModel) ReleaseIdempotencyKey(ctx context.Context, key string) error {
	return m.db.WithContext(ctx).Model(&Backup{}).
		Where("idempotency_key = ? AND status = ?", strings.TrimSpace(key), "failed").
		Update("idempotency_key", nil).Error
}

// FindRecentDuplicateByNameType finds an active backup with the same name and type within the time window (AUD-053
// double-click fallback when the client has no idempotency key: two consecutive submissions of the same full backup create only one).
func (m *BackupModel) FindRecentDuplicateByNameType(ctx context.Context, name, backupType string, window time.Duration) (*Backup, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, errors.New("backup name is required")
	}
	var backup Backup
	if err := m.db.WithContext(ctx).
		Where("name = ? AND type = ? AND status IN ? AND created_at >= ?",
			trimmed, backupType, []string{"pending", "succeeded"}, time.Now().Add(-window)).
		Order("created_at DESC").
		First(&backup).Error; err != nil {
		return nil, err
	}
	return &backup, nil
}

// List returns paginated backups.
func (m *BackupModel) List(ctx context.Context, opts ListBackupsOptions) ([]Backup, int64, error) {
	opts.Normalize()

	var (
		backups []Backup
		total   int64
	)

	query := m.db.WithContext(ctx).Model(&Backup{})
	if opts.Type != "" {
		query = query.Where("type = ?", opts.Type)
	}
	if opts.GameID != "" {
		query = query.Where("game_id = ?", opts.GameID)
	}
	if opts.Env != "" {
		query = query.Where("env = ?", opts.Env)
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := query.Order("created_at DESC").
		Offset(opts.Offset()).
		Limit(opts.PageSize).
		Find(&backups).Error; err != nil {
		return nil, 0, err
	}
	return backups, total, nil
}
