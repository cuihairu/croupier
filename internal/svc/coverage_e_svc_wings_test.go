package svc

// Coverage sweep round 11 (wt-api): closes out the remaining 19 blocks in the svc package —
// 8 blocks in migrations.go (0036 announcement_games / 0037 email_verifications /
// 0038 cicd two tables: wrapGorm probe-failure wings + CreateTable/AddColumn
// write-refusal wings, fully reusing the batch C/D injection approach);
// 11 blocks in service_context.go (LogRetention.ResolveDays closure's (0,0) short-circuit
// during the settings singleton gap, bootstrap admin phone-profile backfill main path
// and blocked-backfill degraded wing, AuthMiddleware.Handle reaching mfaGate's 403
// return, and cachedOTPEnabled cache hit / TTL-expiry reload / fail-open on store failure).
// Avoids domains in flight in other sessions (git status ?? list): api/announcement,
// api/auth x2, api/extension, api/sitesettings, security/identity — no overlap with
// this file's directory.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/settings"
	jwtutil "github.com/cuihairu/croupier/internal/security/jwtutil"
	"github.com/gin-gonic/gin"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// ---------- migrations.go: error wings of migrations 0036/0037/0038 ----------

// Probe-failing connection: the wrapGorm err propagation branch of all three migration bodies.
func TestCoverageE_Migrations0036To0038_WrapGormProbeError(t *testing.T) {
	db := probeFailingDBC()
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()

	require.Error(t, migrateAnnouncementGamesTable(ctx, db))
	require.Error(t, migrateEmailVerification(ctx, db))
	require.Error(t, migrateCicdTables(ctx, db))
}

// 0036: announcement_games table missing -> CreateTable fails (query_only refuses writes).
func TestCoverageE_Mig0036_CreateTableError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	sqlDB := writeRefusingSQLiteDBC(t, db)

	err := migrateAnnouncementGamesTable(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0036")
}

// 0037: email_verifications table missing -> CreateTable fails.
func TestCoverageE_Mig0037_CreateEmailVerificationError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	sqlDB := writeRefusingSQLiteDBC(t, db)

	err := migrateEmailVerification(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0037")
}

// 0037: the ev table already exists (table creation skipped) and admins is a
// hand-built minimal table (no email_verified column) -> AddColumn fails. The table
// is created manually rather than via AutoMigrate — the latter would bring out all
// columns, making HasColumn always true and the AddColumn branch unreachable.
func TestCoverageE_Mig0037_AddColumnError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	require.NoError(t, db.Migrator().CreateTable(&model.EmailVerification{}))
	require.NoError(t, db.Exec("CREATE TABLE admins (id integer primary key)").Error)
	sqlDB := writeRefusingSQLiteDBC(t, db)

	err := migrateEmailVerification(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0037")
}

// 0038: cicd_integrations table missing -> the first CreateTable fails.
func TestCoverageE_Mig0038_CreateIntegrationsError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	sqlDB := writeRefusingSQLiteDBC(t, db)

	err := migrateCicdTables(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0038")
}

// 0038: integrations already exists (skipped), cicd_builds missing -> the second CreateTable fails.
func TestCoverageE_Mig0038_CreateBuildsError(t *testing.T) {
	db := openSharedMemSQLiteC(t)
	require.NoError(t, db.Migrator().CreateTable(&model.CicdIntegration{}))
	sqlDB := writeRefusingSQLiteDBC(t, db)

	err := migrateCicdTables(context.Background(), sqlDB)
	require.Error(t, err)
	require.Contains(t, err.Error(), "0038")
}

// ---------- service_context.go: ResolveDays closure during the settings gap ----------

// TestLogRetentionResolveDaysSettingsLifecycle covers both wings of the closure:
// the (0,0) short-circuit during the settings singleton gap (falling back to the
// static retention period) and reading L3 RetentionDays once settings are ready;
// both Sweep stages must not panic and must delete nothing. Not run in parallel —
// resetting the settings singleton is mutually exclusive with parallel cases.
func TestLogRetentionResolveDaysSettingsLifecycle(t *testing.T) {
	svcCtx := NewServiceContext(newSvcConfig(t, false))
	t.Cleanup(svcCtx.Close)
	require.NotNil(t, svcCtx.LogRetention, "ExecutionLog 默认开启应构建 LogRetention")

	t.Cleanup(settings.ResetForTest)

	// Stage one: sweeper runs before settings is ready, in the singleton gap -> closure short-circuits to (0,0)
	settings.ResetForTest()
	summary := svcCtx.LogRetention.Sweep(context.Background())
	assert.Zero(t, summary.ExecutionLogsDeleted)
	assert.Zero(t, summary.TaskRunsDeleted)

	// Stage two: settings ready (empty L2/L3 config) -> closure reads RetentionDays
	store := model.NewPlatformSettingModel(svcCtx.DB)
	settings.InitLayered(context.Background(), &settings.ConfigInput{}, store)
	summary = svcCtx.LogRetention.Sweep(context.Background())
	assert.Zero(t, summary.ExecutionLogsDeleted)
	assert.Zero(t, summary.TaskRunsDeleted)
}

// ---------- service_context.go: bootstrap admin phone-profile backfill ----------

// newBackfillFixture writes three bootstrap config files and builds a
// ServiceContext (with real AdminManager/AdminModel), returning a context ready
// for calling seedBootstrapAdmins directly.
func newBackfillFixture(t *testing.T, usersJSON string) *ServiceContext {
	t.Helper()
	dir := t.TempDir()
	write := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
	}
	write("admins.json", usersJSON)
	write("permissions.json", `[]`)
	write("roles.json", `[]`)

	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pinMemorySQLite(t, db)
	require.NoError(t, model.AutoMigrate(db))

	ctx := &ServiceContext{
		DB:           db,
		AdminManager: NewAdminManager(dir),
		AdminModel:   model.NewAdminModel(db),
		RoleModel:    model.NewRoleModel(db),
	}
	require.NoError(t, ctx.AdminManager.Initialize())
	return ctx
}

