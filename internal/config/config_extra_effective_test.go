package config

// Additional tests for config.go: both arms of the Effective* accessors for ProvisionConfig
// / TaskLogConfig / ClusterConfig, plus ValidateInterconnectTLS's missing file + skip-validation
// accumulate arm (previously these accessors had no test references, only the default side was covered indirectly).
//
// Honest skips: none - all pure construction/conditional branches, directly testable.

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestEffectiveBinaryPathBothArms(t *testing.T) {
	require.Equal(t, "tofu", (ProvisionConfig{}).EffectiveBinaryPath())
	require.Equal(t, "/opt/custom/opentofu",
		(ProvisionConfig{BinaryPath: "/opt/custom/opentofu"}).EffectiveBinaryPath())
}

func TestEffectiveWorkDirBothArms(t *testing.T) {
	require.Equal(t, "data/provision", (ProvisionConfig{}).EffectiveWorkDir())
	require.Equal(t, "/srv/provision", (ProvisionConfig{WorkDir: "/srv/provision"}).EffectiveWorkDir())
}

func TestEffectiveBootstrapTokenEnvBothArms(t *testing.T) {
	require.Equal(t, "CROUPIER_PROVISION_TOKEN", (ProvisionConfig{}).EffectiveBootstrapTokenEnv())
	require.Equal(t, "MY_TOKEN_VAR",
		(ProvisionConfig{BootstrapTokenEnv: "MY_TOKEN_VAR"}).EffectiveBootstrapTokenEnv())
}

func TestEffectiveRegisterTimeoutBothArms(t *testing.T) {
	require.Equal(t, 300*time.Second, (ProvisionConfig{}).EffectiveRegisterTimeout())
	require.Equal(t, 90*time.Second,
		(ProvisionConfig{RegisterTimeoutSec: 90}).EffectiveRegisterTimeout())
}

func TestEffectiveReaperTimeoutArms(t *testing.T) {
	require.Equal(t, 5*time.Minute, (TaskLogConfig{}).EffectiveReaperTimeout())
	require.Equal(t, 5*time.Minute,
		(TaskLogConfig{ReaperTimeout: "not-a-duration"}).EffectiveReaperTimeout())
	require.Equal(t, 5*time.Minute,
		(TaskLogConfig{ReaperTimeout: "0s"}).EffectiveReaperTimeout())
	require.Equal(t, 2*time.Minute,
		(TaskLogConfig{ReaperTimeout: "2m"}).EffectiveReaperTimeout())
	// whitespace input: TrimSpace normalization then parse.
	require.Equal(t, 3*time.Minute,
		(TaskLogConfig{ReaperTimeout: " 3m "}).EffectiveReaperTimeout())
}

// ValidateInterconnectTLS missing cert file + skip-validation accumulate arm:
// interconnectTls explicitly enabled=true (true branch) but cert/key/ca all empty, and
// insecureSkipVerify=true - diagnostics must list missing files and the skip switch together
// (previous cases covered only enabled=false and complete-cert arms).
func TestValidateInterconnectTLS_MissingFilesAndSkipVerifyAccumulate(t *testing.T) {
	var cfg Config
	require.NoError(t, yaml.Unmarshal([]byte(`
cluster:
  enabled: true
  interconnectTls:
    enabled: true
    insecureSkipVerify: true
`), &cfg))

	err := cfg.Cluster.ValidateInterconnectTLS()
	require.Error(t, err)
	msg := err.Error()
	require.Contains(t, msg, "missing certFile/keyFile/caFile")
	require.Contains(t, msg, "interconnectTls.insecureSkipVerify=true")
	require.NotContains(t, msg, "insecureSkipTls=true")
}
