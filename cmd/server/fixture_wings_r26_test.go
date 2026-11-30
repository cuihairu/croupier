// Coverage sweep round 26 (wt-api): assembly wings of cmd/server
// dashboard_fixture.go — deterministic direct tests without a full boot:
// pure helper matrix (fixtureAddrWithPort / fixtureListenAddr /
// defaultFixtureBootstrapDir / fixtureSDKDir) + pre-boot error wings of
// StartDashboardFixture (control/agent-local addr pre-allocation parse
// failure, MkdirTemp failure, the owned-directory branch of an empty
// BaseDir and the cleanupOnError deletion chain) + hand-built fixture
// error wings of the start* methods (bind failure / listen port taken /
// MkdirAll port taken / SDK cmd.Start failure) + the ensureUIScope nil
// model wing + empty-state and idempotence wings of
// WaitReady/ready/Close/CleanupScope + all-method arms of the fixture API
// endpoints (real HTTP requests over a real listener, including the
// audit tri-states 404/500 decode failure/200).
// Registered as unreachable (no fake test cases, no removal of defensive
// branches):
//   - the net.Listen("tcp","127.0.0.1:0") error wing of fixtureFreePort
//     and its pass-through wings in both fixtureAddrWithPort branches:
//     loopback random-port binding has no deterministic failure injection
//     surface inside the test process (fd exhaustion is not constructible);
//   - the filepath.Abs failure wing inside the candidate loops of
//     defaultFixtureBootstrapDir/fixtureSDKDir: entering the loop requires
//     Getwd to have succeeded, and the only window where the immediately
//     following Abs (relative input goes through Getwd) fails again is a
//     concurrent deletion of cwd, which sequential test cases cannot
//     construct stably;
//   - the NewTelemetryService error wing of startServer: already refuted
//     by the round-24 six-shape probes (the OTLP client does not
//     pre-resolve the endpoint; construction always yields nil error);
//   - the ensureUIScope error pass-through wing inside startServer (335):
//     the boot's own NewServiceContext creates a fully migrated DB every
//     time, and the deep error ladder of ensureUIScope is directly closed
//     off by TestEnsureUIScope_EscalationWings; "breaking its own DB in
//     the middle of a real boot" has no injection seam;
//   - the non-ErrServerClosed error log wings of the three Serve
//     goroutines (http/agent/provider/fixtureAPI, four sites): Close goes
//     through Shutdown so ErrServerClosed is filtered out; the remaining
//     shapes require a live listener to fail suddenly — no deterministic
//     injection surface;
//   - the json.Marshal error wing of Game.SetEnvs: []GameEnv holds pure
//     string/color fields, so Marshal has no failure path;
//   - the json.Marshal error wing of startSDKLocked: FixtureSDKFunction
//     has all-string fields, so Marshal has no failure path;
//   - the 60s timeout wing of WaitReady: hardcoded deadline; the wait cost
//     is out of proportion to the value.
//   - wings lost to the bind-first rework (2026-11-18, removing the
//     -count=N pre-allocated port race): the pre-parse error wings of bad
//     http/provider/fixture-api addrs (fixtureListenAddr normalization +
//     kernel bind as the authority; invalid shapes converge on :0; see
//     TestFixtureListenAddr for the helper matrix); the
//     SplitHostPort/Sscanf parse wings of startServer (bind is the first
//     action); the serving=false defer close branch (after a successful
//     listen all remaining failure wings are registered unreachable —
//     pure defense); the CROUPIER_E2E_PUBLISH_REVIEW env override body
//     (after the listen moved earlier, boot no longer passes through cfg
//     construction; with the env unset, a successful boot never enters
//     the branch body).
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/common/dbtype"
	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/db/router"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/server"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/cuihairu/croupier/internal/telemetry"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// r26TestDBSeq hands out a uniquely-named in-memory DB name per call. A DB
// named file:<x>?mode=memory&cache=shared stays alive as long as any
// connection is open: under -count=3 the previous run's not-fully-closed
// pool makes the next run hit residual data (audit table non-empty → 404
// expected but 200 returned).
var r26TestDBSeq atomic.Uint64

func r26TestDBName(prefix string) string {
	return fmt.Sprintf("file:%s_%d?mode=memory&cache=shared", prefix, r26TestDBSeq.Add(1))
}

