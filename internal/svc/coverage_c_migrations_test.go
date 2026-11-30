package svc

// Batch C coverage backfill (error branches of the six migration bodies in migrations.go).
// Two kinds of deterministic injection:
//  1. A connection where every query fails (Prepare fails immediately) -> all four
//     probeDialect probes fail -> wrapGorm returns an error (the wrapGorm err
//     propagation branch at the entry of each migration body);
//  2. A single-connection in-memory sqlite with PRAGMA query_only=ON: reads
//     (sqlite_master probes / HasTable / HasColumn / HasIndex) all succeed while
//     writes (CREATE / ALTER / CREATE INDEX) are all rejected, used to drive the
//     failure-return branches of CreateTable / AddColumn / CreateIndex.
//     Both injections produce deterministic errors, depend on no timing, and never touch production code.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// --- Injection helper 1: a *sql.DB where all probes fail ---

type refusePrepareConnC struct{}

func (refusePrepareConnC) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("coverage: prepare refused")
}
func (refusePrepareConnC) Close() error { return nil }
func (refusePrepareConnC) Begin() (driver.Tx, error) {
	return nil, errors.New("coverage: tx refused")
}

type refusePrepareConnectorC struct{}

func (refusePrepareConnectorC) Connect(context.Context) (driver.Conn, error) {
	return refusePrepareConnC{}, nil
}
func (refusePrepareConnectorC) Driver() driver.Driver { return nil }

// probeFailingDBC returns a *sql.DB whose every query fails (the conn does not
// implement Queryer, so database/sql fails on the Prepare path).
func probeFailingDBC() *sql.DB {
	return sql.OpenDB(refusePrepareConnectorC{})
}

// wrapGorm probe failure: all six migration bodies share the same entry branch (each returns err).
func TestCoverageC_Migrations_WrapGormProbeError(t *testing.T) {
	db := probeFailingDBC()
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()

	require.Error(t, addContractExecutionStateColumn(ctx, db))
	require.Error(t, migrateSDKVersionHighwatermark(ctx, db))
	require.Error(t, migrateFunctionContractVersionTable(ctx, db))
	require.Error(t, migrateFunctionVersionFloorTable(ctx, db))
	require.Error(t, migrateContractRemovalPendingColumn(ctx, db))
	require.Error(t, migrateMenuItemTables(ctx, db))
}

// --- Injection helper 2: an in-memory sqlite that refuses writes ---

var roDBSeqC atomic.Uint64

// writeRefusingSQLiteDBC turns an open gorm sqlite into "reads succeed, all
// writes refused": a single connection ensures PRAGMA query_only applies to the
// connection actually used by the migration function.
func writeRefusingSQLiteDBC(t *testing.T, db *gorm.DB) *sql.DB {
	t.Helper()
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	_, err = sqlDB.Exec("PRAGMA query_only = ON")
	require.NoError(t, err)
	return sqlDB
}

// openSharedMemSQLiteC opens a uniquely named shared-cache in-memory DB (invisible across tests).
func openSharedMemSQLiteC(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(fmt.Sprintf("file:cov_c_ro_%d?mode=memory&cache=shared", roDBSeqC.Add(1))), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	return db
}

// 0025: function_contracts exists but lacks the execution_state column -> AddColumn fails.
func TestCoverageC_Mig0025_AddColumnError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	require.NoError(t, db.AutoMigrate(&model.FunctionContract{}))
	require.NoError(t, db.Migrator().DropColumn(&model.FunctionContract{}, "ExecutionState"))
	sqlDB := writeRefusingSQLiteDBC(t, db)

	err := addContractExecutionStateColumn(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0025")
}

// 0028: sdk_version_highwatermarks table is missing -> CreateTable fails.
func TestCoverageC_Mig0028_CreateTableError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	sqlDB := writeRefusingSQLiteDBC(t, db)

	err := migrateSDKVersionHighwatermark(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0028")
}

// 0029: function_contract_versions table is missing -> CreateTable fails.
func TestCoverageC_Mig0029_CreateTableError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	sqlDB := writeRefusingSQLiteDBC(t, db)

	err := migrateFunctionContractVersionTable(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0029")
}

// 0030: function_version_floors table is missing -> CreateTable fails.
func TestCoverageC_Mig0030_CreateTableError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	sqlDB := writeRefusingSQLiteDBC(t, db)

	err := migrateFunctionVersionFloorTable(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0030")
}

// 0031: removal_pending_at column is missing -> AddColumn fails.
func TestCoverageC_Mig0031_AddColumnError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	require.NoError(t, db.AutoMigrate(&model.FunctionContract{}))
	require.NoError(t, db.Migrator().DropColumn(&model.FunctionContract{}, "RemovalPendingAt"))
	sqlDB := writeRefusingSQLiteDBC(t, db)

	err := migrateContractRemovalPendingColumn(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0031")
}

// 0031: the column exists but the cleanup index is missing -> CreateIndex fails.
func TestCoverageC_Mig0031_CreateIndexError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	require.NoError(t, db.AutoMigrate(&model.FunctionContract{}))
	require.NoError(t, db.Migrator().DropIndex(&model.FunctionContract{}, "idx_function_contracts_removal_pending"))
	sqlDB := writeRefusingSQLiteDBC(t, db)

	err := migrateContractRemovalPendingColumn(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0031")
}

// 0027: menu_items table is missing -> CreateTable fails.
func TestCoverageC_Mig0027_CreateTableError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	sqlDB := writeRefusingSQLiteDBC(t, db)

	err := migrateMenuItemTables(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0027")
}

// 0027: menu_items exists and page_specs exists but lacks the menu_id column -> AddColumn fails.
func TestCoverageC_Mig0027_AddColumnError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	require.NoError(t, db.AutoMigrate(&model.MenuItem{}, &model.PageSpec{}))
	require.NoError(t, db.Migrator().DropColumn(&model.PageSpec{}, "MenuID"))
	sqlDB := writeRefusingSQLiteDBC(t, db)

	err := migrateMenuItemTables(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0027")
}
