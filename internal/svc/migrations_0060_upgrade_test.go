package svc

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/db/migrate"
	"github.com/cuihairu/croupier/internal/model"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Exercise the registered goose chain, not just each migration in isolation.
// Use only the legacy columns touched by the upgrade; never run AutoMigrate.
func TestGoMigrations_UpgradeFrom0060(t *testing.T) {
	db := openMigrationTestDB(t)
	for _, stmt := range []string{
		v9GooseVersionTableDDL,
		`WITH RECURSIVE versions(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM versions WHERE n<60)
		 INSERT INTO goose_db_version(version_id, is_applied) SELECT n, 1 FROM versions`,
		`CREATE TABLE agent_metrics_hourly (id INTEGER PRIMARY KEY, agent_id text, hour_start datetime)`,
		`CREATE INDEX idx_agent_hour ON agent_metrics_hourly(agent_id, hour_start)`,
		`INSERT INTO agent_metrics_hourly VALUES (1,'a','2026-11-04'), (2,'a','2026-11-04'), (3,'b','2026-11-04')`,
		`CREATE TABLE games (id INTEGER PRIMARY KEY, game_id text UNIQUE)`,
		`INSERT INTO games VALUES (1,'demo')`,
		`CREATE TABLE external_tokens (id INTEGER PRIMARY KEY, token_hash text)`,
		`CREATE TABLE retention_cohorts (id INTEGER PRIMARY KEY, retention json)`,
		`CREATE TABLE backups (id INTEGER PRIMARY KEY, backup_id text UNIQUE)`,
		`INSERT INTO backups VALUES (1,'first'), (2,'second')`,
	} {
		require.NoError(t, db.Exec(stmt).Error, stmt)
	}

	for boot := 1; boot <= 2; boot++ {
		version, err := migrate.EnsureUpToDate(context.Background(), db, migrate.ScopeSingle, func(*gorm.DB) error {
			t.Fatal("an existing 0060 database must not run the baseline")
			return nil
		})
		require.NoError(t, err, "boot %d", boot)
		require.Equal(t, migrate.MinimumRequiredVersion, version)
		var versions []int
		require.NoError(t, db.Raw(`SELECT version_id FROM goose_db_version WHERE version_id BETWEEN 61 AND 72 AND is_applied=1 ORDER BY version_id`).Scan(&versions).Error)
		require.Equal(t, []int{61, 62, 63, 64, 65, 66, 67, 68, 69, 70, 71, 72}, versions)
	}
	m := db.Migrator()
	for _, table := range []string{"runbooks", "runbook_runs", "power_requests", "admin_refresh_tokens"} {
		require.True(t, m.HasTable(table), table)
	}
	for table, cols := range map[string][]string{
		"games":                          {"support_secret", "support_secret_previous", "support_secret_version"},
		"power_request_targets":          {"status"},
		"external_tokens":                {"game_allowlist", "env_allowlist"},
		"retention_cohorts":              {"window_states", "timezone", "computed_at"},
		"business_operation_credentials": {"request_payload"},
		"backups":                        {"idempotency_key"},
	} {
		for _, col := range cols {
			require.True(t, m.HasColumn(table, col), "%s.%s", table, col)
		}
	}
	require.True(t, m.HasIndex(&model.Backup{}, "IdempotencyKey"))
	require.True(t, m.HasIndex(&reg.AgentMetricsHourly{}, "uidx_agent_hour"))
	require.False(t, m.HasIndex(&reg.AgentMetricsHourly{}, "idx_agent_hour"))
	var ids []int
	require.NoError(t, db.Raw(`SELECT id FROM agent_metrics_hourly ORDER BY id`).Scan(&ids).Error)
	require.Equal(t, []int{1, 3}, ids)
	var backups []string
	require.NoError(t, db.Raw(`SELECT backup_id FROM backups WHERE idempotency_key IS NULL ORDER BY id`).Scan(&backups).Error)
	require.Equal(t, []string{"first", "second"}, backups)
	var secretVersion int
	require.NoError(t, db.Raw(`SELECT support_secret_version FROM games WHERE game_id='demo'`).Scan(&secretVersion).Error)
	require.Equal(t, 1, secretVersion)
}
