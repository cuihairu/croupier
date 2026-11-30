// ARCH-018 fault-drill execution: inject four kinds of execution interruption into a real runServer process
// — disconnect / drain / SIGTERM / watchdog — and record, for each, new-request rejection, convergence
// to terminal/unknown state, deadlines, and resource release.
//
// Honest boundaries: the probe (e2e-agent-probe -hang / -step-ms) is only a counting fixture —
// task/side-effect counts on the probe side do not constitute game-recovery evidence. This file asserts only
// platform convergence behavior (state-machine terminal/unknown state, rejection semantics, resource release),
// not game exactly-once (GAME-010 is still NOT RUN; see the known boundaries in docs/design/task-retry-recovery-protocol.md).
//
// All scenarios share one runServer plus one probe subprocess; package variables are shared, so they run sequentially (no Parallel).
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/security/jwtutil"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/cuihairu/croupier/internal/tasks"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const (
	drillFunctionID = "drill.echo"
	drillGameID     = "default"
	drillEnv        = "dev"
	drillAdminUser  = "admin"
	drillAdminPass  = "admin123"
	drillJWTSecret  = "drill-secret-0123456789"
	// Watchdog budget: drill config taskLog.reaperTimeout=4s; a short budget drives a 2s reaping tick.
	drillReaperBudget = 4 * time.Second
)

// The probe binary is built only once (sync.Once) and shared by all four scenarios.
var (
	drillProbeOnce sync.Once
	drillProbePath string
	drillProbeErr  error
)

func drillRepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	// fault_drill_r27_test.go → cmd/server → cmd → repository root.
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

func drillBuildProbe(t *testing.T) string {
	t.Helper()
	drillProbeOnce.Do(func() {
		root := drillRepoRoot(t)
		dir, err := os.MkdirTemp("", "drill-probe-*")
		if err != nil {
			drillProbeErr = err
			return
		}
		bin := filepath.Join(dir, "e2e-agent-probe")
		cmd := exec.Command("go", "build", "-o", bin, "./examples/cmd/e2e-agent-probe")
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			drillProbeErr = fmt.Errorf("build probe: %v\n%s", err, out)
			return
		}
		drillProbePath = bin
	})
	require.NoError(t, drillProbeErr)
	return drillProbePath
}

// drillServer holds the handle and resources of one runServer boot.
type drillServer struct {
	base     string // http://127.0.0.1:<port>
	ctrlAddr string // 127.0.0.1:<control-port> (the probe's dial target)
	dbPath   string
	probeBin string
	done     chan error
	exited   bool
	runErr   error
}

