package svc

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/db/migrate"
	"github.com/cuihairu/croupier/internal/model"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	gsqlite "github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openMigrationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "migrate.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	return db
}

// TestGoMigrationsRegistered pins the numbered Go migrations so the provider
// sees exactly versions 1..4 on the production path.
func TestGoMigrationsRegistered(t *testing.T) {
	db := openMigrationTestDB(t)
	version, err := migrate.EnsureUpToDate(context.Background(), db, migrate.ScopeSingle, autoMigrate)
	if err != nil {
		t.Fatalf("EnsureUpToDate: %v", err)
	}
	if version != migrate.MinimumRequiredVersion {
		t.Fatalf("version = %d, want %d (Go migrations not collected by provider?)", version, migrate.MinimumRequiredVersion)
	}

	// Second boot is a no-op catch-up and must not re-run the baseline.
	calls := 0
	wrapped := func(db *gorm.DB) error {
		calls++
		return autoMigrate(db)
	}
	if _, err := migrate.EnsureUpToDate(context.Background(), db, migrate.ScopeSingle, wrapped); err != nil {
		t.Fatalf("second EnsureUpToDate: %v", err)
	}
	if calls != 0 {
		t.Fatalf("baseline ran %d times on up-to-date database, want 0", calls)
	}
}

// TestEnsureUpToDate_ConvertsLegacyVarcharEnum simulates a pre-versioning
// database whose enum column is still varchar: the baseline bridge must
// convert values (not destroy them) and the Go migrations must complete.
func TestEnsureUpToDate_ConvertsLegacyVarcharEnum(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.Exec("CREATE TABLE function_contracts (id INTEGER PRIMARY KEY, capability VARCHAR(16))").Error; err != nil {
		t.Fatalf("seed legacy table: %v", err)
	}
	if err := db.Exec("INSERT INTO function_contracts (id, capability) VALUES (1, 'delete'), (2, 'create')").Error; err != nil {
		t.Fatalf("seed legacy rows: %v", err)
	}

	if _, err := migrate.EnsureUpToDate(context.Background(), db, migrate.ScopeSingle, autoMigrate); err != nil {
		t.Fatalf("EnsureUpToDate: %v", err)
	}

	var caps []int
	if err := db.Raw("SELECT capability FROM function_contracts ORDER BY id").Scan(&caps).Error; err != nil {
		t.Fatalf("read back capability: %v", err)
	}
	if len(caps) != 2 || caps[0] != 6 || caps[1] != 4 {
		t.Fatalf("capability values = %v, want [6 4] ('delete'->6, 'create'->4)", caps)
	}
}

// TestProbeDialect_Sqlite covers the dialect probe used by Go migrations.
func TestProbeDialect_Sqlite(t *testing.T) {
	db := openMigrationTestDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	dialect, err := probeDialect(sqlDB)
	if err != nil {
		t.Fatalf("probeDialect: %v", err)
	}
	if dialect != "sqlite" {
		t.Fatalf("dialect = %q, want sqlite", dialect)
	}
	wrapped, err := wrapGorm(sqlDB)
	if err != nil {
		t.Fatalf("wrapGorm: %v", err)
	}
	if wrapped.Dialector == nil || wrapped.Name() != "sqlite" {
		t.Fatalf("wrapped dialector = %+v, want sqlite", wrapped.Dialector)
	}
}

// TestGoMigrations_TaskSchedulesCatchUp regression: an existing database past the baseline
// (AutoMigrate no longer runs) obtains the two task_schedules tables via the 0014 catch-up;
// otherwise GET /api/v1/schedules 500s on deployed databases (missing tables).
func TestGoMigrations_TaskSchedulesCatchUp(t *testing.T) {
	db := openMigrationTestDB(t)
	ctx := context.Background()

	// Simulate an existing deployment: only the baseline (AutoMigrate over all models) plus the goose table
	// set of the 0013 era ran; the two TaskSchedule tables are treated as "0014 new tables that do not exist yet".
	if err := autoMigrate(db); err != nil {
		t.Fatalf("autoMigrate: %v", err)
	}
	// Drop the tables 0014 backfills, simulating a database baselined before 6aba002b6.
	if err := db.Migrator().DropTable("task_schedules", "task_schedule_run_logs"); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if _, err := migrate.EnsureUpToDate(ctx, db, migrate.ScopeSingle, func(db *gorm.DB) error {
		return nil // baseline already done; AutoMigrate must not run again
	}); err != nil {
		t.Fatalf("EnsureUpToDate: %v", err)
	}
	if !db.Migrator().HasTable("task_schedules") {
		t.Fatal("task_schedules 未由 0014 迁移创建")
	}
	if !db.Migrator().HasTable("task_schedule_run_logs") {
		t.Fatal("task_schedule_run_logs 未由 0014 迁移创建")
	}
}

