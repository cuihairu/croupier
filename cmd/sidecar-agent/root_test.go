package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/cuihairu/croupier/core/healthprobe"
)

func TestAgentConfigUnmarshalUppercaseSections(t *testing.T) {
	data := []byte(`
Name: croupier-agent
Host: 0.0.0.0
Port: 19091

Server:
  Addr: "server:19090"
  Insecure: true

Agent:
  LocalAddr: "agent:19090"
  HTTPAddr: "agent:19091"

Upstream:
  HeartbeatInterval: 30
  RetryInterval: 5
  MaxRetries: 3
  Timeout: 10000
`)

	var cfg AgentConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}

	if cfg.Server.Addr != "server:19090" {
		t.Fatalf("server addr = %q, want %q", cfg.Server.Addr, "server:19090")
	}
	if cfg.Agent.LocalAddr != "agent:19090" {
		t.Fatalf("local addr = %q, want %q", cfg.Agent.LocalAddr, "agent:19090")
	}
	if cfg.Agent.HTTPAddr != "agent:19091" {
		t.Fatalf("http addr = %q, want %q", cfg.Agent.HTTPAddr, "agent:19091")
	}
	if cfg.Upstream.HeartbeatInterval != 30 {
		t.Fatalf("heartbeat interval = %d, want %d", cfg.Upstream.HeartbeatInterval, 30)
	}
}

func TestResolveAgentID(t *testing.T) {
	if got := resolveAgentID("fixed-agent"); got != "fixed-agent" {
		t.Fatalf("resolveAgentID() = %q, want %q", got, "fixed-agent")
	}

	if got := resolveAgentID(""); got == "" {
		t.Fatal("resolveAgentID() returned empty id for blank config")
	}
}

func TestAgentConfigDefaultsToTLSServerAndPlainGateway(t *testing.T) {
	data := []byte(`
name: croupier-agent
server:
  addr: "server:19090"
agent:
  localAddr: "127.0.0.1:19091"
`)

	var cfg AgentConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}

	if cfg.Server.Insecure {
		t.Fatal("server insecure = true, want false by default")
	}
	if cfg.TLS.Enabled {
		t.Fatal("local gateway tls = true, want false by default")
	}
}

func TestBundledDevConfigsUsePlainControlWhenServerHasNoTLS(t *testing.T) {
	t.Parallel()

	for _, path := range []string{
		"../../configs/agent.yaml",
		"../../configs/agent.local.yaml",
		"../../docker/configs/agent.yaml",
	} {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read config: %v", err)
			}

			var cfg AgentConfig
			if err := yaml.Unmarshal(data, &cfg); err != nil {
				t.Fatalf("unmarshal config: %v", err)
			}
			if !cfg.Server.Insecure {
				t.Fatal("expected bundled dev agent config to use plain control connection")
			}
		})
	}
}

// The probe section in the sample config is part of the docs: the whole block is
// commented out by default (probes disabled), but its content must really parse
// and really assemble -- a broken example teaches users to write it broken.
func TestBundledAgentConfigProbeExampleIsValidButDisabled(t *testing.T) {
	data, err := os.ReadFile("../../configs/agent.yaml")
	if err != nil {
		t.Fatalf("read config: %v", err)
	}

	// 1) Probes off by default: the commented block must not parse into an enabled state.
	var cfg AgentConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	if cfg.Probe != nil {
		t.Fatalf("bundled config must ship with probes disabled, got %+v", cfg.Probe)
	}

	// 2) Once uncommented, it must parse and assemble successfully.
	uncommented := uncommentProbeBlock(string(data))
	if uncommented == "" {
		t.Fatal("agent.yaml should document the probe section as a commented example")
	}
	var probeCfg struct {
		Probe *ProbeConfig `yaml:"probe"`
	}
	if err := yaml.Unmarshal([]byte(uncommented), &probeCfg); err != nil {
		t.Fatalf("unmarshal uncommented probe example: %v", err)
	}
	if probeCfg.Probe == nil || len(probeCfg.Probe.Targets) == 0 {
		t.Fatal("uncommented probe example yielded no targets")
	}
	if _, err := healthprobe.NewManager(probeCfg.Probe.Targets, "demo", "prod", nil, nil); err != nil {
		t.Fatalf("documented probe example must assemble: %v", err)
	}
}

