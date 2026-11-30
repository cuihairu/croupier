package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cuihairu/croupier/core/healthprobe"
	"github.com/cuihairu/croupier/core/otelrec"
	"github.com/cuihairu/croupier/core/transport/tcp"
	agentcore "github.com/cuihairu/croupier/internal/app/agent"
	"github.com/cuihairu/croupier/internal/cli/common"
	"github.com/cuihairu/croupier/internal/devcert"
	"github.com/cuihairu/croupier/internal/platform/tlsutil"
	"github.com/cuihairu/croupier/internal/telemetry"
	"github.com/cuihairu/croupier/internal/telemetry/agentrec"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

var (
	Version   = "dev"
	GitCommit = "unknown"
	BuildTime = ""

	cfgFile string
	mode    string
	debug   bool
)

var rootCmd = &cobra.Command{
	Use:   "croupier-agent",
	Short: "Croupier Agent 服务守护进程",
	Long: `Croupier Agent 用于与游戏实例交互、分发作业以及上报指标。

支持通过配置文件或命令行参数覆盖运行时行为。`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runAgent()
	},
}

// Execute runs the CLI entrypoint.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

// main is the entry point for the croupier-agent CLI
func main() {
	Execute()
}

func init() {
	rootCmd.Version = Version
	rootCmd.SetVersionTemplate("{{printf \"%s\\n\" .Version}}")

	rootCmd.PersistentFlags().StringVarP(&cfgFile, "config", "f", "etc/agent.yaml", "配置文件路径")
	rootCmd.PersistentFlags().StringVarP(&mode, "mode", "m", "dev", "运行模式 (dev|prod|test)")
	rootCmd.PersistentFlags().BoolVarP(&debug, "debug", "d", false, "启用调试模式")

	rootCmd.AddCommand(&cobra.Command{
		Use:   "agent",
		Short: "Run agent (alias)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAgent()
		},
	})
	rootCmd.AddCommand(versionCmd)
}

// AgentConfig represents the agent-specific configuration
type AgentConfig struct {
	Name        string                           `json:"name" yaml:"name"`
	Host        string                           `json:"host" yaml:"host"`
	Port        int                              `json:"port" yaml:"port"`
	Server      AgentServerConfig                `json:"server" yaml:"server"`
	Agent       AgentInfoConfig                  `json:"agent" yaml:"agent"`
	Upstream    AgentUpstreamConfig              `json:"upstream" yaml:"upstream"`
	Logging     common.LogConfig                 `json:"log" yaml:"log"`
	TLS         AgentTLSConfig                   `json:"tls" yaml:"tls"`
	OutboundTLS AgentTLSConfig                   `json:"outboundTLS" yaml:"outboundTLS"`
	Ops         *OpsConfig                       `json:"ops,omitempty" yaml:"ops,omitempty"`
	Probe       *ProbeConfig                     `json:"probe,omitempty" yaml:"probe,omitempty"`
	Functions   *agentcore.FunctionPluginsConfig `json:"functions,omitempty" yaml:"functions,omitempty"`
	// Telemetry is the OTel telemetry surface (todo.md:31, same structure and semantics as the server's):
	// enabled master switch + enable_tracing/enable_metrics sub-switches + collector_url;
	// OTEL_* environment variables are overlaid with the same semantics via telemetry.MergeEnv. Defaults (unconfigured) = off,
	// with no provider or periodic export task created.
	Telemetry telemetry.TelemetryConfig `json:"telemetry" yaml:"telemetry"`
}

// ProbeConfig is the probe surface config (declarative probes, R2). targets[] only declares what to probe; thresholds,
// semantics, intervals and uplink policy come from explicit defaults in core/healthprobe. Keys are always lowerCamelCase.
type ProbeConfig struct {
	Targets []healthprobe.TargetConfig `json:"targets" yaml:"targets"`
	// MaxDetailsPerWindow caps failure detail entries per target per failure window (<=0 uses the default 10).
	MaxDetailsPerWindow int `json:"maxDetailsPerWindow,omitempty" yaml:"maxDetailsPerWindow,omitempty"`
}

// OpsConfig is the wire-adjacent shape of agentcore.OpsConfig. It is converted
// immediately after parsing; runtime validation and defaults stay in one place.
type OpsConfig = agentcore.OpsConfig

type AgentTLSConfig struct {
	Enabled            bool   `json:"enabled" yaml:"enabled"`
	CertFile           string `json:"certFile" yaml:"certFile"`
	KeyFile            string `json:"keyFile" yaml:"keyFile"`
	CAFile             string `json:"caFile" yaml:"caFile"`
	ServerName         string `json:"serverName,omitempty" yaml:"serverName,omitempty"`
	InsecureSkipVerify bool   `json:"insecureSkipVerify" yaml:"insecureSkipVerify"`
}

