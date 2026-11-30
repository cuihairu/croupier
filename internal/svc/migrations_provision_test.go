package svc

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

// 0052 creates provision_runs: a new table with no legacy constraint-name drift (0023 lesson),
// CreateTable after a HasTable check; repeated runs are idempotent; the model column set matches the table (round-trip).
func TestProvisionRunsTableMigration_CreatesAndIdempotent(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	ctx := context.Background()

	// First run: creates the table.
	require.NoError(t, migrateProvisionRunsTable(ctx, sqlDB))
	assert.True(t, db.Migrator().HasTable(&model.ProvisionRun{}))

	// Idempotent: running again does not error and the table is still there.
	require.NoError(t, migrateProvisionRunsTable(ctx, sqlDB))
	assert.True(t, db.Migrator().HasTable(&model.ProvisionRun{}))

	// Model round-trip: written fields read back identical.
	m := model.NewProvisionRunModel(db)
	run := &model.ProvisionRun{
		RunID:       "prov-test1",
		Provider:    "aws",
		Region:      "us-east-1",
		GameID:      "demo",
		Env:         "prod",
		Policy:      "direct",
		Count:       1,
		State:       "adopted",
		ApprovalID:  "",
		RequestedBy: "admin",
	}
	require.NoError(t, m.Create(ctx, run))
	got, err := m.FindByRunID(ctx, "prov-test1")
	require.NoError(t, err)
	assert.Equal(t, "aws", got.Provider)
	assert.Equal(t, "us-east-1", got.Region)
	assert.Equal(t, "adopted", got.State)
}

// The migration registry must contain 0052 (guards against registerSvcMigrations omissions): after resetting the
// global registry and re-running registerSvcMigrations, registering 0052 alone must hit "already registered"
// — proving 52 is already in the global set (the same restore-state pattern as
// TestRegisterSvcMigrations_PanicsOnDuplicateRegistration; executed in order).
func TestRegisterSvcMigrations_ContainsProvisionRuns(t *testing.T) {
	goose.ResetGlobalMigrations()
	registerSvcMigrations()
	err := goose.SetGlobalMigrations(provisionRunsTableMigration())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "version 52 already registered")
}

// 0053 adds the destroy_protected column (OPS-002 data-disk guard): add-column 0025 pattern,
// idempotent, missing-table skip (fanout replay onto databases without the table neither errors nor creates empty shells); existing rows default
// to false = unguarded.
func TestProvisionRunDestroyProtectionMigration_AddsColumnIdempotent(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	ctx := context.Background()

	// Missing-table skip: without the table it neither errors nor creates an empty shell.
	require.NoError(t, migrateProvisionRunDestroyProtection(ctx, sqlDB))
	assert.False(t, db.Migrator().HasTable(&model.ProvisionRun{}))

	// Run 0052 to create the table first, then run 0053 to add the column. 0052's CreateTable uses the current model (which already
	// has the destroy_protected field) and creates that column too; to replicate "an old 0052-era table (without the
	// column)", DROP the column first and then run 0053 — that is the real shape of existing databases (migration contract:
	// regression cases must replicate the legacy shape, not an AutoMigrate-fresh table).
	require.NoError(t, migrateProvisionRunsTable(ctx, sqlDB))
	assert.True(t, db.Migrator().HasColumn(&model.ProvisionRun{}, "destroy_protected"))
	require.NoError(t, db.Migrator().DropColumn(&model.ProvisionRun{}, "DestroyProtected"))
	assert.False(t, db.Migrator().HasColumn(&model.ProvisionRun{}, "destroy_protected"))
	require.NoError(t, migrateProvisionRunDestroyProtection(ctx, sqlDB))
	assert.True(t, db.Migrator().HasColumn(&model.ProvisionRun{}, "destroy_protected"))

	// Idempotent: running again does not error.
	require.NoError(t, migrateProvisionRunDestroyProtection(ctx, sqlDB))
	assert.True(t, db.Migrator().HasColumn(&model.ProvisionRun{}, "destroy_protected"))

	// Existing rows default to false: insert without an explicit DestroyProtected value → reads back false.
	m := model.NewProvisionRunModel(db)
	run := &model.ProvisionRun{
		RunID:    "prov-prot",
		Provider: "aws",
		Region:   "us-east-1",
		GameID:   "demo",
		Env:      "prod",
		Policy:   "direct",
		Count:    1,
		State:    "adopted",
	}
	require.NoError(t, m.Create(ctx, run))
	got, err := m.FindByRunID(ctx, "prov-prot")
	require.NoError(t, err)
	assert.False(t, got.DestroyProtected)

	// Write true, read back true (round-trip).
	got.DestroyProtected = true
	require.NoError(t, m.Update(ctx, got))
	got2, err := m.FindByRunID(ctx, "prov-prot")
	require.NoError(t, err)
	assert.True(t, got2.DestroyProtected)
}

// The migration registry must contain 0053 (guards against registerSvcMigrations omissions).
func TestRegisterSvcMigrations_ContainsProvisionDestroyProtection(t *testing.T) {
	goose.ResetGlobalMigrations()
	registerSvcMigrations()
	err := goose.SetGlobalMigrations(provisionRunDestroyProtectionMigration())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "version 53 already registered")
}

