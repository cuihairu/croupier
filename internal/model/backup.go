package model

import (
	"time"

	"gorm.io/gorm"
)

// Backup stores backup metadata.
type Backup struct {
	gorm.Model
	BackupID     string `gorm:"size:64;uniqueIndex"`
	Name         string `gorm:"size:128"`
	Size         int64
	Type         string `gorm:"size:32"`
	Status       string `gorm:"size:32"`
	Location     string `gorm:"size:255"`
	Checksum     string `gorm:"size:64"`
	ErrorMessage string `gorm:"type:text"`
	CompletedAt  *time.Time

	// OPS-008: game database backup ownership (via the data source registration seen by capture). Platform-level backups
	// (meta DB) leave these three columns empty; SourceID points to db_sources.id (after source deletion SourceName
	// is the fallback so list rows remain readable).
	GameID     string `gorm:"size:64;index:idx_backup_scope,priority:1"`
	Env        string `gorm:"size:64;index:idx_backup_scope,priority:2"`
	SourceID   uint   `gorm:"index:idx_backup_scope,priority:3"`
	SourceName string `gorm:"size:128"`

	// AUD-053 idempotency key: when a client retry/double-click carries the same Idempotency-Key,
	// the pending/succeeded backup with that key is created only once (the later caller reuses the existing row).
	// Pointer column: rows without a key store NULL, and multiple NULLs do not conflict in pg/mysql/sqlite;
	// the unique index covers the concurrent double-write race window (the conflicting writer falls back to the existing row).
	IdempotencyKey *string `gorm:"size:128;uniqueIndex"`
}

func (Backup) TableName() string {
	return "backups"
}
