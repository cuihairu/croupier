package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/security/jwtutil"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestLogoutRouteRevokesOnlyAuthenticatedAccount(t *testing.T) {
	const secret = "logout-route-test-secret-for-local-signing"
	restore := jwtutil.ResetGlobalSecretForTesting(secret)
	t.Cleanup(restore)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.Migrator().CreateTable(&model.Admin{}))
	alice := model.Admin{Username: "alice", Status: 1}
	bob := model.Admin{Username: "bob", Status: 1}
	require.NoError(t, db.Create(&alice).Error)
	require.NoError(t, db.Create(&bob).Error)
	ctx := &svc.ServiceContext{DB: db, AdminModel: model.NewAdminModel(db)}
	ctx.Config.Auth.JWTSecret = secret
	ctx.Authority = svc.NewAuthMiddleware(ctx)
	r := gin.New()
	registerAuthRoutes(r.Group("/api/v1/auth"), ctx)
	logout := func(token string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", strings.NewReader(`{"username":"bob","adminId":2}`))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code
	}
	require.Equal(t, http.StatusUnauthorized, logout(""))
	token, err := jwtutil.Sign(secret, alice.Username, []string{"operator"}, alice.ID, alice.TokenVersion, time.Now())
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, logout(token))
	// The authorizing middleware had just cached the previous version.
	require.Equal(t, http.StatusUnauthorized, logout(token))
	for _, account := range []struct {
		id      uint
		version int
	}{{alice.ID, alice.TokenVersion + 1}, {bob.ID, bob.TokenVersion}} {
		v, err := ctx.AdminModel.GetTokenVersion(context.Background(), account.id)
		require.NoError(t, err)
		require.Equal(t, account.version, v)
	}
}