// TestGoMigrations_AgentSessionAddrCatchUp regression: an existing meta database obtains the
// agent_sessions.addr column via 0015 (the IP dependency of the HA cross-instance node view);
// game databases without the table do not get an empty shell table on replay.
func TestGoMigrations_AgentSessionAddrCatchUp(t *testing.T) {
	db := openMigrationTestDB(t)
	ctx := context.Background()

	if err := reg.MigrateAgentSessions(db); err != nil {
		t.Fatalf("migrate agent sessions: %v", err)
	}
	// Simulate the old schema of the 0014 era (no addr column) — sqlite's DropColumn
	// rebuilds the table and loses the unique index, so creating the table with the old structure directly is more faithful.
	if err := db.Migrator().DropTable(&reg.AgentSessionDB{}); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	if err := db.Exec(`CREATE TABLE agent_sessions (
		id integer primary key autoincrement,
		agent_id text not null, game_id text, env text, version text,
		region text, zone text, labels text, functions text, providers text,
		expire_at datetime, last_seen datetime,
		created_at datetime, updated_at datetime, deleted_at datetime)`).Error; err != nil {
		t.Fatalf("create legacy table: %v", err)
	}
	if err := db.Exec("CREATE UNIQUE INDEX idx_agent_sessions_agent ON agent_sessions(agent_id)").Error; err != nil {
		t.Fatalf("create unique index: %v", err)
	}
	if _, err := migrate.EnsureUpToDate(ctx, db, migrate.ScopeSingle, func(db *gorm.DB) error {
		return nil
	}); err != nil {
		t.Fatalf("EnsureUpToDate: %v", err)
	}
	if !db.Migrator().HasColumn(&reg.AgentSessionDB{}, "Addr") {
		t.Fatal("addr column not backfilled by 0015")
	}

	// Persistence round-trip: Addr is stored and read back.
	m := reg.NewAgentSessionModel(db)
	if err := m.Upsert(ctx, &reg.AgentSession{
		AgentID: "ag-1", GameID: "g", Env: "prod",
		Addr: "10.1.2.3:54321", ExpireAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	sessions, err := m.LoadActiveSessions(ctx)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("load: %v (n=%d)", err, len(sessions))
	}
	if sessions[0].Addr != "10.1.2.3:54321" {
		t.Fatalf("addr round-trip = %q, want 10.1.2.3:54321", sessions[0].Addr)
	}
}

// TestGoMigrations_ContractExecutionStateCatchUp regression (D2/T3): an existing database past the
// baseline (no execution_state column, contract rows already present) obtains the column via the
// 0025 catch-up, with existing rows backfilled to bound by the DEFAULT; new rows explicitly written as unbound keep their value in a round-trip.
func TestGoMigrations_ContractExecutionStateCatchUp(t *testing.T) {
	db := openMigrationTestDB(t)
	ctx := context.Background()

	if err := autoMigrate(db); err != nil {
		t.Fatalf("autoMigrate: %v", err)
	}
	// First insert a contract row from before the 0025 era, then drop the column to simulate the legacy shape (sqlite's
	// DropColumn rebuilds the table but keeps row data).
	if err := db.Exec(`INSERT INTO function_contracts
		(game_id, env, function_id, execution, created_at, updated_at)
		VALUES ('g', 'e', 'player.get', 'sync', datetime('now'), datetime('now'))`).Error; err != nil {
		t.Fatalf("seed legacy row: %v", err)
	}
	if err := db.Migrator().DropColumn(&model.FunctionContract{}, "ExecutionState"); err != nil {
		t.Fatalf("drop column: %v", err)
	}
	if _, err := migrate.EnsureUpToDate(ctx, db, migrate.ScopeSingle, func(db *gorm.DB) error {
		return nil // baseline already done; AutoMigrate must not run again
	}); err != nil {
		t.Fatalf("EnsureUpToDate: %v", err)
	}
	if !db.Migrator().HasColumn(&model.FunctionContract{}, "ExecutionState") {
		t.Fatal("execution_state column not backfilled by 0025")
	}
	var state string
	if err := db.Raw("SELECT execution_state FROM function_contracts WHERE function_id = 'player.get'").Scan(&state).Error; err != nil {
		t.Fatalf("read legacy row state: %v", err)
	}
	if state != "bound" {
		t.Fatalf("legacy row execution_state = %q, want bound (DEFAULT backfill)", state)
	}

	// A new row explicitly written as unbound keeps its value in a round-trip (the write shape of the T4 upload pipeline).
	if err := db.Exec("UPDATE function_contracts SET execution_state = 'unbound' WHERE function_id = 'player.get'").Error; err != nil {
		t.Fatalf("flip to unbound: %v", err)
	}
	state = ""
	if err := db.Raw("SELECT execution_state FROM function_contracts WHERE function_id = 'player.get'").Scan(&state).Error; err != nil {
		t.Fatalf("read flipped state: %v", err)
	}
	if state != "unbound" {
		t.Fatalf("execution_state round-trip = %q, want unbound", state)
	}

	// A gorm zero-value insert goes through the column DEFAULT → bound.
	if err := db.Exec(`INSERT INTO function_contracts
		(game_id, env, function_id, execution, created_at, updated_at)
		VALUES ('g', 'e', 'mail.send', 'sync', datetime('now'), datetime('now'))`).Error; err != nil {
		t.Fatalf("insert default row: %v", err)
	}
	state = ""
	if err := db.Raw("SELECT execution_state FROM function_contracts WHERE function_id = 'mail.send'").Scan(&state).Error; err != nil {
		t.Fatalf("read default row state: %v", err)
	}
	if state != "bound" {
		t.Fatalf("new row execution_state = %q, want bound (column DEFAULT)", state)
	}
}

// TestAddContractExecutionStateColumnIdempotent: 0025 skips when the column already exists
// (idempotent); databases without the table (e.g. meta tables replayed onto game databases) also skip.
func TestAddContractExecutionStateColumnIdempotent(t *testing.T) {
	sqlDB := openRawSQLiteDBG(t)
	if err := addContractExecutionStateColumn(context.Background(), sqlDB); err != nil {
		t.Fatalf("missing table should skip, got %v", err)
	}

	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "idem.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.FunctionContract{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sqlDB2, err := db.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := addContractExecutionStateColumn(context.Background(), sqlDB2); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
	}
}

