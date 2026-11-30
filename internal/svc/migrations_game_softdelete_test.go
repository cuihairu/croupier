package svc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 0039: existing soft-deleted game tombstone rows are physically purged, live rows are kept —
// recreating the same name no longer collides with the idx_games_game_id/idx_games_alias_name physical unique indexes (same family as 0024/0026).
func TestMigrateGameSoftDeleteResiduePurgesTombstones(t *testing.T) {
	sqlDB := openRawSQLiteDBG(t)
	_, err := sqlDB.Exec(`CREATE TABLE games (
		id INTEGER PRIMARY KEY,
		game_id TEXT,
		name TEXT,
		alias_name TEXT,
		deleted_at DATETIME)`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO games (id, game_id, name, alias_name, deleted_at)
		VALUES (1, 'tombstone_game', 'tombstone_game', '墓碑', '2026-10-04 23:19:05')`)
	require.NoError(t, err)
	_, err = sqlDB.Exec(`INSERT INTO games (id, game_id, name, alias_name, deleted_at)
		VALUES (2, 'live_game', 'live_game', '活游戏', NULL)`)
	require.NoError(t, err)

	require.NoError(t, migrateGameSoftDeleteResidue(context.Background(), sqlDB))

	var n int
	require.NoError(t, sqlDB.QueryRow("SELECT COUNT(1) FROM games").Scan(&n))
	assert.Equal(t, 1, n, "墓碑行应被清除，活跃行保留")
	var live string
	require.NoError(t, sqlDB.QueryRow("SELECT game_id FROM games").Scan(&live))
	assert.Equal(t, "live_game", live)

	// Idempotent: rerunning neither errors nor deletes live rows.
	require.NoError(t, migrateGameSoftDeleteResidue(context.Background(), sqlDB))
	require.NoError(t, sqlDB.QueryRow("SELECT COUNT(1) FROM games").Scan(&n))
	assert.Equal(t, 1, n)
}

// 0039: missing table is skipped (fanout replay to a database without this table neither errors nor creates an empty shell).
func TestMigrateGameSoftDeleteResidueSkipsMissingTable(t *testing.T) {
	sqlDB := openRawSQLiteDBG(t)
	require.NoError(t, migrateGameSoftDeleteResidue(context.Background(), sqlDB))
}

// 0039: table exists but has no deleted_at column (this database has no soft-delete shape for this model) → skip.
func TestMigrateGameSoftDeleteResidueSkipsTableWithoutDeletedAt(t *testing.T) {
	sqlDB := openRawSQLiteDBG(t)
	_, err := sqlDB.Exec("CREATE TABLE games (id INTEGER PRIMARY KEY)")
	require.NoError(t, err)
	require.NoError(t, migrateGameSoftDeleteResidue(context.Background(), sqlDB))
}

// 0039: wrapGorm stage fails (every dialect probe errors on a closed *sql.DB).
func TestMigrateGameSoftDeleteResidueProbeFailure(t *testing.T) {
	closed := openRawSQLiteDBG(t)
	require.NoError(t, closed.Close())
	err := migrateGameSoftDeleteResidue(context.Background(), closed)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "probe dialect")
}

// 0039: when the DELETE fails on a query_only connection the error carries the table name (same assertion shape as 0024).
func TestMigrateGameSoftDeleteResidueDeleteFailure(t *testing.T) {
	sqlDB := makeReadOnlySQLiteDBG(t,
		"CREATE TABLE games (id INTEGER PRIMARY KEY, deleted_at DATETIME)",
		"INSERT INTO games (deleted_at) VALUES ('2026-10-04 23:19:05')")
	err := migrateGameSoftDeleteResidue(context.Background(), sqlDB)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "migrate: 0039 purge soft-deleted rows from games")
}