func drillBoot(t *testing.T) *drillServer {
	// Pre-register SIGINT/SIGTERM: a Kill at any moment does not fall through to the default disposition (killing the test process).
	mine := make(chan os.Signal, 4)
	signal.Notify(mine, syscall.SIGINT, syscall.SIGTERM)
	t.Cleanup(func() { signal.Stop(mine) })

	oldLogger := slog.Default()
	t.Cleanup(func() { slog.SetDefault(oldLogger) })

	// Isolate relative paths (data/uploads, logs).
	t.Chdir(t.TempDir())

	dbPath := filepath.Join(t.TempDir(), "drill.db")
	// Pre-select free HTTP/control ports (deterministic dial targets; the HTTP server always listens after the ready line).
	httpPort := drillFreePort(t)
	ctrlPort := drillFreePort(t)

	cfg := writeCfgR22(t, "server:\n  host: 127.0.0.1\n  port: "+strconv.Itoa(httpPort)+"\n"+
		"database:\n  driver: sqlite\n  dataSource: "+dbPath+"\n"+
		"auth:\n  jwtSecret: "+drillJWTSecret+"\n"+
		"  allowDefaultCredentials: true\n"+
		"control:\n  addr: 127.0.0.1:"+strconv.Itoa(ctrlPort)+"\n"+
		"cluster:\n  enabled: false\n"+
		"telemetry:\n  enabled: false\n"+
		"taskLog:\n  reaperTimeout: "+strconv.Itoa(int(drillReaperBudget/time.Second))+"s\n")

	oldCfg, oldMode, oldPort, oldDebug := cfgFile, mode, port, debug
	oldHost, oldLevel, oldBoot := host, logLevel, bootstrapDataDir
	t.Cleanup(func() {
		cfgFile, mode, port, debug = oldCfg, oldMode, oldPort, oldDebug
		host, logLevel, bootstrapDataDir = oldHost, oldLevel, oldBoot
	})
	cfgFile = cfg
	// Real configs bootstrap: seed admin (admin/admin123) and the default game.
	bootstrapDataDir = filepath.Join(drillRepoRoot(t), "configs")

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stdout = w
	readyCh := make(chan struct{}, 1)
	go func() {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "Starting Croupier Server at ") {
				readyCh <- struct{}{}
				break
			}
		}
		// Keep draining: heavy output such as gin's debug route table filling the pipe would block the startup path.
		io.Copy(io.Discard, r)
	}()

	// Process-level singleton reset: the jwtutil global secret is a sync.Once, so whichever test initializes it first wins.
	// In a full run an earlier test has already initialized it — InitGlobalSecret in the drill's runServer then becomes a silent
	// no-op, so login signs with the configured secret while authority verifies with the old global secret
	// → 401 (observed in full runs). The reset makes the drill's configured secret current (cleanup restores it).
	jwtRestore := jwtutil.ResetGlobalSecretForTesting(drillJWTSecret)
	t.Cleanup(jwtRestore)

	// DB env override cleanup (CROP-REAP-001): the CI Test step injects DATABASE_URL=:memory:
	// (svc.resolveDriverAndDSN lets env unconditionally override the configured dataSource), so the drill's runServer would
	// run on an in-process in-memory database — lost on shutdown, making the final drillReadStatusDB assertion against the
	// config-file database never hold (in practice the file is never created). Clear DB_DRIVER/DATABASE_URL for runServer here
	// so it uses the dbPath configured above (an independent TempDir, still hermetic); other env (STORAGE_*) does not conflict
	// and is preserved.
	oldDBDriver, oldDBURL := os.Getenv("DB_DRIVER"), os.Getenv("DATABASE_URL")
	require.NoError(t, os.Unsetenv("DB_DRIVER"))
	require.NoError(t, os.Unsetenv("DATABASE_URL"))
	t.Cleanup(func() {
		require.NoError(t, os.Setenv("DB_DRIVER", oldDBDriver))
		require.NoError(t, os.Setenv("DATABASE_URL", oldDBURL))
	})

	done := make(chan error, 1)
	go func() { done <- runServer() }()

	select {
	case <-readyCh:
	case <-time.After(120 * time.Second):
		os.Stdout = oldStdout
		t.Fatal("runServer 未在期限内打出就绪行")
	}

	s := &drillServer{
		base:     fmt.Sprintf("http://127.0.0.1:%d", httpPort),
		ctrlAddr: fmt.Sprintf("127.0.0.1:%d", ctrlPort),
		dbPath:   dbPath,
		probeBin: drillBuildProbe(t),
		done:     done,
	}
	t.Cleanup(func() {
		s.stop(t)
		os.Stdout = oldStdout
		_ = w.Close()
	})
	return s
}

func drillFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())
	return port
}

// waitExit waits for runServer to return, records the outcome, and returns its error (fails the test on timeout).
func (s *drillServer) waitExit(t *testing.T, timeout time.Duration) error {
	t.Helper()
	select {
	case err := <-s.done:
		s.exited = true
		s.runErr = err
		return err
	case <-time.After(timeout):
		t.Fatalf("runServer 未在 %s 内退出", timeout)
		return nil
	}
}

// stop triggers graceful shutdown with SIGINT and waits for runServer to return (no-op if already exited in a shutdown test).
func (s *drillServer) stop(t *testing.T) {
	t.Helper()
	if s.exited {
		return
	}
	require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGINT))
	s.waitExit(t, 30*time.Second)
}

// drillProbe is a handle to the probe subprocess.
type drillProbe struct {
	cmd     *exec.Cmd
	logPath string
}

// spawnProbe starts the probe in serve mode and waits for it to print "serving function".
func (s *drillServer) spawnProbe(t *testing.T, agentID string, extra ...string) *drillProbe {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "probe.log")
	logFile, err := os.Create(logPath)
	require.NoError(t, err)
	args := []string{
		"-addr", s.ctrlAddr,
		"-agent-id", agentID,
		"-game-id", drillGameID,
		"-env", drillEnv,
		"-mock-task", drillFunctionID,
		"-serve-duration", "120s",
	}
	args = append(args, extra...)
	cmd := exec.Command(s.probeBin, args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = logFile.Close()
	})
	p := &drillProbe{cmd: cmd, logPath: logPath}
	p.waitServing(t)
	return p
}

