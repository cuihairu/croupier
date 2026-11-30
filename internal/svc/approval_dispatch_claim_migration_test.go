package svc

// 0050: regression for adding claim/dispatch columns to approvals (ARCH-002). Legacy
// databases' approvals table lacks claim_status/claim_token/claimed_at/payload_digest, so
// migration must add the columns idempotently without breaking existing rows; on a fresh
// database it creates the table directly (fanout to a database with no approvals table).

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/internal/platform/approvals"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestApprovalDispatchClaimMigration_AddsColumnsToExistingTable(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "m50.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	// Legacy shape: manually create the approvals table (no claim columns) with one
	// existing approval row.
	require.NoError(t, db.Exec(`CREATE TABLE approvals (
		id varchar(255) primary key,
		state varchar(50) NOT NULL,
		function_id varchar(255) NOT NULL,
		game_id varchar(255) NOT NULL,
		env varchar(100) NOT NULL,
		actor varchar(255) NOT NULL,
		approver varchar(255),
		reviewed_at datetime,
		mode varchar(50),
		idempotency_key varchar(255),
		route varchar(500),
		target_service_id varchar(255),
		hash_key varchar(255),
		payload blob,
		metadata_json json,
		reason text,
		result_kind varchar(50),
		task_id varchar(255),
		result blob,
		created_at datetime NOT NULL,
		updated_at datetime NOT NULL,
		deleted_at datetime
	)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO approvals
		(id, state, function_id, game_id, env, actor, created_at, updated_at)
		VALUES ('legacy-ap', 'approved', 'fn.x', 'game', 'prod', 'alice', datetime(), datetime())`).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateApprovalDispatchClaimColumns(context.Background(), sqlDB))

	for _, col := range []string{"claim_status", "claim_token", "claimed_at", "payload_digest"} {
		require.True(t, db.Migrator().HasColumn(&approvals.ApprovalModel{}, col), "missing column %s", col)
	}

	// The existing row keeps its terminal state with default empty claim fields
	// (it can still be claimed once).
	var row struct {
		State         string
		ClaimStatus   string
		ClaimToken    string
		PayloadDigest string
	}
	require.NoError(t, db.Raw(`SELECT state, claim_status, claim_token, payload_digest FROM approvals WHERE id = 'legacy-ap'`).Scan(&row).Error)
	require.Equal(t, "approved", row.State)
	require.Empty(t, row.ClaimStatus)
	require.Empty(t, row.ClaimToken)
	require.Empty(t, row.PayloadDigest)

	// Idempotence: re-running must not error or add columns again.
	require.NoError(t, migrateApprovalDispatchClaimColumns(context.Background(), sqlDB))
}

func TestApprovalDispatchClaimMigration_CreatesMissingTable(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "m50-empty.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	// No approvals table (multiGame fanout to a database without it): create the table
	// including the claim columns.
	require.NoError(t, migrateApprovalDispatchClaimColumns(context.Background(), sqlDB))
	require.True(t, db.Migrator().HasTable("approvals"))
	require.True(t, db.Migrator().HasColumn(&approvals.ApprovalModel{}, "claim_status"))
}