func TestFixtureAddrWithPort_Matrix(t *testing.T) {
	// empty string → loopback random port
	addr, err := fixtureAddrWithPort("")
	require.NoError(t, err)
	host, port, err := net.SplitHostPort(addr)
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1", host)
	assert.NotEqual(t, "0", port)

	// after trimming, surrounding whitespace still hits the ":0" branch → loopback random port
	addr2, err := fixtureAddrWithPort("  :0  ")
	require.NoError(t, err)
	_, port2, err := net.SplitHostPort(addr2)
	require.NoError(t, err)
	assert.NotEqual(t, "0", port2)

	// 0.0.0.0 normalizes to loopback, explicit port preserved
	got, err := fixtureAddrWithPort("0.0.0.0:1234")
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1:1234", got)

	// named host preserved (no normalization)
	got, err = fixtureAddrWithPort("localhost:1234")
	require.NoError(t, err)
	assert.Equal(t, "localhost:1234", got)

	// Non-numeric ports are allowed at the addr layer (SplitHostPort only
	// requires a colon) — contract behavior; this shape is caught by the
	// Sscanf wing of startServer
	got, err = fixtureAddrWithPort("127.0.0.1:notaport")
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1:notaport", got)

	// no colon → SplitHostPort error
	_, err = fixtureAddrWithPort("no-port")
	require.Error(t, err)
}

// defaultFixtureBootstrapDir: fallback to "configs" when no candidate
// exists (206) and fallback on Getwd failure (191, chdir into a deleted
// directory). Uses manual chdir throughout (not t.Chdir: its cleanup would
// hold a doomed path that has already been deleted), restored uniformly
// via t.Cleanup.
func TestDefaultFixtureBootstrapDir_Wings(t *testing.T) {
	home, err := os.Getwd()
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Chdir(home) })

	doomed := t.TempDir()
	require.NoError(t, os.Chdir(doomed))
	require.NoError(t, os.RemoveAll(doomed))
	assert.Equal(t, "configs", defaultFixtureBootstrapDir(), "Getwd 失败回落")

	// return to a directory without configs/admins.json to retest the
	// no-candidate fallback
	require.NoError(t, os.Chdir(t.TempDir()))
	assert.Equal(t, "configs", defaultFixtureBootstrapDir(), "无候选回落")
}

// fixtureSDKDir: the Getwd failure wing (511) and the missing-module
// error wing (497).
func TestFixtureSDKDir_Wings(t *testing.T) {
	home, err := os.Getwd()
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Chdir(home) })

	doomed := t.TempDir()
	require.NoError(t, os.Chdir(doomed))
	require.NoError(t, os.RemoveAll(doomed))
	_, err = fixtureSDKDir()
	require.Error(t, err, "Getwd 失败须报错")

	require.NoError(t, os.Chdir(t.TempDir()))
	_, err = fixtureSDKDir()
	require.ErrorContains(t, err, "sdks/go module not found")
}

// The addr pre-allocation parse error wings of StartDashboardFixture —
// after the bind-first rework only control/agent-local still go through
// fixtureAddrWithPort pre-allocation (those components only accept a
// concrete address); a bad addr is rejected before startServer, with no
// boot at all. Bad http/provider/fixture-api addrs are already normalized
// by fixtureListenAddr (the kernel bind is authoritative) and no longer
// produce a pre-boot error. The control bad-addr + empty-BaseDir variant
// also covers the MkdirTemp branch (225), ownsBaseDir=true (229), and the
// cleanupOnError RemoveAll chain (255-258); TMPDIR pointing at a file
// covers the MkdirTemp error wing (226-228).
func TestStartDashboardFixture_AddrWings(t *testing.T) {
	cases := []struct {
		name string
		opts DashboardFixtureOptions
	}{
		{"control", DashboardFixtureOptions{BaseDir: t.TempDir(), ControlAddr: "no-port"}},
		{"agent-local", DashboardFixtureOptions{BaseDir: t.TempDir(), AgentLocalAddr: "no-port"}},
		{"empty-basedir-mkdirtmp", DashboardFixtureOptions{ControlAddr: "no-port"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := StartDashboardFixture(context.Background(), tc.opts)
			require.Error(t, err)
			assert.Nil(t, f)
		})
	}

	t.Run("mkdirtmp-error", func(t *testing.T) {
		occupied := filepath.Join(t.TempDir(), "occupied-file")
		require.NoError(t, os.WriteFile(occupied, nil, 0o600))
		t.Setenv("TMPDIR", occupied)
		f, err := StartDashboardFixture(context.Background(), DashboardFixtureOptions{})
		require.Error(t, err)
		assert.Nil(t, f)
	})
}

// The bind-first wings of startServer — bind is the function's first
// action (cfg/svc come after it), so a bad addr fails at zero boot cost;
// address validity is authoritatively decided by net.Listen (the
// SplitHostPort/Sscanf parse wings were removed along with the bind-first
// rework).
func TestStartServer_BindFirstWings(t *testing.T) {
	ctx := context.Background()

	f := &DashboardFixture{BaseDir: t.TempDir(), HTTPAddr: "no-port"}
	require.ErrorContains(t,
		f.startServer(ctx, DashboardFixtureOptions{BootstrapDir: t.TempDir()}), "missing port")

	f2 := &DashboardFixture{BaseDir: t.TempDir(), HTTPAddr: "127.0.0.1:notaport"}
	require.ErrorContains(t,
		f2.startServer(ctx, DashboardFixtureOptions{BootstrapDir: t.TempDir()}), "unknown port")
}