// uncommentProbeBlock extracts the block in agent.yaml starting with "# probe:" and uncomments it.
func uncommentProbeBlock(doc string) string {
	var out []string
	started := false
	for _, line := range strings.Split(doc, "\n") {
		trimmed := strings.TrimSpace(line)
		if !started {
			if trimmed == "# probe:" {
				started = true
				out = append(out, "probe:")
			}
			continue
		}
		// The commented block ends at the next non-comment non-blank line or the next top-level comment heading.
		if trimmed == "" || !strings.HasPrefix(trimmed, "#") {
			continue
		}
		out = append(out, strings.TrimPrefix(strings.TrimPrefix(trimmed, "#"), " "))
	}
	if !started {
		return ""
	}
	// The db target example carries a plaintext password placeholder and is excluded
	// from assembly validation: drop that entire target.
	for i, line := range out {
		if strings.HasPrefix(strings.TrimSpace(line), "- name: game-db") {
			return strings.Join(out[:i], "\n") + "\n"
		}
	}
	return strings.Join(out, "\n") + "\n"
}

func TestBundledDockerConfigUsesDedicatedLocalGatewayPort(t *testing.T) {
	data, err := os.ReadFile("../../docker/configs/agent.yaml")
	if err != nil {
		t.Fatalf("read config: %v", err)
	}

	var cfg AgentConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	// localAddr is the listen address: binding 0.0.0.0 keeps the container healthcheck
	// (nc 127.0.0.1) reachable; the advertised address is carried by httpAddr
	// (agent:19091). Binding the container name would make the listener listen only
	// on the container IP, so localhost probes fail (seen in real deployment acceptance).
	if cfg.Agent.LocalAddr != "0.0.0.0:19091" {
		t.Fatalf("localAddr = %q, want %q", cfg.Agent.LocalAddr, "0.0.0.0:19091")
	}
	if cfg.Agent.HTTPAddr != "agent:19091" {
		t.Fatalf("httpAddr = %q, want %q", cfg.Agent.HTTPAddr, "agent:19091")
	}
}

// Ops key naming contract: canonical lowerCamelCase + legacy snake_case parsed only for compatibility.
func TestAgentConfigOpsMetricsKeys(t *testing.T) {
	canon := []byte(`
ops:
  enabled: true
  metricsInterval: 30s
  metricsEnabled: true
`)
	var cfg AgentConfig
	if err := yaml.Unmarshal(canon, &cfg); err != nil {
		t.Fatalf("unmarshal canonical: %v", err)
	}
	if cfg.Ops == nil || !cfg.Ops.MetricsEnabled || cfg.Ops.MetricsInterval != 30*time.Second {
		t.Fatalf("canonical ops keys not parsed: %+v", cfg.Ops)
	}

	legacy := []byte(`
ops:
  enabled: true
  metrics_interval: 45s
  metrics_enabled: false
`)
	var cfg2 AgentConfig
	if err := yaml.Unmarshal(legacy, &cfg2); err != nil {
		t.Fatalf("unmarshal legacy: %v", err)
	}
	if cfg2.Ops == nil || cfg2.Ops.MetricsInterval != 45*time.Second || cfg2.Ops.MetricsEnabled {
		t.Fatalf("legacy ops keys not compat-parsed: %+v", cfg2.Ops)
	}
}

