package svc

// 0049: regression for adding audit_records.chain_version (ARCH-008). A legacy database's
// audit_records has no chain_version column (the old shape past the 0001 baseline); the
// migration must add the column idempotently and leave existing rows at DEFAULT 1 (the
// old algorithm version), with existing hashes left unrewritten.

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/internal/audit"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestAuditChainVersionMigration_LegacyTableShape(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "m49.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	// Legacy shape: manual CREATE TABLE without a chain_version column, with one existing
	// hash row.
	require.NoError(t, db.Exec(`CREATE TABLE audit_records (
		id integer primary key autoincrement,
		audit_id text NOT NULL UNIQUE,
		timestamp datetime NOT NULL,
		event_type text NOT NULL,
		category text NOT NULL,
		severity text NOT NULL,
		actor_json json,
		action text,
		resource_json json,
		details_json json,
		changes_json json,
		context_json json,
		outcome text NOT NULL,
		error_message text,
		chain_hash varchar(64) NOT NULL,
		chain_prev_hash varchar(64),
		chain_sequence integer NOT NULL,
		chain_signer_id varchar(255),
		chain_signature text,
		game_id varchar(100),
		env varchar(50),
		function_id varchar(255),
		duration_ms integer NOT NULL DEFAULT 0,
		ip varchar(64),
		actor_id varchar(255),
		created_at datetime NOT NULL
	)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO audit_records
		(audit_id, timestamp, event_type, category, severity, outcome, chain_hash, chain_sequence, created_at)
		VALUES ('legacy-1', datetime(), 'auth.login', 'security', 'info', 'success', 'abc123', 1, datetime())`).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateAuditChainVersionColumn(context.Background(), sqlDB))

	require.True(t, db.Migrator().HasColumn(&audit.AuditModel{}, "ChainVersion"))

	// Existing rows backfill to version 1 (old algorithm); hash values are kept as-is
	// (never rewritten).
	var row struct {
		ChainVersion int
		ChainHash    string
	}
	require.NoError(t, db.Raw(`SELECT chain_version, chain_hash FROM audit_records WHERE audit_id = 'legacy-1'`).Scan(&row).Error)
	require.Equal(t, 1, row.ChainVersion, "existing rows must backfill to the legacy chain version")
	require.Equal(t, "abc123", row.ChainHash, "existing hashes must never be rewritten")

	// After the column is added, the table accepts writes normally (the migration did not
	// break the table shape).
	require.NoError(t, db.Exec(`INSERT INTO audit_records
		(audit_id, timestamp, event_type, category, severity, outcome, chain_hash, chain_sequence, chain_version, created_at)
		VALUES ('v2-1', datetime(), 'auth.login', 'security', 'info', 'success', 'def456', 2, 2, datetime())`).Error)

	// Idempotence: re-running must not error or add columns again.
	require.NoError(t, migrateAuditChainVersionColumn(context.Background(), sqlDB))
}

func TestAuditChainVersionMigration_SkipsAbsentTable(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "m49-empty.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	// No audit_records table (multiGame fanout to a database without it): skip without
	// error and do not create an empty shell.
	require.NoError(t, migrateAuditChainVersionColumn(context.Background(), sqlDB))
	require.False(t, db.Migrator().HasTable("audit_records"))
}