// TestGoMigrations_MenuItemTablesCatchUp regression (T-M1/T-M4): an existing database past the
// baseline (no menu_items table, no page_specs.menu_id column, page rows already present) gets the
// table created and column added via the 0027 catch-up, with existing rows preserved — proven on production postgres:
// the menus API 500s on the missing table, and the page save/publish chain breaks on the all-fields INSERT with
// column "menu_id" does not exist (sqlite/dev environments build all columns via AutoMigrateGame, so CI cannot catch it).
func TestGoMigrations_MenuItemTablesCatchUp(t *testing.T) {
	db := openMigrationTestDB(t)
	ctx := context.Background()

	if err := autoMigrate(db); err != nil {
		t.Fatalf("autoMigrate: %v", err)
	}
	// First insert a page row from before the menu era, then drop the column + drop the table to simulate the legacy shape (sqlite's
	// DropColumn rebuilds the table but keeps row data).
	if err := db.Exec(`INSERT INTO page_specs
		(game_id, env, page_key, status, spec_json, created_at, updated_at)
		VALUES ('demo_game', 'dev', 'resource--player', 'published', '{}', datetime('now'), datetime('now'))`).Error; err != nil {
		t.Fatalf("seed legacy row: %v", err)
	}
	if err := db.Migrator().DropColumn(&model.PageSpec{}, "MenuID"); err != nil {
		t.Fatalf("drop menu_id: %v", err)
	}
	if err := db.Migrator().DropTable(&model.MenuItem{}); err != nil {
		t.Fatalf("drop menu_items: %v", err)
	}
	if _, err := migrate.EnsureUpToDate(ctx, db, migrate.ScopeSingle, func(db *gorm.DB) error {
		return nil // baseline already done; AutoMigrate must not run again
	}); err != nil {
		t.Fatalf("EnsureUpToDate: %v", err)
	}
	if !db.Migrator().HasTable(&model.MenuItem{}) {
		t.Fatal("menu_items table not created by 0027")
	}
	if !db.Migrator().HasColumn(&model.PageSpec{}, "MenuID") {
		t.Fatal("page_specs.menu_id not backfilled by 0027")
	}
	var count int64
	if err := db.Raw("SELECT COUNT(*) FROM page_specs WHERE page_key = 'resource--player'").Scan(&count).Error; err != nil {
		t.Fatalf("read legacy row: %v", err)
	}
	if count != 1 {
		t.Fatalf("legacy page_specs row lost: %d", count)
	}
	// The created menu_items accepts writes (with the uniqueIndex, a second write with the same scope key should be rejected)
	if err := db.Exec(`INSERT INTO menu_items (created_at, updated_at, game_id, env, menu_key, labels, is_visible)
		VALUES (datetime('now'), datetime('now'), 'demo_game', 'dev', 'ops', '{}', 1)`).Error; err != nil {
		t.Fatalf("insert menu_items: %v", err)
	}
	if err := db.Exec(`INSERT INTO menu_items (created_at, updated_at, game_id, env, menu_key, labels, is_visible)
		VALUES (datetime('now'), datetime('now'), 'demo_game', 'dev', 'ops', '{}', 1)`).Error; err == nil {
		t.Fatal("duplicate scope key should violate unique index")
	}
	// After the column is added, attaching a menu to a page (all-fields UPDATE with the menu_id column) no longer reports a missing column
	var menuID uint
	if err := db.Raw("SELECT id FROM menu_items LIMIT 1").Scan(&menuID).Error; err != nil {
		t.Fatalf("read menu id: %v", err)
	}
	if err := db.Exec("UPDATE page_specs SET menu_id = ? WHERE page_key = 'resource--player'", menuID).Error; err != nil {
		t.Fatalf("update menu_id: %v", err)
	}
}

