package ops

// System maintenance section (OPEN-ISSUES #52): running version/start time/
// uptime snapshot plus the check-for-updates endpoint.
//
// "Automatic update" is deliberately minimal: this file only performs the
// check plus a version note; it does not execute the upgrade (binary
// replacement and restart orchestration are tracked separately). The check
// source is the optional L3 setting system.updateCheckUrl: when unset it
// returns a version note (checked=false); when set it fetches a JSON version
// manifest (recognizing any of version/tagName/tag_name/latestVersion,
// compatible with GitHub releases/latest) and compares it with the current
// version by numeric dot-separated segments.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/platform/settings"
	"github.com/cuihairu/croupier/internal/security/secguard"
	"github.com/cuihairu/croupier/internal/svc"
)

// SystemRuntimeResponse is the response for GET /api/v1/ops/system/runtime.
type SystemRuntimeResponse struct {
	Version       string `json:"version"`
	GitCommit     string `json:"gitCommit"`
	BuildTime     string `json:"buildTime"`
	StartedAt     string `json:"startedAt"` // RFC3339; empty when process start time is unknown
	UptimeSeconds int64  `json:"uptimeSeconds"`
}

// SystemCheckUpdateResponse is the response for POST /api/v1/ops/system/check-update.
// Checked is true only when the remote version was successfully retrieved;
// HasUpdate is true only when versions are comparable and a newer remote
// version exists. Note is always a human-readable note (passed through
// verbatim by the frontend).
type SystemCheckUpdateResponse struct {
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion,omitempty"`
	HasUpdate      bool   `json:"hasUpdate"`
	Checked        bool   `json:"checked"`
	CheckedAt      string `json:"checkedAt"`
	Note           string `json:"note"`
}

// Injectable seams (same function-variable pattern used at the top of Service):
// update-source read and remote fetch.
var (
	systemUpdateCheckURLFn = func() string {
		// bare-background-ok: zero-argument injectable seam (same
		// function-variable pattern used at the top of Service); the settings
		// read does not go through the request ctx (CR-FIX-22 exemption list).
		v, _, ok := settings.Current().GetString(context.Background(), settings.KeySystemUpdateCheckURL)
		if !ok {
			return ""
		}
		return strings.TrimSpace(v)
	}
	systemUpdateFetchFn = fetchRemoteVersion
)

func systemRuntime(svcCtx *svc.ServiceContext) *SystemRuntimeResponse {
	resp := &SystemRuntimeResponse{}
	if svcCtx != nil {
		resp.Version = svcCtx.ServerVersion
		resp.GitCommit = svcCtx.ServerGitCommit
		resp.BuildTime = svcCtx.ServerBuildTime
		if !svcCtx.StartTime.IsZero() {
			resp.StartedAt = svcCtx.StartTime.Format(time.RFC3339)
			resp.UptimeSeconds = int64(time.Since(svcCtx.StartTime).Seconds())
		}
	}
	// ldflags fallback (tests often construct a nil svcCtx by hand; in
	// production the two values agree).
	if resp.Version == "" {
		resp.Version = svc.ServerVersion
	}
	if resp.GitCommit == "" {
		resp.GitCommit = svc.ServerGitCommit
	}
	if resp.BuildTime == "" {
		resp.BuildTime = svc.ServerBuildTime
	}
	return resp
}