// The listen and directory-creation error wings of
// startProvider / startAgent / startFixtureAPI — hand-built fixture with
// a single injection point for each.
func TestStartComponents_ErrorWings(t *testing.T) {
	ctx := context.Background()

	t.Run("provider-listen-occupied", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		defer func() { _ = ln.Close() }()
		f := &DashboardFixture{ProviderAddr: ln.Addr().String()}
		require.ErrorContains(t, f.startProvider(), "listen")
	})

	t.Run("agent-mkdir-occupied", func(t *testing.T) {
		base := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(base, "agent"), nil, 0o600))
		f := &DashboardFixture{BaseDir: base}
		require.Error(t, f.startAgent(ctx))
	})

	t.Run("fixture-api-listen-occupied", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		defer func() { _ = ln.Close() }()
		f := &DashboardFixture{FixtureAddr: ln.Addr().String()}
		require.ErrorContains(t, f.startFixtureAPI(), "listen")
	})

	// CROUPIER_E2E_PROVIDER_BIN pointing at a directory: exec.Start must
	// fail (558-559)
	t.Run("sdk-cmd-start-fail", func(t *testing.T) {
		t.Setenv("CROUPIER_E2E_PROVIDER_BIN", t.TempDir())
		f := &DashboardFixture{
			BaseDir:        t.TempDir(),
			AgentLocalAddr: "127.0.0.1:19099",
			FixtureAddr:    "127.0.0.1:19098",
			GameID:         "g", Env: "e",
		}
		require.ErrorContains(t, f.startSDK(ctx, DefaultFixtureSDKFunctions()), "start e2eprovider")
	})
}

// The nil-model guard wing of ensureUIScope.
func TestEnsureUIScope_NilModelsWing(t *testing.T) {
	f := &DashboardFixture{}
	require.ErrorContains(t, f.ensureUIScope(context.Background()), "fixture scope models are unavailable")
}

// WaitReady's ctx-cancel wing + ready's nil svcCtx wing + Close's
// empty-state/idempotence wings + CleanupScope's nil-DB early-return wing.
func TestFixture_LifecycleCheapWings(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, (&DashboardFixture{}).WaitReady(ctx), context.Canceled)

	assert.False(t, (&DashboardFixture{}).ready(), "nil svcCtx 不得判就绪")

	f := &DashboardFixture{}
	require.NoError(t, f.Close(context.Background()))
	require.NoError(t, f.Close(context.Background()), "Close 幂等")

	require.NoError(t, (&DashboardFixture{}).CleanupScope(context.Background()), "nil DB 早退 nil")
}

// The underlying error pass-through wing of ensureUIScope (335-336):
// hand-assemble svcCtx (games table missing) → FindByGameIDString errors →
// the Create fallback also errors → wrapped and propagated.
func TestEnsureUIScope_QueryErrorWing(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(r26TestDBName("r26scope")), &gorm.Config{})
	require.NoError(t, err)
	f := &DashboardFixture{
		GameID: "r26-g",
		Env:    "r26-e",
		svcCtx: &svc.ServiceContext{
			GameModel:  model.NewGameModel(db),
			AdminModel: model.NewAdminModel(db),
		},
	}
	require.ErrorContains(t, f.ensureUIScope(context.Background()), "fixture game")
}