// TestMigrateMenuItemTablesIdempotent: 0027 skips when tables and columns already exist (idempotent);
// an empty database does not error on the missing page_specs table (menu_items is still created, following the 0019 create-table precedent).
func TestMigrateMenuItemTablesIdempotent(t *testing.T) {
	sqlDB := openRawSQLiteDBG(t)
	if err := migrateMenuItemTables(context.Background(), sqlDB); err != nil {
		t.Fatalf("empty db should not error, got %v", err)
	}

	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "m27.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.PageSpec{}, &model.MenuItem{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sqlDB2, err := db.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := migrateMenuItemTables(context.Background(), sqlDB2); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
	}
}

// TestMigrateSDKVersionHighwatermarkIdempotent: 0028 skips when the table already exists
// (idempotent); an empty database does not error.
func TestMigrateSDKVersionHighwatermarkIdempotent(t *testing.T) {
	sqlDB := openRawSQLiteDBG(t)
	if err := migrateSDKVersionHighwatermark(context.Background(), sqlDB); err != nil {
		t.Fatalf("empty db should not error, got %v", err)
	}

	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "m28.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.SDKVersionHighwatermark{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sqlDB2, err := db.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := migrateSDKVersionHighwatermark(context.Background(), sqlDB2); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
	}
}

