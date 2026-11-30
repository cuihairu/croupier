package server

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/cuihairu/croupier/internal/common/labels"
)

// Agent registration self-reported system labels (os/arch/hostname/ip) must survive: after
// the LB every /ops/nodes source IP is the LB address, so labels are what distinguish agents.
// Cap count and length to prevent oversized label sets on the registration path.
func TestSanitizeAgentLabels(t *testing.T) {
	t.Run("nil 与空输入返回空 map", func(t *testing.T) {
		assert.Empty(t, sanitizeAgentLabels(nil))
		assert.Empty(t, sanitizeAgentLabels(map[string]string{}))
	})

	t.Run("保留正常系统标签", func(t *testing.T) {
		out := sanitizeAgentLabels(map[string]string{
			"os": "linux", "arch": "amd64", "hostname": "agent-1", "ip": "172.18.0.5",
		})
		assert.Equal(t, map[string]string{
			"os": "linux", "arch": "amd64", "hostname": "agent-1", "ip": "172.18.0.5",
		}, out)
	})

	t.Run("丢弃空键与空值", func(t *testing.T) {
		out := sanitizeAgentLabels(map[string]string{"": "v", "k": "", "  ": "v"})
		assert.Empty(t, out)
	})

	t.Run("超长值截断且键数封顶", func(t *testing.T) {
		long := strings.Repeat("x", 500)
		out := sanitizeAgentLabels(map[string]string{"big": long})
		assert.Len(t, out["big"], 256)

		many := map[string]string{}
		for i := 0; i < 50; i++ {
			many["k"+string(rune('a'+i%26))+string(rune('0'+i/26))] = "v"
		}
		assert.Len(t, sanitizeAgentLabels(many), 32)
	})

	t.Run("超长键丢弃", func(t *testing.T) {
		out := sanitizeAgentLabels(map[string]string{strings.Repeat("k", 100): "v"})
		assert.Empty(t, out)
	})

	// Platform contract keys (the self-reported running-binary fingerprint, sole data source
	// of the system-info persistent anchor) are exempt from the count cap: random map iteration
	// would silently drop the anchor by luck; the cap bounds user labels, the platform key is free.
	t.Run("平台契约键豁免限额不被丢弃", func(t *testing.T) {
		many := map[string]string{}
		for i := 0; i < 50; i++ {
			many["k"+string(rune('a'+i%26))+string(rune('0'+i/26))] = "v"
		}
		many[labels.AgentBinarySHA256] = "fp-anchor"
		out := sanitizeAgentLabels(many)
		assert.Equal(t, "fp-anchor", out[labels.AgentBinarySHA256])
		assert.Len(t, out, 33) // 32 user labels + 1 platform key
	})

	t.Run("平台契约键空值不入集合", func(t *testing.T) {
		many := map[string]string{}
		for i := 0; i < 50; i++ {
			many["k"+string(rune('a'+i%26))+string(rune('0'+i/26))] = "v"
		}
		many[labels.AgentBinarySHA256] = "   "
		out := sanitizeAgentLabels(many)
		_, ok := out[labels.AgentBinarySHA256]
		assert.False(t, ok)
		assert.Len(t, out, 32)
	})

	t.Run("平台契约键超长值截断后仍保留", func(t *testing.T) {
		out := sanitizeAgentLabels(map[string]string{
			labels.AgentBinarySHA256: strings.Repeat("f", 500),
		})
		assert.Len(t, out[labels.AgentBinarySHA256], 256)
	})
}