// All-method arms of the fixture API endpoints: a real listener + real
// HTTP requests drive every handler branch of the mux (health /
// sdk/functions tri-states / sdk/calls five arms / audit tri-states /
// the two provider endpoints).
func TestFixtureAPI_Endpoints(t *testing.T) {
	port, err := fixtureFreePort()
	require.NoError(t, err)
	base := "http://127.0.0.1:" + strconv.Itoa(port)

	db, err := gorm.Open(sqlite.Open(r26TestDBName("r26fixture")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&audit.AuditModel{}))

	f := &DashboardFixture{
		GameID:       "r26-g",
		Env:          "r26-e",
		HTTPAddr:     "127.0.0.1:19095",
		ProviderAddr: "127.0.0.1:19094",
		FixtureAddr:  "127.0.0.1:" + strconv.Itoa(port),
		provider:     newPlayersProvider(),
		svcCtx:       &svc.ServiceContext{DB: db},
	}
	require.NoError(t, f.startFixtureAPI())
	t.Cleanup(func() { _ = f.Close(context.Background()) })

	get := func(path string) (int, string) {
		resp, err := http.Get(base + path)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}
	do := func(method, path, body string) (int, string) {
		req, err := http.NewRequest(method, base+path, strings.NewReader(body))
		require.NoError(t, err)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}

	t.Run("health", func(t *testing.T) {
		code, body := get("/__fixture__/health")
		require.Equal(t, http.StatusOK, code)
		assert.Contains(t, body, `"status":"ok"`)
		assert.Contains(t, body, `"agentConnected":false`)
	})

	t.Run("sdk-functions", func(t *testing.T) {
		code, _ := do(http.MethodGet, "/__fixture__/sdk/functions", "")
		require.Equal(t, http.StatusMethodNotAllowed, code)

		code, body := do(http.MethodPost, "/__fixture__/sdk/functions", "{not json")
		require.Equal(t, http.StatusBadRequest, code)
		assert.Contains(t, body, "invalid_json")

		// valid payload + replacement failure (BIN points at a directory) → 500
		t.Setenv("CROUPIER_E2E_PROVIDER_BIN", t.TempDir())
		code, body = do(http.MethodPost, "/__fixture__/sdk/functions", `{"functions":[]}`)
		require.Equal(t, http.StatusInternalServerError, code)
		assert.Contains(t, body, "sdk_replace_failed")
	})

	t.Run("sdk-calls", func(t *testing.T) {
		code, body := get("/__fixture__/sdk/calls")
		require.Equal(t, http.StatusOK, code)
		assert.Contains(t, body, `"calls":[]`)

		code, _ = do(http.MethodPost, "/__fixture__/sdk/calls", "{bad")
		require.Equal(t, http.StatusBadRequest, code)

		code, _ = do(http.MethodPost, "/__fixture__/sdk/calls", `{"functionId":"mail.send"}`)
		require.Equal(t, http.StatusOK, code)
		code, body = get("/__fixture__/sdk/calls")
		assert.Contains(t, body, "mail.send", "POST 后调用须可查询")

		code, _ = do(http.MethodDelete, "/__fixture__/sdk/calls", "")
		require.Equal(t, http.StatusOK, code)
		code, body = get("/__fixture__/sdk/calls")
		assert.Contains(t, body, `"calls":[]`, "DELETE 后清空")

		code, _ = do(http.MethodPatch, "/__fixture__/sdk/calls", "")
		require.Equal(t, http.StatusMethodNotAllowed, code)
	})

	t.Run("audit-page-execute", func(t *testing.T) {
		// empty table → 404
		code, body := get("/__fixture__/audit/page-execute")
		require.Equal(t, http.StatusNotFound, code)
		assert.Contains(t, body, "page_execute_audit_not_found")

		// garbage ActorJSON → ToRecord decode failure → 500
		bad := &audit.AuditModel{
			AuditID: "r26-bad", Timestamp: time.Now(),
			EventType: string(audit.EventPageExecute), Category: "page",
			Severity: "info", Outcome: "success",
			ActorJSON: dbtype.JSON("not-json"),
			ChainHash: "h", ChainSequence: 1, CreatedAt: time.Now(),
		}
		require.NoError(t, db.Create(bad).Error)
		code, body = get("/__fixture__/audit/page-execute")
		require.Equal(t, http.StatusInternalServerError, code)
		assert.Contains(t, body, "audit_decode_failed")

		// valid row (JSON columns all empty) → 200
		require.NoError(t, db.Unscoped().Where("audit_id = ?", "r26-bad").Delete(&audit.AuditModel{}).Error)
		good := &audit.AuditModel{
			AuditID: "r26-good", Timestamp: time.Now(),
			EventType: string(audit.EventPageExecute), Category: "page",
			Severity: "info", Action: "exec", Outcome: "success",
			ChainHash: "h2", ChainSequence: 2, CreatedAt: time.Now(),
		}
		require.NoError(t, db.Create(good).Error)
		code, body = get("/__fixture__/audit/page-execute")
		require.Equal(t, http.StatusOK, code)
		assert.Contains(t, body, `"eventType":"`+string(audit.EventPageExecute)+`"`)
	})

	t.Run("provider-endpoints", func(t *testing.T) {
		code, body := get("/__fixture__/provider/calls")
		require.Equal(t, http.StatusOK, code)
		assert.Contains(t, body, `"calls":`)

		code, _ = do(http.MethodGet, "/__fixture__/provider/reset", "")
		require.Equal(t, http.StatusMethodNotAllowed, code)
		code, _ = do(http.MethodPost, "/__fixture__/provider/reset", "")
		require.Equal(t, http.StatusOK, code)
	})
}

// occupyTCP holds a loopback port and returns its address (the listener
// stays open for the whole test case).
func occupyTCP(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	return ln.Addr().String()
}

