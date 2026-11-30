package handler

// Game icon static route (registerIconStaticRoute) test cases: mount main chain (GET/HEAD registration +
// automatic icons directory creation), GET response header triple (immutable cache / nosniff / SVG fallback
// CSP) and Content-Type, HEAD works, path traversal cannot escape the icons subtree, LocalIconDir
// resolution failure and MkdirAll failure wing do not mount.

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func iconRouteCount(r *gin.Engine, method string) int {
	n := 0
	for _, rt := range r.Routes() {
		if rt.Method == method && strings.HasPrefix(rt.Path, "/uploads/icons") {
			n++
		}
	}
	return n
}

func TestRegisterIconStaticRoute_MountAndHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)

	base := t.TempDir()
	r := gin.New()
	registerIconStaticRoute(r, base)

	assert.Equal(t, 1, iconRouteCount(r, http.MethodGet), "应挂载图标 GET 静态路由")
	assert.Equal(t, 1, iconRouteCount(r, http.MethodHead), "应挂载图标 HEAD 静态路由")
	assert.DirExists(t, filepath.Join(base, "icons"), "目录未建也可挂载，此处应被自动创建")

	// Drop a real PNG into icons/games/<hash>.png (the upload endpoint's key shape).
	body := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x01}
	name := "games/0123456789abcdef.png"
	require.NoError(t, os.MkdirAll(filepath.Join(base, "icons", "games"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(base, "icons", name), body, 0o644))

	// GET: 200 + Content-Type + three response headers.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/uploads/icons/"+name, nil))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "image/png", w.Header().Get("Content-Type"))
	assert.Equal(t, "public, max-age=31536000, immutable", w.Header().Get("Cache-Control"))
	assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "default-src 'none'; style-src 'unsafe-inline'", w.Header().Get("Content-Security-Policy"))
	assert.Equal(t, body, w.Body.Bytes())

	// HEAD: 200 (no body).
	wh := httptest.NewRecorder()
	r.ServeHTTP(wh, httptest.NewRequest(http.MethodHead, "/uploads/icons/"+name, nil))
	assert.Equal(t, http.StatusOK, wh.Code)

	// Missing file -> 404.
	wm := httptest.NewRecorder()
	r.ServeHTTP(wm, httptest.NewRequest(http.MethodGet, "/uploads/icons/games/deadbeef.png", nil))
	assert.Equal(t, http.StatusNotFound, wm.Code)

	// Path traversal: files outside the icons subtree are unreachable. Two layers of defense combined -- the
	// handler's Clean("/"+param)+prefix check clamps ".." back inside the icons subtree (the target does not
	// exist at that point, the intent being to return 404); net/http.ServeFile, when the raw URL contains "..",
	// returns 400 "invalid URL path" before the existence check. Both codes are safe; here we assert not 200 and
	// that content outside the subtree is never leaked.
	require.NoError(t, os.WriteFile(filepath.Join(base, "secret.txt"), []byte("top-secret"), 0o644))
	wt := httptest.NewRecorder()
	r.ServeHTTP(wt, httptest.NewRequest(http.MethodGet, "/uploads/icons/%2e%2e/secret.txt", nil))
	assert.NotEqual(t, http.StatusOK, wt.Code)
	assert.NotContains(t, wt.Body.String(), "top-secret")
}

func TestRegisterIconStaticRoute_FailureWings(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// MkdirAll failure wing: the icons path is blocked by a same-named file -> warn then do not mount.
	base := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(base, "icons"), []byte("x"), 0o644))
	r := gin.New()
	registerIconStaticRoute(r, base)
	assert.Zero(t, iconRouteCount(r, http.MethodGet))

	// LocalIconDir failure wing: a relative baseDir must be resolved to an absolute path via Getwd;
	// chdir into a deleted directory makes os.Getwd fail (no parallel tests in this package, cwd restore is safe).
	oldWd, err := os.Getwd()
	require.NoError(t, err)
	dead := t.TempDir()
	require.NoError(t, os.Chdir(dead))
	require.NoError(t, os.RemoveAll(dead))
	r2 := gin.New()
	registerIconStaticRoute(r2, "uploads")
	assert.Zero(t, iconRouteCount(r2, http.MethodGet), "目录解析失败不挂载")
	require.NoError(t, os.Chdir(oldWd))
}
