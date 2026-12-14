package svc

// 0072 games.support_secret/support_secret_previous/support_secret_version
// (AUD-041 player-support token registry). Without the columns the write-only
// per-game HS256 secret cannot be registered, so the public support-ticket
// token gate would have nothing to verify against — the exact "accepted
// design, missing storage" gap this test guards.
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

func TestGameSupportSecretColumnsMigration_AddsColumnsIdempotent(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	ctx := context.Background()

	// Missing table is skipped (fanout replay must not create empty shells).
	require.NoError(t, migrateGameSupportSecretColumns(ctx, sqlDB))
	assert.False(t, db.Migrator().HasTable("games"))

	// Legacy games shape: no support-secret columns.
	require.NoError(t, db.Exec(`
CREATE TABLE games (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  created_at datetime,
  updated_at datetime,
  deleted_at datetime,
  game_id text,
  name text,
  alias_name text
)`).Error)

	require.NoError(t, migrateGameSupportSecretColumns(ctx, sqlDB))
	for _, col := range []string{"support_secret", "support_secret_previous", "support_secret_version"} {
		assert.True(t, db.Migrator().HasColumn(&model.Game{}, col), "column %s must exist after 0072", col)
	}

	// Idempotent on rerun.
	require.NoError(t, migrateGameSupportSecretColumns(ctx, sqlDB))
}

func TestGameSupportSecretColumnsMigration_Registered(t *testing.T) {
	goose.ResetGlobalMigrations()
	registerSvcMigrations()
	err := goose.SetGlobalMigrations(gameSupportSecretColumnsMigration())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "version 72 already registered")
}
