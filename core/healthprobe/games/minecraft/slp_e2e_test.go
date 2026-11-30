package minecraft

// Real-server E2E (todo:13 acceptance): docker starts the official vanilla server
// (online-mode=false, no accounts), the SLP Checker verifies against the real server — a mock SLP server
// only proves the protocol self-consistent; the real server proves "the published protocol spec was read correctly".
//
// Gate: MC_E2E=1 explicitly enabled (not run in CI or default go test — pulling images, downloading
// server.jar, starting a real server are heavy environment dependencies; migrations_integration_test
// is the same opt-in precedent). Coverage = SLP status; online-mode encryption (Login) awaits accounts (§6 blocker).

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	e2eManifestURL = "https://launchermeta.mojang.com/mc/game/version_manifest_v2.json"
	// fixed port inside the container, randomly mapped on the host side (parallel runs do not collide).
	e2eContainerPort = "25565"
	e2eImagePrefix   = "eclipse-temurin:"
)

type e2eVersionMeta struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	URL  string `json:"url"`
}

type e2eVersionDetail struct {
	JavaVersion struct {
		MajorVersion int `json:"majorVersion"`
	} `json:"javaVersion"`
	Downloads struct {
		Server struct {
			URL  string `json:"url"`
			SHA1 string `json:"sha1"`
		} `json:"server"`
	} `json:"downloads"`
}

// TestSLPCheckerRealServerE2E full-chain SLP verification against the official vanilla server (offline-mode).
func TestSLPCheckerRealServerE2E(t *testing.T) {
	if os.Getenv("MC_E2E") != "1" {
		t.Skip("MC_E2E=1 to run the real vanilla server e2e (needs docker + network)")
	}
	for _, bin := range []string{"docker", "curl"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not on PATH: %v", bin, err)
		}
	}

	ctx := context.Background()
	versionID, javaMajor := e2eResolveVersion(t)
	jar := e2eEnsureServerJar(t, versionID)
	addr, stop := e2eStartVanilla(t, jar, versionID, javaMajor)
	defer stop()

	// Boot complete = real server ready; Checker timeout set generously (can still be slow after first world gen).
	chk := NewSLPChecker(addr, 10*time.Second)
	require.NoError(t, chk.Check(ctx), "SLP against real vanilla server must verify")

	d := chk.Details()
	assert.Equal(t, "done", d["phase"])
	assert.Equal(t, versionID, d["version"], "vanilla reports exact version id in status")
	assert.NotEmpty(t, d["serverProtocol"], "real server reports its protocol number")
	assert.Contains(t, d["players"], "/", "players summary form online/max")
	// handshake declares 47 (1.8.9) while the server is the latest version: vanilla status does not
	// validate the version (§5.5.6 boundary ③ confirmed on the real server).
	assert.NotEqual(t, "47", d["serverProtocol"], "modern server protocol != declared 47")
}

// ---- environment assembly helpers (each can fail independently, errors carry environment diagnostics) ----

func e2eResolveVersion(t *testing.T) (string, int) {
	t.Helper()
	if v := os.Getenv("MC_E2E_VERSION"); v != "" {
		return v, e2eJavaMajor(t, v)
	}
	meta := e2eFetchJSON(t, e2eManifestURL)
	var manifest struct {
		Latest struct {
			Release string `json:"release"`
		} `json:"latest"`
		Versions []e2eVersionMeta `json:"versions"`
	}
	require.NoError(t, json.Unmarshal(meta, &manifest))
	require.NotEmpty(t, manifest.Latest.Release, "manifest latest release missing")
	id := manifest.Latest.Release
	return id, e2eJavaMajor(t, id)
}

func e2eJavaMajor(t *testing.T, versionID string) int {
	t.Helper()
	meta := e2eFetchJSON(t, e2eVersionURL(t, versionID))
	var detail e2eVersionDetail
	require.NoError(t, json.Unmarshal(meta, &detail))
	require.NotZero(t, detail.JavaVersion.MajorVersion, "javaVersion missing for %s", versionID)
	return detail.JavaVersion.MajorVersion
}

func e2eVersionURL(t *testing.T, versionID string) string {
	t.Helper()
	meta := e2eFetchJSON(t, e2eManifestURL)
	var manifest struct {
		Versions []e2eVersionMeta `json:"versions"`
	}
	require.NoError(t, json.Unmarshal(meta, &manifest))
	for _, v := range manifest.Versions {
		if v.ID == versionID && v.Type == "release" {
			return v.URL
		}
	}
	t.Fatalf("release version %q not in manifest", versionID)
	return ""
}

