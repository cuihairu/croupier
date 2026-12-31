package svc

// Batch C coverage backfill (db.go / menu_seeder.go / approval_seed.go / service_context.go):
// the remaining gaps in each function are concentrated in error-injection/guard
// branches, all driven through existing package-level seams (openMemorySQLite /
// setSQLiteQueryOnly / sqlOpen / validateStoreConfig) or built at pure-function
// boundaries; every injection is deterministic and timing-independent.
// Note: seam replacement only happens in non-parallel tests (Go runs top-level
// sequential tests before parallel ones; coverage_group_g_test.go already has the
// same pattern as precedent), each replaced via defer, so there is no overlap
// with t.Parallel cases.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/approvals"
	objstore "github.com/cuihairu/croupier/internal/platform/objstore"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// --- Test helpers ---

// openCoverageCFileDB opens a temporary file-backed sqlite (gorm pre-migrates tables for it).
func openCoverageCFileDB(t *testing.T, name string, models ...interface{}) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), name)), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if len(models) > 0 {
		require.NoError(t, db.AutoMigrate(models...))
	}
	return db
}

// --- db.go: three seam-injection branches ---

// openGorm memory-DB open failure propagation: openMemorySQLite is a package-level
// seam; injecting a failure drives the signature-contract branch for a DSN that is
// always valid and has no deterministic failure input in production.
func TestCoverageC_OpenGorm_MemoryOpenError(t *testing.T) {
	orig := openMemorySQLite
	openMemorySQLite = func(uint64) (*gorm.DB, error) { return nil, errors.New("coverage: memory open refused") }
	defer func() { openMemorySQLite = orig }()

	db, err := openGorm("sqlite", ":memory:")
	require.Error(t, err)
	require.Nil(t, db)
	require.Contains(t, err.Error(), "coverage: memory open refused")
}

