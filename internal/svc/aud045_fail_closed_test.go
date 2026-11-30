package svc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/settings"
	jwtutil "github.com/cuihairu/croupier/internal/security/jwtutil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const aud045TestSecret = "test-secret-aud045-fail-closed"

// newAud045Context builds a middleware context with a real AdminModel; server.mode is
// set explicitly and CROUPIER_MODE/CROUPIER_ENV are cleared so environment signals come
// only from mode.
func newAud045Context(t *testing.T, mode string) (*ServiceContext, *AuthMiddleware) {
	t.Helper()
	svcCtx := newSvcTestContext(t)
	svcCtx.Config = config.Config{Server: config.ServerConfig{Mode: mode}}
	t.Setenv("CROUPIER_MODE", "")
	t.Setenv("CROUPIER_ENV", "")
	return svcCtx, NewAuthMiddlewareImpl(svcCtx)
}

// aud045CloseDB closes the underlying sql.DB: all later model queries return real errors,
// simulating the "auth-critical queries hitting failing storage" shape. The gorm.DB handle
// stays non-nil, so models do not take the "not wired up -> skip the whole section"
// compat branch.
func aud045CloseDB(t *testing.T, svcCtx *ServiceContext) {
	t.Helper()
	sqlDB, err := svcCtx.DB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
}

// TestAuthMiddleware_Aud045_TokenVersionStorageFailure token version query failure:
// production signals must fail closed (401); test/lean modes keep the availability-first
// compatibility bypass.
func TestAuthMiddleware_Aud045_TokenVersionStorageFailure(t *testing.T) {
	defer jwtutil.ResetGlobalSecretForTesting(aud045TestSecret)()

	for _, tc := range []struct {
		mode  string
		code  int
		body  string
		label string
	}{
		{mode: "prod", code: http.StatusUnauthorized, body: "authentication_failed", label: "prod fails closed"},
		{mode: "dev", code: http.StatusOK, body: "alice", label: "dev keeps compat bypass"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			svcCtx, mw := newAud045Context(t, tc.mode)
			require.NoError(t, svcCtx.AdminModel.Create(context.Background(),
				&model.Admin{Model: gorm.Model{ID: 42}, Username: "alice", Status: 1}, "Str0ngPass!x"))

			token, err := jwtutil.Sign(aud045TestSecret, "alice", nil, 42, 0, time.Now())
			require.NoError(t, err)

			aud045CloseDB(t, svcCtx)

			gin.SetMode(gin.TestMode)
			r := gin.New()
			r.Use(mw.Handle)
			r.GET("/api/v1/anything", func(c *gin.Context) {
				c.JSON(http.StatusOK, gin.H{"user": c.GetString("username")})
			})

			req := httptest.NewRequest(http.MethodGet, "/api/v1/anything", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			assert.Equal(t, tc.code, w.Code, "mode=%s body=%s", tc.mode, w.Body.String())
			if tc.body != "" {
				assert.Contains(t, w.Body.String(), tc.body)
			}
		})
	}
}

// TestAuthMiddleware_Aud045_OTPStorageFailure OTP status query failure: with production
// signals it is treated as "not enabled" -> mfaGate blocks (403 mfa_required); in test
// mode the compatibility bypass lets it pass.
func TestAuthMiddleware_Aud045_OTPStorageFailure(t *testing.T) {
	for _, tc := range []struct {
		mode   string
		passes bool
		label  string
	}{
		{mode: "prod", passes: false, label: "prod fails closed"},
		{mode: "dev", passes: true, label: "dev keeps compat bypass"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			svcCtx, mw := newAud045Context(t, tc.mode)
			require.NoError(t, svcCtx.AdminModel.Create(context.Background(),
				&model.Admin{Model: gorm.Model{ID: 7}, Username: "unbound", Status: 1}, "Str0ngPass!x"))

			store := model.NewPlatformSettingModel(svcCtx.DB)
			settings.InitLayered(context.Background(), &settings.ConfigInput{}, store)
			require.NoError(t, store.Set(context.Background(), settings.KeySecurityMFARequired,
				json.RawMessage(`true`), "tester"))
			settings.Current().Reload(context.Background(), store)
			require.True(t, settings.Current().SecurityPolicy().MFARequired,
				"mfaRequired 未生效则 gate 直接短路，本用例不成立")
			t.Cleanup(settings.ResetForTest)

			aud045CloseDB(t, svcCtx)

			gin.SetMode(gin.TestMode)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/games", nil)
			assert.Equal(t, tc.passes, mw.mfaGate(c, 7), "mode=%s", tc.mode)
			if !tc.passes {
				assert.Equal(t, http.StatusForbidden, w.Code)
				assert.Contains(t, w.Body.String(), "mfa_required")
			}
		})
	}
}

// TestAuthorizeScope_Aud045_ScopeModelErrorFailsClosed scope model failure regression:
// an authorized account must be rejected under storage failure, never let through due to
// a query error.
func TestAuthorizeScope_Aud045_ScopeModelErrorFailsClosed(t *testing.T) {
	svcCtx := newSvcTestContext(t)
	svcCtx.Config = config.Config{Server: config.ServerConfig{Mode: "prod"}}
	t.Setenv("CROUPIER_MODE", "")
	t.Setenv("CROUPIER_ENV", "")
	ctx := context.Background()

	game, admin := seedGameWithEnv(t, svcCtx, "demo", "prod")
	sc := &model.AdminGameEnvScope{AdminID: admin.ID, GameID: game.ID, Env: "prod"}
	require.NoError(t, svcCtx.DB.Create(sc).Error)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("adminID", admin.ID)

	// Control group: allow when the authorized scope exists
	assert.NoError(t, authorizeScope(ctx, svcCtx, c, "demo", "prod"), "健康库 + 已授权 scope 必须放行")

	// Storage failure: both role query and scope query fail -> must reject
	aud045CloseDB(t, svcCtx)
	require.Error(t, authorizeScope(ctx, svcCtx, c, "demo", "prod"),
		"存储故障时 scope 校验必须拒绝，不能回退为放行")
}
