// Coverage audit round 24 (wt-api): cmd/server root.go assembly surface —
// ① runServer missing-config wing + rootCmd.RunE / server alias closures (error path
//
//	sharing the same cheap entry: a bad cfgFile makes runServer return at
//
// loadConfigFile);
//
// ② runServer full chain ×3 boots (full mode/debug/logLevel combination matrix):
//
//	real NewServiceContext + route registration + cluster db coordination +
//
// telemetry service + the full signal-wait and graceful-shutdown sequence.
// Readiness is anchored on the synchronous "Starting Croupier Server at "
// print line (same as the round-23 fixture case: pipe probing + continuous
// draining + idempotent SIGINT resends to eliminate the in-command
// signal.Notify registration window race);
//
//	boot A mode=test/logLevel=debug（131 + 146-150 + gin TestMode）
//	boot B mode=prod（129 + gin ReleaseMode）
//	boot C mode=dev/debug=true（133 + 137-143 + gin DebugMode）
//	boot C additionally exercises the global port/host override wing
//
// (119-124); A/B use the configured 127.0.0.1:0;
//
// ③ startControlServer's two address-normalization wings (""→:19090→0.0.0.0,
// ':' prefix→
//
//	0.0.0.0 concatenation) plus the TLS certificate load-failure wing
//
// (468-471, deterministically constructed with a nonexistent certificate
// file, without relying on port conflicts);
//
// ④ startRegistryCleanup's nil-store wing; ⑤ the three env override
// functions' nil-config wings plus full environment-variable injection bodies;
// ⑥ wrapHTTPHandler's telemetry middleware wing (constructed offline: enabled
// but tracing/metrics off, no exporter and no outbound traffic); ⑦
// validateAndAdjustTimeout matrix (custom/default interval × adjust/pass wings).
//
// Recorded as unreachable (no fabricated cases, no defense branches removed):
//   - root.go Execute/main (65-74): cmd-1 process-boundary exemption (os.Exit);
//   - HTTP ListenAndServe error wing (348-350): the branch body is os.Exit(1),
//     so any in-process construction (triggered by an occupied port) would
//     kill the test binary directly;
//   - session prune ticker body (486-489): hardcoded 30s interval + 5min
//     staleness threshold, with no reconcileTickerInterval-style injection
//     point — waiting is not worth the cost;
//   - tcpListener.Serve non-Canceled error wing (497-498): Close→nil,
//     cancel→Canceled (filtered), with no deterministic third form.
package main

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/server"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/cuihairu/croupier/internal/telemetry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Bad cfgFile: runServer returns an error at loadConfigFile — covering both
// the rootCmd.RunE forwarding closure and the "server" alias command closure
// without a full startup.
func TestRunServer_MissingConfigWing(t *testing.T) {
	oldCfg := cfgFile
	cfgFile = filepath.Join(t.TempDir(), "no-such-server.yaml")
	t.Cleanup(func() { cfgFile = oldCfg })

	require.Error(t, rootCmd.RunE(rootCmd, nil), "rootCmd.RunE → runServer 配置缺失报错")

	found := false
	for _, sub := range rootCmd.Commands() {
		if sub.Name() == "server" {
			found = true
			require.Error(t, sub.RunE(sub, nil), "server 别名闭包 → runServer 配置缺失报错")
		}
	}
	require.True(t, found, "rootCmd 应注册 server 别名子命令")
}

