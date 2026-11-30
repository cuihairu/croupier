package svc

// 0045: db_sources.owner_agent_id column (periodic probe ownership of DB sources by agent,
// agent-health-recovery-review.md §12 R4). The regression reproduces the legacy shape:
// a manual CREATE TABLE with only old columns (no owner_agent_id) -> AddColumn fills it in; idempotent;
// missing table skips; legacy rows are not backfilled (historical sources with no owner = unowned).

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/model"
)

func TestDBSourceOwnerMigration_LegacyTableShape(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m45.db"), &gorm.Config{})
	require.NoError(t, err)
	// Legacy DB shape (table past the 0012 baseline): only the old registration and threshold columns.
	require.NoError(t, db.Exec(`CREATE TABLE db_sources (
		id integer primary key autoincrement,
		created_at datetime, updated_at datetime, deleted_at datetime,
		name text, driver text, kind text, dsn text,
		game_id text, env text,
		enabled integer default 1, sort integer default 0, created_by text,
		lock_wait_warn integer default 0, conn_warn_ratio integer default 0)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO db_sources
		(created_at, name, driver, kind, dsn, enabled)
		VALUES (datetime(), 'legacy-game-db', 'postgres', 'self', 'postgres://ro@h/db', 1)`).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateDBSourceOwnerColumn(context.Background(), sqlDB))
	require.True(t, db.Migrator().HasColumn(&model.DBSource{}, "OwnerAgentID"))

	// Legacy rows are not backfilled: owner_agent_id stays empty (unowned = the server diagnostics endpoint acts as fallback).
	var owner string
	require.NoError(t, db.Raw(
		`SELECT COALESCE(owner_agent_id, '') FROM db_sources WHERE name = 'legacy-game-db'`).
		Scan(&owner).Error)
	require.Empty(t, owner, "legacy row keeps empty owner_agent_id")

	// Idempotent.
	require.NoError(t, migrateDBSourceOwnerColumn(context.Background(), sqlDB))
}

func TestDBSourceOwnerMigration_MissingTableSkips(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m45skip.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateDBSourceOwnerColumn(context.Background(), sqlDB))
	require.False(t, db.Migrator().HasTable(&model.DBSource{}))
}

// Model-side companion: no column-set drift between migration and model (legacy DB through the migration -> model fields readable and writable).
func TestDBSourceOwnerMigration_RoundTripsThroughModelColumn(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m45round.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE db_sources (
		id integer primary key autoincrement,
		created_at datetime, updated_at datetime, deleted_at datetime,
		name text, driver text, kind text, dsn text,
		game_id text, env text,
		enabled integer default 1, sort integer default 0, created_by text,
		lock_wait_warn integer default 0, conn_warn_ratio integer default 0)`).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateDBSourceOwnerColumn(context.Background(), sqlDB))
	require.NoError(t, db.Exec(`INSERT INTO db_sources
		(created_at, name, driver, kind, dsn, owner_agent_id)
		VALUES (datetime(), 'owned-game-db', 'mysql', 'self', 'root:pass@tcp(h)/g', 'agent-sidecar-1')`).Error)

	var src model.DBSource
	require.NoError(t, db.Where("name = ?", "owned-game-db").First(&src).Error)
	require.Equal(t, "agent-sidecar-1", src.OwnerAgentID)

	// Empty owner = unowned (the server diagnostics endpoint fallback path).
	require.NoError(t, db.Model(&model.DBSource{}).
		Where("name = ?", "owned-game-db").Update("owner_agent_id", "").Error)
	require.NoError(t, db.Where("name = ?", "owned-game-db").First(&src).Error)
	require.Empty(t, src.OwnerAgentID)
}
