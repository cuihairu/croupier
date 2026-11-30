package svc

import (
	"context"
	"fmt"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/dispatch"
	"github.com/cuihairu/croupier/internal/platform/registry"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
)

// ---- truncate (previously 0%) ----

func TestTruncateShortAndOverflow(t *testing.T) {
	assert.Equal(t, "short", truncate("short", 10))
	assert.Equal(t, "0123456789...", truncate("0123456789X", 10))
}

// ---- StartScheduler / StopScheduler (previously 0%) ----

func TestSchedulerNilGuards(t *testing.T) {
	var nilCtx *ServiceContext
	assert.Nil(t, nilCtx.StartScheduler())
	nilCtx.StopScheduler() // no panic

	ctx := &ServiceContext{}
	assert.Nil(t, ctx.StartScheduler()) // missing dependencies
	ctx.StopScheduler()
}

func TestSchedulerStartStopWithDeps(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/sched.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.TaskSchedule{}, &model.TaskRun{}, &model.TaskScheduleRunLog{}))

	ctx := &ServiceContext{
		TaskScheduleModel: model.NewTaskScheduleModel(db),
		Dispatcher:        dispatch.NewDispatcher(registry.NewStore()),
	}
	mgr := ctx.StartScheduler()
	require.NotNil(t, mgr)
	// Idempotent: repeated starts return the same instance
	assert.Same(t, mgr, ctx.StartScheduler())
	ctx.StopScheduler()
}

// ---- openGorm sqlite branch (44.9%) ----

func TestOpenGormSQLiteVariants(t *testing.T) {
	db, err := openGorm("sqlite", ":memory:")
	require.NoError(t, err)
	require.NoError(t, db.Exec("SELECT 1").Error)

	db2, err := openGorm("sqlite3", t.TempDir()+"/x.db")
	require.NoError(t, err)
	require.NoError(t, db2.Exec("SELECT 1").Error)

	_, err = openGorm("oracle", "whatever")
	assert.Error(t, err)
}

// ---- probeDialect (27.3%): mysql hit and all-fail ----

func TestProbeDialectMySQLViaMock(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	mock.ExpectQuery("SELECT COUNT").WillReturnError(assert.AnError)
	mock.ExpectQuery("SELECT CURRENT_SETTING").WillReturnError(assert.AnError)
	mock.ExpectQuery("SELECT @@version_comment").WillReturnRows(
		sqlmock.NewRows([]string{"v"}).AddRow("MySQL Community"))

	dialect, err := probeDialect(sqlDB)
	require.NoError(t, err)
	assert.Equal(t, "mysql", dialect)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestProbeDialectUnknown(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	mock.ExpectQuery("SELECT COUNT").WillReturnError(assert.AnError)
	mock.ExpectQuery("SELECT CURRENT_SETTING").WillReturnError(assert.AnError)
	mock.ExpectQuery("SELECT @@version_comment").WillReturnError(assert.AnError)

	dialect, err := probeDialect(sqlDB)
	assert.Error(t, err)
	assert.Empty(t, dialect)
}

// ---- wrapGorm (61.5%): mysql connection wrapping and probe failure ----

func TestWrapGormMySQLConnAndProbeFailure(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	mock.ExpectQuery("SELECT COUNT").WillReturnError(assert.AnError)
	mock.ExpectQuery("SELECT CURRENT_SETTING").WillReturnError(assert.AnError)
	mock.ExpectQuery("SELECT @@version_comment").WillReturnRows(
		sqlmock.NewRows([]string{"v"}).AddRow("MySQL"))

	gdb, err := wrapGorm(sqlDB)
	require.NoError(t, err)
	require.NotNil(t, gdb)

	sqlDB2, mock2, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB2.Close() })
	mock2.ExpectQuery("SELECT COUNT").WillReturnError(assert.AnError)
	mock2.ExpectQuery("SELECT CURRENT_SETTING").WillReturnError(assert.AnError)
	mock2.ExpectQuery("SELECT @@version_comment").WillReturnError(assert.AnError)
	_, err = wrapGorm(sqlDB2)
	assert.Error(t, err)
}