// runServerBootR24: a single full startup + SIGINT graceful shutdown. Global
// parameters are arranged by the caller in advance (the
// mode/debug/logLevel/port/host combination forms the matrix axes).
func runServerBootR24(t *testing.T) {
	t.Helper()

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
		// Continuous draining: large output (e.g. gin's debug route table) filling
		// the pipe would block the startup path
		io.Copy(io.Discard, r)
	}()

	done := make(chan error, 1)
	go func() { done <- runServer() }()

	select {
	case <-readyCh:
	case <-time.After(120 * time.Second):
		os.Stdout = oldStdout
		t.Fatal("runServer 未在期限内打出就绪行")
	}
	// runServer already moves signal.Notify ahead of the readiness line, so the
	// window between the synchronous print and listener registration is gone; the
	// short sleep remains only to make SIGINT land reliably after registration.
	time.Sleep(200 * time.Millisecond)

	// os.Stdout must not be restored until runServer returns: the readiness line
	// is printed by an HTTP goroutine, and pipe data is not a happens-before edge
	// for the race detector, so assigning immediately after readiness races with
	// that goroutine's read of the global. runServer writes to done only after
	// syncing with that goroutine in srv.Shutdown, so receiving from done orders
	// us with it; assertions are printed after restoration so failure messages
	// are not swallowed by the pipe.
	var shutdownErr error
	exited := false
	for i := 0; i < 20 && !exited; i++ {
		require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGINT))
		select {
		case shutdownErr = <-done:
			exited = true
		case <-time.After(3 * time.Second):
		}
	}
	os.Stdout = oldStdout
	if !exited {
		t.Fatal("runServer 未随 SIGINT 退出")
	}
	require.NoError(t, shutdownErr, "SIGINT 后 runServer 须走完优雅停机并返回 nil")
	// Caution: do not Close(w) — runServer's SetupLoggerWithFile points the
	// global slog handler at this pipe's *os.File. After closing, isTerminal
	// gets nil FileInfo from Stat on the closed file and dereferencing it panics
	// (any subsequent slog.Info will crash). Leave it open and let the drain
	// goroutine consume continuously; the matrix case restores slog.Default.
}

func TestRunServer_FullBootMatrix(t *testing.T) {
	// Pre-register SIGINT: a Kill at any moment will not hit the default handler
	// (which would kill the test process)
	mine := make(chan os.Signal, 1)
	signal.Notify(mine, syscall.SIGINT)
	t.Cleanup(func() { signal.Stop(mine) })

	// SetupLoggerWithFile replaces the process-level default slog logger (pointing
	// it at the startup pipe); it is restored after the matrix to avoid polluting
	// the log output path of later cases
	oldLogger := slog.Default()
	t.Cleanup(func() { slog.SetDefault(oldLogger) })

	// Isolate relative paths (data/uploads, logs)
	t.Chdir(t.TempDir())

	dbPath := filepath.Join(t.TempDir(), "r24-fullboot.db")
	cfg := writeCfgR22(t, "server:\n  host: 127.0.0.1\n  port: 0\n"+
		"database:\n  driver: sqlite\n  dataSource: "+dbPath+"\n"+
		"auth:\n  jwtSecret: r24-fullboot-secret-0123456789\n"+
		"control:\n  addr: 127.0.0.1:0\n"+
		"cluster:\n  enabled: true\n  instanceId: server-r24-fullboot\n"+
		"  store: db\n  advertiseAddr: 127.0.0.1:0\n  heartbeatInterval: 500ms\n"+
		"  allowPlaintextInterconnect: true\n"+
		"telemetry:\n  enabled: true\n")

	// Pre-select a free HTTP port (boot C's global port override wing needs a
	// deterministic port)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	httpPort := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())

	oldCfg, oldMode, oldPort, oldDebug := cfgFile, mode, port, debug
	oldHost, oldLevel, oldBoot := host, logLevel, bootstrapDataDir
	t.Cleanup(func() {
		cfgFile, mode, port, debug = oldCfg, oldMode, oldPort, oldDebug
		host, logLevel, bootstrapDataDir = oldHost, oldLevel, oldBoot
	})

	boots := []struct {
		name     string
		modeVal  string
		portVal  int
		hostVal  string
		debugVal bool
		levelVal string
	}{
		// test mode + explicit logLevel: 131 + 146-150 + gin TestMode(306)
		{"test-mode", "test", 0, "", false, "debug"},
		// prod mode: 129 + gin ReleaseMode(304)
		{"prod-mode", "prod", 0, "", false, ""},
		// default mode + debug: 133 + 137-143 + gin DebugMode(308)
		{"dev-debug", "dev", httpPort, "127.0.0.1", true, ""},
	}
	for _, b := range boots {
		t.Run(b.name, func(t *testing.T) {
			cfgFile, mode, port, debug = cfg, b.modeVal, b.portVal, b.debugVal
			host, logLevel = b.hostVal, b.levelVal
			bootstrapDataDir = filepath.Join(t.TempDir(), "boot")
			runServerBootR24(t)
		})
	}
}