// openReadOnlyGorm query_only setup failure propagation: same as above, seam injection.
// Precondition: the dsn file must actually exist (ensureSQLiteFileExists guard).
func TestCoverageC_OpenReadOnlyGorm_QueryOnlyError(t *testing.T) {
	// Create and close a database once first so the dsn file exists
	existing := filepath.Join(t.TempDir(), "seed.db")
	seed, err := gorm.Open(gsqlite.Open(existing), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlSeed, err := seed.DB()
	require.NoError(t, err)
	require.NoError(t, sqlSeed.Close())

	orig := setSQLiteQueryOnly
	var opened *gorm.DB
	setSQLiteQueryOnly = func(db *gorm.DB) error {
		opened = db
		return errors.New("coverage: query_only refused")
	}
	defer func() { setSQLiteQueryOnly = orig }()

	ro, err := openReadOnlyGorm("sqlite", existing)
	require.Error(t, err)
	require.Nil(t, ro)
	require.Contains(t, err.Error(), "coverage: query_only refused")
	require.NotNil(t, opened)
	pool, err := opened.DB()
	require.NoError(t, err)
	require.Error(t, pool.Ping(), "query_only failure must release the opened pool")
}

// createPostgresDatabase sql.Open failure propagation: sqlOpen is a package-level
// seam (its comment declares this branch is driven by seam tests).
func TestCoverageC_CreatePostgresDatabase_SqlOpenError(t *testing.T) {
	orig := sqlOpen
	sqlOpen = func(string, string) (*sql.DB, error) { return nil, errors.New("coverage: open refused") }
	defer func() { sqlOpen = orig }()

	err := createPostgresDatabase("postgres://u:p@127.0.0.1:1/postgres", "cov_c_missing_db")
	require.Error(t, err)
	require.Contains(t, err.Error(), "coverage: open refused")
}

// --- menu_seeder.go ---

// menuSeedC builds a valid seed (menuKey passes validation, labels non-empty).
func menuSeedC(key string) SeedMenuItem {
	return SeedMenuItem{MenuKey: key, Labels: map[string]string{"zh-CN": "菜单-" + key}}
}

// Non-empty scope with nothing missing (missing==0) -> return directly, no backfill (155-157).
func TestCoverageC_MenuSeeder_NonEmptyScopeNoMissing(t *testing.T) {
	db := openCoverageCFileDB(t, "menu_a.db", &model.MenuItem{}, &model.PlatformSetting{})
	menuModel := model.NewMenuItemModel(db)
	settingsModel := model.NewPlatformSettingModel(db)
	seeds := []SeedMenuItem{menuSeedC("ops"), menuSeedC("player")}

	// First pass: empty scope, full seeding
	NewMenuSeeder(menuModel, settingsModel, seeds).EnsureSeeded(context.Background(), "demo", "dev")
	count := int64(0)
	require.NoError(t, db.Model(&model.MenuItem{}).Where("game_id = ? AND env = ?", "demo", "dev").Count(&count).Error)
	require.EqualValues(t, 2, count)

	// Second pass (a new instance bypasses the in-process tried marker): non-empty scope, missing==0 -> return
	NewMenuSeeder(menuModel, settingsModel, seeds).EnsureSeeded(context.Background(), "demo", "dev")
	require.NoError(t, db.Model(&model.MenuItem{}).Where("game_id = ? AND env = ?", "demo", "dev").Count(&count).Error)
	require.EqualValues(t, 2, count, "无缺失时不应重复种入")
}

// Non-empty scope with missing entries and settings==nil -> return conservatively, no backfill (158-160).
func TestCoverageC_MenuSeeder_NonEmptyScopeNilSettings(t *testing.T) {
	db := openCoverageCFileDB(t, "menu_b.db", &model.MenuItem{})
	menuModel := model.NewMenuItemModel(db)
	// Seed one row manually to simulate a legacy scope with pre-existing data from before T-M10
	require.NoError(t, menuModel.Create(context.Background(), &model.MenuItem{
		GameID: "demo", Env: "dev", MenuKey: "player", IsVisible: true,
	}))
	seeds := []SeedMenuItem{menuSeedC("ops"), menuSeedC("player")}

	NewMenuSeeder(menuModel, nil, seeds).EnsureSeeded(context.Background(), "demo", "dev")

	count := int64(0)
	require.NoError(t, db.Model(&model.MenuItem{}).Where("game_id = ? AND env = ?", "demo", "dev").Count(&count).Error)
	require.EqualValues(t, 1, count, "settings 未接线时不改已有数据的 scope")
}

// Non-empty scope with missing entries and a failed settings marker read (platform_settings
// table missing) -> abandon this round's backfill (162-165).
func TestCoverageC_MenuSeeder_BackfillMarkerReadError(t *testing.T) {
	db := openCoverageCFileDB(t, "menu_c.db", &model.MenuItem{})
	menuModel := model.NewMenuItemModel(db)
	settingsModel := model.NewPlatformSettingModel(db) // table not migrated -> Get errors
	require.NoError(t, menuModel.Create(context.Background(), &model.MenuItem{
		GameID: "demo", Env: "dev", MenuKey: "player", IsVisible: true,
	}))
	seeds := []SeedMenuItem{menuSeedC("ops"), menuSeedC("player")}

	NewMenuSeeder(menuModel, settingsModel, seeds).EnsureSeeded(context.Background(), "demo", "dev")

	count := int64(0)
	require.NoError(t, db.Model(&model.MenuItem{}).Where("game_id = ? AND env = ?", "demo", "dev").Count(&count).Error)
	require.EqualValues(t, 1, count, "标记读取失败应放弃补种")
}

// Empty scope and settings==nil: after full seeding markSeedBackfilled returns directly (214-216).
func TestCoverageC_MenuSeeder_EmptyScopeNilSettingsMarksBackfilled(t *testing.T) {
	db := openCoverageCFileDB(t, "menu_d.db", &model.MenuItem{})
	menuModel := model.NewMenuItemModel(db)
	seeds := []SeedMenuItem{menuSeedC("ops"), menuSeedC("player")}

	NewMenuSeeder(menuModel, nil, seeds).EnsureSeeded(context.Background(), "demo", "dev")

	count := int64(0)
	require.NoError(t, db.Model(&model.MenuItem{}).Where("game_id = ? AND env = ?", "demo", "dev").Count(&count).Error)
	require.EqualValues(t, 2, count)
}

// Empty scope with a failed marker write (platform_settings table missing) -> menus are still
// seeded, only a Warn is logged (217-219).
func TestCoverageC_MenuSeeder_MarkBackfillWriteError(t *testing.T) {
	db := openCoverageCFileDB(t, "menu_e.db", &model.MenuItem{})
	menuModel := model.NewMenuItemModel(db)
	settingsModel := model.NewPlatformSettingModel(db) // table not migrated -> Set errors
	seeds := []SeedMenuItem{menuSeedC("ops"), menuSeedC("player")}

	NewMenuSeeder(menuModel, settingsModel, seeds).EnsureSeeded(context.Background(), "demo", "dev")

	count := int64(0)
	require.NoError(t, db.Model(&model.MenuItem{}).Where("game_id = ? AND env = ?", "demo", "dev").Count(&count).Error)
	require.EqualValues(t, 2, count, "标记写入失败不应影响菜单种入")
}

// --- approval_seed.go ---

// failingApprovalStoreC delegates the seed's existence check to a real store.
type failingApprovalStoreC struct {
	approvals.Store
	attempts int
}

func (f *failingApprovalStoreC) Create(*approvals.Approval) (*approvals.Approval, error) {
	f.attempts++
	return nil, errors.New("coverage: create refused")
}

// The three filter edges of demoApprovalScopes: blank envs dropped (148-149), same-env
// deduplication (151-152), stop at the per-game max environment count (156-157).
func TestCoverageC_DemoApprovalScopes_FilterEdges(t *testing.T) {
	bindings := []model.GameEnvBinding{
		{GameID: "default", Env: "   "}, // blank env: dropped
		{GameID: "default", Env: "dev"},
		{GameID: "default", Env: "dev"}, // duplicate env: deduplicated
		{GameID: "default", Env: "prod"},
		{GameID: "default", Env: "test"},
		{GameID: "default", Env: "staging"},
		{GameID: "default", Env: "qa"},
		{GameID: "default", Env: "uat"}, // triggers the maxEnvs break after the 6th append
		{GameID: "default", Env: "perf"},
	}
	scopes := demoApprovalScopes(bindings)
	require.Len(t, scopes, demoApprovalScopesMaxEnvs)
	seen := map[string]bool{}
	for _, s := range scopes {
		require.Equal(t, "default", s.GameID)
		require.False(t, seen[s.Env], "env %s 应去重", s.Env)
		seen[s.Env] = true
	}
	require.Contains(t, seen, "dev")
	require.NotContains(t, seen, "perf", "达到上限后不再采集")
}

// seedDemoApprovalsInto guards: nil store and empty scopes both return 0 (172-174);
// when store.Create fails, skip that entry, continue, and return 0 (201-204).
func TestCoverageC_SeedDemoApprovalsInto_GuardsAndCreateError(t *testing.T) {
	now := time.Now()
	scopes := []GameScope{{GameID: "default", Env: "dev"}}
	require.Equal(t, 0, seedDemoApprovalsInto(nil, scopes, now), "nil store 返回 0")
	require.Equal(t, 0, seedDemoApprovalsInto(approvals.NewMemStore(), nil, now), "空 scopes 返回 0")

	store := &failingApprovalStoreC{Store: approvals.NewMemStore()}
	created := seedDemoApprovalsInto(store, scopes, now)
	require.Equal(t, len(demoApprovalFixtures), store.attempts, "应尝试写入每个条目")
	require.Equal(t, 0, created, "Create 全失败应跳过所有条目")
}

// seedDemoApprovals env-binding read failure branch: game_envs table missing -> Warn
// and return (104-107). The remaining guards (non-dev config / nil store / nil game
// model) are covered by TestSeedDemoApprovals_GateGuards.
func TestCoverageC_SeedDemoApprovals_ListBindingsError(t *testing.T) {
	db := openCoverageCFileDB(t, "approval_c.db", &model.Game{}) // deliberately missing the game_envs table
	cfg := config.Config{Server: config.ServerConfig{Mode: "dev"}}
	ctx := &ServiceContext{
		Config:         cfg,
		ApprovalsStore: approvals.NewMemStore(),
		GameModel:      model.NewGameModel(db),
	}
	require.NotPanics(t, func() { seedDemoApprovals(ctx) })
}

// --- service_context.go ---

// initObjectStore unknown-driver fallback branch: after the validateStoreConfig seam
// lets the config through, the switch default returns an explicit error (1244-1251,
// the defensive branch of a cross-package implicit contract).
func TestCoverageC_InitObjectStore_UnknownDriver(t *testing.T) {
	orig := validateStoreConfig
	validateStoreConfig = func(objstore.Config) error { return nil }
	defer func() { validateStoreConfig = orig }()

	store, err := initObjectStore(context.Background(), config.StorageConfig{Driver: "gcs"})
	require.Error(t, err)
	require.Nil(t, store)
	require.Contains(t, err.Error(), "unsupported storage driver")
}

// Two non-default shapes of the NewServiceContext menu seed file: parse failure -> an
// Error disables seeding without blocking startup (276-278); a valid file -> Info enables
// it (278-280).
func TestCoverageC_NewServiceContext_MenuSeedFileStates(t *testing.T) {
	// Invalid JSON: seeding disabled entirely, the service is still constructed
	cfg := newSvcConfig(t, false)
	require.NoError(t, os.MkdirAll(cfg.BootstrapData.BaseDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(cfg.BootstrapData.BaseDir, DefaultMenusFilename), []byte("{invalid"), 0o644))
	require.NotPanics(t, func() { NewServiceContext(cfg).Close() })

	// Valid file: seeding enabled
	cfg2 := newSvcConfig(t, false)
	require.NoError(t, os.MkdirAll(cfg2.BootstrapData.BaseDir, 0o755))
	seeds := []map[string]interface{}{
		{"menuKey": "ops", "labels": map[string]string{"zh-CN": "运营"}},
	}
	blob, err := json.Marshal(seeds)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(cfg2.BootstrapData.BaseDir, DefaultMenusFilename), blob, 0o644))
	ctx := NewServiceContext(cfg2)
	t.Cleanup(ctx.Close)
	require.NotNil(t, ctx)
}
