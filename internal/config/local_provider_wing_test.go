// Coverage patrol round 18 (wt-api): the LocalEnabled normalization method in config.go
// (added by 964e40b, consumed by api/auth, zero coverage in this package) —
// nil -> true (enabled by default, disabling requires an explicit false), and explicit true/false pass through.
package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLocalProviderConfig_LocalEnabled(t *testing.T) {
	assert.True(t, LocalProviderConfig{}.LocalEnabled(), "nil 视为默认启用")

	enabled := true
	assert.True(t, LocalProviderConfig{Enabled: &enabled}.LocalEnabled())

	disabled := false
	assert.False(t, LocalProviderConfig{Enabled: &disabled}.LocalEnabled(),
		"停用必须显式 false（防 YAML 省略键误停本地登录）")
}
