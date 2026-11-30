package handler

// Coverage inspection round 14 (wt-api): closing 5 remaining gaps in routes.go registerUploadStaticRoute:
// LocalAvatarDir resolution failure arm (relative baseDir + Getwd failure, constructed by chdir into
// a deleted directory; no parallel tests in this package, sequential execution safe), os.MkdirAll
// failure arm (avatars path occupied by a same-named file), successful mount path (route registration + directory
// auto-creation). The file-driver/empty-baseDir guard arms are covered by existing tests.

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func uploadStaticCtx(driver, baseDir string) *svc.ServiceContext {
	return &svc.ServiceContext{Config: config.Config{
		Storage: config.StorageConfig{Driver: driver, BaseDir: baseDir},
	}}
}

func avatarRouteCount(r *gin.Engine) int {
	n := 0
	for _, rt := range r.Routes() {
		if rt.Method == http.MethodGet && strings.HasPrefix(rt.Path, "/uploads/avatars") {
			n++
		}
	}
	return n
}

func TestRegisterUploadStaticRoute_Paths(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Successful mount main path: route registration + automatic avatars directory creation
	r := gin.New()
	base := t.TempDir()
	registerUploadStaticRoute(r, uploadStaticCtx("file", base))
	assert.Equal(t, 1, avatarRouteCount(r), "应挂载头像静态路由")
	assert.DirExists(t, filepath.Join(base, "avatars"), "目录未建也可挂载，此处应被自动创建")

	// MkdirAll failure arm: avatars path occupied by a same-named file -> warn and skip mounting
	r2 := gin.New()
	base2 := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(base2, "avatars"), []byte("x"), 0o644))
	registerUploadStaticRoute(r2, uploadStaticCtx("file", base2))
	assert.Zero(t, avatarRouteCount(r2))

	// LocalAvatarDir failure arm: a relative baseDir needs Getwd to resolve an absolute path;
	// chdir into a deleted directory makes os.Getwd fail (no parallel tests in this package, cwd restoration is safe)
	oldWd, err := os.Getwd()
	require.NoError(t, err)
	dead := t.TempDir()
	require.NoError(t, os.Chdir(dead))
	require.NoError(t, os.RemoveAll(dead))
	r3 := gin.New()
	registerUploadStaticRoute(r3, uploadStaticCtx("file", "uploads"))
	assert.Zero(t, avatarRouteCount(r3), "目录解析失败不挂载")
	require.NoError(t, os.Chdir(oldWd))
}