// TestGoMigrations_SDKHighwatermarkCatchUp regression: an existing database past the baseline
// (the baseline completed before the model change, AutoMigrateGame no longer runs — the production gap shape
// that the CI sqlite environment cannot catch) gets sdk_version_highwatermarks created via the 0028 catch-up,
// with the unique index and write semantics usable.
func TestGoMigrations_SDKHighwatermarkCatchUp(t *testing.T) {
	db := openMigrationTestDB(t)
	ctx := context.Background()

	if err := autoMigrate(db); err != nil {
		t.Fatalf("autoMigrate: %v", err)
	}
	// Simulate an existing database: the table was added to the model only after the baseline → the database lacks it.
	if err := db.Migrator().DropTable(&model.SDKVersionHighwatermark{}); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	if _, err := migrate.EnsureUpToDate(ctx, db, migrate.ScopeSingle, func(db *gorm.DB) error {
		return nil // baseline already done; AutoMigrate must not run again
	}); err != nil {
		t.Fatalf("EnsureUpToDate: %v", err)
	}
	if !db.Migrator().HasTable(&model.SDKVersionHighwatermark{}) {
		t.Fatal("sdk_version_highwatermarks table not created by 0028")
	}
	// The created table accepts writes; the (game_id, env, sdk_language) unique index is enforced.
	if err := db.Exec(`INSERT INTO sdk_version_highwatermarks
		(updated_at, game_id, env, sdk_language, sdk_version)
		VALUES (datetime('now'), 'demo_game', 'dev', 'go', '0.3.0')`).Error; err != nil {
		t.Fatalf("insert row: %v", err)
	}
	if err := db.Exec(`INSERT INTO sdk_version_highwatermarks
		(updated_at, game_id, env, sdk_language, sdk_version)
		VALUES (datetime('now'), 'demo_game', 'dev', 'go', '0.2.0')`).Error; err == nil {
		t.Fatal("duplicate scope key should violate unique index")
	}
}

// TestGoMigrations_FunctionVersionFloorsCatchUp regression (0030): existing databases past the baseline
// no longer run AutoMigrate — function_version_floors must be created by 0030,
// otherwise reads/writes of function-level version floors break the registry evaluation/settings APIs outright.
func TestGoMigrations_FunctionVersionFloorsCatchUp(t *testing.T) {
	db := openMigrationTestDB(t)
	ctx := context.Background()

	if err := autoMigrate(db); err != nil {
		t.Fatalf("autoMigrate: %v", err)
	}
	if err := db.Migrator().DropTable(&model.FunctionVersionFloor{}); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	if _, err := migrate.EnsureUpToDate(ctx, db, migrate.ScopeSingle, func(db *gorm.DB) error {
		return nil // baseline already done; AutoMigrate must not run again
	}); err != nil {
		t.Fatalf("EnsureUpToDate: %v", err)
	}
	if !db.Migrator().HasTable(&model.FunctionVersionFloor{}) {
		t.Fatal("function_version_floors table not created by 0030")
	}
	// The created table accepts writes (physical unique index game+env+function).
	if err := db.Exec(`INSERT INTO function_version_floors
		(created_at, updated_at, game_id, env, function_id, min_version, updated_by)
		VALUES (datetime('now'), datetime('now'), 'demo_game', 'dev', 'player.ban', '0.3.0', 'admin')`).Error; err != nil {
		t.Fatalf("insert row: %v", err)
	}
	// Idempotent: run the migration body again (skips existing, no error).
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB: %v", err)
	}
	if err := migrateFunctionVersionFloorTable(ctx, sqlDB); err != nil {
		t.Fatalf("0030 rerun: %v", err)
	}
}

