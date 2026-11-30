package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/cuihairu/croupier/core/transport/tcp"
	"github.com/cuihairu/croupier/internal/devcert"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"gopkg.in/yaml.v3"
)

// saveRootGlobals restores the flag globals touched by runAgent/startAgentCore tests.
func saveRootGlobals(t *testing.T) {
	t.Helper()
	oldCfgFile, oldMode, oldDebug := cfgFile, mode, debug
	t.Cleanup(func() { cfgFile, mode, debug = oldCfgFile, oldMode, oldDebug })
}

func TestCollectSystemLabels(t *testing.T) {
	labels := collectSystemLabels()
	assert.Equal(t, "linux", labels["os"])
	assert.NotEmpty(t, labels["arch"])
	assert.NotEmpty(t, labels["hostname"])
	assert.NotEmpty(t, labels["cpu_count"])
	assert.Contains(t, labels["go_version"], "go")
	// Either a non-loopback IPv4 on this host or a missing key is acceptable, but the value must not be a loopback address
	if ip, ok := labels["ip"]; ok {
		assert.NotEqual(t, "127.0.0.1", ip)
	}
}

func TestRunAgent_ErrorPaths(t *testing.T) {
	saveRootGlobals(t)
	dir := t.TempDir()

	// Missing config path
	cfgFile = ""
	assert.EqualError(t, runAgent(), "配置文件是必需的")

	// Read failure
	cfgFile = filepath.Join(dir, "missing.yaml")
	assert.ErrorContains(t, runAgent(), "failed to read config file")

	// Parse failure (invalid yaml)
	bad := filepath.Join(dir, "bad.yaml")
	require.NoError(t, os.WriteFile(bad, []byte("server: {unclosed"), 0o644))
	cfgFile = bad
	assert.ErrorContains(t, runAgent(), "failed to parse config")

	// Missing agent.gameId/env (scope is required)
	noScope := filepath.Join(dir, "noscope.yaml")
	require.NoError(t, os.WriteFile(noScope, []byte("server:\n  addr: \"\"\n"), 0o644))
	cfgFile = noScope
	assert.ErrorContains(t, runAgent(), "agent.gameId 和 agent.env 为必填")

	// startAgentCore failure: non-Insecure + missing CA + read-only cert directory (skipped when running as root)
	if os.Getuid() != 0 {
		dir2 := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(dir2, "certs"), 0o555))
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir2, "certs"), 0o755) })
		bad := filepath.Join(dir2, "agent.yaml")
		require.NoError(t, os.WriteFile(bad, []byte(`
server:
  caFile: missing-ca.crt
agent:
  gameId: g
  env: e
`), 0o644))
		cfgFile = bad
		assert.ErrorContains(t, runAgent(), "failed to generate CA cert")
	}
}

// TestRunAgent_SuccessSignalsShutdown takes the full success path: after the local gateway starts listening it sends SIGTERM to
// itself, signal.NotifyContext closes down gracefully (core.Stop runs via defer).
func TestRunAgent_SuccessSignalsShutdown(t *testing.T) {
	saveRootGlobals(t)
	dir := t.TempDir()
	const listenPort = "18931"

	cfgPath := filepath.Join(dir, "agent.yaml")
	cfgData := `
server:
  addr: ""
  insecure: true
agent:
  gameId: demo-game
  env: development
  localAddr: "127.0.0.1:` + listenPort + `"
`
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgData), 0o644))
	cfgFile = cfgPath
	mode = "test"
	debug = true

	done := make(chan error, 1)
	go func() { done <- runAgent() }()

	deadline := time.Now().Add(10 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", "127.0.0.1:"+listenPort, 200*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("local gateway never came up: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Graceful shutdown: SIGTERM is caught by our own handler and runAgent returns nil
	require.NoError(t, syscall.Kill(syscall.Getpid(), syscall.SIGTERM))
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("runAgent did not exit after SIGTERM")
	}
}