// The five-step failure wings of StartDashboardFixture (262-283):
//  1. cheap — a non-numeric port passes through fixtureListenAddr
//     (SplitHostPort only looks for a colon) and startServer's bind-first
//     listen fails immediately (returning before NewServiceContext), with
//     cleanupOnError really executing for the first time (rootCancel +
//     RemoveAll of the owned BaseDir);
//     2-5. each requires startServer to really start fully and then fail at
//     the target step (provider port taken / agent directory taken / SDK
//     cmd.Start failure / fixture API port taken).
func TestStartDashboardFixture_StepFailureWings(t *testing.T) {
	t.Run("server-addr-bind-fail", func(t *testing.T) {
		f, err := StartDashboardFixture(context.Background(), DashboardFixtureOptions{HTTPAddr: "127.0.0.1:notaport"})
		require.ErrorContains(t, err, "start fixture server")
		assert.Nil(t, f)
	})

	t.Run("provider-listen-occupied", func(t *testing.T) {
		f, err := StartDashboardFixture(context.Background(), DashboardFixtureOptions{
			BaseDir:      t.TempDir(),
			ProviderAddr: occupyTCP(t),
		})
		require.ErrorContains(t, err, "start players provider")
		assert.Nil(t, f)
	})

	t.Run("agent-dir-occupied", func(t *testing.T) {
		base := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(base, "agent"), nil, 0o600))
		f, err := StartDashboardFixture(context.Background(), DashboardFixtureOptions{BaseDir: base})
		require.ErrorContains(t, err, "start fixture agent")
		assert.Nil(t, f)
	})

	t.Run("sdk-cmd-start-fail", func(t *testing.T) {
		t.Setenv("CROUPIER_E2E_PROVIDER_BIN", t.TempDir())
		f, err := StartDashboardFixture(context.Background(), DashboardFixtureOptions{BaseDir: t.TempDir()})
		require.ErrorContains(t, err, "start fixture sdk")
		assert.Nil(t, f)
	})

	t.Run("fixture-api-listen-occupied", func(t *testing.T) {
		f, err := StartDashboardFixture(context.Background(), DashboardFixtureOptions{
			BaseDir:     t.TempDir(),
			FixtureAddr: occupyTCP(t),
		})
		require.ErrorContains(t, err, "start fixture api")
		assert.Nil(t, f)
	})

	// startServer's bind-first listen error wing (362): HTTPAddr explicitly
	// occupies the port — bind is the first action, so it fails before
	// cfg/NewServiceContext (the CROUPIER_E2E_PUBLISH_REVIEW env override
	// body has lost its reachable path with the earlier bind; see the
	// registration at the top of the file).
	t.Run("server-listen-occupied", func(t *testing.T) {
		f, err := StartDashboardFixture(context.Background(), DashboardFixtureOptions{
			BaseDir:  t.TempDir(),
			HTTPAddr: occupyTCP(t),
		})
		require.ErrorContains(t, err, "listen")
		assert.Nil(t, f)
	})
}

// startAgent's providers.yaml write failure wing (448-449): the agent
// directory exists but providers.yaml is occupied by a directory →
// WriteFile errors.
func TestStartAgent_ProvidersYAMLOccupiedWing(t *testing.T) {
	base := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(base, "agent", "providers.yaml"), 0o755))
	f := &DashboardFixture{BaseDir: base}
	require.Error(t, f.startAgent(context.Background()))
}

// The fixtureSDKDir failure wing (541-542) and the go build failure wing
// (550-551) of startSDKLocked.
func TestStartSDK_SearchAndBuildWings(t *testing.T) {
	ctx := context.Background()

	t.Run("sdk-dir-missing", func(t *testing.T) {
		home, err := os.Getwd()
		require.NoError(t, err)
		t.Cleanup(func() { _ = os.Chdir(home) })
		require.NoError(t, os.Chdir(t.TempDir())) // no sdks/go candidate
		f := &DashboardFixture{
			BaseDir:        t.TempDir(),
			AgentLocalAddr: "127.0.0.1:19093",
			FixtureAddr:    "127.0.0.1:19092",
			GameID:         "g", Env: "e",
		}
		require.ErrorContains(t, f.startSDK(ctx, DefaultFixtureSDKFunctions()), "sdks/go module not found")
	})

	t.Run("build-fail", func(t *testing.T) {
		// an invalid GOOS makes the go build subprocess fail (sdkDir
		// resolves normally, bin is not pre-staged)
		t.Setenv("GOOS", "invalidos")
		f := &DashboardFixture{
			BaseDir:        t.TempDir(),
			AgentLocalAddr: "127.0.0.1:19091",
			FixtureAddr:    "127.0.0.1:19090",
			GameID:         "g", Env: "e",
		}
		require.ErrorContains(t, f.startSDK(ctx, DefaultFixtureSDKFunctions()), "build e2eprovider")
	})
}