func (c *AgentTLSConfig) UnmarshalYAML(value *yaml.Node) error {
	type plain AgentTLSConfig
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}
	var compat struct {
		Enabled            *bool  `yaml:"Enabled,omitempty"`
		CertFile           string `yaml:"CertFile,omitempty"`
		KeyFile            string `yaml:"KeyFile,omitempty"`
		CAFile             string `yaml:"CAFile,omitempty"`
		ServerName         string `yaml:"ServerName,omitempty"`
		InsecureSkipVerify *bool  `yaml:"InsecureSkipVerify,omitempty"`
	}
	if err := value.Decode(&compat); err != nil {
		return err
	}
	if !decoded.Enabled && compat.Enabled != nil {
		decoded.Enabled = *compat.Enabled
	}
	if decoded.CertFile == "" {
		decoded.CertFile = compat.CertFile
	}
	if decoded.KeyFile == "" {
		decoded.KeyFile = compat.KeyFile
	}
	if decoded.CAFile == "" {
		decoded.CAFile = compat.CAFile
	}
	if decoded.ServerName == "" {
		decoded.ServerName = compat.ServerName
	}
	if !decoded.InsecureSkipVerify && compat.InsecureSkipVerify != nil {
		decoded.InsecureSkipVerify = *compat.InsecureSkipVerify
	}
	*c = AgentTLSConfig(decoded)
	return nil
}

func (c *AgentConfig) UnmarshalYAML(value *yaml.Node) error {
	type plain AgentConfig
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}

	var compat struct {
		Name        string               `yaml:"Name"`
		Host        string               `yaml:"Host"`
		Port        int                  `yaml:"Port"`
		Server      AgentServerConfig    `yaml:"Server"`
		Agent       AgentInfoConfig      `yaml:"Agent"`
		Upstream    AgentUpstreamConfig  `yaml:"Upstream"`
		Logging     legacyAgentLogConfig `yaml:"Logging"`
		TLS         AgentTLSConfig       `yaml:"TLS"`
		OutboundTLS AgentTLSConfig       `yaml:"OutboundTLS"`
	}
	var canonical struct {
		Logging canonicalAgentLogConfig `yaml:"log"`
	}
	if err := value.Decode(&compat); err != nil {
		return err
	}
	if err := value.Decode(&canonical); err != nil {
		return err
	}

	if decoded.Name == "" {
		decoded.Name = compat.Name
	}
	if decoded.Host == "" {
		decoded.Host = compat.Host
	}
	if decoded.Port == 0 {
		decoded.Port = compat.Port
	}
	if isZeroAgentServerConfig(decoded.Server) {
		decoded.Server = compat.Server
	}
	if isZeroAgentInfoConfig(decoded.Agent) {
		decoded.Agent = compat.Agent
	}
	if isZeroAgentUpstreamConfig(decoded.Upstream) {
		decoded.Upstream = compat.Upstream
	}
	if isZeroCommonLogConfig(decoded.Logging) {
		switch {
		case !canonical.Logging.isZero():
			decoded.Logging = canonical.Logging.toCommon()
		case !compat.Logging.isZero():
			decoded.Logging = compat.Logging.toCommon()
		}
	}
	// TLS/OutboundTLS have no separate canonical view: AgentConfig's inline fields are already
	// canonical keys (yaml:"tls"/"outboundTLS") captured by plain decoding; here we only
	// need to accept PascalCase from older deployments (TLS:/OutboundTLS:).
	if isZeroInlineTLSConfig(decoded.TLS) && !isZeroAgentTLSConfig(compat.TLS) {
		decoded.TLS = compat.TLS
	}
	if isZeroInlineTLSConfig(decoded.OutboundTLS) && !isZeroAgentTLSConfig(compat.OutboundTLS) {
		decoded.OutboundTLS = compat.OutboundTLS
	}

	cfg := AgentConfig(decoded)
	applyAgentConfigDefaults(&cfg)
	*c = cfg
	return nil
}

type AgentServerConfig struct {
	Addr               string `json:"addr" yaml:"addr"`
	Transport          string `json:"transport,omitempty" yaml:"transport,omitempty"`
	Insecure           bool   `json:"insecure" yaml:"insecure"`
	ServerName         string `json:"serverName" yaml:"serverName"`
	InsecureSkipVerify bool   `json:"insecureSkipVerify" yaml:"insecureSkipVerify"`
	TLSCertFile        string `json:"tlsCertFile" yaml:"tlsCertFile"`
	TLSKeyFile         string `json:"tlsKeyFile" yaml:"tlsKeyFile"`
	CAFile             string `json:"caFile" yaml:"caFile"`
}