// TestGoMigrations_ContractVersionsCatchUp regression (B2/0029): existing databases past the baseline
// no longer run AutoMigrate — function_contract_versions must be created by 0029,
// otherwise history writes in the registration chain (same transaction as the contract write) break the entire registration.
func TestGoMigrations_ContractVersionsCatchUp(t *testing.T) {
	db := openMigrationTestDB(t)
	ctx := context.Background()

	if err := autoMigrate(db); err != nil {
		t.Fatalf("autoMigrate: %v", err)
	}
	if err := db.Migrator().DropTable(&model.FunctionContractVersion{}); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	if _, err := migrate.EnsureUpToDate(ctx, db, migrate.ScopeSingle, func(db *gorm.DB) error {
		return nil // baseline already done; AutoMigrate must not run again
	}); err != nil {
		t.Fatalf("EnsureUpToDate: %v", err)
	}
	if !db.Migrator().HasTable(&model.FunctionContractVersion{}) {
		t.Fatal("function_contract_versions table not created by 0029")
	}
	// The created table accepts writes, and seq is non-unique (multi-instance races may tie; reads sort by seq,id).
	for i := 0; i < 2; i++ {
		if err := db.Exec(`INSERT INTO function_contract_versions
			(created_at, updated_at, game_id, env, function_id, seq, change_type)
			VALUES (datetime('now'), datetime('now'), 'demo_game', 'dev', 'player.ban', 1, 'updated')`).Error; err != nil {
			t.Fatalf("insert row: %v", err)
		}
	}
	// Idempotent: run the migration body again (skips existing, no error).
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB: %v", err)
	}
	if err := migrateFunctionContractVersionTable(ctx, sqlDB); err != nil {
		t.Fatalf("0029 rerun: %v", err)
	}
}

// TestGoMigrations_ContractRemovalPendingCatchUp regression (removal grace): an existing database past
// the baseline (no removal_pending_at column, contract rows already present) obtains the column via the
// 0031 catch-up, with existing rows backfilled to NULL (non-pending semantics — the flag is written only by
// the registration surface's Removed branch; adding the column must not mislabel existing contracts as removed).
func TestGoMigrations_ContractRemovalPendingCatchUp(t *testing.T) {
	db := openMigrationTestDB(t)
	ctx := context.Background()

	if err := autoMigrate(db); err != nil {
		t.Fatalf("autoMigrate: %v", err)
	}
	// First insert a contract row from before the 0031 era, then drop the column to simulate the legacy shape.
	if err := db.Exec(`INSERT INTO function_contracts
		(game_id, env, function_id, execution, created_at, updated_at)
		VALUES ('g', 'e', 'player.get', 'sync', datetime('now'), datetime('now'))`).Error; err != nil {
		t.Fatalf("seed legacy row: %v", err)
	}
	if err := db.Migrator().DropColumn(&model.FunctionContract{}, "RemovalPendingAt"); err != nil {
		t.Fatalf("drop column: %v", err)
	}
	if _, err := migrate.EnsureUpToDate(ctx, db, migrate.ScopeSingle, func(db *gorm.DB) error {
		return nil // baseline already done; AutoMigrate must not run again
	}); err != nil {
		t.Fatalf("EnsureUpToDate: %v", err)
	}
	if !db.Migrator().HasColumn(&model.FunctionContract{}, "RemovalPendingAt") {
		t.Fatal("removal_pending_at column not backfilled by 0031")
	}
	var count int
	if err := db.Raw("SELECT COUNT(*) FROM function_contracts WHERE function_id = 'player.get' AND removal_pending_at IS NULL").Scan(&count).Error; err != nil {
		t.Fatalf("read legacy row: %v", err)
	}
	if count != 1 {
		t.Fatalf("legacy row removal_pending_at not NULL after 0031 catch-up (rows=%d)", count)
	}
}

// TestAddContractRemovalPendingColumnIdempotent: 0031 skips when the column already exists
// (idempotent); databases without the table (e.g. meta tables replayed onto game databases) also skip.
func TestAddContractRemovalPendingColumnIdempotent(t *testing.T) {
	sqlDB := openRawSQLiteDBG(t)
	if err := migrateContractRemovalPendingColumn(context.Background(), sqlDB); err != nil {
		t.Fatalf("missing table should skip, got %v", err)
	}

	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "idem0031.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.FunctionContract{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sqlDB2, err := db.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := migrateContractRemovalPendingColumn(context.Background(), sqlDB2); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
	}
}