func TestRunAgent_InvalidOpsConfigFailsFast(t *testing.T) {
	saveRootGlobals(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "agent.yaml")
	cfgData := `
server:
  addr: ""
  insecure: true
agent:
  gameId: demo-game
  env: development
  localAddr: "127.0.0.1:0"
ops:
  enabled: true
  allowExec: true
`
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgData), 0o644))
	cfgFile = cfgPath
	mode = "test"
	debug = true

	err := runAgent()
	require.Error(t, err)
	assert.ErrorContains(t, err, "allowExec requires execAllowedCommands")
}

func TestRunAgent_ValidOpsConfigIsWired(t *testing.T) {
	saveRootGlobals(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "agent.yaml")
	cfgData := `
server:
  addr: ""
  insecure: true
agent:
  gameId: demo-game
  env: development
  localAddr: "127.0.0.1:0"
ops:
  enabled: true
  allowRestart: true
  allowExec: true
  allowUpdate: true
  metricsInterval: 4s
  metricsEnabled: true
  snapshotDir: ` + filepath.Join(dir, "snapshots") + `
  supervisorLog:
    dir: ` + filepath.Join(dir, "supervisor") + `
  execAllowedCommands: ["/bin/true"]
  managedProcesses:
    sleeper:
      command: /bin/sleep
      args: ["3600"]
      autoRestart: true
`
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgData), 0o644))
	cfgFile = cfgPath
	mode = "test"
	debug = true

	core, _, runErr, err := startAgentCore(context.Background(), parseAgentConfig(t, cfgData), filepath.Dir(cfgPath), nil, "test-agent")
	require.NoError(t, err)
	t.Cleanup(core.Stop)

	require.Eventually(t, func() bool {
		return core.OpsServer() != nil
	}, 5*time.Second, 20*time.Millisecond)
	server := core.OpsServer()
	require.Eventually(t, func() bool {
		processes, listErr := server.ListProcesses(context.Background(), nil)
		return listErr == nil && len(processes.GetProcesses()) == 1 && processes.GetProcesses()[0].GetPid() != 0
	}, 5*time.Second, 20*time.Millisecond)

	select {
	case err := <-runErr:
		require.NoError(t, err)
	default:
	}
}

