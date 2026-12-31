package svc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/settings"
	"github.com/cuihairu/croupier/internal/testdb"
	"github.com/gin-gonic/gin"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// newMFAGateFixture builds the middleware with an AdminModel plus the real
// settings singleton (mfaRequired controllable), and creates a local account
// with no TOTP bound (OTPEnabled=false); returns the middleware and that
// account — gate-blocking assertions must land on a real existing account
// (an unknown user takes the storage-failure fail-open path, which does not
// carry the enforced-binding semantics).
func newMFAGateFixture(t *testing.T, mfaRequired bool) (*AuthMiddleware, *model.Admin) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dsn := "file:" + t.TempDir() + "/mfagate.db?_pragma=synchronous(OFF)"
	db, err := gorm.Open(gsqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, model.AutoMigrate(db))

	adminModel := model.NewAdminModel(db)
	unbound := &model.Admin{Username: "unbound", Nickname: "unbound", Status: 1, OTPEnabled: false}
	require.NoError(t, adminModel.Create(context.Background(), unbound, "Str0ngPass!x"))

	store := model.NewPlatformSettingModel(db)
	settings.InitLayered(context.Background(), &settings.ConfigInput{}, store)
	raw := `false`
	if mfaRequired {
		raw = `true`
	}
	require.NoError(t, store.Set(context.Background(), settings.KeySecurityMFARequired,
		json.RawMessage(raw), "tester"))
	settings.Current().Reload(context.Background(), store)
	t.Cleanup(settings.ResetForTest)

	return NewAuthMiddlewareImpl(&ServiceContext{AdminModel: adminModel}), unbound
}

func runMFAGate(c *gin.Context, m *AuthMiddleware, adminID uint) bool {
	ctx := c.Request.Context()
	if !m.mfaGate(c, adminID) {
		return false
	}
	_ = ctx
	return true
}

// TestMFAGate_PolicyOffAllowsAll policy off (default): everything passes, not
// even a DB lookup.
func TestMFAGate_PolicyOffAllowsAll(t *testing.T) {
	m, _ := newMFAGateFixture(t, false)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/games", nil)
	assert.True(t, runMFAGate(c, m, 0))
	assert.Equal(t, http.StatusOK, w.Code)
}

// TestMFAGate_BlocksUnboundLocalExceptBypass policy on: an account with no
// TOTP bound gets 403 mfa_required on normal endpoints, while the
// setup/profile whitelist passes; adminID=0 (model-unavailable shape)
// fails open.
func TestMFAGate_BlocksUnboundLocalExceptBypass(t *testing.T) {
	m, unbound := newMFAGateFixture(t, true)

	// Normal endpoint: local account with no TOTP bound → 403 mfa_required
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/games", nil)
	assert.False(t, runMFAGate(c, m, unbound.ID))
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "mfa_required")

	// Setup flow passes via whitelist (same real unbound account; the gate
	// should block it, but the whitelist wins)
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/auth/mfa/setup", nil)
	assert.True(t, runMFAGate(c, m, unbound.ID))

	// Profile (including the password-change recovery channel) passes
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/profile/password", nil)
	assert.True(t, runMFAGate(c, m, unbound.ID))

	// adminID=0 (unit tests/minimal deployments) fails open
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/games", nil)
	assert.True(t, runMFAGate(c, m, 0))
}

// TestMFAGate_EnabledAdminPasses accounts with TOTP bound pass on all
// endpoints.
func TestMFAGate_EnabledAdminPasses(t *testing.T) {
	m, _ := newMFAGateFixture(t, true)

	// Add a bound account to the same fixture DB (cache keys are per adminID,
	// so they do not affect each other)
	adminModel := m.svcCtx.AdminModel
	bound := &model.Admin{Username: "bound", Nickname: "bound", Status: 1, OTPEnabled: true}
	require.NoError(t, adminModel.Create(context.Background(), bound, "Str0ngPass!x"))

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/games", nil)
	assert.True(t, runMFAGate(c, m, bound.ID))
	assert.Equal(t, http.StatusOK, w.Code)
}
