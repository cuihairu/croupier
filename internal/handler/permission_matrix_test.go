package handler

// AUD-042 regression: unified mounting of the admin domain -> permission matrix (least-privilege).
//
// Three layers are covered:
//  1. Catalog alignment: every permission code referenced by the matrix must exist in
//     configs/permissions.json (i.e. grantable on the RBAC page), preventing guards from
//     referencing catalog-missing codes where grant and guard sides drift, roles never get the permission.
//  2. Matching logic: longest prefix, prefix boundaries (/providers must not swallow
//     /providersX), pass-through on no match, and separate read/write verbs.
//  3. Behavior: zero-role accounts get 403 permission_denied (the previous "login is enough"
//     hole is closed), super admins and domain-permission operators pass, unmatched paths pass through.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ---------------------------------------------------------------------------
// 1) Catalog alignment
// ---------------------------------------------------------------------------

func TestManagementPermissionMatrix_CatalogAligned(t *testing.T) {
	raw, err := os.ReadFile("../../configs/permissions.json")
	require.NoError(t, err, "读不到 RBAC 目录 configs/permissions.json")

	var catalog []struct {
		Code string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(raw, &catalog), "permissions.json 必须是合法 JSON 数组")

	codes := make(map[string]bool, len(catalog))
	for _, p := range catalog {
		require.NotEmpty(t, p.Code, "目录出现空 code")
		codes[p.Code] = true
	}

	for _, rule := range managementPermissionMatrix {
		require.NotEmpty(t, rule.prefix, "矩阵出现空 prefix")
		for _, code := range append(append([]string{}, rule.read...), rule.write...) {
			require.True(t, codes[code],
				"矩阵前缀 %s 引用的权限码 %q 不在 configs/permissions.json（RBAC 页无法授予，守卫永远拒）",
				rule.prefix, code)
		}
	}
}

// ---------------------------------------------------------------------------
// 2) Matching logic
// ---------------------------------------------------------------------------

func TestMatchPermissionMatrixRule_LongestPrefix(t *testing.T) {
	rule := matchPermissionMatrixRule("/api/v1/admin/announcements")
	require.NotNil(t, rule)
	assert.Equal(t, "/api/v1/admin/announcements", rule.prefix)

	// /api/v1/messages/broadcast must match the more specific broadcast rule rather
	// than a nonexistent /api/v1/messages rule (self-service messages are not in the table).
	rule = matchPermissionMatrixRule("/api/v1/messages/broadcast")
	require.NotNil(t, rule)
	assert.Equal(t, "/api/v1/messages/broadcast", rule.prefix)
}

func TestMatchPermissionMatrixRule_Boundary(t *testing.T) {
	// Prefix boundary: /api/v1/providers must not swallow /api/v1/providersX.
	assert.Nil(t, matchPermissionMatrixRule("/api/v1/providersX"), "前缀边界必须拒绝相邻路径")
	// Subpaths match (including :id segments); parameterized routes use FullPath (/api/v1/providers/:id).
	require.NotNil(t, matchPermissionMatrixRule("/api/v1/providers/:id/reload"))
	// No match (public/self-service/already guarded at the service layer) passes through.
	assert.Nil(t, matchPermissionMatrixRule("/api/v1/messages/stream"))
	assert.Nil(t, matchPermissionMatrixRule("/api/v1/backups"))
	assert.Nil(t, matchPermissionMatrixRule("/api/v1/admin/users"))
}

func TestIsReadVerb(t *testing.T) {
	assert.True(t, isReadVerb(http.MethodGet))
	assert.True(t, isReadVerb(http.MethodHead))
	assert.True(t, isReadVerb(http.MethodOptions))
	assert.False(t, isReadVerb(http.MethodPost))
	assert.False(t, isReadVerb(http.MethodPut))
	assert.False(t, isReadVerb(http.MethodDelete))
	assert.False(t, isReadVerb(http.MethodPatch))
}

// ---------------------------------------------------------------------------
// 3) Behavior (gin + real svcCtx + seeded accounts)
// ---------------------------------------------------------------------------

const (
	matrixSuperAdmin = "matrix_superadmin"
	matrixOperator   = "matrix_provider_operator" // only holds providers:write
	matrixViewer     = "matrix_viewer"            // zero roles
)

var (
	matrixDBOnce sync.Once
	matrixDBPtr  *gorm.DB
)

func matrixDB(t *testing.T) *gorm.DB {
	t.Helper()
	matrixDBOnce.Do(func() {
		db, err := gorm.Open(gsqlite.Open("file:aud042_matrix?mode=memory&cache=shared"), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Silent),
		})
		require.NoError(t, err)
		require.NoError(t, model.AutoMigrate(db))
		seedMatrixSuperAdmin(t, db)
		seedMatrixOperator(t, db)
		seedMatrixViewer(t, db)
		matrixDBPtr = db
	})
	return matrixDBPtr
}

func seedMatrixSuperAdmin(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx := context.Background()
	adminModel := model.NewAdminModel(db)
	roleModel := model.NewRoleModel(db)

	admin, err := adminModel.FindByUsername(ctx, matrixSuperAdmin)
	if err != nil {
		admin = &model.Admin{Username: matrixSuperAdmin, Status: 1}
		require.NoError(t, adminModel.Create(ctx, admin, "password123"))
	}
	has := false
	roles, err := adminModel.GetAdminRoles(ctx, admin.ID)
	require.NoError(t, err)
	for _, r := range roles {
		if r.Name == "super_admin" {
			has = true
		}
	}
	if !has {
		role := &model.Role{Name: "super_admin"}
		require.NoError(t, roleModel.Create(ctx, role))
		require.NoError(t, adminModel.AssignRole(ctx, admin.ID, role.ID))
	}
}