func (p *drillProbe) waitServing(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(p.logPath)
		if err == nil && bytes.Contains(raw, []byte("serving function")) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	raw, _ := os.ReadFile(p.logPath)
	t.Fatalf("probe 未在期限内打出 serving function（log: %s）", raw)
}

// drillAPI is an HTTP client with a Bearer token and game-scope headers.
type drillAPI struct {
	base   string
	token  string
	client *http.Client
}

func drillLogin(t *testing.T, base string) *drillAPI {
	t.Helper()
	client := &http.Client{Timeout: 15 * time.Second}
	body, _ := json.Marshal(map[string]string{"username": drillAdminUser, "password": drillAdminPass})
	deadline := time.Now().Add(20 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := client.Post(base+"/api/v1/auth/login", "application/json", bytes.NewReader(body))
		if err != nil {
			lastErr = err
			time.Sleep(200 * time.Millisecond)
			continue
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("login status %d: %s", resp.StatusCode, raw)
			time.Sleep(200 * time.Millisecond)
			continue
		}
		var out struct {
			Token string `json:"token"`
		}
		require.NoError(t, json.Unmarshal(raw, &out))
		require.NotEmpty(t, out.Token, "login 未返回 token: %s", raw)
		return &drillAPI{base: base, token: out.Token, client: client}
	}
	t.Fatalf("login 从未成功: %v", lastErr)
	return nil
}

func (a *drillAPI) do(t *testing.T, method, path string, body any) (int, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, a.base+path, rd)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("X-Game-ID", drillGameID)
	req.Header.Set("X-Env", drillEnv)
	resp, err := a.client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, raw
}

func (a *drillAPI) startTask(t *testing.T) string {
	t.Helper()
	code, raw := a.do(t, http.MethodPost, "/api/v1/tasks", map[string]any{
		"functionId": drillFunctionID,
		"gameId":     drillGameID,
		"env":        drillEnv,
	})
	require.Equal(t, http.StatusOK, code, "startTask: %s", raw)
	var out struct {
		TaskID string `json:"taskId"`
	}
	require.NoError(t, json.Unmarshal(raw, &out))
	require.NotEmpty(t, out.TaskID, "startTask 未返回 taskId: %s", raw)
	return out.TaskID
}

type drillDetail struct {
	Status     string `json:"status"`
	Message    string `json:"message"`
	FinishedAt string `json:"finishedAt"`
}