// TestGoMigrations_ProviderMetadataCatchUp regression (0033, OPEN-ISSUES #11):
// existing databases past the baseline no longer run AutoMigrate — provider_metadata must be
// created by 0033, otherwise metadata projection writes in the registration chain all degrade to warnings and the
// dropdown options have no source after restart. The unique index (game_id, env, service_id, meta_key) and upsert semantics are usable.
func TestGoMigrations_ProviderMetadataCatchUp(t *testing.T) {
	db := openMigrationTestDB(t)
	ctx := context.Background()

	if err := autoMigrate(db); err != nil {
		t.Fatalf("autoMigrate: %v", err)
	}
	// Simulate an existing database: the table was added to the model only after the baseline → the database lacks it.
	if err := db.Migrator().DropTable(&model.ProviderMetadata{}); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	if _, err := migrate.EnsureUpToDate(ctx, db, migrate.ScopeSingle, func(db *gorm.DB) error {
		return nil // baseline already done; AutoMigrate must not run again
	}); err != nil {
		t.Fatalf("EnsureUpToDate: %v", err)
	}
	if !db.Migrator().HasTable(&model.ProviderMetadata{}) {
		t.Fatal("provider_metadata table not created by 0033")
	}
	// The created table accepts writes; the (game_id, env, service_id, meta_key) unique index is enforced.
	if err := db.Exec(`INSERT INTO provider_metadata
		(updated_at, game_id, env, service_id, meta_key, meta_value)
		VALUES (datetime('now'), 'demo_game', 'dev', 'svc-1', 'serverId', 's-1')`).Error; err != nil {
		t.Fatalf("insert row: %v", err)
	}
	if err := db.Exec(`INSERT INTO provider_metadata
		(updated_at, game_id, env, service_id, meta_key, meta_value)
		VALUES (datetime('now'), 'demo_game', 'dev', 'svc-1', 'serverId', 's-2')`).Error; err == nil {
		t.Fatal("duplicate EAV key should violate unique index")
	}
	// Idempotent: run the migration body again (skips existing, no error).
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB: %v", err)
	}
	if err := migrateProviderMetadataTable(ctx, sqlDB); err != nil {
		t.Fatalf("0033 rerun: %v", err)
	}
}

// TestGoMigrations_EmailVerificationCatchUp regression (batch 2 of #51c): an existing database past
// the baseline (no email_verifications table, no admins.email_verified
// column, admin rows already present) gets the table created and column added via the 0037 catch-up, with existing rows preserved — adding tables/
// columns in the model does not equal migration complete (same-family lesson as 0023/0027: all green locally, breaks on production postgres immediately).
func TestGoMigrations_EmailVerificationCatchUp(t *testing.T) {
	db := openMigrationTestDB(t)
	ctx := context.Background()

	if err := autoMigrate(db); err != nil {
		t.Fatalf("autoMigrate: %v", err)
	}
	// Insert an existing admin row, then drop the column + drop the table to simulate the pre-0037 shape.
	if err := db.Exec(`INSERT INTO admins (username, nickname, email, password_hash, status, created_at, updated_at)
		VALUES ('legacyadmin', 'Legacy', 'legacy@example.com', 'x', 1, datetime('now'), datetime('now'))`).Error; err != nil {
		t.Fatalf("seed legacy admin: %v", err)
	}
	if err := db.Migrator().DropColumn(&model.Admin{}, "EmailVerified"); err != nil {
		t.Fatalf("drop email_verified: %v", err)
	}
	if err := db.Migrator().DropTable(&model.EmailVerification{}); err != nil {
		t.Fatalf("drop email_verifications: %v", err)
	}
	if _, err := migrate.EnsureUpToDate(ctx, db, migrate.ScopeSingle, func(db *gorm.DB) error {
		return nil // baseline already done; AutoMigrate must not run again
	}); err != nil {
		t.Fatalf("EnsureUpToDate: %v", err)
	}
	if !db.Migrator().HasTable(&model.EmailVerification{}) {
		t.Fatal("email_verifications table not created by 0037")
	}
	if !db.Migrator().HasColumn(&model.Admin{}, "EmailVerified") {
		t.Fatal("admins.email_verified not backfilled by 0037")
	}
	var count int64
	if err := db.Raw("SELECT COUNT(*) FROM admins WHERE username = 'legacyadmin'").Scan(&count).Error; err != nil {
		t.Fatalf("read legacy admin: %v", err)
	}
	if count != 1 {
		t.Fatalf("legacy admin row lost: %d", count)
	}
	// The created email_verifications accepts writes (token_hash uniqueIndex enforced:
	// a second write with the same hash should be rejected).
	if err := db.Exec(`INSERT INTO email_verifications (admin_id, token_hash, purpose, expires_at, created_at)
		VALUES (1, 'deadbeef', 'register', datetime('now'), datetime('now'))`).Error; err != nil {
		t.Fatalf("insert email_verifications: %v", err)
	}
	if err := db.Exec(`INSERT INTO email_verifications (admin_id, token_hash, purpose, expires_at, created_at)
		VALUES (1, 'deadbeef', 'register', datetime('now'), datetime('now'))`).Error; err == nil {
		t.Fatal("duplicate token_hash should violate unique index")
	}
}