func seedMatrixOperator(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx := context.Background()
	adminModel := model.NewAdminModel(db)
	roleModel := model.NewRoleModel(db)

	admin, err := adminModel.FindByUsername(ctx, matrixOperator)
	if err != nil {
		admin = &model.Admin{Username: matrixOperator, Status: 1}
		require.NoError(t, adminModel.Create(ctx, admin, "password123"))
	}
	has := false
	roles, err := adminModel.GetAdminRoles(ctx, admin.ID)
	require.NoError(t, err)
	for _, r := range roles {
		if r.Name == "matrix_provider_operator" {
			has = true
		}
	}
	if !has {
		role := &model.Role{Name: "matrix_provider_operator"}
		require.NoError(t, roleModel.Create(ctx, role))
		require.NoError(t, adminModel.AssignRole(ctx, admin.ID, role.ID))
	}
	roles, err = adminModel.GetAdminRoles(ctx, admin.ID)
	require.NoError(t, err)
	for _, r := range roles {
		if r.Name == "matrix_provider_operator" {
			require.NoError(t, roleModel.ReplacePermissions(ctx, r.ID, []string{"providers:write"}))
			break
		}
	}
}

func seedMatrixViewer(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx := context.Background()
	adminModel := model.NewAdminModel(db)
	admin, err := adminModel.FindByUsername(ctx, matrixViewer)
	if err != nil {
		admin = &model.Admin{Username: matrixViewer, Status: 1}
		require.NoError(t, adminModel.Create(ctx, admin, "password123"))
	}
}

// matrixSvcCtx returns an svcCtx with the seeded identity surface (Admin/Role/DB).
func matrixSvcCtx(t *testing.T) *svc.ServiceContext {
	t.Helper()
	db := matrixDB(t)
	return &svc.ServiceContext{
		DB:         db,
		AdminModel: model.NewAdminModel(db),
		RoleModel:  model.NewRoleModel(db),
	}
}

// matrixIdentityFromHeader injects username (matching the production Authority "username" key);
// the username is injected per request via the X-Test-Username header.
func matrixIdentityFromHeader() gin.HandlerFunc {
	return func(c *gin.Context) {
		username := c.GetHeader("X-Test-Username")
		if username != "" {
			ctx := context.WithValue(c.Request.Context(), "username", username)
			c.Request = c.Request.WithContext(ctx)
		}
		c.Next()
	}
}

// newMatrixEngine mounts the matrix guard and test routes with the same shapes as real
// prefixes. Identity is injected via the X-Test-Username header (simulating authenticated Authority).
func newMatrixEngine(t *testing.T, svc *svc.ServiceContext) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(matrixIdentityFromHeader())
	r.Use(permissionMatrixGuard(svc))
	r.GET("/api/v1/providers", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.POST("/api/v1/providers/:id/reload", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.GET("/api/v1/messages/stream", func(c *gin.Context) { c.Status(http.StatusOK) })  // self-service
	r.GET("/api/v1/backups", func(c *gin.Context) { c.Status(http.StatusOK) })          // guarded by service layer
	r.GET("/api/v1/monitoring/nodes", func(c *gin.Context) { c.Status(http.StatusOK) }) // unmatched
	return r
}

func doRequest(t *testing.T, r *gin.Engine, method, path, username string) int {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("X-Test-Username", username)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec.Code
}

func TestPermissionMatrixGuard_ZeroRoleDenied(t *testing.T) {
	r := newMatrixEngine(t, matrixSvcCtx(t))
	// Write side: zero-role accounts previously could reload providers with just a login; now 403.
	assert.Equal(t, http.StatusForbidden, doRequest(t, r, http.MethodPost, "/api/v1/providers/7/reload", matrixViewer))
	// Read side is also 403 (least-privilege gates reads too).
	assert.Equal(t, http.StatusForbidden, doRequest(t, r, http.MethodGet, "/api/v1/providers", matrixViewer))
}

func TestPermissionMatrixGuard_SuperAdminAllowed(t *testing.T) {
	r := newMatrixEngine(t, matrixSvcCtx(t))
	assert.Equal(t, http.StatusOK, doRequest(t, r, http.MethodPost, "/api/v1/providers/7/reload", matrixSuperAdmin))
	assert.Equal(t, http.StatusOK, doRequest(t, r, http.MethodGet, "/api/v1/providers", matrixSuperAdmin))
}

func TestPermissionMatrixGuard_DomainPermissionGrantsWriteNotRead(t *testing.T) {
	r := newMatrixEngine(t, matrixSvcCtx(t))
	// Only holds providers:write: writes pass.
	assert.Equal(t, http.StatusOK, doRequest(t, r, http.MethodPost, "/api/v1/providers/7/reload", matrixOperator))
	// Reads need providers:read, which the operator lacks -> 403.
	assert.Equal(t, http.StatusForbidden, doRequest(t, r, http.MethodGet, "/api/v1/providers", matrixOperator))
}

func TestPermissionMatrixGuard_UnmatchedRoutesPassThrough(t *testing.T) {
	r := newMatrixEngine(t, matrixSvcCtx(t))
	// Unmatched paths (self-service messages, service-layer-guarded backups, monitoring) are not
	// gated twice; zero-role accounts pass (security is handled by existing auth/service-layer guards).
	assert.Equal(t, http.StatusOK, doRequest(t, r, http.MethodGet, "/api/v1/messages/stream", matrixViewer))
	assert.Equal(t, http.StatusOK, doRequest(t, r, http.MethodGet, "/api/v1/backups", matrixViewer))
	assert.Equal(t, http.StatusOK, doRequest(t, r, http.MethodGet, "/api/v1/monitoring/nodes", matrixViewer))
}
