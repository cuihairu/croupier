package svc

// 0066: external_tokens.game_allowlist/env_allowlist two columns (AUD-036 binding tokens to
// the game/env allowlist surface). The regression case replicates the legacy shape: a database past 0041 only has the old columns (no allowlist surface)
// → AddColumn fills them in column by column; existing rows keep NULL in both columns = unrestricted, matching current behavior; idempotent;
// missing table is skipped (fanout replay to a database without this table neither errors nor creates an empty shell).

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestExternalTokenScopeColumnsMigration_LegacyTableShape(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m66.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE external_tokens (
		id integer primary key autoincrement,
		created_at datetime, updated_at datetime, deleted_at datetime,
		name text NOT NULL,
		token_hash text NOT NULL,
		scope json,
		enabled numeric DEFAULT 1,
		last_used_at datetime,
		created_by text)`).Error)
	// Existing rows: allowlist surface left empty (NULL) after migration, no backfill
	require.NoError(t, db.Exec(
		`INSERT INTO external_tokens (created_at, updated_at, name, token_hash, enabled, created_by)
		VALUES (datetime(), datetime(), 'legacy-bot', 'abc123', 1, 'tester')`).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateExternalTokenScopeColumns(context.Background(), sqlDB))
	for _, col := range []string{"GameAllowlist", "EnvAllowlist"} {
		require.True(t, db.Migrator().HasColumn(&model.ExternalToken{}, col), col)
	}
	// Existing rows keep an empty allowlist surface (NULL or empty string), no backfill
	var nullCount int64
	require.NoError(t, db.Raw(
		`SELECT count(*) FROM external_tokens WHERE game_allowlist IS NULL AND env_allowlist IS NULL`).Scan(&nullCount).Error)
	require.EqualValues(t, 1, nullCount, "legacy rows keep empty allowlist")
	var name string
	require.NoError(t, db.Raw(`SELECT name FROM external_tokens WHERE token_hash = 'abc123'`).Scan(&name).Error)
	require.Equal(t, "legacy-bot", name, "legacy row must be untouched")
	// Idempotent
	require.NoError(t, migrateExternalTokenScopeColumns(context.Background(), sqlDB))
}

func TestExternalTokenScopeColumnsMigration_MissingTableSkips(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/m66skip.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateExternalTokenScopeColumns(context.Background(), sqlDB))
	require.False(t, db.Migrator().HasTable("external_tokens"))
}