// TestSeedBootstrapAdminsBackfillsPhoneProfile: an existing row (status already
// synced, nickname/email/phone all empty) gets all three fields backfilled from
// bootstrap config; a second run is idempotent and does not recreate the row.
func TestSeedBootstrapAdminsBackfillsPhoneProfile(t *testing.T) {
	svcCtx := newBackfillFixture(t,
		`[{"username":"admin","password":"admin123","nickname":"尼克","email":"a@b.c","phone":"13800000000"}]`)

	existing := &model.Admin{Username: "admin", Status: 1}
	require.NoError(t, svcCtx.AdminModel.Create(context.Background(), existing, "admin123"))

	require.NoError(t, seedBootstrapAdmins(svcCtx))

	found, err := svcCtx.AdminModel.FindByUsername(context.Background(), "admin")
	require.NoError(t, err)
	assert.Equal(t, "13800000000", found.Phone, "phone 空字段应被回填")
	assert.Equal(t, "尼克", found.Nickname)
	assert.Equal(t, "a@b.c", found.Email)

	// Second run: fields already non-empty, no re-backfill and no row recreation
	require.NoError(t, seedBootstrapAdmins(svcCtx))
	again, err := svcCtx.AdminModel.FindByUsername(context.Background(), "admin")
	require.NoError(t, err)
	assert.Equal(t, found.ID, again.ID)
}

// TestSeedBootstrapAdminsBackfillUpdateBlocked: the backfill UPDATE is blocked by
// a trigger; the error is only warned, not propagated (seedBootstrapAdmins still
// returns nil), and the profile stays unchanged.
func TestSeedBootstrapAdminsBackfillUpdateBlocked(t *testing.T) {
	svcCtx := newBackfillFixture(t,
		`[{"username":"admin","password":"admin123","nickname":"尼克","phone":"13800000000"}]`)

	existing := &model.Admin{Username: "admin", Status: 1}
	require.NoError(t, svcCtx.AdminModel.Create(context.Background(), existing, "admin123"))

	require.NoError(t, svcCtx.DB.Exec(
		"CREATE TRIGGER blk_backfill BEFORE UPDATE ON admins BEGIN SELECT RAISE(ABORT, 'blocked'); END;").Error)

	require.NoError(t, seedBootstrapAdmins(svcCtx), "回填失败应降级为 warn，不阻断引导")

	found, err := svcCtx.AdminModel.FindByUsername(context.Background(), "admin")
	require.NoError(t, err)
	assert.Empty(t, found.Phone, "UPDATE 被拦时档案不得变化")
	assert.Empty(t, found.Nickname)
}

// ---------- service_context.go: Handle -> mfaGate 403 ----------

// TestAuthMiddlewareHandle_MFAGate403 exercises the full Handle chain: after a
// valid JWT (version aligned) passes authentication, an MFA-enabled policy plus an
// unbound account is rejected by mfaGate with 403 on a non-allowlisted endpoint.
func TestAuthMiddlewareHandle_MFAGate403(t *testing.T) {
	secret := "test-secret-r11-svc"
	defer jwtutil.ResetGlobalSecretForTesting(secret)()
	m, unbound := newMFAGateFixture(t, true)

	token, err := jwtutil.Sign(secret, "unbound", nil, unbound.ID, 0, time.Now())
	require.NoError(t, err)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(m.Handle)
	r.GET("/api/v1/games", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/games", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "mfa_required")
}

// ---------- service_context.go: three wings of cachedOTPEnabled ----------

func TestCachedOTPEnabled_HitExpiryAndStoreFailure(t *testing.T) {
	m, unbound := newMFAGateFixture(t, false)
	ctx := context.Background()

	// Fresh cache hit: answer from the cached version without reloading
	m.otpEnabledCache.Store(unbound.ID, tokenVersionEntry{version: 0, fetchedAt: time.Now()})
	assert.False(t, m.cachedOTPEnabled(ctx, unbound.ID), "缓存 version=0 → 未启用")
	m.otpEnabledCache.Store(unbound.ID, tokenVersionEntry{version: 1, fetchedAt: time.Now()})
	assert.True(t, m.cachedOTPEnabled(ctx, unbound.ID), "缓存 version=1 → 已启用")

	// Expired cache: fall back to FindOne for a reload and refresh the cache (later DB changes no longer affect the result)
	m.otpEnabledCache.Store(unbound.ID, tokenVersionEntry{version: 1, fetchedAt: time.Now().Add(-2 * tokenVersionCacheTTL)})
	assert.False(t, m.cachedOTPEnabled(ctx, unbound.ID), "过期缓存回源：库中未绑定 → false")
	require.NoError(t, m.svcCtx.AdminModel.Update(ctx, unbound.ID, map[string]interface{}{"otp_enabled": true}))
	assert.False(t, m.cachedOTPEnabled(ctx, unbound.ID), "回源后缓存已刷新：库值翻转不影响缓存命中")

	// Store failure: admins table missing -> fail open
	brokenDB, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pinMemorySQLite(t, brokenDB)
	require.NoError(t, model.AutoMigrate(brokenDB))
	require.NoError(t, brokenDB.Migrator().DropTable(&model.Admin{}))
	m2 := NewAuthMiddlewareImpl(&ServiceContext{AdminModel: model.NewAdminModel(brokenDB)})
	assert.True(t, m2.cachedOTPEnabled(ctx, 7), "FindOne 出错应 fail-open")
}