// ---- sqliteFileDSN (66.7%) ----

func TestSQLiteFileDSNPragmaInjection(t *testing.T) {
	assert.Contains(t, sqliteFileDSN("/tmp/a.db"), "_pragma=busy_timeout")
	assert.Contains(t, sqliteFileDSN("file:x.db?cache=shared"), "_pragma=busy_timeout")
}

// 0016: function_contracts.timeout_ms column migration (idempotent + missing-table skip).
func TestContractTimeoutMigration(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m16.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.FunctionContract{}))
	// Simulate a legacy database: drop the column, then run the migration to re-add it
	require.NoError(t, db.Migrator().DropColumn(&model.FunctionContract{}, "TimeoutMs"))

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, addContractTimeoutColumn(context.Background(), sqlDB))
	require.True(t, db.Migrator().HasColumn(&model.FunctionContract{}, "TimeoutMs"))

	// Idempotent: repeated runs do not error
	require.NoError(t, addContractTimeoutColumn(context.Background(), sqlDB))

	// Database missing the table (fanout replay onto a game DB without it): skip, no empty shell table
	db2, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m16b.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB2, err := db2.DB()
	require.NoError(t, err)
	require.NoError(t, addContractTimeoutColumn(context.Background(), sqlDB2))
	require.False(t, db2.Migrator().HasTable(&model.FunctionContract{}))
}

// 0021: function_contracts.prev_input/output_schema column migration (idempotent + missing-table
// skip). When sync-selectors shipped without the legacy-database migration, production agent
// registration upserts failed with column not exist — this test locks in that path.
func TestContractPrevSchemaMigration(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m21.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.FunctionContract{}))
	// Simulate a legacy database: drop the column, then run the migration to re-add it
	require.NoError(t, db.Migrator().DropColumn(&model.FunctionContract{}, "PrevInputSchema"))
	require.NoError(t, db.Migrator().DropColumn(&model.FunctionContract{}, "PrevOutputSchema"))

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, addContractPrevSchemaColumns(context.Background(), sqlDB))
	require.True(t, db.Migrator().HasColumn(&model.FunctionContract{}, "PrevInputSchema"))
	require.True(t, db.Migrator().HasColumn(&model.FunctionContract{}, "PrevOutputSchema"))

	// Idempotent: repeated runs do not error
	require.NoError(t, addContractPrevSchemaColumns(context.Background(), sqlDB))

	// Database missing the table (fanout replay onto a game DB without it): skip, no empty shell table
	db2, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m21b.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB2, err := db2.DB()
	require.NoError(t, err)
	require.NoError(t, addContractPrevSchemaColumns(context.Background(), sqlDB2))
	require.False(t, db2.Migrator().HasTable(&model.FunctionContract{}))
}

// 0022: term_dictionary.display column migration — legacy two-column databases get the display column added and backfilled;
// databases already in JSON column form are idempotent; databases missing the table are skipped.
func TestTermDictionaryDisplayMigration(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m22.db"), &gorm.Config{})
	require.NoError(t, err)
	// Simulate the pre-57fac95df legacy shape: old two-column table, no display column.
	require.NoError(t, db.Exec(`CREATE TABLE term_dictionary (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		domain TEXT NOT NULL,
		term_key TEXT NOT NULL,
		alias TEXT NOT NULL,
		display_zh TEXT,
		display_en TEXT,
		sort_order INTEGER DEFAULT 100,
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME
	)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO term_dictionary
		(domain, term_key, alias, display_zh, display_en, sort_order)
		VALUES ('resource', 'player', 'player', '玩家', 'Player', 10)`).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateTermDictionaryDisplayColumn(context.Background(), sqlDB))

	items, err := model.NewTermDictionaryModel(db).List(t.Context(), "resource")
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, map[string]string{"zh-CN": "玩家", "en-US": "Player"}, items[0].Display)

	// Idempotent: repeated runs do not error
	require.NoError(t, migrateTermDictionaryDisplayColumn(context.Background(), sqlDB))

	// Database missing the table: skip, no empty shell table
	db2, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m22b.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB2, err := db2.DB()
	require.NoError(t, err)
	require.NoError(t, migrateTermDictionaryDisplayColumn(context.Background(), sqlDB2))
	require.False(t, db2.Migrator().HasTable(&model.TermDictionary{}))
}

