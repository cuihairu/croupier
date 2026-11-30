package config

import (
	"github.com/cuihairu/croupier/core/healthprobe"
)

// ServerStatusConfig is the config for the server maintenance status provider (server-status-provider
// design §3.2). Zero config (default) = gate bypassed entirely, behavior unchanged.
type ServerStatusConfig struct {
	// Enabled defaults to false: off = gate bypassed entirely (report everything, behavior unchanged).
	Enabled bool `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	// Provider is the status source registry key (noop | atlas | http). Empty defaults to atlas (batch S4:
	// enabling a source needs zero config beyond providers.atlas.baseUrl); noop = no maintenance info,
	// gate passes through.
	Provider string `json:"provider,omitempty" yaml:"provider,omitempty"`
	// MatchBy is the server location match key (agentId | host | ip; defaults to agentId).
	MatchBy string `json:"matchBy,omitempty" yaml:"matchBy,omitempty"`
	// CacheTtlSeconds is the status query cache TTL in seconds; <=0 uses the default 60.
	CacheTtlSeconds int `json:"cacheTtlSeconds,omitempty" yaml:"cacheTtlSeconds,omitempty"`
	// Providers holds config specific to each status source implementation (key = registry key).
	Providers map[string]ServerStatusSourceConfig `json:"providers,omitempty" yaml:"providers,omitempty"`
}

// ServerStatusSourceConfig is the config specific to a single status source implementation.
type ServerStatusSourceConfig struct {
	// BaseURL is the status source service address (required for real sources like atlas).
	BaseURL string `json:"baseUrl,omitempty" yaml:"baseUrl,omitempty"`
	// TokenEnv is the name of the env var holding the API token (credentials via env var reference,
	// not stored in the config file -- same approach as herald tokenEnv).
	TokenEnv string `json:"tokenEnv,omitempty" yaml:"tokenEnv,omitempty"`
	// TimeoutMs is the per-query timeout in milliseconds; <=0 uses the implementation default 3000.
	TimeoutMs int `json:"timeoutMs,omitempty" yaml:"timeoutMs,omitempty"`
	// StatusPath is the status query path template (common for REST sources; atlas defaults to
	// /v1/discovery/servers/{id}, http defaults to empty = baseUrl is the endpoint;
	// the {id} placeholder is replaced by the path parameter).
	StatusPath string `json:"statusPath,omitempty" yaml:"statusPath,omitempty"`
	// MatchKey is the location parameter name (common for REST sources; defaults to agentId).
	MatchKey string `json:"matchKey,omitempty" yaml:"matchKey,omitempty"`
	// InMaintenanceStatus is the status enum value convention (common for REST sources): when the mapped
	// inMaintenance field is not a bool, compare against this string; atlas defaults to
	// "maintenance", http to "true".
	InMaintenanceStatus string `json:"inMaintenanceStatus,omitempty" yaml:"inMaintenanceStatus,omitempty"`
	// FieldMapping is the response field mapping (common for REST sources: contract field name -> status source JSON key;
	// config-driven, vendor field names are not hardcoded -- same approach as alertInbound labelMapping).
	FieldMapping map[string]string `json:"fieldMapping,omitempty" yaml:"fieldMapping,omitempty"`
}

// VaultConfig is the vault config (vault-provider design §3, todo 4249/4252).
// The master passphrase and credential values are not stored in the config file -- the passphrase comes
// from an env var (passphraseEnv), and env provider credentials use prefixed env vars.
type VaultConfig struct {
	// Enabled defaults to false: off = vault not assembled (ctx.Vault is nil), all integration points
	// keep their current behavior.
	Enabled bool `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	// Provider is the provider registry key (local | env). Empty defaults to local.
	Provider string `json:"provider,omitempty" yaml:"provider,omitempty"`
	// SessionTtlSeconds is the unlock session idle timeout in seconds (local; sliding renewal, <=0 uses
	// the implementation default 900).
	SessionTtlSeconds int `json:"sessionTtlSeconds,omitempty" yaml:"sessionTtlSeconds,omitempty"`
	// Providers holds config specific to each provider implementation (key = registry key, the one selected by
	// Providers[Provider] is assembled).
	Providers map[string]VaultSourceConfig `json:"providers,omitempty" yaml:"providers,omitempty"`
}

// ServerProbeConfig is the server `probe:` section (agent-health-recovery-review §4.2/
// §4.3): the target contract is shared with agent probe.targets (core/healthprobe.TargetConfig,
// all keys in lowerCamelCase). It only declares what to probe; thresholds/semantics/interval are given explicit
// defaults on the assembly side (failThreshold=3, recoverThreshold=1, semantics=readiness, interval=30s).
type ServerProbeConfig struct {
	// Targets is the target list; duplicate names or unknown types make the whole assembly fail (startup failure, same convention as agent).
	Targets []healthprobe.TargetConfig `json:"targets,omitempty" yaml:"targets,omitempty"`
	// MaxDetailsPerWindow is the cap on failure detail entries per target per incident window (<=0 uses default 10).
	MaxDetailsPerWindow int `json:"maxDetailsPerWindow,omitempty" yaml:"maxDetailsPerWindow,omitempty"`
}

// VaultSourceConfig is the config specific to a single provider implementation.
type VaultSourceConfig struct {
	// Path for local: encrypted storage file path (defaults to data/vault.json; directory 0700,
	// file 0600).
	Path string `json:"path,omitempty" yaml:"path,omitempty"`
	// PassphraseEnv for local: name of the env var holding the master passphrase (defaults to
	// CROUPIER_VAULT_PASSPHRASE; the passphrase is not written to the config file or logs).
	PassphraseEnv string `json:"passphraseEnv,omitempty" yaml:"passphraseEnv,omitempty"`
	// Prefix for env: env var name prefix (defaults to CROUPIER_VAULT_ENV_; credential path
	// smtp/password -> CROUPIER_VAULT_ENV_SMTP_PASSWORD).
	Prefix string `json:"prefix,omitempty" yaml:"prefix,omitempty"`
}