// e2eEnsureServerJar downloads the official server.jar into the user cache dir (reused across runs, sha1 verified).
// The download uses a Range resume loop: the middlebox here cuts long streams over ~10MB (small JSON
// responses are fine, a full 60MB body inevitably gets unexpected EOF); resuming finishes against the
// Content-Range total, and each 8MB chunk naturally lands under the cut threshold.
func e2eEnsureServerJar(t *testing.T, versionID string) string {
	t.Helper()
	meta := e2eFetchJSON(t, e2eVersionURL(t, versionID))
	var detail e2eVersionDetail
	require.NoError(t, json.Unmarshal(meta, &detail))
	require.NotEmpty(t, detail.Downloads.Server.URL, "server download url missing")
	wantSHA1 := detail.Downloads.Server.SHA1

	base, err := os.UserCacheDir()
	if err != nil {
		base = t.TempDir()
	}
	dir := filepath.Join(base, "croupier-mc-e2e", versionID)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	jar := filepath.Join(dir, "server.jar")

	if b, err := os.ReadFile(jar); err == nil {
		if sum := sha1.Sum(b); hex.EncodeToString(sum[:]) == wantSHA1 {
			t.Logf("using cached server.jar %s", jar)
			return jar
		}
		t.Log("cached server.jar sha1 mismatch, redownloading")
	}

	tmp := jar + ".part"
	_ = os.Remove(tmp)
	e2eDownloadResume(t, detail.Downloads.Server.URL, tmp, 8*1024*1024)

	body, err := os.ReadFile(tmp)
	require.NoError(t, err)
	sum := sha1.Sum(body)
	require.Equal(t, wantSHA1, hex.EncodeToString(sum[:]), "server.jar sha1 mismatch (piston meta pin)")
	require.NoError(t, os.Rename(tmp, jar))
	return jar
}

// e2eDownloadResume downloads via chunked Range requests to dst (piston-data supports byte ranges):
// request bytes=<off>-<off+chunk-1> per segment; if a segment is cut, continue the next segment from
// the current offset; the final segment ends aligned on the 206 Content-Range total, at most 40 retries.
func e2eDownloadResume(t *testing.T, url, dst string, chunk int64) {
	t.Helper()
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()

	client := &http.Client{Timeout: 120 * time.Second}
	var total int64
	for attempt := 0; attempt < 40; attempt++ {
		off, err := f.Seek(0, io.SeekEnd)
		require.NoError(t, err)
		if total > 0 && off >= total {
			return // fully received
		}
		end := off + chunk - 1
		if total > 0 && end >= total {
			end = total - 1
		}
		req, err := http.NewRequest(http.MethodGet, url, nil)
		require.NoError(t, err)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, end))
		resp, err := client.Do(req) //nolint:noctx // e2e helper, opt-in only
		if err != nil {
			time.Sleep(2 * time.Second)
			continue
		}
		switch resp.StatusCode {
		case http.StatusPartialContent:
			start, last, size, ok := parseContentRange(resp.Header.Get("Content-Range"))
			if !ok || start != off {
				_ = resp.Body.Close()
				t.Fatalf("unexpected Content-Range %q at offset %d", resp.Header.Get("Content-Range"), off)
			}
			total = size
			_, _ = io.Copy(f, resp.Body)
			_ = resp.Body.Close()
			if last == off+resp.ContentLength-1 {
				// segment read fully (approx); the next round's Seek corrects the true on-disk offset
				continue
			}
		case http.StatusOK:
			if off != 0 {
				_ = resp.Body.Close()
				t.Fatal("server ignored Range on resume; cannot continue partial")
			}
			total = resp.ContentLength
			_, _ = io.Copy(f, resp.Body)
			_ = resp.Body.Close()
		case http.StatusRequestedRangeNotSatisfiable:
			// offset already past total: either fully received or corrupted state, left to the next round's Seek/total decision
			_ = resp.Body.Close()
		default:
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			_ = resp.Body.Close()
			t.Fatalf("download %s: status %d: %s", url, resp.StatusCode, body)
		}
	}
	t.Fatalf("download %s: resume attempts exhausted at %d/%d bytes", dst, mustSize(t, dst), total)
}