// dispatcherAdapter.StartTask delegation coverage (previously 0%: scheduling fired only on a real cron hit).
func TestDispatcherAdapter_StartTask_Delegates(t *testing.T) {
	called := false
	adapter := dispatcherAdapter{d: &fakeDispatcher{onStart: func() { called = true }}}
	resp, err := adapter.StartTask(context.Background(), &sdkv1.InvokeRequest{FunctionId: "f"})
	require.NoError(t, err)
	assert.NotNil(t, resp)
	assert.True(t, called, "应委托给 Dispatcher.StartTaskRequest")
}

type fakeDispatcher struct {
	onStart func()
}

func (f *fakeDispatcher) StartTaskRequest(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
	f.onStart()
	return &sdkv1.StartTaskResponse{TaskId: "t-1"}, nil
}

// 0023: component_templates.params/digest column migration (idempotent + missing-table skip).
// When U6 added Params and U11 added Digest, only the models changed; after legacy game databases
// passed the baseline they no longer ran AutoMigrate, so production template create/update failed
// with column "params" does not exist. This test locks in the column backfill path.
func TestComponentTemplateColumnsMigration(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m23.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.ComponentTemplate{}))
	// Simulate a legacy database: drop both columns, then run the migration to re-add them
	require.NoError(t, db.Migrator().DropColumn(&model.ComponentTemplate{}, "Params"))
	require.NoError(t, db.Migrator().DropColumn(&model.ComponentTemplate{}, "Digest"))

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateComponentTemplateColumns(context.Background(), sqlDB))
	require.True(t, db.Migrator().HasColumn(&model.ComponentTemplate{}, "Params"))
	require.True(t, db.Migrator().HasColumn(&model.ComponentTemplate{}, "Digest"))

	// Idempotent: repeated runs do not error
	require.NoError(t, migrateComponentTemplateColumns(context.Background(), sqlDB))

	// Database missing the table (fanout replay onto a game DB without it): skip, no empty shell table
	db2, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m23b.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB2, err := db2.DB()
	require.NoError(t, err)
	require.NoError(t, migrateComponentTemplateColumns(context.Background(), sqlDB2))
	require.False(t, db2.Migrator().HasTable(&model.ComponentTemplate{}))
}

