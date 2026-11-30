package svc

// 0068 backups.idempotency_key column + unique index (AUD-053): add column +
// create index, idempotent, skip when the table is missing; also reproduces
// the legacy DB shape of a "0067-era table (without the column/index)"
// (migration contract: regression tests must reproduce the legacy shape,
// not an AutoMigrate-created new table).
import (
	"context"
	"testing"

	gsqlite "github.com/glebarez/sqlite"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/model"
)

func TestBackupIdempotencyKeyMigration_AddsColumnAndIndexIdempotent(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	ctx := context.Background()

	// Missing table is skipped: no error and no empty shell when backups
	// does not exist.
	require.NoError(t, migrateBackupIdempotencyKey(ctx, sqlDB))
	assert.False(t, db.Migrator().HasTable(&model.Backup{}))

	// Reproduce the legacy DB shape after creating the table: drop the
	// model's new column and index (an AutoMigrate-created table already has
	// both), then run the migration to add them back — this is the real
	// legacy-DB path.
	require.NoError(t, db.AutoMigrate(&model.Backup{}))
	require.NoError(t, db.Migrator().DropIndex(&model.Backup{}, "IdempotencyKey"))
	require.NoError(t, db.Migrator().DropColumn(&model.Backup{}, "IdempotencyKey"))
	assert.False(t, db.Migrator().HasColumn(&model.Backup{}, "idempotency_key"))

	require.NoError(t, migrateBackupIdempotencyKey(ctx, sqlDB))
	assert.True(t, db.Migrator().HasColumn(&model.Backup{}, "idempotency_key"))
	assert.True(t, db.Migrator().HasIndex(&model.Backup{}, "IdempotencyKey"))

	// Idempotent: a second run must not error.
	require.NoError(t, migrateBackupIdempotencyKey(ctx, sqlDB))
	assert.True(t, db.Migrator().HasColumn(&model.Backup{}, "idempotency_key"))

	// Multiple NULL rows do not conflict (backups without a key are normal):
	// two NULL-key rows and one keyed row coexist, while a second row with
	// the same key is rejected by the unique index.
	key := "aud053-migration-key"
	require.NoError(t, db.Create(&model.Backup{BackupID: "b-1", Name: "n1", Type: "full", Status: "pending"}).Error)
	require.NoError(t, db.Create(&model.Backup{BackupID: "b-2", Name: "n2", Type: "full", Status: "pending"}).Error)
	require.NoError(t, db.Create(&model.Backup{BackupID: "b-3", Name: "n3", Type: "full", Status: "pending", IdempotencyKey: &key}).Error)
	assert.Error(t, db.Create(&model.Backup{BackupID: "b-4", Name: "n4", Type: "full", Status: "pending", IdempotencyKey: &key}).Error,
		"同键第二行必须被唯一索引拒绝（并发双写兜底）")
}

// The migration registry must contain 0068 (guards against
// registerSvcMigrations omitting it).
func TestRegisterSvcMigrations_ContainsBackupIdempotencyKey(t *testing.T) {
	goose.ResetGlobalMigrations()
	registerSvcMigrations()
	err := goose.SetGlobalMigrations(backupIdempotencyKeyMigration())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "version 68 already registered")
}
