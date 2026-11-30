package svc

// Batch D coverage backfill (error branches of the four migrations 0032-0035 in migrations.go).
// Fully reuses the two kinds of deterministic injection from batch C (coverage_c_migrations_test.go):
//  1. a connection where every query fails -> wrapGorm err propagation branch;
//  2. a write-refusing connection (PRAGMA query_only) -> CreateTable / AddColumn failure branches.
// The 0032/0033/0035 migration bodies are NewGoMigration inline closures, invoked
// directly via the exported field UpFnNoTxContext (goose's mapping of RunDB); the
// 0034 body is extracted as migrateProviderMetadataTable and callable directly.

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/require"
)

// Probe-failing connection: the wrapGorm err propagation branch of all four migration bodies.
func TestCoverageD_Migrations_WrapGormProbeError(t *testing.T) {
	db := probeFailingDBC()
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()

	mig32 := adminOtpRecoveryCodesMigration()
	require.NotNil(t, mig32.UpFnNoTxContext, "0032 应带 RunDB 闭包")
	require.Error(t, mig32.UpFnNoTxContext(ctx, db))

	mig33 := adminPasswordPolicyMigration()
	require.NotNil(t, mig33.UpFnNoTxContext, "0033 应带 RunDB 闭包")
	require.Error(t, mig33.UpFnNoTxContext(ctx, db))

	require.Error(t, migrateProviderMetadataTable(ctx, db))

	mig35 := bugTicketLinkMigration()
	require.NotNil(t, mig35.UpFnNoTxContext, "0035 应带 RunDB 闭包")
	require.Error(t, mig35.UpFnNoTxContext(ctx, db))
}

// 0032: admin_otp_recovery_codes table missing -> CreateTable fails (query_only refuses writes).
func TestCoverageD_Mig0032_CreateTableError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	sqlDB := writeRefusingSQLiteDBC(t, db)

	mig := adminOtpRecoveryCodesMigration()
	require.NotNil(t, mig.UpFnNoTxContext)
	err := mig.UpFnNoTxContext(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0032")
}

// 0033: admins table exists but the two password-policy columns are missing -> AddColumn fails.
func TestCoverageD_Mig0033_AddColumnError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	require.NoError(t, db.AutoMigrate(&model.Admin{}))
	require.NoError(t, db.Migrator().DropColumn(&model.Admin{}, "MustChangePassword"))
	require.NoError(t, db.Migrator().DropColumn(&model.Admin{}, "PasswordExpiresAt"))
	sqlDB := writeRefusingSQLiteDBC(t, db)

	mig := adminPasswordPolicyMigration()
	require.NotNil(t, mig.UpFnNoTxContext)
	err := mig.UpFnNoTxContext(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0033")
}

// 0034: provider_metadata table missing -> CreateTable fails.
func TestCoverageD_Mig0034_CreateTableError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	sqlDB := writeRefusingSQLiteDBC(t, db)

	err := migrateProviderMetadataTable(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0034")
}

// 0035: bug_ticket_links table missing -> CreateTable fails.
func TestCoverageD_Mig0035_CreateTableError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	sqlDB := writeRefusingSQLiteDBC(t, db)

	mig := bugTicketLinkMigration()
	require.NotNil(t, mig.UpFnNoTxContext)
	err := mig.UpFnNoTxContext(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0035")
}