func (c *AgentServerConfig) UnmarshalYAML(value *yaml.Node) error {
	type plain AgentServerConfig
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}
	var compat struct {
		Addr               string `yaml:"Addr,omitempty"`
		Transport          string `yaml:"Transport,omitempty"`
		Insecure           *bool  `yaml:"Insecure,omitempty"`
		ServerName         string `yaml:"ServerName,omitempty"`
		InsecureSkipVerify *bool  `yaml:"InsecureSkipVerify,omitempty"`
		TLSCertFile        string `yaml:"TLSCertFile,omitempty"`
		TLSKeyFile         string `yaml:"TLSKeyFile,omitempty"`
		CAFile             string `yaml:"CAFile,omitempty"`
	}
	if err := value.Decode(&compat); err != nil {
		return err
	}
	if decoded.Addr == "" {
		decoded.Addr = compat.Addr
	}
	if decoded.Transport == "" {
		decoded.Transport = compat.Transport
	}
	if !decoded.Insecure && compat.Insecure != nil {
		decoded.Insecure = *compat.Insecure
	}
	if decoded.ServerName == "" {
		decoded.ServerName = compat.ServerName
	}
	if !decoded.InsecureSkipVerify && compat.InsecureSkipVerify != nil {
		decoded.InsecureSkipVerify = *compat.InsecureSkipVerify
	}
	if decoded.TLSCertFile == "" {
		decoded.TLSCertFile = compat.TLSCertFile
	}
	if decoded.TLSKeyFile == "" {
		decoded.TLSKeyFile = compat.TLSKeyFile
	}
	if decoded.CAFile == "" {
		decoded.CAFile = compat.CAFile
	}
	*c = AgentServerConfig(decoded)
	return nil
}

type AgentInfoConfig struct {
	ID        string            `json:"id" yaml:"id"`
	GameID    string            `json:"gameId" yaml:"gameId"`
	Env       string            `json:"env" yaml:"env"`
	Transport string            `json:"transport,omitempty" yaml:"transport,omitempty"`
	LocalAddr string            `json:"localAddr" yaml:"localAddr"`
	HTTPAddr  string            `json:"httpAddr" yaml:"httpAddr"`
	Labels    map[string]string `json:"labels" yaml:"labels"`
	// InvokeTimeoutMs is the default budget for Agent → Provider synchronous calls (milliseconds).
	// When request metadata["timeout_ms"] declares a smaller value, the smaller one wins; default 15000
	// (aligned with the Server dispatch layer); cap 60000.
	InvokeTimeoutMs int `json:"invokeTimeoutMs,omitempty" yaml:"invokeTimeoutMs,omitempty"`
	// ProviderAuth controls SDK Provider handshake authentication (CR-FIX-11): when Require=true,
	// ProviderConnectRequest.metadata["authToken"] must equal Token,
	// otherwise the handshake is rejected (connection closed, no session registered).
	ProviderAuth AgentProviderAuthConfig `json:"providerAuth,omitempty" yaml:"providerAuth,omitempty"`
}

// AgentProviderAuthConfig is the agent.providerAuth config block.
type AgentProviderAuthConfig struct {
	// Require enables mandatory handshake auth; when enabled Token must be non-empty (startup validation blocks
	// the config, fail-closed forbids running unprotected).
	Require bool `json:"require,omitempty" yaml:"require,omitempty"`
	// Token is the handshake shared secret; SDK Provider sides inject the authToken field from each
	// language's config into ProviderConnectRequest.metadata["authToken"].
	Token string `json:"token,omitempty" yaml:"token,omitempty"`
}

func (c *AgentInfoConfig) UnmarshalYAML(value *yaml.Node) error {
	type plain AgentInfoConfig
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}
	var compat struct {
		ID        string            `yaml:"ID,omitempty"`
		GameID    string            `yaml:"GameID,omitempty"`
		Env       string            `yaml:"Env,omitempty"`
		Transport string            `yaml:"Transport,omitempty"`
		LocalAddr string            `yaml:"LocalAddr,omitempty"`
		HTTPAddr  string            `yaml:"HTTPAddr,omitempty"`
		Labels    map[string]string `yaml:"Labels,omitempty"`
	}
	if err := value.Decode(&compat); err != nil {
		return err
	}
	if decoded.ID == "" {
		decoded.ID = compat.ID
	}
	if decoded.GameID == "" {
		decoded.GameID = compat.GameID
	}
	if decoded.Env == "" {
		decoded.Env = compat.Env
	}
	if decoded.Transport == "" {
		decoded.Transport = compat.Transport
	}
	if decoded.LocalAddr == "" {
		decoded.LocalAddr = compat.LocalAddr
	}
	if decoded.HTTPAddr == "" {
		decoded.HTTPAddr = compat.HTTPAddr
	}
	if decoded.Labels == nil {
		decoded.Labels = compat.Labels
	}
	*c = AgentInfoConfig(decoded)
	return nil
}