// TestComponentTemplateColumnsMigration_LegacyTableShape reproduces the production legacy table
// shape (root cause of the 2026-09-12 deployment incident): the key column's unique constraint
// uses the old table-creation-time name (component_templates_key_key), which differs from the
// model's default uniqueIndex name, and it has no params/digest columns. The migration must
// add columns one by one via AddColumn without touching existing constraints — a degraded
// whole-model AutoMigrate would panic on postgres with constraint does not exist (sqlite is silent but same-rooted).
func TestComponentTemplateColumnsMigration_LegacyTableShape(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m23c.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE component_templates (
		id integer primary key autoincrement,
		created_at datetime, updated_at datetime, deleted_at datetime,
		key text NOT NULL,
		name json NOT NULL,
		description json, category text, icon text, required_functions json,
		tree json NOT NULL, builtin numeric DEFAULT 0, created_by text,
		CONSTRAINT component_templates_key_key UNIQUE (key))`).Error)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateComponentTemplateColumns(context.Background(), sqlDB))
	require.True(t, db.Migrator().HasColumn(&model.ComponentTemplate{}, "Params"))
	require.True(t, db.Migrator().HasColumn(&model.ComponentTemplate{}, "Digest"))
	// Existing unique constraint (the origin='u' autoindex) kept as-is (no index rename/drop)
	var uniIdx []struct {
		Origin string
	}
	require.NoError(t, db.Raw("PRAGMA index_list(component_templates)").Scan(&uniIdx).Error)
	require.NotEmpty(t, uniIdx, "legacy unique constraint must be untouched")
	// After the column backfill the table accepts writes (migration did not break the table)
	require.NoError(t, db.Exec(
		`INSERT INTO component_templates (created_at, updated_at, key, name, tree, builtin)
		 VALUES (datetime(), datetime(), 'smoke', '{"zh-CN":"冒烟"}', '[]', 0)`).Error)
	// Idempotent
	require.NoError(t, migrateComponentTemplateColumns(context.Background(), sqlDB))
}

// 0024: soft-delete residue cleanup migration (idempotent + missing-table skip). After the delete
// path switched to hard deletes, historical soft-deleted rows in legacy databases still occupied
// physical unique indexes (recreating the same key returned duplicate-key 500; seen in production
// on page_specs id=60 / component_templates 5 rows). This test locks in the residue-clearing
// path for the five tables.
func TestSoftDeleteResidueCleanupMigration(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m24.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.PageSpec{}, &model.PageProposal{},
		&model.ComponentTemplate{}, &model.OpenAPISourceBinding{}, &model.RegistrationWarningDB{},
	))

	// Seed one soft-deleted residue row + one live row per table.
	require.NoError(t, db.Exec(`INSERT INTO page_specs (created_at, updated_at, deleted_at, game_id, env, page_key, type, spec_json)
		VALUES (datetime(), datetime(), datetime(), 'demo', 'dev', 'legacy', 'composite', '{}'),
		(datetime(), datetime(), NULL, 'demo', 'dev', 'live', 'composite', '{}')`).Error)
	require.NoError(t, db.Exec(`INSERT INTO page_proposals (created_at, updated_at, deleted_at, game_id, env, proposal_key, page_key)
		VALUES (datetime(), datetime(), datetime(), 'demo', 'dev', 'legacy', 'legacy'),
		(datetime(), datetime(), NULL, 'demo', 'dev', 'live', 'live')`).Error)
	require.NoError(t, db.Exec(`INSERT INTO component_templates (created_at, updated_at, deleted_at, key, name, tree, builtin)
		VALUES (datetime(), datetime(), datetime(), 'legacy', '{}', '[]', 0),
		(datetime(), datetime(), NULL, 'live', '{}', '[]', 0)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO openapi_source_bindings (created_at, updated_at, deleted_at, game_id, env, source_id, binding_id, operation_id, kind)
		VALUES (datetime(), datetime(), datetime(), 'demo', 'dev', 'src', 'legacy', 'op', 'operation'),
		(datetime(), datetime(), NULL, 'demo', 'dev', 'src', 'live', 'op', 'operation')`).Error)
	require.NoError(t, db.Exec(`INSERT INTO registration_warnings (created_at, updated_at, deleted_at, key, game_id, env, agent_id, function_id, code, message, status, count, first_seen, last_seen)
		VALUES (datetime(), datetime(), datetime(), 'legacy', 'demo', 'dev', 'a1', 'f1', 'schema_mismatch', 'm', 'resolved', 1, datetime(), datetime()),
		(datetime(), datetime(), NULL, 'live', 'demo', 'dev', 'a1', 'f1', 'schema_mismatch', 'm', 'active', 1, datetime(), datetime())`).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateSoftDeleteResidue(context.Background(), sqlDB))

	// Residue rows are physically cleared; live rows are kept.
	for _, table := range []string{
		"page_specs", "page_proposals",
		"component_templates", "openapi_source_bindings", "registration_warnings",
	} {
		var dead, alive int64
		require.NoError(t, db.Raw(fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE deleted_at IS NOT NULL", table)).Scan(&dead).Error)
		require.NoError(t, db.Raw(fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE deleted_at IS NULL", table)).Scan(&alive).Error)
		assert.Zero(t, dead, table+" 的软删残留应被清除")
		assert.Equal(t, int64(1), alive, table+" 的活跃行应保留")
	}

	// Idempotent: repeated runs do not error.
	require.NoError(t, migrateSoftDeleteResidue(context.Background(), sqlDB))

	// Database without these tables (fanout replay): skip, no empty shell tables.
	db2, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m24b.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB2, err := db2.DB()
	require.NoError(t, err)
	require.NoError(t, migrateSoftDeleteResidue(context.Background(), sqlDB2))
	require.False(t, db2.Migrator().HasTable(&model.PageSpec{}))
}

// TestRoleAdminSoftDeleteCleanupMigration verifies 0026: roles/admins soft-deleted residue rows
// are physically cleared, live rows kept, dangling admin_roles links cleaned up, idempotent, missing-table skip.
func TestRoleAdminSoftDeleteCleanupMigration(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m26.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Admin{}, &model.AdminRole{}))

	// Seed one soft-deleted residue row + one live row in roles/admins; admin_roles points at a residue role + a live role.
	require.NoError(t, db.Exec(`INSERT INTO roles (created_at, updated_at, deleted_at, name)
		VALUES (datetime(), datetime(), datetime(), 'legacy-role'),
		(datetime(), datetime(), NULL, 'live-role')`).Error)
	require.NoError(t, db.Exec(`INSERT INTO admins (created_at, updated_at, deleted_at, username)
		VALUES (datetime(), datetime(), datetime(), 'legacy-admin'),
		(datetime(), datetime(), NULL, 'live-admin')`).Error)
	require.NoError(t, db.Exec(`INSERT INTO admin_roles (created_at, updated_at, admin_id, role_id)
		VALUES (datetime(), datetime(), 1, 1),
		(datetime(), datetime(), 2, 2)`).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateRoleAdminSoftDelete(context.Background(), sqlDB))

	for _, table := range []string{"roles", "admins"} {
		var dead, alive int64
		require.NoError(t, db.Raw(fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE deleted_at IS NOT NULL", table)).Scan(&dead).Error)
		require.NoError(t, db.Raw(fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE deleted_at IS NULL", table)).Scan(&alive).Error)
		assert.Zero(t, dead, table+" 的软删残留应被清除")
		assert.Equal(t, int64(1), alive, table+" 的活跃行应保留")
	}
	var dangling int64
	require.NoError(t, db.Raw(`SELECT COUNT(*) FROM admin_roles ar
		LEFT JOIN roles r ON r.id = ar.role_id WHERE r.id IS NULL`).Scan(&dangling).Error)
	assert.Zero(t, dangling, "admin_roles 悬挂关联应被清除")

	// Idempotent: repeated runs do not error.
	require.NoError(t, migrateRoleAdminSoftDelete(context.Background(), sqlDB))

	// Database missing the table: skip, no empty shell table.
	db2, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m26b.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB2, err := db2.DB()
	require.NoError(t, err)
	require.NoError(t, migrateRoleAdminSoftDelete(context.Background(), sqlDB2))
	require.False(t, db2.Migrator().HasTable(&model.Role{}))
}

// TestRoleAdminSoftDeleteCleanupMigration_ErrorBranches covers 0026's error and skip branches:
// wrapGorm probe failure, table present but without a deleted_at column (HasColumn skip), and
// DELETE failures in purge / dangling-link cleanup (raw Exec bypasses gorm callbacks, so
// injection uses sqlite RAISE triggers).
func TestRoleAdminSoftDeleteCleanupMigration_ErrorBranches(t *testing.T) {
	// All wrapGorm dialect probes fail -> return an error.
	t.Run("wrapGorm 探测失败", func(t *testing.T) {
		sqlDB, mock, err := sqlmock.New()
		require.NoError(t, err)
		t.Cleanup(func() { _ = sqlDB.Close() })
		mock.ExpectQuery("SELECT COUNT").WillReturnError(assert.AnError)
		mock.ExpectQuery("SELECT CURRENT_SETTING").WillReturnError(assert.AnError)
		mock.ExpectQuery("SELECT @@version_comment").WillReturnError(assert.AnError)
		assert.Error(t, migrateRoleAdminSoftDelete(context.Background(), sqlDB))
	})

	// Table present but missing the deleted_at column (a column-pruned legacy shape) -> skip and add nothing.
	t.Run("缺 deleted_at 列跳过", func(t *testing.T) {
		db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m26c.db"), &gorm.Config{})
		require.NoError(t, err)
		require.NoError(t, db.Exec(`CREATE TABLE roles (id integer primary key, name text)`).Error)
		require.NoError(t, db.Exec(`CREATE TABLE admins (id integer primary key, username text)`).Error)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		require.NoError(t, migrateRoleAdminSoftDelete(context.Background(), sqlDB))
		assert.False(t, db.Migrator().HasColumn(&model.Role{}, "DeletedAt"), "不应给存量表补列")
	})

	// A RAISE trigger on roles blocks the DELETE -> the purge failure propagates.
	t.Run("purge DELETE 失败", func(t *testing.T) {
		db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m26d.db"), &gorm.Config{})
		require.NoError(t, err)
		require.NoError(t, db.AutoMigrate(&model.Role{}))
		require.NoError(t, db.Exec(`INSERT INTO roles (created_at, updated_at, deleted_at, name)
			VALUES (datetime(), datetime(), datetime(), 'legacy')`).Error)
		require.NoError(t, db.Exec(`CREATE TRIGGER block_purge BEFORE DELETE ON roles
			BEGIN SELECT RAISE(ABORT, 'injected purge failure'); END`).Error)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		err = migrateRoleAdminSoftDelete(context.Background(), sqlDB)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "purge soft-deleted rows from roles")
	})

	// A RAISE trigger on admin_roles blocks the dangling-link cleanup DELETE (roles/admins purge succeeds as a no-op).
	t.Run("悬挂收口 DELETE 失败", func(t *testing.T) {
		db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m26e.db"), &gorm.Config{})
		require.NoError(t, err)
		require.NoError(t, db.AutoMigrate(&model.Role{}, &model.Admin{}, &model.AdminRole{}))
		require.NoError(t, db.Exec(`INSERT INTO roles (created_at, updated_at, name)
			VALUES (datetime(), datetime(), 'live')`).Error)
		require.NoError(t, db.Exec(`INSERT INTO admin_roles (created_at, updated_at, admin_id, role_id)
			VALUES (datetime(), datetime(), 1, 999)`).Error)
		require.NoError(t, db.Exec(`CREATE TRIGGER block_dangling BEFORE DELETE ON admin_roles
			BEGIN SELECT RAISE(ABORT, 'injected dangling failure'); END`).Error)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		err = migrateRoleAdminSoftDelete(context.Background(), sqlDB)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "purge dangling admin_roles")
	})
}

// 0036: announcement_games table migration (#45 announcement<->game M2M binding). New tables are
// created via CreateTable after a HasTable check (same pattern as 0019); idempotent: skip if present.
func TestAnnouncementGamesTableMigration(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m36.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)

	require.NoError(t, migrateAnnouncementGamesTable(context.Background(), sqlDB))
	require.True(t, db.Migrator().HasTable(&model.AnnouncementGame{}))

	// Idempotent: repeated runs do not error
	require.NoError(t, migrateAnnouncementGamesTable(context.Background(), sqlDB))
}

// 0042: alerts workflow-state four-column migration (risk-event extension). Legacy shape: a
// hand-written CREATE TABLE with only the old columns (no handle_*) -> AddColumn fills them in
// one by one + existing rows backfilled to pending; idempotent; missing-table skip (fanout replay builds no shell).
func TestAlertHandlingColumnsMigration_LegacyTableShape(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m42.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE alerts (
		id integer primary key autoincrement,
		created_at datetime, updated_at datetime, deleted_at datetime,
		alert_id text NOT NULL,
		type text, level text, message text, source text, status text,
		details json, metadata json, created_by text,
		CONSTRAINT alerts_alert_id_key UNIQUE (alert_id))`).Error)
	// Existing rows: backfilled to pending after the migration (the workflow's honest initial state)
	require.NoError(t, db.Exec(
		`INSERT INTO alerts (created_at, updated_at, alert_id, type, level, message, source, status)
		 VALUES (datetime(), datetime(), 'legacy-1', 'capture_rule_hit', 'critical', 'm', 'capture', 'firing'),
		 (datetime(), datetime(), 'legacy-2', 'infra', 'warning', 'm', 'system', 'firing')`).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateAlertHandlingColumns(context.Background(), sqlDB))
	for _, col := range []string{"HandleStatus", "HandledBy", "HandledRemark", "HandledAt"} {
		require.True(t, db.Migrator().HasColumn(&model.Alert{}, col), col)
	}
	var pending int64
	require.NoError(t, db.Raw(`SELECT count(*) FROM alerts WHERE handle_status = 'pending'`).Scan(&pending).Error)
	require.EqualValues(t, 2, pending, "legacy rows backfilled to pending")
	// Existing unique constraint kept as-is
	var uniIdx []struct {
		Origin string
	}
	require.NoError(t, db.Raw("PRAGMA index_list(alerts)").Scan(&uniIdx).Error)
	require.NotEmpty(t, uniIdx, "legacy unique constraint must be untouched")
	// Idempotent
	require.NoError(t, migrateAlertHandlingColumns(context.Background(), sqlDB))
}

