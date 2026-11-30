package config

import (
	"github.com/cuihairu/croupier/internal/cli/common"
	"gopkg.in/yaml.v3"
)

type Config struct {
	Server        ServerConfig             `json:"server" yaml:"server"`
	Database      DatabaseConfig           `json:"database" yaml:"database"`
	Control       ControlConfig            `json:"control" yaml:"control"`
	Registry      RegistryConfig           `json:"registry" yaml:"registry"`
	Cluster       ClusterConfig            `json:"cluster" yaml:"cluster"`
	AgentDispatch AgentDispatchConfig      `json:"agentDispatch" yaml:"agentDispatch"`
	Auth          AuthConfig               `json:"auth" yaml:"auth"`
	Approval      ApprovalConfig           `json:"approval" yaml:"approval"`
	ExecutionLog  ExecutionLogConfig       `json:"executionLog" yaml:"executionLog"`
	TaskLog       TaskLogConfig            `json:"taskLog" yaml:"taskLog"`
	BootstrapData BootstrapDataConfig      `json:"bootstrapData" yaml:"bootstrapData"`
	Descriptors   DescriptorConfig         `json:"descriptors" yaml:"descriptors"`
	Schemas       SchemasConfig            `json:"schemas" yaml:"schemas"`
	Storage       StorageConfig            `json:"storage" yaml:"storage"`
	Cache         CacheConfig              `json:"cache" yaml:"cache"`
	Audit         AuditConfig              `json:"audit,omitempty" yaml:"audit,omitempty"`
	Logging       common.LogConfig         `json:"log,omitempty" yaml:"log"`
	Metrics       MetricsConfig            `json:"metrics" yaml:"metrics"`
	Telemetry     TelemetryConfig          `json:"telemetry" yaml:"telemetry"`
	Profiles      map[string]ProfileConfig `json:"profiles" yaml:"profiles"`
	SSE           SSEConfig                `json:"sse" yaml:"sse"`
	// Pages publish grading (T10/D5): whether composite saves skip human proposal review.
	Pages PagesConfig `json:"pages" yaml:"pages"`
	// OpenAPI upload pipeline guardrails (M6): large-document hint threshold (warn level, non-blocking).
	OpenAPI OpenAPIConfig `json:"openapi,omitempty" yaml:"openapi,omitempty"`
	// FeatureFlags switches optional product domains on/off at the control
	// plane (API routes + dashboard menus). Unset flags default to enabled;
	// only explicit `false` disables a domain. Data-plane components (agent,
	// analytics worker, ingest) are not governed by these flags.
	FeatureFlags FeatureFlagsConfig `json:"featureFlags,omitempty" yaml:"featureFlags,omitempty"`
	// Herald alert outlet (first built-in Outlet, plugin-mechanism design §5/M2):
	// alerts delivered via herald (courier-style, channels/recipients configured
	// there). Enabled defaults to false = plain croupier alert page, unchanged.
	Herald HeraldConfig `json:"herald,omitempty" yaml:"herald,omitempty"`
	// AlertInbound inbound-alert webhook (plugin-mechanism design §5.3/M3):
	// third-party alerts land in croupier's alert store. Per-source secretEnv
	// (env-var ref, like herald tokenEnv); alertmanager label -> envelope
	// field mapping is config-driven, not vendor-hardcoded.
	AlertInbound AlertInboundConfig `json:"alertInbound,omitempty" yaml:"alertInbound,omitempty"`
	// ExternalAPI external REST API (incident-reports §9): call-token auth
	// plus per-token-name rate limiting. rateLimitPerMinute defaults to 30.
	ExternalAPI ExternalAPIConfig `json:"externalAPI,omitempty" yaml:"externalAPI,omitempty"`
	// ServerStatus server maintenance-status provider (server-status-provider §3.2):
	// gate for abnormal agent health. Enabled defaults to false = gate bypassed;
	// provider defaults to noop (zero config = no behavior change, no outbound).
	ServerStatus ServerStatusConfig `json:"serverStatus,omitempty" yaml:"serverStatus,omitempty"`
	// Vault secret vault (vault-provider design §3): unified access to channel and
	// payment secrets, upstream and DB credentials. Enabled=false keeps current
	// behavior; switching providers only changes the provider key.
	Vault VaultConfig `json:"vault,omitempty" yaml:"vault,omitempty"`
	// Probe server-local probe (agent-health-recovery-review §4.2/§4.3, R3
	// server-side assembly): periodic probing of server-only ops-truth targets
	// shares the agent uplink Alert lifecycle for window events.
	// Empty section = not assembled.
	Probe ServerProbeConfig `json:"probe,omitempty" yaml:"probe,omitempty"`
	// Provision cloud-resource engine (OPS-001): terraform-exec drives
	// tofu/terraform with embedded provider templates. Enabled defaults to
	// false = not assembled (/ops/provision reports not configured).
	Provision ProvisionConfig `json:"provision,omitempty" yaml:"provision,omitempty"`
	// Backup data-plane backup (OPS-008) config: schedule.enabled defaults to
	// false (not assembled; periodic loop only on explicit true), interval 6h.
	Backup BackupConfig `json:"backup,omitempty" yaml:"backup,omitempty"`
	// Powerops remote power management (OPS power management): enabled
	// defaults to false = not assembled; /ops/power reports 503 powerops_not_configured.
	Powerops PoweropsConfig `json:"powerops,omitempty" yaml:"powerops,omitempty"`
	// Server metadata for registration
	Region string            `json:"region,omitempty" yaml:"region,omitempty"`
	Zone   string            `json:"zone,omitempty" yaml:"zone,omitempty"`
	Labels map[string]string `json:"labels,omitempty" yaml:"labels,omitempty"`
}

