package handler

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/cuihairu/croupier/internal/platform/objstore"
	"github.com/cuihairu/croupier/internal/svc"

	"log/slog"

	"github.com/gin-gonic/gin"
)

// registerUploadStaticRoute mounts the avatar static directory for the file storage driver.
//
// fileStore.SignedURL returns a relative `/uploads/<key>` path when PublicURL is not configured,
// but previously no handler served that path -- so successfully uploaded avatars always returned 404 and the page could only
// show a blank placeholder (docs/BUGS.md BUG-012). S3/OSS/COS drivers return signed absolute
// URLs and do not need this route.
//
// Only the **avatars subtree** is mounted: the general storage API also writes files to the same directory (bug attachments, exports, etc.),
// statically exposing the whole uploads directory would leak them too; avatars must be loadable directly via <img src>
// (browser <img> requests carry no Authorization header, so they cannot go through an authenticated route).
func registerUploadStaticRoute(r *gin.Engine, serverCtx *svc.ServiceContext) {
	baseDir := strings.TrimSpace(serverCtx.Config.Storage.BaseDir)
	if baseDir == "" || !strings.EqualFold(strings.TrimSpace(serverCtx.Config.Storage.Driver), "file") {
		return
	}
	dir, err := objstore.LocalAvatarDir(baseDir)
	if err != nil {
		slog.Default().Warn("本地头像静态目录无效，未挂载 "+objstore.AvatarPublicPrefix,
			"baseDir", baseDir, "error", err)
		return
	}
	// The directory may not exist yet (no avatar uploaded so far): StaticFS can still be mounted and returns 404 for missing files.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		slog.Default().Warn("本地头像目录创建失败，未挂载 "+objstore.AvatarPublicPrefix,
			"dir", dir, "error", err)
		return
	}
	r.StaticFS(objstore.AvatarPublicPrefix, gin.Dir(dir, false))
	slog.Default().Info("已挂载本地头像静态目录",
		"prefix", objstore.AvatarPublicPrefix, "dir", dir)

	registerIconStaticRoute(r, baseDir)
}

// registerIconStaticRoute mounts the game icon static directory (file driver, key space
// icons/**, upload endpoint POST /api/v1/games/icons).
//
// StaticFS is not used here: SVG can embed <script>, so opening the URL directly would be stored XSS -- manually register
// GET/HEAD and add response headers (CSP blocks scripts and external resources + nosniff; inline styles are kept, since icon
// gradients/fills commonly use them). Icon keys are content-addressed hash names (produced by the upload endpoint), so
// long immutable caching is safe.
func registerIconStaticRoute(r *gin.Engine, baseDir string) {
	dir, err := objstore.LocalIconDir(baseDir)
	if err != nil {
		slog.Default().Warn("本地图标静态目录无效，未挂载 "+objstore.IconPublicPrefix,
			"baseDir", baseDir, "error", err)
		return
	}
	// The directory may not exist yet (no icon uploaded so far): still mount it, return 404 for missing files.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		slog.Default().Warn("本地图标目录创建失败，未挂载 "+objstore.IconPublicPrefix,
			"dir", dir, "error", err)
		return
	}
	handler := func(c *gin.Context) {
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		// A leading "/" anchors Clean at a virtual root, so ".." cannot escape the directory after cleaning; the
		// prefix check below is a second layer of defense.
		name := filepath.Clean("/" + c.Param("filepath"))
		full := filepath.Join(dir, filepath.FromSlash(name))
		if abs, err := filepath.Abs(full); err != nil ||
			!strings.HasPrefix(abs, dir+string(filepath.Separator)) {
			c.String(http.StatusNotFound, "not found")
			return
		}
		c.File(full)
	}
	pattern := objstore.IconPublicPrefix + "*filepath"
	r.GET(pattern, handler)
	r.HEAD(pattern, handler)
	slog.Default().Info("已挂载本地游戏图标静态目录",
		"prefix", objstore.IconPublicPrefix, "dir", dir)
}
