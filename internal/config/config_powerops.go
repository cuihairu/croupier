package config

// PoweropsConfig is the remote machine power lifecycle (OPS power
// management, docs/design/ops-power-management.md). enabled=false (default)
// means the orchestrator is not wired and /ops/power endpoints honestly
// report 503 powerops_not_configured.
type PoweropsConfig struct {
	// Enabled defaults to false: the power orchestrator is not wired.
	Enabled bool `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	// IPMI uses ipmitool by default; if the binary is missing the provider is not
	// wired (reported at submission time rather than failing after approval).
	IPMI PoweropsIPMIConfig `json:"ipmi,omitempty" yaml:"ipmi,omitempty"`
	// Cloud is the command template layer (design §9): per-action command lines with {instanceRef} placeholders.
	Cloud PoweropsCloudConfig `json:"cloud,omitempty" yaml:"cloud,omitempty"`
	// VerifyTimeoutMs is the state verification window (ms, default 120000).
	VerifyTimeoutMs int `json:"verifyTimeoutMs,omitempty" yaml:"verifyTimeoutMs,omitempty"`
	// VerifyIntervalMs is the poll interval (ms, default 2000).
	VerifyIntervalMs int `json:"verifyIntervalMs,omitempty" yaml:"verifyIntervalMs,omitempty"`
	// ActionTimeoutMs caps a provider action call incl. status query (ms, default
	// 30000): on timeout the machine is marked failed and processing continues, so
	// a never-returning provider cannot block request convergence (PWR-002).
	ActionTimeoutMs int `json:"actionTimeoutMs,omitempty" yaml:"actionTimeoutMs,omitempty"`
	// RequestTimeoutMs caps the whole request (actions + state verification) (ms,
	// default 300000): on timeout it reaches a terminal state instead of hanging.
	RequestTimeoutMs int `json:"requestTimeoutMs,omitempty" yaml:"requestTimeoutMs,omitempty"`
}

// PoweropsIPMIConfig is the ipmitool wrapper config. Password lives in the
// named environment variable (provision bootstrap-token pattern) — committed
// config carries the name, never the secret.
type PoweropsIPMIConfig struct {
	// BinaryPath defaults to ipmitool.
	BinaryPath string `json:"binaryPath,omitempty" yaml:"binaryPath,omitempty"`
	// User is the BMC username (may be empty: some management-network BMCs need no auth).
	User string `json:"user,omitempty" yaml:"user,omitempty"`
	// PasswordEnv is the name of the env var holding the BMC password (may be empty).
	PasswordEnv string `json:"passwordEnv,omitempty" yaml:"passwordEnv,omitempty"`
	// ExtraArgs are appended before the chassis subcommand (e.g. -I lanplus).
	ExtraArgs []string `json:"extraArgs,omitempty" yaml:"extraArgs,omitempty"`
}

// PoweropsCloudConfig maps actions to provider CLI command templates; the
// {instanceRef} placeholder is replaced per machine.
type PoweropsCloudConfig struct {
	PowerOnCmd  string `json:"powerOnCmd,omitempty" yaml:"powerOnCmd,omitempty"`
	PowerOffCmd string `json:"powerOffCmd,omitempty" yaml:"powerOffCmd,omitempty"`
	ForceOffCmd string `json:"forceOffCmd,omitempty" yaml:"forceOffCmd,omitempty"`
	RebootCmd   string `json:"rebootCmd,omitempty" yaml:"rebootCmd,omitempty"`
	StatusCmd   string `json:"statusCmd,omitempty" yaml:"statusCmd,omitempty"`
}

// EffectiveVerifyTimeout defaults to 120s.
func (c PoweropsConfig) EffectiveVerifyTimeout() int {
	if c.VerifyTimeoutMs > 0 {
		return c.VerifyTimeoutMs
	}
	return 120000
}

// EffectiveVerifyInterval defaults to 2s.
func (c PoweropsConfig) EffectiveVerifyInterval() int {
	if c.VerifyIntervalMs > 0 {
		return c.VerifyIntervalMs
	}
	return 2000
}

// EffectiveActionTimeout defaults to 30s.
func (c PoweropsConfig) EffectiveActionTimeout() int {
	if c.ActionTimeoutMs > 0 {
		return c.ActionTimeoutMs
	}
	return 30000
}

// EffectiveRequestTimeout defaults to 5m.
func (c PoweropsConfig) EffectiveRequestTimeout() int {
	if c.RequestTimeoutMs > 0 {
		return c.RequestTimeoutMs
	}
	return 300000
}