type AgentUpstreamConfig struct {
	HeartbeatInterval int `json:"heartbeatInterval" yaml:"heartbeatInterval"`
	RetryInterval     int `json:"retryInterval" yaml:"retryInterval"`
	MaxRetries        int `json:"maxRetries" yaml:"maxRetries"`
	Timeout           int `json:"timeout" yaml:"timeout"`
}

func (c *AgentUpstreamConfig) UnmarshalYAML(value *yaml.Node) error {
	type plain AgentUpstreamConfig
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}
	var compat struct {
		HeartbeatInterval *int `yaml:"HeartbeatInterval,omitempty"`
		RetryInterval     *int `yaml:"RetryInterval,omitempty"`
		MaxRetries        *int `yaml:"MaxRetries,omitempty"`
		Timeout           *int `yaml:"Timeout,omitempty"`
	}
	if err := value.Decode(&compat); err != nil {
		return err
	}
	if decoded.HeartbeatInterval == 0 && compat.HeartbeatInterval != nil {
		decoded.HeartbeatInterval = *compat.HeartbeatInterval
	}
	if decoded.RetryInterval == 0 && compat.RetryInterval != nil {
		decoded.RetryInterval = *compat.RetryInterval
	}
	if decoded.MaxRetries == 0 && compat.MaxRetries != nil {
		decoded.MaxRetries = *compat.MaxRetries
	}
	if decoded.Timeout == 0 && compat.Timeout != nil {
		decoded.Timeout = *compat.Timeout
	}
	*c = AgentUpstreamConfig(decoded)
	return nil
}

type canonicalAgentLogConfig struct {
	Level      string `yaml:"level,omitempty"`
	Format     string `yaml:"format,omitempty"`
	Output     string `yaml:"output,omitempty"`
	File       string `yaml:"file,omitempty"`
	MaxSize    int    `yaml:"maxSize,omitempty"`
	MaxBackups int    `yaml:"maxBackups,omitempty"`
	MaxAge     int    `yaml:"maxAge,omitempty"`
	Compress   bool   `yaml:"compress,omitempty"`
}

func (c canonicalAgentLogConfig) isZero() bool { return c == (canonicalAgentLogConfig{}) }
func (c canonicalAgentLogConfig) toCommon() common.LogConfig {
	return common.LogConfig{
		Level: c.Level, Format: c.Format, Output: c.Output, File: c.File,
		MaxSize: c.MaxSize, MaxBackups: c.MaxBackups, MaxAge: c.MaxAge, Compress: c.Compress,
	}
}

type legacyAgentLogConfig struct {
	Level      string `yaml:"Level,omitempty"`
	Format     string `yaml:"Format,omitempty"`
	Output     string `yaml:"Output,omitempty"`
	File       string `yaml:"File,omitempty"`
	MaxSize    int    `yaml:"MaxSize,omitempty"`
	MaxBackups int    `yaml:"MaxBackups,omitempty"`
	MaxAge     int    `yaml:"MaxAge,omitempty"`
	Compress   bool   `yaml:"Compress,omitempty"`
}

func (c legacyAgentLogConfig) isZero() bool { return c == (legacyAgentLogConfig{}) }
func (c legacyAgentLogConfig) toCommon() common.LogConfig {
	return common.LogConfig{
		Level: c.Level, Format: c.Format, Output: c.Output, File: c.File,
		MaxSize: c.MaxSize, MaxBackups: c.MaxBackups, MaxAge: c.MaxAge, Compress: c.Compress,
	}
}