// Telemetry service initialization-failure wing (198-199) is recorded as
// unreachable: probing confirmed (round 24, temporary cases on the
// internal/telemetry side scanned across six shapes then removed) that
// NewGameTelemetryService eagerly returns nil error for all malformed input —
// the OTLP HTTP client does not parse the endpoint up front (it only fails on
// first upload), resource attribute parsing is lenient, and malformed header
// JSON is not validated at construction. Errors only arise during exporter
// uploads at runtime, so there is no injectable failure surface on the
// construction path; no fake case was added.

// startControlServer's two address-normalization wings + TLS certificate
// load-failure wing.
func TestStartControlServer_AddrAndTLSWings(t *testing.T) {
	newCfg := func(addr, cert, key string) *config.Config {
		c := &config.Config{}
		c.Control.Addr = addr
		c.Control.Cert = cert
		c.Control.Key = key
		return c
	}

	// ① addr "": defaults :19090 → 0.0.0.0:19090. Either bind outcome is valid
	// (it lands on the error wing when a real server occupies the port);
	// assertions only pin the returned structure.
	svcCtx, _ := newControlServerSvcCtx(t)
	ctx, cancel := context.WithCancel(context.Background())
	rt := startControlServer(ctx, newCfg("", "", ""), svcCtx, server.NewAgentSessionStore())
	require.NotNil(t, rt.controlService)
	if rt.tcpListener != nil {
		require.NoError(t, rt.tcpListener.Close())
	}
	rt.controlService.Stop()
	cancel()

	// ② ':' prefix: concatenated with 0.0.0.0 → random-port bind succeeds, all
	// handles present.
	svcCtx2, _ := newControlServerSvcCtx(t)
	ctx2, cancel2 := context.WithCancel(context.Background())
	rt2 := startControlServer(ctx2, newCfg(":0", "", ""), svcCtx2, server.NewAgentSessionStore())
	require.NotNil(t, rt2.controlService)
	require.NotNil(t, rt2.tcpListener, "0.0.0.0:0 绑定应成功")
	require.NoError(t, rt2.tcpListener.Close())
	rt2.controlService.Stop()
	cancel2()

	// ③ TLS certificate missing: NewTCPListener load fails → only controlService
	// is returned.
	svcCtx3, _ := newControlServerSvcCtx(t)
	ctx3, cancel3 := context.WithCancel(context.Background())
	rt3 := startControlServer(ctx3, newCfg("127.0.0.1:0", "no-such-cert.pem", "no-such-key.pem"), svcCtx3, server.NewAgentSessionStore())
	require.NotNil(t, rt3.controlService)
	assert.Nil(t, rt3.tcpListener, "证书加载失败 → 无监听句柄")
	rt3.controlService.Stop()
	cancel3()
}

// startRegistryCleanup's nil-store wing (prints then skips the cleanup routine).
func TestStartRegistryCleanup_NilStoreWing(t *testing.T) {
	out := captureServerStdout(t, func() {
		startRegistryCleanup(context.Background(), &svc.ServiceContext{})
	})
	assert.Contains(t, out, "RegistryStore is nil")
}