func parseContentRange(v string) (start, last, total int64, ok bool) {
	// bytes start-last/total
	var s, l, tot int64
	if _, err := fmt.Sscanf(v, "bytes %d-%d/%d", &s, &l, &tot); err != nil {
		return 0, 0, 0, false
	}
	return s, l, tot, true
}

func mustSize(t *testing.T, p string) int64 {
	t.Helper()
	st, err := os.Stat(p)
	require.NoError(t, err)
	return st.Size()
}

// e2eStartVanilla starts an offline-mode vanilla server in docker, waits for boot to complete, returns the host address.
func e2eStartVanilla(t *testing.T, jar, versionID string, javaMajor int) (string, func()) {
	t.Helper()

	// grab a free port on the host side first, then release it for the -p mapping (probability of being taken in the window is negligible).
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	hostPort := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())

	// the run dir only holds server-written artifacts; server.jar is bound read-only as a single file (cache dir reused).
	runDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(runDir, "eula.txt"),
		[]byte("eula=true\n"), 0o644))
	props := "online-mode=false\nserver-port=" + e2eContainerPort +
		"\nlevel-type=minecraft\\:flat\ngenerate-structures=false\nview-distance=2\n" +
		"simulation-distance=1\nmotd=croupier slp e2e " + versionID + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(runDir, "server.properties"),
		[]byte(props), 0o644))

	name := fmt.Sprintf("croupier-mc-e2e-%d-%d", os.Getpid(), time.Now().UnixNano())
	image := os.Getenv("MC_E2E_JAVA_IMAGE")
	if image == "" {
		image = fmt.Sprintf("%s%d-jre", e2eImagePrefix, javaMajor)
	}
	// --entrypoint java: compatible with JDK images that ship their own ENTRYPOINT (e.g. gradle:*),
	// also works for images without one; --user host uid/gid: world files written inside the container belong to
	// the test user, so t.TempDir cleanup will not fail on unlinkat due to root ownership.
	args := []string{"run", "--rm", "-d", "--name", name,
		"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
		"-e", "HOME=/data",
		"-p", fmt.Sprintf("127.0.0.1:%d:%s", hostPort, e2eContainerPort),
		"-v", runDir + ":/data",
		"-v", jar + ":/data/" + filepath.Base(jar) + ":ro",
		"-w", "/data", "--entrypoint", "java", image,
		"-jar", "/data/" + filepath.Base(jar), "nogui"}
	cmd := exec.Command("docker", args...)
	out, err := execCmd(cmd)
	require.NoError(t, err, "docker run failed: %s", out)

	bootTimeout := 5 * time.Minute
	if v := os.Getenv("MC_E2E_BOOT_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			bootTimeout = d
		}
	}
	deadline := time.Now().Add(bootTimeout)
	ready := false
	for time.Now().Before(deadline) {
		time.Sleep(3 * time.Second)
		logs, _ := execCmd(exec.Command("docker", "logs", "--tail", "50", name))
		if strings.Contains(logs, "Done (") {
			ready = true
			break
		}
		if strings.Contains(logs, "Failed to start") ||
			strings.Contains(logs, "Exception in thread \"main\"") {
			t.Fatalf("vanilla server failed during boot:\n%s", logs)
		}
		st, _ := execCmd(exec.Command("docker", "inspect", "-f", "{{.State.Status}}", name))
		if strings.TrimSpace(st) != "running" {
			logs, _ := execCmd(exec.Command("docker", "logs", "--tail", "100", name))
			t.Fatalf("vanilla server container %s before boot done (status=%s):\n%s", name, st, logs)
		}
	}
	if !ready {
		logs, _ := execCmd(exec.Command("docker", "logs", "--tail", "100", name))
		t.Fatalf("vanilla server not ready within %s:\n%s", bootTimeout, logs)
	}
	t.Logf("vanilla %s ready at 127.0.0.1:%d", versionID, hostPort)

	return fmt.Sprintf("127.0.0.1:%d", hostPort), func() {
		_, _ = execCmd(exec.Command("docker", "rm", "-f", name))
	}
}

func e2eFetchJSON(t *testing.T, url string) []byte {
	t.Helper()
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(url) //nolint:noctx // e2e helper, opt-in only
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode, "GET %s", url)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return body
}