// TestGoMigrations_CicdTablesCatchUp regression (batch 1 of #58): existing databases past the
// baseline lack the cicd_integrations/cicd_builds tables; 0038 must backfill them idempotently and the unique
// indexes (same integration same external_id, same scope same integration name) are enforced.
func TestGoMigrations_CicdTablesCatchUp(t *testing.T) {
	db := openMigrationTestDB(t)
	ctx := context.Background()

	if err := autoMigrate(db); err != nil {
		t.Fatalf("autoMigrate: %v", err)
	}
	// Simulate the legacy shape: both tables entirely missing
	if err := db.Migrator().DropTable(&model.CicdBuild{}); err != nil {
		t.Fatalf("drop cicd_builds: %v", err)
	}
	if err := db.Migrator().DropTable(&model.CicdIntegration{}); err != nil {
		t.Fatalf("drop cicd_integrations: %v", err)
	}
	if _, err := migrate.EnsureUpToDate(ctx, db, migrate.ScopeSingle, func(db *gorm.DB) error {
		return nil // baseline already done; AutoMigrate must not run again
	}); err != nil {
		t.Fatalf("EnsureUpToDate: %v", err)
	}
	if !db.Migrator().HasTable(&model.CicdIntegration{}) {
		t.Fatal("cicd_integrations table not created by 0038")
	}
	if !db.Migrator().HasTable(&model.CicdBuild{}) {
		t.Fatal("cicd_builds table not created by 0038")
	}
	// cicd_integrations accepts writes and the (game_id, env, name) unique index is enforced
	cols := `created_at, updated_at, game_id, env, kind, name, endpoint, token, enabled`
	if err := db.Exec(`INSERT INTO cicd_integrations (` + cols + `)
		VALUES (datetime('now'), datetime('now'), 'demo', 'prod', 'jenkins', 'main-ci', 'https://ci.example.com', 'tok', 1)`).Error; err != nil {
		t.Fatalf("insert cicd_integrations: %v", err)
	}
	if err := db.Exec(`INSERT INTO cicd_integrations (` + cols + `)
		VALUES (datetime('now'), datetime('now'), 'demo', 'prod', 'generic', 'main-ci', 'https://ci2.example.com', '', 1)`).Error; err == nil {
		t.Fatal("duplicate (game, env, name) should violate unique index")
	}
	// cicd_builds accepts writes and the (integration_id, external_id) unique index is enforced
	bcols := `created_at, updated_at, game_id, env, integration_id, external_id, kind, pipeline, status, triggered_by`
	if err := db.Exec(`INSERT INTO cicd_builds (` + bcols + `)
		VALUES (datetime('now'), datetime('now'), 'demo', 'prod', 1, 'main-ci#12', 'jenkins', 'pack', 'queued', 'api')`).Error; err != nil {
		t.Fatalf("insert cicd_builds: %v", err)
	}
	if err := db.Exec(`INSERT INTO cicd_builds (` + bcols + `)
		VALUES (datetime('now'), datetime('now'), 'demo', 'prod', 1, 'main-ci#12', 'jenkins', 'pack', 'success', 'webhook')`).Error; err == nil {
		t.Fatal("duplicate (integration, external_id) should violate unique index")
	}
}