// The deep error wing ladder of ensureUIScope: missing table for
// FindEnvBinding / write refused by trigger for AddEnvBinding / missing
// table for FindByUsername / write refused by trigger for UpdateLastScope.
func TestEnsureUIScope_EscalationWings(t *testing.T) {
	ctx := context.Background()
	newDB := func(name string) *gorm.DB {
		db, err := gorm.Open(sqlite.Open(r26TestDBName(name)), &gorm.Config{})
		require.NoError(t, err)
		return db
	}
	newFixture := func(db *gorm.DB, gameID string) *DashboardFixture {
		return &DashboardFixture{
			GameID: gameID,
			Env:    "r26-e",
			svcCtx: &svc.ServiceContext{
				GameModel:  model.NewGameModel(db),
				AdminModel: model.NewAdminModel(db),
			},
		}
	}

	t.Run("env-binding-table-missing", func(t *testing.T) {
		db := newDB("r26_esc1")
		require.NoError(t, db.AutoMigrate(&model.Game{}))
		require.ErrorContains(t, newFixture(db, "esc1").ensureUIScope(ctx), "find fixture environment binding")
	})

	t.Run("env-binding-write-refused", func(t *testing.T) {
		db := newDB("r26_esc2")
		require.NoError(t, db.AutoMigrate(&model.Game{}, &model.GameEnvBinding{}))
		require.NoError(t, db.Exec("CREATE TRIGGER block_env_insert BEFORE INSERT ON game_envs BEGIN SELECT RAISE(ABORT, 'blocked'); END").Error)
		// non-nil Router wing (412): databaseName goes through
		// Router.NameForGame
		f := newFixture(db, "esc2")
		f.svcCtx.Router = router.New(router.Config{}, db)
		require.ErrorContains(t, f.ensureUIScope(ctx), "create fixture environment binding")
	})

	t.Run("admins-table-missing", func(t *testing.T) {
		db := newDB("r26_esc3")
		require.NoError(t, db.AutoMigrate(&model.Game{}, &model.GameEnvBinding{}))
		require.ErrorContains(t, newFixture(db, "esc3").ensureUIScope(ctx), "find fixture admin")
	})

	t.Run("update-last-scope-refused", func(t *testing.T) {
		db := newDB("r26_esc4")
		require.NoError(t, db.AutoMigrate(&model.Game{}, &model.GameEnvBinding{}, &model.Admin{}))
		require.NoError(t, db.Create(&model.Admin{Username: "admin"}).Error)
		require.NoError(t, db.Exec("CREATE TRIGGER block_admin_update BEFORE UPDATE ON admins BEGIN SELECT RAISE(ABORT, 'blocked'); END").Error)
		require.ErrorContains(t, newFixture(db, "esc4").ensureUIScope(ctx), "select fixture scope for admin")
	})
}