// Publish grading values (T10/D5).
const (
	// PublishReviewAuto publish on save: writes published_page_specs automatically
	// after a successful composite save, skipping human proposal acceptance.
	PublishReviewAuto = "auto"
	// PublishReviewRequired proposal -> human review -> publish (current chain).
	PublishReviewRequired = "required"
)

// Feature flag names. Keep in sync with web/src/access.ts.
const (
	FlagDev        = "dev"        // dev domain (defect tracking / task scheduling)
	FlagSupport    = "support"    // support domain (tickets / FAQ / feedback)
	FlagAnalytics  = "analytics"  // analytics domain
	FlagOps        = "ops"        // ops-center domain
	FlagExtensions = "extensions" // extensions-center domain
)

func (c *Config) UnmarshalYAML(value *yaml.Node) error {
	type plain Config
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}

	var compat struct {
		Server        ServerConfig        `yaml:"Server"`
		Control       ControlConfig       `yaml:"Control"`
		AgentDispatch AgentDispatchConfig `yaml:"AgentDispatch"`
		BootstrapData BootstrapDataConfig `yaml:"BootstrapData"`
		Logging       legacyLogConfig     `yaml:"Log"`
	}
	var canonical struct {
		Logging canonicalLogConfig `yaml:"log"`
	}
	if err := value.Decode(&compat); err != nil {
		return err
	}
	if err := value.Decode(&canonical); err != nil {
		return err
	}

	if isZeroServerConfig(decoded.Server) {
		decoded.Server = compat.Server
	}
	if isZeroControlConfig(decoded.Control) {
		decoded.Control = compat.Control
	}
	if isZeroAgentDispatchConfig(decoded.AgentDispatch) {
		decoded.AgentDispatch = compat.AgentDispatch
	}
	if isZeroBootstrapDataConfig(decoded.BootstrapData) {
		decoded.BootstrapData = compat.BootstrapData
	}
	if isZeroLogConfig(decoded.Logging) {
		switch {
		case !canonical.Logging.isZero():
			decoded.Logging = canonical.Logging.toCommon()
		case !compat.Logging.isZero():
			decoded.Logging = compat.Logging.toCommon()
		}
	}

	*c = Config(decoded)
	return nil
}

func isZeroServerConfig(cfg ServerConfig) bool {
	return cfg == (ServerConfig{})
}

func isZeroControlConfig(cfg ControlConfig) bool {
	// ControlConfig has slices (AllowedGameEnvs), so check zero field-by-field.
	return cfg.Transport == "" && cfg.Addr == "" && cfg.IPCAddr == "" &&
		cfg.Cert == "" && cfg.Key == "" && cfg.CA == "" && !cfg.RequireAuth &&
		len(cfg.AllowedGameEnvs) == 0
}

func isZeroAgentDispatchConfig(cfg AgentDispatchConfig) bool {
	return cfg == (AgentDispatchConfig{})
}

func isZeroBootstrapDataConfig(cfg BootstrapDataConfig) bool {
	return cfg == (BootstrapDataConfig{})
}

func isZeroTLSClientConfig(cfg TLSClientConfig) bool {
	return cfg == (TLSClientConfig{})
}

func isZeroLogConfig(cfg common.LogConfig) bool {
	return cfg == (common.LogConfig{})
}

type canonicalLogConfig struct {
	Level      string `yaml:"level,omitempty"`
	Format     string `yaml:"format,omitempty"`
	Output     string `yaml:"output,omitempty"`
	File       string `yaml:"file,omitempty"`
	MaxSize    int    `yaml:"maxSize,omitempty"`
	MaxBackups int    `yaml:"maxBackups,omitempty"`
	MaxAge     int    `yaml:"maxAge,omitempty"`
	Compress   bool   `yaml:"compress,omitempty"`
}

func (c canonicalLogConfig) isZero() bool {
	return c == (canonicalLogConfig{})
}

func (c canonicalLogConfig) toCommon() common.LogConfig {
	return common.LogConfig{
		Level:      c.Level,
		Format:     c.Format,
		Output:     c.Output,
		File:       c.File,
		MaxSize:    c.MaxSize,
		MaxBackups: c.MaxBackups,
		MaxAge:     c.MaxAge,
		Compress:   c.Compress,
	}
}

type legacyLogConfig struct {
	Level      string `yaml:"Level,omitempty"`
	Format     string `yaml:"Format,omitempty"`
	Output     string `yaml:"Output,omitempty"`
	File       string `yaml:"File,omitempty"`
	MaxSize    int    `yaml:"MaxSize,omitempty"`
	MaxBackups int    `yaml:"MaxBackups,omitempty"`
	MaxAge     int    `yaml:"MaxAge,omitempty"`
	Compress   bool   `yaml:"Compress,omitempty"`
}

func (c legacyLogConfig) isZero() bool {
	return c == (legacyLogConfig{})
}

func (c legacyLogConfig) toCommon() common.LogConfig {
	return common.LogConfig{
		Level:      c.Level,
		Format:     c.Format,
		Output:     c.Output,
		File:       c.File,
		MaxSize:    c.MaxSize,
		MaxBackups: c.MaxBackups,
		MaxAge:     c.MaxAge,
		Compress:   c.Compress,
	}
}