func execCmd(cmd *exec.Cmd) (string, error) {
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// TestSLPProbePluginsRealServerE2E plugin paths on a real server (PROBE-001 acceptance):
// the same vanilla server, SLP goes through a go-plugin sidecar process for a real Describe/Check
// round trip — the Go reference plugin (mcslpprobe) plus Python/Node reference probes (sdks/plugins probe_mc_slp),
// assertions uniformly converge on hostdriver (same vocabulary as the SDK suites). The Python/Node legs skip
// when the interpreter or build deps are absent (with diagnostics, not silently). The constraint clause holds:
// SLP passing only proves server state, never evidence of player login.
func TestSLPProbePluginsRealServerE2E(t *testing.T) {
	if os.Getenv("MC_E2E") != "1" {
		t.Skip("MC_E2E=1 to run the real vanilla server e2e (needs docker + network)")
	}
	for _, bin := range []string{"docker", "curl", "go"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not on PATH: %v", bin, err)
		}
	}

	versionID, javaMajor := e2eResolveVersion(t)
	jar := e2eEnsureServerJar(t, versionID)
	addr, stop := e2eStartVanilla(t, jar, versionID, javaMajor)
	defer stop()

	repoRoot, err := filepath.Abs("../../../..")
	require.NoError(t, err)
	workDir := t.TempDir()

	driver := filepath.Join(workDir, "croupier-hostdriver-mce2e")
	e2eBuild(t, repoRoot, driver, "./sdks/plugins/hostdriver")
	goPlugin := filepath.Join(workDir, "mcslpprobe")
	e2eBuild(t, repoRoot, goPlugin, "./agents/synthetics/pluginhost/examples/mcslpprobe")

	t.Run("go-plugin path", func(t *testing.T) {
		e2eDriveSLP(t, driver, addr, goPlugin, nil)
	})

	t.Run("python-plugin path", func(t *testing.T) {
		py, err := exec.LookPath("python3")
		if err != nil {
			t.Skipf("python3 not on PATH: %v", err)
		}
		probe := filepath.Join(repoRoot, "sdks", "plugins", "python", "examples", "probe_mc_slp.py")
		if out, err := execCmd(exec.Command(py, "-c", "import grpc")); err != nil {
			t.Skipf("python3 grpc unavailable (%v): %s", err, out)
		}
		e2eDriveSLP(t, driver, addr, py, []string{probe})
	})

	t.Run("node-plugin path", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skipf("node not on PATH: %v", err)
		}
		jsSDK := filepath.Join(repoRoot, "sdks", "plugins", "js")
		tsc := filepath.Join(jsSDK, "node_modules", ".bin", "tsc")
		if _, err := os.Stat(tsc); err != nil {
			t.Skipf("js sdk deps not installed (%v); run pnpm --dir sdks/plugins/js install", err)
		}
		tscBuild := exec.Command(tsc, "-p", "tsconfig.json")
		tscBuild.Dir = jsSDK
		if out, err := execCmd(tscBuild); err != nil {
			t.Fatalf("building js examples failed: %v: %s", err, out)
		}
		probe := filepath.Join(jsSDK, "dist", "examples", "probe_mc_slp.js")
		e2eDriveSLP(t, driver, addr, node, []string{probe})
	})
}

func e2eBuild(t *testing.T, dir, out, pkg string) {
	t.Helper()
	build := exec.Command("go", "build", "-o", out, pkg)
	build.Dir = dir
	if outb, err := execCmd(build); err != nil {
		t.Fatalf("go build %s: %v: %s", pkg, err, outb)
	}
}

// e2eDriveSLP drives one plugin command against the real server via the hostdriver probe-mc-slp scenario;
// assertions inside the scenario (PASS/exit 0) are identical to the SDK suites.
func e2eDriveSLP(t *testing.T, driver, addr, command string, args []string) {
	t.Helper()
	cmdArgs := []string{"-mode", "probe", "-scenario", "probe-mc-slp",
		"-command", command, "-target", addr}
	cmdArgs = append(cmdArgs, "-args", strings.Join(args, ","))
	cmd := exec.Command(driver, cmdArgs...)
	cmd.Env = append(os.Environ(), "GO_LOG_FORMAT=standard", "GO_LOG_LEVEL=warn")
	out, err := execCmd(cmd)
	require.NoError(t, err, "hostdriver probe-mc-slp failed:\n%s", out)
	// go-plugin's handshake DEBUG/TRACE logs appear before the result line, so the assertion uses contains.
	require.True(t, strings.Contains(out, "PASS probe-mc-slp"),
		"hostdriver output lacks PASS marker:\n%s", out)
}
