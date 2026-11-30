package config

// AlertInboundConfig configures inbound alert webhooks (plugin-mechanism design §5.3/M3).
// Sources start as a closed set: alertmanager / generic; each source has its own secret and mapping.
type AlertInboundConfig struct {
	// Sources maps source name (closed set alertmanager/generic) to its config.
	Sources map[string]AlertInboundSourceConfig `json:"sources,omitempty" yaml:"sources,omitempty"`
}

// AlertInboundSourceConfig configures a single inbound source.
type AlertInboundSourceConfig struct {
	// SecretEnv names the env var holding the HMAC shared secret (credentials are
	// referenced via env vars, never stored in config files; empty = source disabled).
	SecretEnv string `json:"secretEnv,omitempty" yaml:"secretEnv,omitempty"`
	// LabelMapping maps alertmanager label keys -> envelope field names
	// (config-driven, not hardcoded vendor field names; generic sources use the
	// §5.2 envelope directly and do not need this mapping).
	LabelMapping map[string]string `json:"labelMapping,omitempty" yaml:"labelMapping,omitempty"`
}

// ExternalAPIConfig configures the external REST API (incident-reports §9).
type ExternalAPIConfig struct {
	// RateLimitPerMinute is the sliding-window limit bucketed by token name; <=0 uses the default 30.
	RateLimitPerMinute int `json:"rateLimitPerMinute,omitempty" yaml:"rateLimitPerMinute,omitempty"`
}