// 0042 missing-table skip: databases without an alerts table (fanout replay) neither error nor build shells.
func TestAlertHandlingColumnsMigration_MissingTableSkips(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m42skip.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateAlertHandlingColumns(context.Background(), sqlDB))
	require.False(t, db.Migrator().HasTable("alerts"))
}

// 0043: alerts scope columns game_id/env (4862 ops alert list filters by game/env). Legacy shape: a
// hand-written CREATE TABLE with only the old columns (no game_id/env) -> AddColumn fills them in one by one;
// existing rows are not backfilled (historical alerts have no scope, honestly left empty); idempotent; missing-table skip.
func TestAlertScopeColumnsMigration_LegacyTableShape(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m43.db"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE alerts (
		id integer primary key autoincrement,
		created_at datetime, updated_at datetime, deleted_at datetime,
		alert_id text NOT NULL,
		type text, level text, message text, source text, status text,
		details json, metadata json, created_by text,
		CONSTRAINT alerts_alert_id_key UNIQUE (alert_id))`).Error)
	// Existing rows: game_id/env left empty (NULL) after the migration, no backfill
	require.NoError(t, db.Exec(
		`INSERT INTO alerts (created_at, updated_at, alert_id, type, level, message, source, status)
		VALUES (datetime(), datetime(), 'legacy-s1', 'capture_rule_hit', 'critical', 'm', 'capture', 'firing')`).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateAlertScopeColumns(context.Background(), sqlDB))
	for _, col := range []string{"GameID", "Env"} {
		require.True(t, db.Migrator().HasColumn(&model.Alert{}, col), col)
	}
	// Existing rows keep empty game_id/env (NULL or empty string), no backfill
	var nullCount int64
	require.NoError(t, db.Raw(`SELECT count(*) FROM alerts WHERE game_id IS NULL OR game_id = ''`).Scan(&nullCount).Error)
	require.EqualValues(t, 1, nullCount, "legacy rows keep empty game_id/env")
	// Existing unique constraint kept as-is
	var uniIdx []struct {
		Origin string
	}
	require.NoError(t, db.Raw("PRAGMA index_list(alerts)").Scan(&uniIdx).Error)
	require.NotEmpty(t, uniIdx, "legacy unique constraint must be untouched")
	// Idempotent
	require.NoError(t, migrateAlertScopeColumns(context.Background(), sqlDB))
}

// 0043 missing-table skip: databases without an alerts table (fanout replay) neither error nor build shells.
func TestAlertScopeColumnsMigration_MissingTableSkips(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/m43skip.db"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, migrateAlertScopeColumns(context.Background(), sqlDB))
	require.False(t, db.Migrator().HasTable("alerts"))
}