// Three environment-variable override functions: nil-config wings + full
// injection bodies.
func TestApplyEnvOverrides_Wings(t *testing.T) {
	t.Run("nil-config", func(t *testing.T) {
		applyStorageEnvironmentOverrides(nil)
		applyClusterEnvironmentOverrides(nil)
		applyAuthSecretEnvironmentOverrides(nil)
	})

	t.Run("storage", func(t *testing.T) {
		t.Setenv("STORAGE_DRIVER", "s3")
		t.Setenv("STORAGE_BASE_DIR", "/tmp/r24-uploads")
		c := &config.Config{}
		applyStorageEnvironmentOverrides(c)
		assert.Equal(t, "s3", c.Storage.Driver)
		assert.Equal(t, "/tmp/r24-uploads", c.Storage.BaseDir)
	})

	t.Run("cluster", func(t *testing.T) {
		t.Setenv("CROUPIER_CLUSTER_ENABLED", "yes")
		t.Setenv("CROUPIER_CLUSTER_INSTANCE_ID", "server-r24-env")
		t.Setenv("CROUPIER_CLUSTER_STORE", "redis")
		t.Setenv("CROUPIER_CLUSTER_REDIS_ADDR", "127.0.0.1:6379")
		t.Setenv("CROUPIER_CLUSTER_ADVERTISE_ADDR", "127.0.0.1:19091")
		t.Setenv("CROUPIER_LB_PROMETHEUS_URL", "http://prom:9090")
		c := &config.Config{}
		applyClusterEnvironmentOverrides(c)
		assert.True(t, c.Cluster.Enabled, "yes 形态应解析为启用")
		assert.Equal(t, "server-r24-env", c.Cluster.InstanceID)
		assert.Equal(t, "redis", c.Cluster.Store)
		assert.Equal(t, "127.0.0.1:6379", c.Cluster.RedisAddr)
		assert.Equal(t, "127.0.0.1:19091", c.Cluster.AdvertiseAddr)
		assert.Equal(t, "http://prom:9090", c.Cluster.LbPrometheusUrl)
	})

	t.Run("auth-secrets", func(t *testing.T) {
		t.Setenv("CROUPIER_AUTH_LDAP_BIND_PASSWORD", "ldap-pw")
		t.Setenv("CROUPIER_AUTH_OIDC_CLIENT_SECRET", "oidc-secret")
		c := &config.Config{}
		applyAuthSecretEnvironmentOverrides(c)
		assert.Equal(t, "ldap-pw", c.Auth.Providers.LDAP.BindPassword)
		assert.Equal(t, "oidc-secret", c.Auth.Providers.OIDC.ClientSecret)
	})
}

// wrapHTTPHandler's telemetry middleware wing: constructed offline (tracing/
// metrics off, no exporter and no outbound connections).
func TestWrapHTTPHandler_TelemetryWing(t *testing.T) {
	telSvc, err := telemetry.NewGameTelemetryService(telemetry.TelemetryConfig{
		Enabled:     true,
		ServiceName: "r24-telemetry",
	}, slog.Default())
	require.NoError(t, err)
	require.NotNil(t, telSvc)

	called := false
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	wrapped := wrapHTTPHandler(&svc.ServiceContext{Telemetry: telSvc}, h)
	// The direct-return form of the original handler is already locked by the
	// existing NilSvcCtx/NilTelemetry cases; this wing proves behaviorally that
	// the returned wrapper still delegates to the inner handler (otelhttp.NewHandler
	// itself also returns http.HandlerFunc, so type assertions cannot tell them
	// apart and identity comparison is not used).
	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.True(t, called, "包装后仍委托内层 handler")
	assert.Equal(t, http.StatusOK, rec.Code)
}

// validateAndAdjustTimeout: custom interval × adjust wing / default interval ×
// pass wing.
func TestValidateAndAdjustTimeout_Matrix(t *testing.T) {
	// Timeout below 3× keep-alive → warn and auto-adjust
	c := &config.Config{}
	c.SSE.UpdateInterval = 5
	c.SSE.KeepAliveInterval = 30
	c.Server.Timeout = 10000
	out := captureServerStdout(t, func() { validateAndAdjustTimeout(c) })
	assert.Contains(t, out, "自动调整")
	assert.Equal(t, int64(90000), c.Server.Timeout)

	// Default intervals (2/30) + sufficient timeout → validation passes, unchanged
	c2 := &config.Config{}
	c2.Server.Timeout = 600000
	out2 := captureServerStdout(t, func() { validateAndAdjustTimeout(c2) })
	assert.Contains(t, out2, "SSE 配置验证通过")
	assert.Equal(t, int64(600000), c2.Server.Timeout)
}