func systemCheckUpdate(ctx context.Context, svcCtx *svc.ServiceContext) *SystemCheckUpdateResponse {
	resp := &SystemCheckUpdateResponse{
		CurrentVersion: systemRuntime(svcCtx).Version,
		CheckedAt:      time.Now().Format(time.RFC3339),
	}
	resp.Note = "自动更新未实现：本入口仅做版本检查，不自动执行升级（#52 最小收口）。"
	url := systemUpdateCheckURLFn()
	if url == "" {
		resp.Note = "未配置更新检查源（settings: system.updateCheckUrl）。" + resp.Note
		return resp
	}
	remote, err := systemUpdateFetchFn(ctx, url)
	if err != nil {
		resp.Note = "更新检查失败：" + err.Error() + "。" + resp.Note
		return resp
	}
	resp.Checked = true
	resp.LatestVersion = remote
	cur, errCur := parseVersionParts(resp.CurrentVersion)
	lat, errLat := parseVersionParts(remote)
	switch {
	case errCur != nil || errLat != nil:
		resp.Note = fmt.Sprintf("版本号无法比较（当前 %s / 远端 %s）。%s", resp.CurrentVersion, remote, resp.Note)
	case compareVersions(lat, cur) > 0:
		resp.HasUpdate = true
		resp.Note = fmt.Sprintf("发现新版本 %s（当前 %s）。%s", remote, resp.CurrentVersion, resp.Note)
	default:
		resp.Note = fmt.Sprintf("当前已是最新版本（%s）。%s", resp.CurrentVersion, resp.Note)
	}
	return resp
}

// fetchRemoteVersion fetches the update source and returns the remote version
// as a string.
// Outbound security guard (OPEN-ISSUES #56): when sec.* is enabled, blocks
// restricted targets.
// Outbound call policy (OPEN-ISSUES #57): net.* timeout/retry/backoff wiring
// (a GET is idempotent and safe to retry).
func fetchRemoteVersion(ctx context.Context, url string) (string, error) {
	guard := secguard.Resolve(settings.Current())
	if err := secguard.CheckURL(ctx, guard, url); err != nil {
		return "", err
	}
	client := secguard.HTTPClient(guard, &http.Client{Timeout: guard.TimeoutOrDefault(5 * time.Second)})
	httpResp, err := secguard.DoWithRetry(ctx, client, http.MethodGet, url, nil, nil, guard.Retries(), guard.Backoff())
	if err != nil {
		return "", err
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("更新源返回 %d", httpResp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(httpResp.Body, 64<<10))
	if err != nil {
		return "", err
	}
	version, err := extractVersionFromManifest(body)
	if err != nil {
		return "", err
	}
	return version, nil
}

// extractVersionFromManifest extracts a version number from a JSON manifest:
// any non-empty string key among version/tagName/tag_name/latestVersion
// (tag_name is for GitHub releases/latest compatibility); errors on non-JSON
// input or when all keys are missing.
func extractVersionFromManifest(body []byte) (string, error) {
	var manifest map[string]any
	if err := json.Unmarshal(body, &manifest); err != nil {
		return "", fmt.Errorf("更新源响应不是 JSON 版本清单")
	}
	for _, key := range []string{"version", "tagName", "tag_name", "latestVersion"} {
		if v, ok := manifest[key]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s), nil
			}
		}
	}
	return "", fmt.Errorf("更新源清单缺少版本字段（version/tagName/tag_name/latestVersion）")
}

// versionParts holds the numeric segments of a dot-separated version.
type versionParts []int

// parseVersionParts parses a dot-separated version such as "v1.2.3"; any
// non-numeric segment is an error (the checker then declines to guess and
// honestly reports "incomparable").
func parseVersionParts(v string) (versionParts, error) {
	v = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(v), "v"), "V")
	if v == "" {
		return nil, fmt.Errorf("空版本号")
	}
	parts := strings.Split(v, ".")
	out := make(versionParts, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return nil, fmt.Errorf("版本段 %q 不是数字", p)
		}
		out = append(out, n)
	}
	return out, nil
}

// compareVersions compares segment by segment numerically, padding missing
// segments with zero (1.2 == 1.2.0).
func compareVersions(a, b versionParts) int {
	n := len(a)
	if len(b) > n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		av, bv := 0, 0
		if i < len(a) {
			av = a[i]
		}
		if i < len(b) {
			bv = b[i]
		}
		if av != bv {
			if av < bv {
				return -1
			}
			return 1
		}
	}
	return 0
}