func isZeroAgentServerConfig(cfg AgentServerConfig) bool { return cfg == (AgentServerConfig{}) }
func isZeroAgentInfoConfig(cfg AgentInfoConfig) bool {
	return cfg.ID == "" &&
		cfg.GameID == "" &&
		cfg.Env == "" &&
		cfg.LocalAddr == "" &&
		cfg.HTTPAddr == "" &&
		len(cfg.Labels) == 0
}
func isZeroAgentUpstreamConfig(cfg AgentUpstreamConfig) bool {
	return cfg == (AgentUpstreamConfig{})
}
func isZeroCommonLogConfig(cfg common.LogConfig) bool { return cfg == (common.LogConfig{}) }
func isZeroAgentTLSConfig(cfg AgentTLSConfig) bool    { return cfg == (AgentTLSConfig{}) }
func isZeroInlineTLSConfig(cfg AgentTLSConfig) bool   { return cfg == (AgentTLSConfig{}) }

func applyAgentConfigDefaults(cfg *AgentConfig) {
	if cfg == nil {
		return
	}

	// Agent <-> Server defaults to TLS. The legacy "insecure" switch only
	// changes this when callers explicitly opt out.
	if strings.TrimSpace(cfg.Server.Addr) != "" && !cfg.Server.Insecure {
		cfg.Server.Insecure = false
	}

	// SDK <-> Agent local gateway remains plain TCP by default unless TLS is
	// explicitly configured.
	if isZeroAgentTLSConfig(cfg.TLS) {
		cfg.TLS.Enabled = false
	}
}

func runAgent() (retErr error) {
	if cfgFile == "" {
		return fmt.Errorf("配置文件是必需的")
	}

	// Get the directory containing the config file (for auxiliary config such as providers.yaml)
	configDir := filepath.Dir(cfgFile)

	// Read YAML config file
	data, err := os.ReadFile(cfgFile)
	if err != nil {
		return fmt.Errorf("failed to read config file: %w", err)
	}

	var c AgentConfig
	if err := yaml.Unmarshal(data, &c); err != nil {
		return fmt.Errorf("failed to parse config: %w", err)
	}
	if c.Functions != nil {
		if err := c.Functions.Validate(); err != nil {
			return fmt.Errorf("invalid functions config: %w", err)
		}
	}
	// An Agent session binds a single (gameId, env) (scope spec §14) — scope is required,
	// missing scope fails startup (no empty-value fallback: provider validation depends on a non-empty agent scope).
	if err := agentcore.ValidateAgentScope(c.Agent.GameID, c.Agent.Env); err != nil {
		return err
	}
	slog.Info("parsed agent upstream config",
		"server_addr", strings.TrimSpace(c.Server.Addr),
		"local_addr", strings.TrimSpace(c.Agent.LocalAddr),
		"http_addr", strings.TrimSpace(c.Agent.HTTPAddr),
		"game_id", strings.TrimSpace(c.Agent.GameID),
		"env", strings.TrimSpace(c.Agent.Env),
	)

	// Initialize logging
	if c.Logging.Level == "" {
		c.Logging.Level = "info"
	}
	if c.Logging.Format == "" {
		c.Logging.Format = "console"
	}
	common.SetupLoggerWithFile(
		c.Logging.Level,
		c.Logging.Format,
		c.Logging.Output,
		c.Logging.MaxSize,
		c.Logging.MaxBackups,
		c.Logging.MaxAge,
		c.Logging.Compress,
	)

	runCtx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	// Agent observability surface (OBS-AGENT-001): reuses the same telemetry master switch / collector endpoint
	// (no metrics emitted when the enable_metrics sub-switch is off); disabled returns a zero-cost noop, enabled is
	// fail-closed (no_otel trimmed build + enabled=true is an error, never silently no-export).
	rec, err := agentrec.Build(runCtx, buildAgentRecorderConfig(buildAgentTelemetryConfig(&c)), slog.Default())
	if err != nil {
		return err
	}
	// The observability base must be set before go core.Run: core.Run's Connected/Disconnected
	// callbacks reach the recorder via armRecorderChaining; if Start lags the startup goroutine,
	// the first connection event loses role/agent dimensions and start/connected arrive out of order (review finding 863).
	// As with other agents, base also carries the agent id and role.
	// The agent id is resolved once: without a configured id the fallback is host-<Unix seconds>; resolving it
	// independently in two places across a second boundary would yield different ids (recorder base vs core registration). The result is
	// used by both the recorder base and startAgentCore.
	agentID := resolveAgentID(strings.TrimSpace(c.Agent.ID))
	rec.Start(runCtx, map[string]string{"agent": agentID, "role": "sidecar"})
	core, localAddr, runErr, err := startAgentCore(runCtx, &c, configDir, rec, agentID)
	if err != nil {
		// Start is already metered: assembly failures must also finish the span (otherwise lifecycle=start has no matching stop).
		rec.Stop(runCtx, err)
		_ = rec.Shutdown(context.Background())
		return err
	}

	defer func() {
		// A clean shutdown (runCtx canceled and retErr==nil) means Stop carries no error; only a real failure
		// carries one (the named return value lets defer see the actual exit reason, not runCtx.Err()).
		rec.Stop(runCtx, retErr)
		_ = rec.Shutdown(context.Background())
	}()
	defer func() {
		if core != nil {
			core.Stop()
		}
	}()

	fmt.Printf("Starting Croupier Agent (mode: %s, debug: %v)...\n", mode, debug)
	slog.Info("agent local server started", "listen", localAddr)

	select {
	case <-runCtx.Done():
		return nil
	case err := <-runErr:
		if err != nil {
			return fmt.Errorf("agent run failed: %w", err)
		}
		return nil
	}
}

