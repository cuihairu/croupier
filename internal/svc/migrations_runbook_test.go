package svc

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// TestMigrateRunbookTables: migration 0062 creates runbooks + runbook_runs, and repeated execution is idempotent.
func TestMigrateRunbookTables(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	ctx := context.Background()
	require.NoError(t, migrateRunbookTables(ctx, sqlDB))
	assert.True(t, db.Migrator().HasTable(&model.Runbook{}))
	assert.True(t, db.Migrator().HasTable(&model.RunbookRun{}))
	// Idempotent: second run must not error or rebuild
	require.NoError(t, migrateRunbookTables(ctx, sqlDB))
	assert.True(t, db.Migrator().HasTable(&model.Runbook{}))
	assert.True(t, db.Migrator().HasTable(&model.RunbookRun{}))
}
