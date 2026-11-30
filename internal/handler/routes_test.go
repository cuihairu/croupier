package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestRegisterHandlers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	ctx := &svc.ServiceContext{}
	RegisterHandlers(r, ctx)
}

// TestRegisterHandlers_SiteSettingsPaths regression: site settings routes must be
// /api/v1/site/... not /api/v1/site/site/... from a wrong group mount (previously all 404).
func TestRegisterHandlers_SiteSettingsPaths(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterHandlers(r, &svc.ServiceContext{})

	paths := make(map[string]bool)
	for _, ri := range r.Routes() {
		paths[ri.Method+" "+ri.Path] = true
		assert.NotContains(t, ri.Path, "/site/site/",
			"site 路由出现双前缀（RegisterAdmin 挂错组）: %s %s", ri.Method, ri.Path)
	}
	for _, want := range []string{
		"GET /api/v1/site/features",
		"GET /api/v1/site/observability",
		"GET /api/v1/site/notification",
		"PUT /api/v1/site/:key",
		"DELETE /api/v1/site/:key",
	} {
		assert.True(t, paths[want], "缺少路由 %s", want)
	}
}

// TestRegisterHandlers_MetaRootNoTrailingSlash regression: production server disables
// RedirectTrailingSlash, so GET /api/v1 (no trailing slash) must return 200 directly, not 404.
func TestRegisterHandlers_MetaRootNoTrailingSlash(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.RedirectTrailingSlash = false // matches cmd/server/root.go
	RegisterHandlers(r, &svc.ServiceContext{})

	for _, target := range []string{"/api/v1", "/api/v1/"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code, "GET %s 应返回 200", target)
	}
}

// TestRegisterHandlers_RuntimeSourcesPath regression: the runtime-sources endpoint must be
// registered in the route table the server actually uses (internal/handler/routes.go).
// It was first mounted only in the unreferenced internal/router/router.go: CI and handler tests
// passed but production returned 404 (proven by the Gin debug route table), so assert full here.
func TestRegisterHandlers_RuntimeSourcesPath(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterHandlers(r, &svc.ServiceContext{})

	paths := make(map[string]bool)
	for _, ri := range r.Routes() {
		paths[ri.Method+" "+ri.Path] = true
	}
	for _, want := range []string{
		"GET /api/v1/openapi/sources",
		"GET /api/v1/openapi/runtime-sources",
	} {
		assert.True(t, paths[want], "缺少路由 %s", want)
	}
}