// waitStatus polls task detail until status==want (returns the final detail).
func (a *drillAPI) waitStatus(t *testing.T, taskID string, timeout time.Duration, want string) drillDetail {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last drillDetail
	for time.Now().Before(deadline) {
		code, raw := a.do(t, http.MethodGet, "/api/v1/tasks/"+taskID, nil)
		if code == http.StatusOK {
			require.NoError(t, json.Unmarshal(raw, &last))
			if last.Status == want {
				return last
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("task %s 未在 %s 内到 %s（最后 status=%q msg=%q finishedAt=%q）",
		taskID, timeout, want, last.Status, last.Message, last.FinishedAt)
	return last
}

// waitEvent polls task events until the given type appears.
func (a *drillAPI) waitEvent(t *testing.T, taskID, eventType string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var seen []string
	for time.Now().Before(deadline) {
		code, raw := a.do(t, http.MethodGet, "/api/v1/tasks/"+taskID+"/events", nil)
		if code == http.StatusOK {
			var out struct {
				Items []struct {
					Type string `json:"type"`
				} `json:"items"`
			}
			require.NoError(t, json.Unmarshal(raw, &out))
			seen = seen[:0]
			for _, it := range out.Items {
				seen = append(seen, it.Type)
				if it.Type == eventType {
					return
				}
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("task %s: 事件 %q 未在 %s 内出现（已见 %v）", taskID, eventType, timeout, seen)
}

// drillSeedFunction inserts a function-metadata row directly (needed by the REST entry FindByFunctionID).
// Call after the ready line (the table has been created by server-side AutoMigrate).
func drillSeedFunction(t *testing.T, dbPath string) {
	t.Helper()
	// The functions table belongs to the game database (database-per-game); the meta database does not contain it, and the
	// router only lazily migrates it on first open (which has not happened yet). Locate the game DSN using the same derivation
	// as runServer and create the table proactively, avoiding writes to the meta database (no such table: functions)
	// or waiting in vain for the router's lazy migration.
	gameDSN, err := svc.EnsureGameDatabase(context.Background(), "sqlite", dbPath, drillGameID)
	require.NoError(t, err)
	db, err := gorm.Open(gsqlite.Open(gameDSN+"?_pragma=busy_timeout(5000)"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrateGame(db))
	fn := model.Function{
		FunctionID: drillFunctionID,
		Name:       "Drill Echo",
		GameID:     drillGameID,
		Version:    "1.0.0",
		Status:     1,
	}
	require.NoError(t, db.Clauses(clause.OnConflict{DoNothing: true}).Create(&fn).Error)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
}

// drillReadStatusDB reads a task's final value over a separate connection after shutdown (pool closed).
// The drill config uses a single database (no multiGame → no router): task_runs lives in svcCtx.DB
// (the dbPath file; the ScopeSingle baseline includes GameModels); the separate game database created by drillSeedFunction
// carries only the functions table — so read dbPath directly here, without deriving a game DSN.
func drillReadStatusDB(t *testing.T, dbPath, taskID string) model.TaskRun {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(dbPath+"?_pragma=busy_timeout(5000)"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	var run model.TaskRun
	require.NoError(t, db.Where("task_id = ?", taskID).First(&run).Error)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
	return run
}

// --- Scenario 1: disconnect (kill probe) → running converges to unknown, new requests 503 ---

func TestDrill_AgentKilled_MarksUnknown(t *testing.T) {
	s := drillBoot(t)
	api := drillLogin(t, s.base)
	drillSeedFunction(t, s.dbPath)

	p := s.spawnProbe(t, "drill-agent-kill", "-step-ms", "500")
	taskID := api.startTask(t)
	api.waitEvent(t, taskID, "started", 15*time.Second)

	// Disconnect injection: kill the probe process → server serveConn EOF → session removal → disconnect reaping.
	require.NoError(t, p.cmd.Process.Kill())

	// Convergence: running → unknown + disconnect message (execution state not established, no automatic rerun).
	detail := api.waitStatus(t, taskID, 15*time.Second, tasks.StatusUnknown)
	require.Equal(t, "agent session lost; execution state unknown", detail.Message)
	require.NotEmpty(t, detail.FinishedAt, "unknown 收割须置 finished_at")

	// New-request rejection: the only agent is dead, routing has no candidate → 503 (new-request rejection recorded).
	code, raw := api.do(t, http.MethodPost, "/api/v1/tasks", map[string]any{
		"functionId": drillFunctionID, "gameId": drillGameID, "env": drillEnv,
	})
	require.Equal(t, http.StatusServiceUnavailable, code, "断链后新请求应 503: %s", raw)
}

// --- Scenario 2: drain → in-flight completes + new requests rejected; recovered after undrain ---

func TestDrill_Drain_InflightCompletes_NewRejected(t *testing.T) {
	s := drillBoot(t)
	api := drillLogin(t, s.base)
	drillSeedFunction(t, s.dbPath)

	s.spawnProbe(t, "drill-agent-drain", "-step-ms", "300")
	t1 := api.startTask(t)
	api.waitEvent(t, t1, "started", 15*time.Second)

	// Drain injection: the registry routing gate first stops new requests (the probe continues in-flight work).
	code, raw := api.do(t, http.MethodPost, "/api/v1/ops/nodes/drill-agent-drain/drain",
		map[string]string{"nodeId": "drill-agent-drain"})
	require.Equal(t, http.StatusOK, code, "drain: %s", raw)

	// New-request rejection: the only node is draining → no candidate → 503.
	code, raw = api.do(t, http.MethodPost, "/api/v1/tasks", map[string]any{
		"functionId": drillFunctionID, "gameId": drillGameID, "env": drillEnv,
	})
	require.Equal(t, http.StatusServiceUnavailable, code, "drain 期间新请求应 503: %s", raw)

	// In-flight work is not disturbed: the probe keeps streaming events → terminal state succeeded.
	detail := api.waitStatus(t, t1, 15*time.Second, tasks.StatusSucceeded)
	require.NotEmpty(t, detail.FinishedAt)

	// undrain → new requests recover and complete successfully.
	code, raw = api.do(t, http.MethodPost, "/api/v1/ops/nodes/drill-agent-drain/undrain",
		map[string]string{"nodeId": "drill-agent-drain"})
	require.Equal(t, http.StatusOK, code, "undrain: %s", raw)
	t2 := api.startTask(t)
	api.waitStatus(t, t2, 15*time.Second, tasks.StatusSucceeded)
}

// --- Scenario 3: watchdog reaps a hang task → timed_out (agent alive, not caused by disconnect) ---

func TestDrill_Watchdog_ReapsHangingToTimedOut(t *testing.T) {
	s := drillBoot(t)
	api := drillLogin(t, s.base)
	drillSeedFunction(t, s.dbPath)

	// -hang: never emits a terminal after started, the session stays alive (no disconnect reaping),
	// so only the D3 watchdog can reap it as timed_out per reaperTimeout=4s (tick=2s).
	s.spawnProbe(t, "drill-agent-hang", "-hang")
	taskID := api.startTask(t)
	anchor := time.Now() // Anchor: just around when the started event is written (bumping updated_at).
	api.waitEvent(t, taskID, "started", 15*time.Second)

	detail := api.waitStatus(t, taskID, 20*time.Second, tasks.StatusTimedOut)
	elapsed := time.Since(anchor)

	// Deadlines: not earlier than the budget (no event, full budget must elapse before transition) and not significantly later than
	// budget+tick+polling. The lower bound of 3s tolerates anchor slop (started may be written milliseconds before anchor), while
	// still distinguishing the pathological immediate-reap case (≤1s); the upper bound of 12s is well beyond budget+tick (4+2s),
	// leaving scheduling margin.
	require.GreaterOrEqual(t, elapsed, 3*time.Second,
		"timed_out 早于看门狗预算：收割谓词失效（预算未生效）")
	require.LessOrEqual(t, elapsed, 12*time.Second,
		"timed_out 显著晚于预算+tick：收割循环失灵")
	require.NotEmpty(t, detail.FinishedAt, "timed_out 必须置 finished_at")

	// Agent still alive: timed_out is a "no-evidence" terminal state, not caused by disconnect — new requests dispatch normally.
	code, raw := api.do(t, http.MethodPost, "/api/v1/tasks", map[string]any{
		"functionId": drillFunctionID, "gameId": drillGameID, "env": drillEnv,
	})
	require.Equal(t, http.StatusOK, code, "hang 探针存活时新请求应 200: %s", raw)
}

// --- Scenario 4: SIGTERM → graceful shutdown + in-flight converges to unknown + resources released ---

func TestDrill_Sigterm_InFlightUnknown_ResourcesReleased(t *testing.T) {
	s := drillBoot(t)
	api := drillLogin(t, s.base)
	drillSeedFunction(t, s.dbPath)

	s.spawnProbe(t, "drill-agent-sigterm", "-step-ms", "500")
	taskID := api.startTask(t)
	api.waitEvent(t, taskID, "started", 15*time.Second)

	// SIGTERM injection: runServer's own Notify catches it and goes through ARCH-017 graceful shutdown.
	require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGTERM))
	runErr := s.waitExit(t, 30*time.Second)
	require.NoError(t, runErr, "SIGTERM 后 runServer 须走完优雅停机并返回 nil")

	// Resources released: the HTTP listener is closed (no new requests can be accepted).
	conn, err := net.DialTimeout("tcp", strings.TrimPrefix(s.base, "http://"), 2*time.Second)
	if err == nil {
		conn.Close()
		t.Fatal("停机后 HTTP 端口仍可连接：监听未释放")
	}

	// Disconnect reaping on the shutdown path has been persisted: in-flight task → unknown (final value read over a separate connection, pool closed).
	//
	// Historical bug (exposed by CI on 2026-11-10, fixed by CROP-REAP-001): taskStore used to bind only to svcCtx.DB (the meta
	// database), while the task_runs table exists only in the game database (model.GameModels); under multi-game, reaping reported
	// no such table: task_runs and the DB final value was never persisted. Fix: tasks.Store uses SetScopeResolver to fan out per
	// game database via Router.OpenScopes (dbctx injection, the cmd/server routerTaskScopes adapter); single-database setups (this
	// drill's config shape) keep the original path writing directly to svcCtx.DB. The env gate remains as a regression switch;
	// the CI Test step sets CROUPIER_DRILL_DB_FIXED=1 to enable this assertion.
	if os.Getenv("CROUPIER_DRILL_DB_FIXED") != "1" {
		t.Skip("断连收割 DB 落库断言默认跳过（历史缺陷回归门）；设 CROUPIER_DRILL_DB_FIXED=1 启用（CI Test 步骤已设）。")
	}
	run := drillReadStatusDB(t, s.dbPath, taskID)
	require.Equal(t, tasks.StatusUnknown, run.Status)
	require.Equal(t, "agent session lost; execution state unknown", run.Message)
	require.NotNil(t, run.FinishedAt)
}