func TestRunAgent_OpsLifecyclePersistsAndFailsOnListenerConflict(t *testing.T) {
	saveRootGlobals(t)
	dir := t.TempDir()
	const listenPort = "18932"
	baseConfig := `
server:
  addr: ""
  insecure: true
agent:
  gameId: demo-game
  env: development
  localAddr: "127.0.0.1:%s"
  id: lifecycle-agent
ops:
  enabled: true
  allowRestart: true
  allowUpdate: true
  metricsInterval: 3s
  supervisorLog:
    dir: %q
  managedProcesses:
    sleeper:
      command: /bin/sleep
      args: ["30"]
      autoRestart: true
`
	cfgData := fmt.Sprintf(baseConfig, listenPort, filepath.Join(dir, "supervisor"))
	cfgPath := filepath.Join(dir, "agent.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgData), 0o644))
	cfgFile = cfgPath
	mode = "test"
	debug = true

	firstDone := make(chan error, 1)
	go func() { firstDone <- runAgent() }()
	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp", "127.0.0.1:"+listenPort, 100*time.Millisecond)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 5*time.Second, 20*time.Millisecond)
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+listenPort, time.Second)
	require.NoError(t, err)
	opsMux := tcp.NewMuxConn(conn, &tcp.Config{RecvTimeout: 5 * time.Second, SendTimeout: 5 * time.Second}, nil)
	opsRunDone := make(chan error, 1)
	go func() { opsRunDone <- opsMux.Run(context.Background()) }()
	connectReq, err := proto.Marshal(&sdkv1.ProviderConnectRequest{
		ServiceId: "croupier-ops-driver",
		Metadata:  map[string]string{"croupier-ops": "local-v1"},
	})
	require.NoError(t, err)
	_, _, err = opsMux.Call(context.Background(), protocol.MsgProviderConnectRequest, connectReq)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		stopReq, err := proto.Marshal(&opsv1.StopProcessRequest{ProcessName: "sleeper"})
		if err != nil {
			return false
		}
		_, respData, callErr := opsMux.Call(context.Background(), protocol.MsgStopProcessRequest, stopReq)
		if callErr != nil {
			return false
		}
		resp := &opsv1.StopProcessResponse{}
		unmarshalErr := proto.Unmarshal(respData, resp)
		return unmarshalErr == nil && resp.GetSuccess()
	}, 5*time.Second, 50*time.Millisecond, "manual stop must wait for boot and honor allowRestart")
	require.NoError(t, opsMux.Close())
	<-opsRunDone
	require.NoError(t, syscall.Kill(syscall.Getpid(), syscall.SIGTERM))
	require.NoError(t, <-firstDone)

	// The same binary startup path reloads persisted desired-stopped state.
	cfg2 := fmt.Sprintf(baseConfig, "18933", filepath.Join(dir, "supervisor"))
	cfgPath2 := filepath.Join(dir, "agent2.yaml")
	require.NoError(t, os.WriteFile(cfgPath2, []byte(cfg2), 0o644))
	cfgFile = cfgPath2
	secondDone := make(chan error, 1)
	go func() { secondDone <- runAgent() }()
	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp", "127.0.0.1:18933", 100*time.Millisecond)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 5*time.Second, 20*time.Millisecond)
	desiredState, err := os.ReadFile(filepath.Join(dir, "supervisor", "desired_state.json"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"sleeper":false}`, string(desiredState))
	require.NoError(t, syscall.Kill(syscall.Getpid(), syscall.SIGTERM))
	require.NoError(t, <-secondDone)

	// A real occupied listener must surface as a startup error and exit path.
	blocker, err := net.Listen("tcp", "127.0.0.1:"+listenPort)
	require.NoError(t, err)
	t.Cleanup(func() { _ = blocker.Close() })
	cfgFile = cfgPath
	err = runAgent()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "agent run failed")
}

func parseAgentConfig(t *testing.T, data string) *AgentConfig {
	t.Helper()
	var cfg AgentConfig
	require.NoError(t, yaml.Unmarshal([]byte(data), &cfg))
	return &cfg
}

func TestStartAgentCore_NilConfig(t *testing.T) {
	_, _, _, err := startAgentCore(context.Background(), nil, "", nil, "")
	assert.EqualError(t, err, "missing config")
}

// TestStartAgentCore_Wiring covers address derivation and the TLS/Outbound/Ops wiring branches;
// leave server addr empty so Run does not open an upstream connection, and Stop at test end.
func TestStartAgentCore_Wiring(t *testing.T) {
	saveRootGlobals(t)
	dir := t.TempDir()
	cfgFile = filepath.Join(dir, "agent.yaml")

	cases := []struct {
		name         string
		cfg          AgentConfig
		wantLocal    string
		wantOpsOnOff bool
	}{
		{
			name: "localAddr 直配",
			cfg: AgentConfig{
				Server: AgentServerConfig{Insecure: true},
				Agent:  AgentInfoConfig{GameID: "g", Env: "e", LocalAddr: "127.0.0.1:0"},
			},
			wantLocal: "127.0.0.1:0",
		},
		{
			name: "tcp:// 前缀剥离",
			cfg: AgentConfig{
				Server: AgentServerConfig{Insecure: true},
				Agent:  AgentInfoConfig{GameID: "g", Env: "e", LocalAddr: "tcp://127.0.0.1:0"},
			},
			wantLocal: "127.0.0.1:0",
		},
		{
			name: "回落 host:port（0.0.0.0）",
			cfg: AgentConfig{
				Host:   "0.0.0.0",
				Port:   0,
				Server: AgentServerConfig{Insecure: true},
				Agent:  AgentInfoConfig{GameID: "g", Env: "e"},
			},
			wantLocal: "0.0.0.0:0",
		},
		{
			name: "回落具体 host",
			cfg: AgentConfig{
				Host:   "192.168.1.10",
				Port:   19999,
				Server: AgentServerConfig{Insecure: true},
				Agent:  AgentInfoConfig{GameID: "g", Env: "e"},
			},
			wantLocal: "192.168.1.10:19999",
		},
		{
			name: "TLS + OutboundTLS + Ops 全开",
			cfg: AgentConfig{
				Server: AgentServerConfig{
					Addr: "", Insecure: true, // Insecure=true → TLSConfig=nil branch
					TLSCertFile: "/no/cert.pem", TLSKeyFile: "/no/key.pem",
				},
				Agent:       AgentInfoConfig{GameID: "g", Env: "e", LocalAddr: "127.0.0.1:0", InvokeTimeoutMs: 3000},
				OutboundTLS: AgentTLSConfig{Enabled: true, CertFile: "/no/o.pem"},
				Ops:         &OpsConfig{Enabled: true, MetricsEnabled: true, MetricsInterval: 5 * time.Second},
			},
			wantLocal:    "127.0.0.1:0",
			wantOpsOnOff: true,
		},
		{
			name: "Ops interval 非法 → 回落默认",
			cfg: AgentConfig{
				Server:      AgentServerConfig{Insecure: true},
				Agent:       AgentInfoConfig{GameID: "g", Env: "e", LocalAddr: "127.0.0.1:0", Labels: map[string]string{"rack": "a"}},
				OutboundTLS: AgentTLSConfig{}, // Enabled=false → nil branch
				Ops:         &OpsConfig{Enabled: true, MetricsInterval: -time.Second},
			},
			wantLocal:    "127.0.0.1:0",
			wantOpsOnOff: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core, localAddr, _, err := startAgentCore(context.Background(), &tc.cfg, dir, nil, "test-agent")
			require.NoError(t, err)
			require.NotNil(t, core)
			assert.Equal(t, tc.wantLocal, localAddr)
			core.Stop()
		})
	}
}

// TestStartAgentCore_DevCertGeneration: non-Insecure + missing CA → generate a dev certificate automatically;
// generation failure when the cert directory is unwritable is reported as an error (the permission model does not apply under root, so the failure branch is skipped).
func TestStartAgentCore_DevCertGeneration(t *testing.T) {
	saveRootGlobals(t)
	dir := t.TempDir()
	cfgFile = filepath.Join(dir, "agent.yaml")

	cfg := &AgentConfig{
		Server: AgentServerConfig{Insecure: false, CAFile: filepath.Join(dir, "no-such-ca.crt")},
		Agent:  AgentInfoConfig{GameID: "g", Env: "e", LocalAddr: "127.0.0.1:0"},
	}
	core, _, runErr, err := startAgentCore(context.Background(), cfg, dir, nil, "test-agent")
	_ = runErr
	require.NoError(t, err)
	core.Stop()
	_, statErr := os.Stat(filepath.Join(dir, "certs", "ca.crt"))
	assert.NoError(t, statErr, "dev CA 应已生成")

	if os.Getuid() != 0 {
		// An independent config directory plus a pre-created empty read-only cert directory → EnsureDevCA write failure.
		// (The first case's certDir already has a certificate and EnsureDevCA reuses it without triggering a write.)
		dir2 := t.TempDir()
		cfgFile = filepath.Join(dir2, "agent.yaml")
		certDir2 := filepath.Join(dir2, "certs")
		require.NoError(t, os.MkdirAll(certDir2, 0o555))
		t.Cleanup(func() { _ = os.Chmod(certDir2, 0o755) })
		cfg2 := &AgentConfig{
			Server: AgentServerConfig{Insecure: false, CAFile: filepath.Join(dir2, "missing.crt")},
			Agent:  AgentInfoConfig{GameID: "g", Env: "e", LocalAddr: "127.0.0.1:0"},
		}
		_, _, _, err = startAgentCore(context.Background(), cfg2, dir2, nil, "test-agent")
		assert.ErrorContains(t, err, "failed to generate CA cert")
	}
}

// TestStartAgentCore_UsesPassedAgentID (review finding 885): startAgentCore must use the agent id resolved once by the caller,
// not re-run resolveAgentID from config. Previously runAgent and startAgentCore each resolved it; when no id was configured, the
// host-<Unix seconds> fallback could differ across a second boundary, leaving the recorder base and core registration inconsistent.
// Observability: read back via App.AgentID() — pass an id different from the config; if core uses the config value (old behavior)
// the assertion fails.
func TestStartAgentCore_UsesPassedAgentID(t *testing.T) {
	saveRootGlobals(t)
	dir := t.TempDir()
	cfgFile = filepath.Join(dir, "agent.yaml")
	cfg := &AgentConfig{
		// Leave server addr empty so Run does not open an upstream connection (aligned with TestStartAgentCore_Wiring).
		Server: AgentServerConfig{Insecure: true},
		Agent:  AgentInfoConfig{ID: "config-id", GameID: "g", Env: "e", LocalAddr: "127.0.0.1:0"},
	}
	core, _, _, err := startAgentCore(context.Background(), cfg, dir, nil, "resolved-once-id")
	require.NoError(t, err)
	t.Cleanup(core.Stop)
	assert.Equal(t, "resolved-once-id", core.AgentID(),
		"startAgentCore 必须使用调用方传入的 agent id，不得从配置重新解析")
}

// ---- YAML compatibility parsing matrix: legacy PascalCase ↔ canonical lowerCamelCase ----

func TestUnmarshalLegacyLogConfigCompat(t *testing.T) {
	// legacy Logging（PascalCase）→ toCommon（legacyAgentLogConfig.toCommon）
	legacy := []byte(`
agent:
  gameId: g
  env: e
Logging:
  Level: debug
  Format: json
  Output: file
  File: /tmp/a.log
  MaxSize: 10
  MaxBackups: 2
  MaxAge: 7
  Compress: true
`)
	var cfg AgentConfig
	require.NoError(t, yaml.Unmarshal(legacy, &cfg))
	assert.Equal(t, "debug", cfg.Logging.Level)
	assert.Equal(t, "json", cfg.Logging.Format)
	assert.Equal(t, "file", cfg.Logging.Output)
	assert.Equal(t, "/tmp/a.log", cfg.Logging.File)
	assert.Equal(t, 10, cfg.Logging.MaxSize)
	assert.Equal(t, 2, cfg.Logging.MaxBackups)
	assert.Equal(t, 7, cfg.Logging.MaxAge)
	assert.True(t, cfg.Logging.Compress)

	// Canonical log (lowerCamelCase) → canonicalAgentLogConfig.toCommon.
	// Note: common.LogConfig has no explicit yaml key names (yaml.v3 lowercases everything), so the camelCase keys
	// maxSize/maxBackups can only be taken over via the canonical branch — provided plain decoding yields all zeros.
	canon := []byte(`
agent:
  gameId: g
  env: e
log:
  maxSize: 5
  maxAge: 7
`)
	var cfg2 AgentConfig
	require.NoError(t, yaml.Unmarshal(canon, &cfg2))
	assert.Equal(t, 5, cfg2.Logging.MaxSize)
	assert.Equal(t, 7, cfg2.Logging.MaxAge)

	// Supply both legacy + canonical → canonical takes priority
	both := []byte(`
agent:
  gameId: g
  env: e
Logging:
  Level: debug
log:
  level: info
`)
	var cfg3 AgentConfig
	require.NoError(t, yaml.Unmarshal(both, &cfg3))
	assert.Equal(t, "info", cfg3.Logging.Level)
}

func TestUnmarshalLegacyTLSCompat(t *testing.T) {
	// The legacy TLS section (PascalCase fields) goes through the AgentTLSConfig compat branch
	legacy := []byte(`
agent:
  gameId: g
  env: e
TLS:
  Enabled: true
  CertFile: /c.pem
  KeyFile: /k.pem
  CAFile: /ca.pem
  ServerName: srv.local
  InsecureSkipVerify: true
`)
	var cfg AgentConfig
	require.NoError(t, yaml.Unmarshal(legacy, &cfg))
	assert.True(t, cfg.TLS.Enabled)
	assert.Equal(t, "/c.pem", cfg.TLS.CertFile)
	assert.Equal(t, "/k.pem", cfg.TLS.KeyFile)
	assert.Equal(t, "/ca.pem", cfg.TLS.CAFile)
	assert.Equal(t, "srv.local", cfg.TLS.ServerName)
	assert.True(t, cfg.TLS.InsecureSkipVerify)

	// The legacy OutboundTLS section works the same way
	outbound := []byte(`
agent:
  gameId: g
  env: e
OutboundTLS:
  Enabled: true
  CertFile: /oc.pem
`)
	var cfg2 AgentConfig
	require.NoError(t, yaml.Unmarshal(outbound, &cfg2))
	assert.True(t, cfg2.OutboundTLS.Enabled)
	assert.Equal(t, "/oc.pem", cfg2.OutboundTLS.CertFile)
}

func TestUnmarshalLegacyServerInfoUpstreamCompat(t *testing.T) {
	// Legacy fields in the Server/Agent sections (PascalCase) go through the compat branch.
	// Note: compat merges whole sections (replace only when the decoded section is all zeros), not field by field.
	data := []byte(`
Server:
  Addr: srv:19090
  Transport: tcp
  Insecure: true
  ServerName: sni
  InsecureSkipVerify: true
  TLSCertFile: /tc.pem
  TLSKeyFile: /tk.pem
  CAFile: /ca.pem
Agent:
  ID: fixed
  GameID: g2
  Env: prod
  Transport: tcp
  LocalAddr: 127.0.0.1:1
  HTTPAddr: 127.0.0.1:2
  Labels:
    rack: a
`)
	var cfg AgentConfig
	require.NoError(t, yaml.Unmarshal(data, &cfg))
	assert.Equal(t, "srv:19090", cfg.Server.Addr)
	assert.Equal(t, "tcp", cfg.Server.Transport)
	assert.True(t, cfg.Server.Insecure)
	assert.Equal(t, "sni", cfg.Server.ServerName)
	assert.True(t, cfg.Server.InsecureSkipVerify)
	assert.Equal(t, "/tc.pem", cfg.Server.TLSCertFile)
	assert.Equal(t, "/tk.pem", cfg.Server.TLSKeyFile)
	assert.Equal(t, "/ca.pem", cfg.Server.CAFile)
	assert.Equal(t, "fixed", cfg.Agent.ID)
	assert.Equal(t, "g2", cfg.Agent.GameID)
	assert.Equal(t, "prod", cfg.Agent.Env)
	assert.Equal(t, "tcp", cfg.Agent.Transport)
	assert.Equal(t, "127.0.0.1:1", cfg.Agent.LocalAddr)
	assert.Equal(t, "127.0.0.1:2", cfg.Agent.HTTPAddr)
	assert.Equal(t, map[string]string{"rack": "a"}, cfg.Agent.Labels)

	// Upstream legacy int pointer compat
	up := []byte(`
agent:
  gameId: g
  env: e
Upstream:
  HeartbeatInterval: 11
  RetryInterval: 12
  MaxRetries: 13
  Timeout: 14
`)
	var cfg2 AgentConfig
	require.NoError(t, yaml.Unmarshal(up, &cfg2))
	assert.Equal(t, 11, cfg2.Upstream.HeartbeatInterval)
	assert.Equal(t, 12, cfg2.Upstream.RetryInterval)
	assert.Equal(t, 13, cfg2.Upstream.MaxRetries)
	assert.Equal(t, 14, cfg2.Upstream.Timeout)
}

func TestUnmarshalTopLevelLegacyCompat(t *testing.T) {
	// Legacy pass-through of top-level Name/Host/Port
	data := []byte(`
Name: top-name
Host: 10.0.0.1
Port: 12345
agent:
  gameId: g
  env: e
`)
	var cfg AgentConfig
	require.NoError(t, yaml.Unmarshal(data, &cfg))
	assert.Equal(t, "top-name", cfg.Name)
	assert.Equal(t, "10.0.0.1", cfg.Host)
	assert.Equal(t, 12345, cfg.Port)
}

func TestUnmarshalDecodeErrors(t *testing.T) {
	// Plain decode failure: invalid Port type
	var cfg AgentConfig
	assert.Error(t, yaml.Unmarshal([]byte("Port: [not-a-number]"), &cfg))

	// Canonical decode failure: invalid log.maxSize type
	var cfg2 AgentConfig
	assert.Error(t, yaml.Unmarshal([]byte("log:\n  maxSize: {bad: mapping}"), &cfg2))

	// Compat decode failure: invalid Logging.MaxSize type
	var cfg3 AgentConfig
	assert.Error(t, yaml.Unmarshal([]byte("Logging:\n  MaxSize: [1,2]"), &cfg3))

	// Plain decode failure in the Server section
	var cfg4 AgentConfig
	assert.Error(t, yaml.Unmarshal([]byte("Server: 42"), &cfg4))
}

func TestApplyAgentConfigDefaults_Nil(t *testing.T) {
	// A nil input returns immediately (defensive branch)
	applyAgentConfigDefaults(nil)
}

// TestRootCommandRunEAliases directly calls the RunE closures of the root command and agent alias (empty cfgFile returns an error).
func TestRootCommandRunEAliases(t *testing.T) {
	saveRootGlobals(t)
	cfgFile = ""
	assert.EqualError(t, rootCmd.RunE(rootCmd, nil), "配置文件是必需的")

	cmd, _, err := rootCmd.Find([]string{"agent"})
	require.NoError(t, err)
	require.NotNil(t, cmd.RunE)
	assert.EqualError(t, cmd.RunE(cmd, nil), "配置文件是必需的")

	cmd, _, err = rootCmd.Find([]string{"version"})
	require.NoError(t, err)
	require.NotNil(t, cmd.Run)
	cmd.Run(cmd, nil) // Only verify no panic (PrintVersionInfo output is covered by its own unit test)
}

// TestUnmarshalCompatDecodeErrors covers compat parsing error branches:
// yaml.v3 matches keys exactly; PascalCase/snake-only keys are invisible to plain decoding and hit type errors in compat.
func TestUnmarshalCompatDecodeErrors(t *testing.T) {
	cases := []struct {
		name string
		data string
	}{
		{"Ops plain 标量", "ops: 42"},
		{"TLS plain 标量", "TLS: 42"},
		{"TLS compat 键类型错", "TLS:\n  InsecureSkipVerify: [x]"},
		{"顶层 plain 键类型错", "port: [x]"},
		{"Server compat 键类型错", "Server:\n  InsecureSkipVerify: [x]"},
		{"Agent plain 键类型错", "agent:\n  gameId: [x]"},
		{"Agent compat 键类型错", "Agent:\n  GameID: [x]"},
		{"Upstream plain 键类型错", "Upstream:\n  heartbeatInterval: [x]"},
		{"Upstream compat 键类型错", "Upstream:\n  HeartbeatInterval: [x]"},
	}
	for _, tc := range cases {
		var cfg AgentConfig
		assert.Error(t, yaml.Unmarshal([]byte(tc.data), &cfg), tc.name)
	}
}

// TestUnmarshalCanonicalTLSOverride: canonical tls/outboundTLS sections take over (when inline plain decoding is all zeros).
func TestUnmarshalCanonicalTLSOverride(t *testing.T) {
	data := []byte(`
agent:
  gameId: g
  env: e
tls:
  enabled: true
  certFile: /c.pem
outboundTLS:
  enabled: true
  caFile: /ca.pem
`)
	var cfg AgentConfig
	require.NoError(t, yaml.Unmarshal(data, &cfg))
	assert.True(t, cfg.TLS.Enabled)
	assert.Equal(t, "/c.pem", cfg.TLS.CertFile)
	assert.True(t, cfg.OutboundTLS.Enabled)
	assert.Equal(t, "/ca.pem", cfg.OutboundTLS.CAFile)
}

// TestIsLoopbackAddr (AUD-001): loopback check for bind addresses — only a loopback host/IP counts; an empty host
// (all interfaces) and any NIC address do not.
func TestIsLoopbackAddr(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1:19091", true},
		{"127.0.0.1", true},
		{"localhost:19091", true},
		{"[::1]:19091", true},
		{"::1", true},
		{"0.0.0.0:19091", false},
		{":19091", false},
		{"192.168.1.10:19091", false},
		{"agent:19091", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isLoopbackAddr(tc.addr); got != tc.want {
			t.Errorf("isLoopbackAddr(%q)=%v want %v", tc.addr, got, tc.want)
		}
	}
}

// TestStartAgentCore_ProviderAuthCleartextGuard (AUD-001): with providerAuth.require=true and a local listener bound to a
// non-loopback address while agent.tls is off → startup is blocked (the token could be sniffed and replayed over the cleartext
// link; this is not just a comment warning); equivalent configs with a loopback binding or TLS enabled remain usable.
func TestStartAgentCore_ProviderAuthCleartextGuard(t *testing.T) {
	saveRootGlobals(t)
	dir := t.TempDir()
	cfgFile = filepath.Join(dir, "agent.yaml")

	// The TLS-enabled branch loads real certificates (startAgentCore validates the cert files), so generate a usable dev
	// certificate pair for that branch.
	caCrt, caKey, err := devcert.EnsureDevCA(dir)
	require.NoError(t, err)
	srvCrt, srvKey, err := devcert.EnsureServerCert(dir, caCrt, caKey, []string{"localhost"})
	require.NoError(t, err)

	auth := AgentProviderAuthConfig{Require: true, Token: "secret"}

	cases := []struct {
		name    string
		cfg     AgentConfig
		wantErr string
	}{
		{
			name: "非 loopback + TLS 关闭 → 启动阻断",
			cfg: AgentConfig{
				Server: AgentServerConfig{Insecure: true},
				Agent:  AgentInfoConfig{GameID: "g", Env: "e", LocalAddr: "0.0.0.0:19091", ProviderAuth: auth},
			},
			wantErr: "cleartext (replayable)",
		},
		{
			name: "loopback + TLS 关闭 → 可用",
			cfg: AgentConfig{
				Server: AgentServerConfig{Insecure: true},
				Agent:  AgentInfoConfig{GameID: "g", Env: "e", LocalAddr: "127.0.0.1:0", ProviderAuth: auth},
			},
			wantErr: "",
		},
		{
			name: "非 loopback + TLS 开启 → 可用",
			cfg: AgentConfig{
				Server: AgentServerConfig{Insecure: true},
				Agent:  AgentInfoConfig{GameID: "g", Env: "e", LocalAddr: "0.0.0.0:0", ProviderAuth: auth},
				TLS:    AgentTLSConfig{Enabled: true, CertFile: srvCrt, KeyFile: srvKey},
			},
			wantErr: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core, _, _, err := startAgentCore(context.Background(), &tc.cfg, dir, nil, "test-agent")
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, core)
			core.Stop()
		})
	}
}
