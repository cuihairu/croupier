package objstore

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// avatarTTL is the validity window for signed read URLs generated for avatars.
//
// Avatar URLs are computed on the fly **on every profile read** rather than storing
// the signed URL in the database: signed URLs carry an expiry, so storing one means
// storing a link scheduled to die (S3/OSS/COS drivers default to a 15min TTL, and
// STORAGE_SIGNED_URL_TTL in configs can tune it further); the user's avatar would
// break the next time they refresh the page.
const avatarTTL = 30 * time.Minute

// AvatarPrefix is the conventional prefix for avatar object keys.
const AvatarPrefix = "avatars/"

// PublicUploadPrefix is the externally visible path prefix for relative URLs under the file driver.
const PublicUploadPrefix = "/uploads/"

// AvatarPublicPrefix is the path prefix under which avatars are exposed by the HTTP
// static route in the file driver.
//
// Only the avatars subtree is **deliberately** exposed, not the whole uploads
// directory: the generic storage API (POST /api/v1/storage/objects) can also write
// to the same directory, which may hold sensitive content such as defect attachments
// or export files; avatars, by contrast, only have keys made of a timestamp plus a
// random segment, and must be loadable directly by <img src> (browsers do not send
// an Authorization header with <img> requests, so authenticated routes could never
// be hit here anyway).
const AvatarPublicPrefix = PublicUploadPrefix + AvatarPrefix

// LocalBaseDir validates and normalizes the local storage directory for the file driver.
//
// Because the directory is exposed directly by the HTTP static route, values that would
// enlarge the exposure surface are rejected: empty strings (equivalent to the service
// working directory) and "." / "./" style relative-to-cwd spellings. Returns the
// absolutized path.
func LocalBaseDir(baseDir string) (string, error) {
	dir := strings.TrimSpace(baseDir)
	if dir == "" {
		return "", fmt.Errorf("base_dir 不能为空")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("base_dir 解析失败: %w", err)
	}
	// filepath.Abs(".") = the current working directory: statically exposing an entire
	// directory tree is not an acceptable default.
	if strings.TrimSuffix(abs, string(filepath.Separator)) == strings.TrimSuffix(mustGetwd(), string(filepath.Separator)) {
		return "", fmt.Errorf("base_dir 不能是当前工作目录（会暴露整个服务目录）")
	}
	return abs, nil
}

// LocalAvatarDir returns the absolute path of the avatar subdirectory under the file
// driver (for the static route to mount).
func LocalAvatarDir(baseDir string) (string, error) {
	abs, err := LocalBaseDir(baseDir)
	if err != nil {
		return "", err
	}
	// The directory name is a package constant, not external input, so a join followed
	// by one more traversal check is all that is needed here.
	return LocalBaseDir(filepath.Join(abs, AvatarPrefix))
}

// Windows keeps the current directory open; use the same failure path even
// when a deleted working directory cannot be reproduced by the filesystem.
var getwd = os.Getwd

func mustGetwd() string {
	wd, err := getwd()
	if err != nil {
		return ""
	}
	return wd
}

// NormalizeAvatarKey normalizes any avatar value submitted by the user into a **bare
// object key**.
//
// Three input forms are accepted, and all are stored as the third (bare key):
//
//	"avatars/123-abc.png"                → "avatars/123-abc.png"
//	"/uploads/avatars/123-abc.png"       → "avatars/123-abc.png"   (file-driver legacy value)
//	"https://cdn.example.com/prefix/avatars/123-abc.png" → "avatars/123-abc.png"
//
// An empty string return means "the user explicitly cleared the avatar" (callers
// persist the empty string accordingly).
//
// Absolute URLs keep only the part after AvatarPrefix: S3/OSS/COS PublicURLs often
// carry a custom prefix (e.g. https://cdn.example.com/my-assets), and a bare key cannot
// reliably be reverse-engineered from the prefix position, so the conventional prefix is
// authoritative — keys produced by the upload API always start with it.
//
// Path traversal ("..") is rejected in every input form.
func NormalizeAvatarKey(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}

	// Absolute URL: strip scheme://host first, then the public prefix, then take the AvatarPrefix segment.
	if u, err := url.Parse(value); err == nil && u.IsAbs() {
		if u.Scheme != "http" && u.Scheme != "https" {
			return "", fmt.Errorf("头像地址仅支持 http/https，收到 %q", u.Scheme)
		}
		value = u.Path
	}

	// Strip the file driver's /uploads/ prefix (legacy values) and any trailing query/fragment.
	if idx := strings.Index(value, "?"); idx >= 0 {
		value = value[:idx]
	}
	if idx := strings.Index(value, "#"); idx >= 0 {
		value = value[:idx]
	}
	if strings.HasPrefix(value, PublicUploadPrefix) {
		value = strings.TrimPrefix(value, PublicUploadPrefix)
	}

	// Locate the conventional prefix using its **last** occurrence, to accommodate CDN
	// paths with custom prefixes.
	idx := strings.LastIndex(value, AvatarPrefix)
	if idx < 0 {
		return "", fmt.Errorf("头像地址必须位于 %q 目录下：%q", AvatarPrefix, raw)
	}
	value = value[idx:]

	// Normalize + traversal check. sanitizeKey folds "a/../../etc" down to "etc",
	// so the normalized result is additionally required to still start with AvatarPrefix.
	key := sanitizeKey(value)
	if !strings.HasPrefix(key, AvatarPrefix) || strings.Contains(key, "..") {
		return "", fmt.Errorf("非法的头像对象 key：%q", raw)
	}
	if key == AvatarPrefix {
		return "", fmt.Errorf("头像对象 key 不能是目录：%q", raw)
	}
	return key, nil
}

// ResolveAvatarURL resolves a bare object key from the database into a **currently
// accessible** URL.
//
// An empty key returns an empty string. A nil store (purely local deployments without
// object storage, unit tests) falls back to the file driver's relative-path form, so
// callers do not need to know whether a store is available.
//
// Values that are already absolute URLs are returned unchanged: normalization
// (NormalizeAvatarKey) was introduced only after this fix, so existing databases hold
// signed URLs or CDN addresses. Although those will expire as signatures age, they
// **must not** be concatenated here into obviously wrong addresses like
// `/uploads/https://…` — that would turn "possibly expired" into "guaranteed 404".
// Keeping the original value means it will be normalized to a bare key the next time
// the user saves their profile, repairing it automatically.
func ResolveAvatarURL(ctx context.Context, store Store, key string) (string, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "", nil
	}
	if u, err := url.Parse(key); err == nil && u.IsAbs() {
		return key, nil
	}
	// Legacy relative paths (file-driver historical values) are already directly
	// accessible; just fill in the missing prefix.
	if strings.HasPrefix(key, PublicUploadPrefix) {
		return key, nil
	}
	if store == nil {
		return PublicUploadPrefix + strings.TrimPrefix(key, "/"), nil
	}
	url, err := store.SignedURL(ctx, key, "GET", avatarTTL)
	if err != nil {
		return "", fmt.Errorf("生成头像访问地址失败: %w", err)
	}
	return url, nil
}