func TestAgentConfigOpsFullCanonicalKeys(t *testing.T) {
	data := []byte(`
ops:
  enabled: true
  allowRestart: true
  allowExec: true
  allowUpdate: true
  metricsInterval: 4s
  metricsEnabled: true
  execAllowedCommands: [/bin/true]
  execTimeout: 30s
  supervisorLog: {dir: logs/supervisor, maxSizeMB: 10, maxBackups: 5, maxAgeDays: 7}
  snapshotDir: logs/snapshots
  managedProcesses:
    sleeper:
      command: /bin/sleep
      args: [3600]
      autoRestart: true
      restartBackoffInitial: 1s
      restartBackoffMax: 60s
      snapshotProfile: none
      schedule: [{action: start, cron: "* * * * *"}]
`)
	var cfg AgentConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	ops := cfg.Ops
	if ops == nil || !ops.AllowRestart || !ops.AllowExec || !ops.AllowUpdate || !ops.MetricsEnabled {
		t.Fatalf("authorization/metrics fields not parsed: %+v", ops)
	}
	if len(ops.ExecAllowedCommands) != 1 || ops.ManagedProcesses["sleeper"].Command != "/bin/sleep" {
		t.Fatalf("whitelist/process fields not parsed: %+v", ops)
	}
	if ops.SupervisorLog.Dir != "logs/supervisor" || ops.SnapshotDir != "logs/snapshots" {
		t.Fatalf("log/snapshot fields not parsed: %+v", ops)
	}
	if !ops.ManagedProcesses["sleeper"].AutoRestart || len(ops.ManagedProcesses["sleeper"].Schedule) != 1 {
		t.Fatalf("managed process lifecycle fields not parsed: %+v", ops.ManagedProcesses)
	}
}

// Declarative probe config surface (§12 R2): `probe.targets[]` lowerCamelCase keys
// map straight onto core/healthprobe.TargetConfig (one shared contract; no extra
// struct invented on the CLI side).
func TestAgentConfigProbeTargetsCanonicalKeys(t *testing.T) {
	data := []byte(`
probe:
  maxDetailsPerWindow: 5
  targets:
    - name: redis
      type: tcp
      address: 127.0.0.1:6379
      semantics: readiness
      interval: 15s
      failThreshold: 2
      recoverThreshold: 1
    - name: gateway
      type: http
      url: http://127.0.0.1:8080/healthz
      timeout: 3s
`)
	var cfg AgentConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal probe section: %v", err)
	}
	if cfg.Probe == nil {
		t.Fatal("probe section not parsed")
	}
	if cfg.Probe.MaxDetailsPerWindow != 5 {
		t.Fatalf("maxDetailsPerWindow = %d, want 5", cfg.Probe.MaxDetailsPerWindow)
	}
	if len(cfg.Probe.Targets) != 2 {
		t.Fatalf("targets = %d, want 2", len(cfg.Probe.Targets))
	}
	first := cfg.Probe.Targets[0]
	if first.Name != "redis" || first.Type != "tcp" || first.Address != "127.0.0.1:6379" {
		t.Fatalf("tcp target not parsed: %+v", first)
	}
	if first.Interval.String() != "15s" || first.FailThreshold != 2 || first.RecoverThreshold != 1 {
		t.Fatalf("thresholds/interval not parsed: %+v", first)
	}
	if first.Semantics != healthprobe.SemanticsReadiness {
		t.Fatalf("semantics = %q", first.Semantics)
	}
	second := cfg.Probe.Targets[1]
	if second.URL != "http://127.0.0.1:8080/healthz" || second.Timeout.String() != "3s" {
		t.Fatalf("http target not parsed: %+v", second)
	}
}

// Canonical top-level `tls:` / `outboundTLS:` keys are captured directly by the
// AgentConfig inline fields (yaml:"tls"/"outboundTLS"); there is no canonical second
// view of TLS (overlapping key sets, redundant branches removed). This locks the
// parse path from canonical keys to TLS/OutboundTLS.
func TestAgentConfigUnmarshalCanonicalTLS(t *testing.T) {
	data := []byte(`
Name: croupier-agent
tls:
  enabled: true
  certFile: /etc/croupier/tls/agent.crt
  keyFile: /etc/croupier/tls/agent.key
  serverName: croupier.local
outboundTLS:
  enabled: true
  caFile: /etc/croupier/tls/ca.crt
  insecureSkipVerify: true
`)
	var cfg AgentConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal canonical tls: %v", err)
	}
	if !cfg.TLS.Enabled || cfg.TLS.CertFile != "/etc/croupier/tls/agent.crt" ||
		cfg.TLS.ServerName != "croupier.local" {
		t.Fatalf("canonical tls not parsed: %+v", cfg.TLS)
	}
	if !cfg.OutboundTLS.Enabled || cfg.OutboundTLS.CAFile != "/etc/croupier/tls/ca.crt" ||
		!cfg.OutboundTLS.InsecureSkipVerify {
		t.Fatalf("canonical outboundTLS not parsed: %+v", cfg.OutboundTLS)
	}
}