// isLoopbackAddr reports whether a bind address only binds loopback, so a
// credential sent to it never crosses a network interface (AUD-001). An empty
// host ("":port) binds all interfaces and is therefore not loopback.
func isLoopbackAddr(addr string) bool {
	host := addr
	if h, _, err := net.SplitHostPort(addr); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	switch host {
	case "":
		return false
	case "localhost", "localhost.localdomain":
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func startAgentCore(ctx context.Context, c *AgentConfig, configDir string, rec otelrec.Recorder, agentID string) (*agentcore.App, string, <-chan error, error) {
	if c == nil {
		return nil, "", nil, fmt.Errorf("missing config")
	}

	slog.Info("loading agent config", "config_file", cfgFile, "config_dir", configDir)

	// SDKs connect to the Agent's local TCP service, not the Server control port.
	localListenAddr := strings.TrimSpace(c.Agent.LocalAddr)
	if localListenAddr == "" {
		host := strings.TrimSpace(c.Host)
		switch host {
		case "", "0.0.0.0":
			localListenAddr = net.JoinHostPort("0.0.0.0", strconv.Itoa(c.Port))
		default:
			localListenAddr = net.JoinHostPort(host, strconv.Itoa(c.Port))
		}
	}
	localListenAddr = strings.TrimPrefix(localListenAddr, "tcp://")
	localAddr := localListenAddr

	// Collect system labels
	labels := collectSystemLabels()
	labels["role"] = "sidecar"
	// Merge with config labels
	for k, v := range c.Agent.Labels {
		labels[k] = v
	}

	// Use NewWithConfigDir so providers.yaml loads from the right directory
	core := agentcore.NewWithConfigDir(strings.TrimSpace(c.Server.Addr), agentID, configDir)
	core.SetLocalAddr(localAddr)
	core.SetUpstreamTransportKind(strings.TrimSpace(c.Server.Transport))
	// Observability surface (OBS-AGENT-001): must be wired before App.Run (go core.Run), guaranteeing
	// connection/event callbacks inside Run read the installed recorder. rec==nil falls back to noop.
	core.SetRecorder(rec)

	// OTel telemetry wiring (todo.md:31): same TelemetryConfig / master switch semantics
	// as the server. Off = no service created (zero exporters / periodic export tasks for the App's lifetime);
	// on = attached via App.WithTelemetry, with a unified bounded 5s Shutdown in App.Stop.
	// With a no_otel trimmed build, enabling in config makes NewGameTelemetryService fail-closed,
	// failing at startup rather than silently exporting nothing.
	telCfg := buildAgentTelemetryConfig(c)
	if telCfg.Enabled {
		telSvc, telErr := telemetry.NewGameTelemetryService(telCfg, slog.Default())
		if telErr != nil {
			return nil, "", nil, fmt.Errorf("agent telemetry: %w", telErr)
		}
		core.WithTelemetry(telSvc)
		slog.Info("agent telemetry enabled",
			"tracing", telCfg.EnableTracing,
			"metrics", telCfg.EnableMetrics,
			"collector_configured", strings.TrimSpace(telCfg.CollectorURL) != "",
		)
	}

	// Agent → Provider synchronous call budget (15s default, configurable via agent.invokeTimeoutMs)
	core.SetProviderCallTimeout(time.Duration(c.Agent.InvokeTimeoutMs) * time.Millisecond)

	// Provider handshake authentication (CR-FIX-11, configurable via agent.providerAuth):
	// require=true with an empty token is invalid config — under fail-closed semantics all handshakes
	// would be rejected, effectively cutting off SDK registration; startup errors instead of silently running unprotected.
	providerAuth := c.Agent.ProviderAuth
	providerAuth.Token = strings.TrimSpace(providerAuth.Token)
	if providerAuth.Require && providerAuth.Token == "" {
		return nil, "", nil, fmt.Errorf(
			"agent.providerAuth.require=true but providerAuth.token is empty: every provider handshake would be rejected (fail-closed); configure a token or disable require")
	}
	// AUD-001: bind the handshake token to transport confidentiality when require=true. When the local listener binds
	// to a non-loopback address and agent.tls is off, the token can be sniffed and replayed on a plaintext link,
	// so startup blocks it (an unignorable config error, not merely a comment warning); loopback dev configs still work.
	if providerAuth.Require && !c.TLS.Enabled && !isLoopbackAddr(localAddr) {
		return nil, "", nil, fmt.Errorf(
			"agent.providerAuth.require=true but agent.tls.enabled=false and local listener %q binds non-loopback: the provider handshake token would cross the network in cleartext (replayable); enable agent.tls (certFile+keyFile) or bind only loopback", localAddr)
	}
	core.SetProviderAuth(providerAuth.Require, providerAuth.Token)
	core.WithUpstreamMetadata(agentcore.UpstreamMetadata{
		GameID:            strings.TrimSpace(c.Agent.GameID),
		Env:               strings.TrimSpace(c.Agent.Env),
		Version:           Version,
		Region:            "",
		Zone:              "",
		Labels:            labels,
		DialTimeout:       time.Duration(c.Upstream.Timeout) * time.Millisecond,
		RequestTimeout:    time.Duration(c.Upstream.Timeout) * time.Millisecond,
		HeartbeatInterval: time.Duration(c.Upstream.HeartbeatInterval) * time.Second,
	})

	// Ensure CA cert exists (if needed for Server certificate verification)
	if !c.Server.Insecure && strings.TrimSpace(c.Server.CAFile) != "" {
		caFile := strings.TrimSpace(c.Server.CAFile)
		if _, err := os.Stat(caFile); os.IsNotExist(err) {
			certDir := filepath.Join(filepath.Dir(cfgFile), "certs")
			fmt.Printf("CA cert not found, auto-generating dev certs in %s...\n", certDir)
			if _, _, err := devcert.EnsureDevCA(certDir); err != nil {
				return nil, "", nil, fmt.Errorf("failed to generate CA cert: %w", err)
			}
			fmt.Printf("  CA: %s\n", filepath.Join(certDir, "ca.crt"))
		}
	}

	if !c.Server.Insecure {
		core.WithUpstreamTLSConfig(&tlsutil.ClientTLSConfig{
			CertFile:           strings.TrimSpace(c.Server.TLSCertFile),
			KeyFile:            strings.TrimSpace(c.Server.TLSKeyFile),
			CAFile:             strings.TrimSpace(c.Server.CAFile),
			ServerName:         strings.TrimSpace(c.Server.ServerName),
			InsecureSkipVerify: c.Server.InsecureSkipVerify,
		})
	} else {
		core.WithUpstreamTLSConfig(nil)
	}

	if c.OutboundTLS.Enabled {
		core.WithOutboundTLSConfig(&tlsutil.ClientTLSConfig{
			CertFile:           strings.TrimSpace(c.OutboundTLS.CertFile),
			KeyFile:            strings.TrimSpace(c.OutboundTLS.KeyFile),
			CAFile:             strings.TrimSpace(c.OutboundTLS.CAFile),
			ServerName:         strings.TrimSpace(c.OutboundTLS.ServerName),
			InsecureSkipVerify: c.OutboundTLS.InsecureSkipVerify,
		})
	} else {
		core.WithOutboundTLSConfig(nil)
	}

	// Local gateway TLS (`tls:` section): encryption surface for SDK Providers dialing the agent's local listener.
	// TLS sits above TCP and below framing; the wire protocol is unaffected. Missing certificates fail at startup,
	// eliminating silent "configured but ineffective" downgrades (capability matrix batch E wiring).
	if c.TLS.Enabled {
		localTLS, err := tcp.BuildServerTLSConfig(
			strings.TrimSpace(c.TLS.CertFile),
			strings.TrimSpace(c.TLS.KeyFile),
			strings.TrimSpace(c.TLS.CAFile),
			c.TLS.InsecureSkipVerify,
		)
		if err != nil {
			return nil, "", nil, fmt.Errorf("agent local gateway tls: %w", err)
		}
		core.WithLocalTLSConfig(localTLS)
	}

	// Configure ops module if enabled
	if c.Ops != nil && c.Ops.Enabled {
		opsCfg := agentcore.DefaultOpsConfig()
		*opsCfg = *c.Ops
		opsCfg.Enabled = true
		if err := opsCfg.Validate(); err != nil {
			return nil, "", nil, fmt.Errorf("invalid ops config: %w", err)
		}
		core.WithOpsConfig(opsCfg)
		slog.Info("ops module enabled",
			"metrics_interval", opsCfg.MetricsInterval,
			"managed_processes", len(opsCfg.ManagedProcesses),
			"allow_restart", opsCfg.AllowRestart,
			"allow_exec", opsCfg.AllowExec,
			"allow_update", opsCfg.AllowUpdate,
		)
	}

	// Probe surface participation (presence of the `probe:` section = enabled): targets may be empty — empty static target set
	// = only DB targets derived by the server from db_sources.owner_agent_id (R4). Invalid
	// target declarations fail startup: silently not probing with bad observability config is more dangerous than an error.
	if c.Probe != nil {
		probeCfg := &agentcore.ProbeConfig{
			Targets:             c.Probe.Targets,
			MaxDetailsPerWindow: c.Probe.MaxDetailsPerWindow,
		}
		if err := core.WithProbeConfig(probeCfg); err != nil {
			return nil, "", nil, fmt.Errorf("agent probe config: %w", err)
		}
		slog.Info("probe face enabled", "static_targets", len(c.Probe.Targets))
	}

	// Function adapter plugins (`functions:` section, todo.md:35): explicitly declared plugin processes are
	// launched and registered by the host; scope validation is fail-closed in the assembly layer (functions inherit
	// the agent's game/env; plugins do not carry their own scope).
	if c.Functions != nil {
		if err := core.WithFunctionPlugins(c.Functions); err != nil {
			return nil, "", nil, fmt.Errorf("agent function plugins: %w", err)
		}
	}

	runErr := make(chan error, 1)
	go func() {
		if err := core.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			runErr <- err
		}
	}()

	return core, localAddr, runErr, nil
}

// buildAgentTelemetryConfig parses sidecar telemetry config (todo.md:31): service
// name defaults to croupier-agent, then the same OTEL_* env overrides and
// normalization as the server apply (master switch honors only the enabled field / OTEL_ENABLED / CROUPIER_TELEMETRY_ENABLED).
func buildAgentTelemetryConfig(c *AgentConfig) telemetry.TelemetryConfig {
	cfg := c.Telemetry
	if strings.TrimSpace(cfg.ServiceName) == "" {
		cfg.ServiceName = "croupier-agent"
	}
	return telemetry.MergeEnv(cfg)
}

// buildAgentRecorderConfig maps the existing telemetry block (game telemetry/analytics, todo.md:31)
// to the agent observability recorder config (OBS-AGENT-001). Same master switch, same collector endpoint:
// no metrics when enable_metrics is off (counters/histograms belong to the metrics surface); use_tls decides whether
// the exporter uses https or http.
func buildAgentRecorderConfig(tc telemetry.TelemetryConfig) otelrec.TelemetryConfig {
	serviceName := tc.ServiceName
	if strings.TrimSpace(serviceName) == "" {
		serviceName = "croupier-agent"
	}
	return otelrec.TelemetryConfig{
		Enabled:      tc.Enabled && tc.EnableMetrics,
		OTLPEndpoint: tc.CollectorURL,
		Insecure:     !tc.UseTLS,
		ServiceName:  serviceName,
	}
}

func resolveAgentID(configured string) string {
	if strings.TrimSpace(configured) != "" {
		return strings.TrimSpace(configured)
	}
	host, _ := os.Hostname()
	// os.Hostname is always non-empty for a runnable process (only pathological syscall failures hit the fallback);
	// the branch is unconstructible (coverage-exemptions.md cmd-6).
	if host == "" {
		host = "agent"
	}
	return fmt.Sprintf("%s-%d", host, time.Now().Unix())
}

// collectSystemLabels gathers system information as labels
func collectSystemLabels() map[string]string {
	labels := make(map[string]string)

	// OS
	labels["os"] = runtime.GOOS
	// CPU architecture
	labels["arch"] = runtime.GOARCH

	// Hostname
	if hostname, err := os.Hostname(); err == nil {
		labels["hostname"] = hostname
	}

	// Get the first non-loopback IP address
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, addr := range addrs {
			if ipnet, ok := addr.(*net.IPNet); ok && !ipnet.IP.IsLoopback() {
				if ipnet.IP.To4() != nil {
					labels["ip"] = ipnet.IP.String()
					break
				}
			}
		}
	}

	// CPU core count
	labels["cpu_count"] = fmt.Sprintf("%d", runtime.NumCPU())

	// Go version
	labels["go_version"] = runtime.Version()

	return labels
}