// The health agent-online branch (880-881) of the fixture API and the
// deep wings of ready: after injecting a session with function contracts
// via UpsertAgent, health reports agentConnected=true; ready finishes
// function verification but reports not-ready where DB is nil; ready on
// an empty store goes straight through the agent-absent wing.
func TestFixtureAPI_HealthAndReady_WithAgent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(r26TestDBName("r26agent")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, registry.MigrateAgentSessions(db))
	store := registry.NewStoreWithDB(db)

	fns := DefaultFixtureSDKFunctions()
	fnMap := map[string]registry.FunctionMeta{}
	for _, fn := range fns {
		fnMap[fn.ID] = registry.FunctionMeta{}
	}
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID:   "real-dashboard-agent",
		GameID:    "r26-g",
		Env:       "r26-e",
		Functions: fnMap,
		ExpireAt:  time.Now().Add(time.Minute),
		LastSeen:  time.Now(),
	}))

	port, err := fixtureFreePort()
	require.NoError(t, err)
	f := &DashboardFixture{
		GameID:       "r26-g",
		Env:          "r26-e",
		HTTPAddr:     "127.0.0.1:19089",
		ProviderAddr: "127.0.0.1:19088",
		FixtureAddr:  "127.0.0.1:" + strconv.Itoa(port),
		provider:     newPlayersProvider(),
		svcCtx:       &svc.ServiceContext{RegistryStore: store},
		sdkFns:       fns,
	}
	require.NoError(t, f.startFixtureAPI())
	t.Cleanup(func() { _ = f.Close(context.Background()) })

	resp, err := http.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/__fixture__/health")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, string(raw), `"agentConnected":true`)
	assert.Contains(t, string(raw), "mail.send")

	assert.False(t, f.ready(), "函数齐备但 DB 为 nil → 仍未就绪")

	emptyDB, err := gorm.Open(sqlite.Open(r26TestDBName("r26empty")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, registry.MigrateAgentSessions(emptyDB))
	empty := &DashboardFixture{
		svcCtx: &svc.ServiceContext{RegistryStore: registry.NewStoreWithDB(emptyDB)},
		sdkFns: fns,
		GameID: "r26-g",
		Env:    "r26-e",
	}
	assert.False(t, empty.ready(), "无 agent 会话 → 未就绪")

	// missing-function wing (668): the agent session exists but lacks one
	// sdkFn → verification breaks and reports not-ready
	partialDB, err := gorm.Open(sqlite.Open(r26TestDBName("r26partial")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, registry.MigrateAgentSessions(partialDB))
	partialMap := map[string]registry.FunctionMeta{}
	for _, fn := range fns[1:] { // skip fns[0]; Functions lacks that function
		partialMap[fn.ID] = registry.FunctionMeta{}
	}
	partialStore := registry.NewStoreWithDB(partialDB)
	require.NoError(t, partialStore.UpsertAgent(&registry.AgentSession{
		AgentID:   "partial-dashboard-agent",
		GameID:    "r26-g",
		Env:       "r26-e",
		Functions: partialMap,
		ExpireAt:  time.Now().Add(time.Minute),
		LastSeen:  time.Now(),
	}))
	partial := &DashboardFixture{
		svcCtx: &svc.ServiceContext{RegistryStore: partialStore, DB: partialDB},
		sdkFns: fns,
		GameID: "r26-g",
		Env:    "r26-e",
	}
	assert.False(t, partial.ready(), "agent 函数缺一 → 未就绪")

	// contract-count wing (668): agent functions complete + DB non-nil but
	// function_contracts missing its table → contract verification errors
	// and reports not-ready (only reached after function verification
	// passes)
	missingDB, err := gorm.Open(sqlite.Open(r26TestDBName("r26nocontract")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, registry.MigrateAgentSessions(missingDB))
	fullStore := registry.NewStoreWithDB(missingDB)
	require.NoError(t, fullStore.UpsertAgent(&registry.AgentSession{
		AgentID:   "real-dashboard-agent",
		GameID:    "r26-g",
		Env:       "r26-e",
		Functions: fnMap,
		ExpireAt:  time.Now().Add(time.Minute),
		LastSeen:  time.Now(),
	}))
	contractsMissing := &DashboardFixture{
		svcCtx: &svc.ServiceContext{RegistryStore: fullStore, DB: missingDB},
		sdkFns: fns,
		GameID: "r26-g",
		Env:    "r26-e",
	}
	assert.False(t, contractsMissing.ready(), "契约缺表 → 未就绪")
}

// The audit query failure wing of the fixture API (880-881): DB is
// non-nil but audit_records is missing its table → 500 audit_query_failed.
func TestFixtureAPI_AuditQueryFailedWing(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(r26TestDBName("r26noaudit")), &gorm.Config{})
	require.NoError(t, err)

	port, err := fixtureFreePort()
	require.NoError(t, err)
	f := &DashboardFixture{
		GameID:       "r26-g",
		Env:          "r26-e",
		HTTPAddr:     "127.0.0.1:19087",
		ProviderAddr: "127.0.0.1:19086",
		FixtureAddr:  "127.0.0.1:" + strconv.Itoa(port),
		provider:     newPlayersProvider(),
		svcCtx:       &svc.ServiceContext{DB: db},
	}
	require.NoError(t, f.startFixtureAPI())
	t.Cleanup(func() { _ = f.Close(context.Background()) })

	resp, err := http.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/__fixture__/audit/page-execute")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	require.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Contains(t, string(raw), "audit_query_failed")
}

// The populated runtime-handle branch of Close (754-793): the control
// listener + both HTTP servers + telemetry + the owned BaseDir deletion
// chain all run through.
func TestClose_PopulatedRuntimeWings(t *testing.T) {
	svcCtxCtl, _ := newControlServerSvcCtx(t)
	c := &config.Config{}
	c.Control.Addr = "127.0.0.1:0"
	ctx, cancel := context.WithCancel(context.Background())
	rt := startControlServer(ctx, c, svcCtxCtl, server.NewAgentSessionStore())

	telSvc, err := telemetry.NewGameTelemetryService(telemetry.TelemetryConfig{}, slog.Default())
	require.NoError(t, err)

	base := t.TempDir()
	f := &DashboardFixture{
		control:    rt,
		httpSrv:    &http.Server{},
		fixtureSrv: &http.Server{},
		rootCancel: cancel,
		svcCtx: &svc.ServiceContext{
			Telemetry: telSvc,
			// non-nil Router wing (781): the tail of Close goes through
			// Router.Close (empty cache, always nil error)
			Router: router.New(router.Config{}, nil),
		},
		BaseDir:     base,
		ownsBaseDir: true,
	}
	require.NoError(t, f.Close(context.Background()))

	_, statErr := os.Stat(base)
	assert.True(t, os.IsNotExist(statErr), "自有 BaseDir 须随 Close 删除")
}

// The error wing ladder of CleanupScope (689-735): injection at six
// returns, one level at a time — the first two use missing tables
// (subquery errors), the third uses a missing PageSpec table inside the
// scoped loop, and the last three use BEFORE UPDATE/DELETE triggers to
// fire precisely where "everything before passes and the target step is
// refused." Each arm has its own in-memory DB, so triggers do not
// interfere with one another.
func TestCleanupScope_EscalationWings(t *testing.T) {
	ctx := context.Background()
	newDB := func(name string) *gorm.DB {
		db, err := gorm.Open(sqlite.Open(r26TestDBName(name)), &gorm.Config{})
		require.NoError(t, err)
		return db
	}
	migrateAll := func(db *gorm.DB, skipPageSpec bool) {
		tables := []interface{}{
			&model.CapabilitySemantics{}, &model.CapabilitySemanticVersion{},
			&model.PageProposal{}, &model.PageProposalVersion{},
			&model.FunctionContract{}, &model.ResourceCapability{},
			&model.BlockedProposalIssue{},
			&model.PublishedPageSpec{}, &model.PageVersion{},
			&model.OpenAPISource{}, &model.OpenAPISourceBinding{},
			&model.Game{}, &model.GameEnvBinding{}, &model.Admin{},
			&registry.AgentSessionDB{}, &registry.AgentRegistrationOperationDB{},
		}
		if !skipPageSpec {
			tables = append(tables, &model.PageSpec{})
		}
		require.NoError(t, db.AutoMigrate(tables...))
	}

	t.Run("semantic-versions-missing", func(t *testing.T) {
		db := newDB("r26_cs1")
		f := &DashboardFixture{GameID: "cs1", Env: "e", svcCtx: &svc.ServiceContext{DB: db}}
		require.ErrorContains(t, f.CleanupScope(ctx), "cleanup capability semantic versions")
	})

	t.Run("proposal-versions-missing", func(t *testing.T) {
		db := newDB("r26_cs2")
		require.NoError(t, db.AutoMigrate(&model.CapabilitySemantics{}, &model.CapabilitySemanticVersion{}))
		f := &DashboardFixture{GameID: "cs2", Env: "e", svcCtx: &svc.ServiceContext{DB: db}}
		require.ErrorContains(t, f.CleanupScope(ctx), "cleanup page proposal versions")
	})

	t.Run("scoped-pagespec-missing", func(t *testing.T) {
		db := newDB("r26_cs3")
		migrateAll(db, true)
		f := &DashboardFixture{GameID: "cs3", Env: "e", svcCtx: &svc.ServiceContext{DB: db}}
		require.ErrorContains(t, f.CleanupScope(ctx), "cleanup *model.PageSpec")
	})

	t.Run("admin-scope-restore-refused", func(t *testing.T) {
		db := newDB("r26_cs4")
		migrateAll(db, false)
		admin := &model.Admin{Username: "cs4-admin"}
		require.NoError(t, db.Create(admin).Error)
		// UPDATE must hit a real row — a zero-row update does not error, so
		// the trigger would never fire
		require.NoError(t, db.Exec("CREATE TRIGGER block_admin_upd BEFORE UPDATE ON admins BEGIN SELECT RAISE(ABORT, 'blocked'); END").Error)
		f := &DashboardFixture{
			GameID: "cs4", Env: "e",
			svcCtx:                 &svc.ServiceContext{DB: db, AdminModel: model.NewAdminModel(db)},
			scopeAdminScopeUpdated: true,
			scopeAdminID:           admin.ID,
			scopeAdminPrevious:     model.LastScope{GameID: "old", Env: "old"},
		}
		require.ErrorContains(t, f.CleanupScope(ctx), "restore fixture admin scope")
	})

	t.Run("env-binding-removal-refused", func(t *testing.T) {
		db := newDB("r26_cs5")
		migrateAll(db, false)
		// DELETE must hit a real binding row
		require.NoError(t, db.Create(&model.GameEnvBinding{GameID: "cs5", Env: "e", DatabaseName: "cs5db"}).Error)
		require.NoError(t, db.Exec("CREATE TRIGGER block_env_del BEFORE DELETE ON game_envs BEGIN SELECT RAISE(ABORT, 'blocked'); END").Error)
		f := &DashboardFixture{
			GameID: "cs5", Env: "e",
			svcCtx:              &svc.ServiceContext{DB: db, GameModel: model.NewGameModel(db)},
			scopeBindingCreated: true,
		}
		require.ErrorContains(t, f.CleanupScope(ctx), "cleanup fixture environment binding")
	})

	t.Run("game-delete-refused", func(t *testing.T) {
		db := newDB("r26_cs6")
		migrateAll(db, false)
		// DELETE must hit a real game row
		require.NoError(t, db.Create(&model.Game{GameID: "cs6", Name: "cs6"}).Error)
		require.NoError(t, db.Exec("CREATE TRIGGER block_game_del BEFORE DELETE ON games BEGIN SELECT RAISE(ABORT, 'blocked'); END").Error)
		f := &DashboardFixture{
			GameID: "cs6", Env: "e",
			svcCtx:           &svc.ServiceContext{DB: db},
			scopeGameCreated: true,
		}
		require.ErrorContains(t, f.CleanupScope(ctx), "cleanup fixture game")
	})
}
