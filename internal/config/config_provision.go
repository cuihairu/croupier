package config

import (
	"time"
)

// HeraldConfig is the herald alert outlet integration config (plugin-mechanism design §5/M2).
// Courier-style integration: croupier only emits events; channels/recipients are configured on the herald side.
type HeraldConfig struct {
	// Enabled defaults to false: off = pure croupier alerts page, behavior unchanged.
	Enabled bool `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	// BaseURL is the herald service address (e.g. http://herald:8080).
	BaseURL string `json:"baseUrl,omitempty" yaml:"baseUrl,omitempty"`
	// App is the app namespace on the herald side (herald config seed name, defaults to croupier).
	App string `json:"app,omitempty" yaml:"app,omitempty"`
	// TokenEnv is the name of the env var holding the trigger token (defaults to HERALD_TRIGGER_TOKEN):
	// credentials go via env var reference, not into the config file.
	TokenEnv string `json:"tokenEnv,omitempty" yaml:"tokenEnv,omitempty"`
	// Target is the default audience ref (defaults to group:gm-ops, resolved by herald to a group/on-call schedule).
	Target string `json:"target,omitempty" yaml:"target,omitempty"`
}

// ProvisionConfig is the cloud resource provisioning engine config (OPS-001). Cloud provider credentials are not
// stored in config: they go through their own env vars (ALICLOUD_ACCESS_KEY_ID / TENCENTCLOUD_SECRET_ID /
// AWS_ACCESS_KEY_ID / HCLOUD_TOKEN); the agent registration bootstrap token goes through the
// BootstrapTokenEnv env var reference. This section only holds driver and topology parameters.
type ProvisionConfig struct {
	// Enabled defaults to false: do not assemble the provisioning engine.
	Enabled bool `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	// Approval is the network-level approval mode (OPS-003 dual approval modes): auto = individual pass-through (default),
	// workflow = team scale-up/destroy request (create -> approve -> execute, audit trail).
	Approval string `json:"approval,omitempty" yaml:"approval,omitempty"`
	// BinaryPath is the tofu/terraform binary path (defaults to tofu).
	BinaryPath string `json:"binaryPath,omitempty" yaml:"binaryPath,omitempty"`
	// WorkDir is the root of the terraform working dir for each provisioning run (defaults to data/provision).
	WorkDir string `json:"workDir,omitempty" yaml:"workDir,omitempty"`
	// HubAddr is the agent dial-in address host:port (injected into cloud-init user_data).
	HubAddr string `json:"hubAddr,omitempty" yaml:"hubAddr,omitempty"`
	// BootstrapTokenEnv is the env var name holding the agent registration token (defaults to
	// CROUPIER_PROVISION_TOKEN; empty = not configured, provisioning requests are rejected).
	BootstrapTokenEnv string `json:"bootstrapTokenEnv,omitempty" yaml:"bootstrapTokenEnv,omitempty"`
	// AgentInstallURL is the agent install script URL (injected via cloud-init; empty = write config only, no install).
	AgentInstallURL string `json:"agentInstallUrl,omitempty" yaml:"agentInstallUrl,omitempty"`
	// RegisterTimeoutSec is the timeout waiting for self-registration (seconds, defaults to 300).
	RegisterTimeoutSec int `json:"registerTimeoutSec,omitempty" yaml:"registerTimeoutSec,omitempty"`
}

// ProvisionApprovalAuto / ProvisionApprovalWorkflow are the provisioning network-level approval mode values.
const (
	// ProvisionApprovalAuto is individual pass-through: scale-up/destroy runs directly (default).
	ProvisionApprovalAuto = "auto"
	// ProvisionApprovalWorkflow is team request: scale-up/destroy creates an approval record,
	// executed after approval.
	ProvisionApprovalWorkflow = "workflow"
)

// EffectiveApproval returns the network-level approval mode, defaulting to auto when empty.
func (c ProvisionConfig) EffectiveApproval() string {
	if c.Approval == ProvisionApprovalWorkflow {
		return ProvisionApprovalWorkflow
	}
	return ProvisionApprovalAuto
}

// EffectiveBinaryPath returns the binary path, defaulting to tofu when empty.
func (c ProvisionConfig) EffectiveBinaryPath() string {
	if c.BinaryPath != "" {
		return c.BinaryPath
	}
	return "tofu"
}

// EffectiveWorkDir returns the working directory root, defaulting to data/provision when empty.
func (c ProvisionConfig) EffectiveWorkDir() string {
	if c.WorkDir != "" {
		return c.WorkDir
	}
	return "data/provision"
}

// EffectiveBootstrapTokenEnv returns the token env var name, using the default when empty.
func (c ProvisionConfig) EffectiveBootstrapTokenEnv() string {
	if c.BootstrapTokenEnv != "" {
		return c.BootstrapTokenEnv
	}
	return "CROUPIER_PROVISION_TOKEN"
}

// EffectiveRegisterTimeout returns the self-registration wait timeout (seconds, defaults to 300).
func (c ProvisionConfig) EffectiveRegisterTimeout() time.Duration {
	if c.RegisterTimeoutSec > 0 {
		return time.Duration(c.RegisterTimeoutSec) * time.Second
	}
	return 300 * time.Second
}