// 0054 adds the destroy_approval_id column (OPS-003 dual-mode approval workflow): add-column 0025
// pattern, idempotent, missing-table skip (fanout replay onto databases without the table neither errors nor creates empty shells); existing rows
// empty = no destroy approval requested.
func TestProvisionRunDestroyApprovalMigration_AddsColumnIdempotent(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	ctx := context.Background()

	// Missing-table skip: without the table it neither errors nor creates an empty shell.
	require.NoError(t, migrateProvisionRunDestroyApproval(ctx, sqlDB))
	assert.False(t, db.Migrator().HasTable(&model.ProvisionRun{}))

	// Run 0052 to create the table first, then DROP the 0054 column to replicate the legacy shape, then run 0054 to add it back.
	require.NoError(t, migrateProvisionRunsTable(ctx, sqlDB))
	assert.True(t, db.Migrator().HasColumn(&model.ProvisionRun{}, "destroy_approval_id"))
	require.NoError(t, db.Migrator().DropColumn(&model.ProvisionRun{}, "DestroyApprovalID"))
	assert.False(t, db.Migrator().HasColumn(&model.ProvisionRun{}, "destroy_approval_id"))
	require.NoError(t, migrateProvisionRunDestroyApproval(ctx, sqlDB))
	assert.True(t, db.Migrator().HasColumn(&model.ProvisionRun{}, "destroy_approval_id"))

	// Idempotent: running again does not error.
	require.NoError(t, migrateProvisionRunDestroyApproval(ctx, sqlDB))
	assert.True(t, db.Migrator().HasColumn(&model.ProvisionRun{}, "destroy_approval_id"))

	// Existing rows are empty: insert without an explicit value → reads back empty.
	m := model.NewProvisionRunModel(db)
	run := &model.ProvisionRun{
		RunID:    "prov-appr",
		Provider: "aws",
		Region:   "us-east-1",
		GameID:   "demo",
		Env:      "prod",
		Policy:   "ticket",
		Count:    1,
		State:    "destroy_pending",
	}
	require.NoError(t, m.Create(ctx, run))
	got, err := m.FindByRunID(ctx, "prov-appr")
	require.NoError(t, err)
	assert.Empty(t, got.DestroyApprovalID)

	// Write the approval id, read back identical (round-trip).
	got.DestroyApprovalID = "appr-1"
	require.NoError(t, m.Update(ctx, got))
	got2, err := m.FindByRunID(ctx, "prov-appr")
	require.NoError(t, err)
	assert.Equal(t, "appr-1", got2.DestroyApprovalID)
}

// The migration registry must contain 0054 (guards against registerSvcMigrations omissions).
func TestRegisterSvcMigrations_ContainsProvisionDestroyApproval(t *testing.T) {
	goose.ResetGlobalMigrations()
	registerSvcMigrations()
	err := goose.SetGlobalMigrations(provisionRunDestroyApprovalMigration())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "version 54 already registered")
}

// 0059 adds the cloud_init_extra column (#657 ticket follow-up preserving non-sensitive custom fragments):
// add-column 0025 pattern, idempotent, missing-table skip; existing rows empty = not provided; round-trip identical.
func TestProvisionRunCloudInitExtraMigration_AddsColumnIdempotent(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	ctx := context.Background()

	// Missing-table skip: without the table it neither errors nor creates an empty shell.
	require.NoError(t, migrateProvisionRunCloudInitExtra(ctx, sqlDB))
	assert.False(t, db.Migrator().HasTable(&model.ProvisionRun{}))

	// Run 0052 to create the table first, then DROP the 0059 column to replicate the legacy shape, then run 0059 to add it back.
	require.NoError(t, migrateProvisionRunsTable(ctx, sqlDB))
	assert.True(t, db.Migrator().HasColumn(&model.ProvisionRun{}, "cloud_init_extra"))
	require.NoError(t, db.Migrator().DropColumn(&model.ProvisionRun{}, "CloudInitExtra"))
	assert.False(t, db.Migrator().HasColumn(&model.ProvisionRun{}, "cloud_init_extra"))
	require.NoError(t, migrateProvisionRunCloudInitExtra(ctx, sqlDB))
	assert.True(t, db.Migrator().HasColumn(&model.ProvisionRun{}, "cloud_init_extra"))

	// Idempotent: running again does not error.
	require.NoError(t, migrateProvisionRunCloudInitExtra(ctx, sqlDB))
	assert.True(t, db.Migrator().HasColumn(&model.ProvisionRun{}, "cloud_init_extra"))

	// Round-trip: write a fragment, read back identical; existing rows empty = not provided.
	m := model.NewProvisionRunModel(db)
	run := &model.ProvisionRun{
		RunID:          "prov-cix",
		Provider:       "aws",
		Region:         "us-east-1",
		GameID:         "demo",
		Env:            "prod",
		Policy:         "ticket",
		Count:          1,
		State:          "pending",
		CloudInitExtra: "[ systemctl, enable, --now, croupier-agent ]",
	}
	require.NoError(t, m.Create(ctx, run))
	got, err := m.FindByRunID(ctx, "prov-cix")
	require.NoError(t, err)
	assert.Equal(t, "[ systemctl, enable, --now, croupier-agent ]", got.CloudInitExtra)
}

// The migration registry must contain 0059 (guards against registerSvcMigrations omissions).
func TestRegisterSvcMigrations_ContainsProvisionCloudInitExtra(t *testing.T) {
	goose.ResetGlobalMigrations()
	registerSvcMigrations()
	err := goose.SetGlobalMigrations(provisionRunCloudInitExtraMigration())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "version 59 already registered")
}
