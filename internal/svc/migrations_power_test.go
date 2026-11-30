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

// TestMigratePowerRequestTables: migration 0064 creates power_requests + power_request_targets,
// and repeated execution is idempotent.
func TestMigratePowerRequestTables(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	// Single connection for :memory: so pool handles cannot each see their own DB (test infra pitfall).
	sqlDB.SetMaxOpenConns(1)
	ctx := context.Background()
	require.NoError(t, migratePowerRequestTables(ctx, sqlDB))
	assert.True(t, db.Migrator().HasTable(&model.PowerRequest{}))
	assert.True(t, db.Migrator().HasTable(&model.PowerRequestTarget{}))
	// Idempotent: second run must not error or rebuild
	require.NoError(t, migratePowerRequestTables(ctx, sqlDB))
	assert.True(t, db.Migrator().HasTable(&model.PowerRequest{}))
	assert.True(t, db.Migrator().HasTable(&model.PowerRequestTarget{}))
}
