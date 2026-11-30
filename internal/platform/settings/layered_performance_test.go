package settings

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPerformanceSettings_DefaultsAndL3 performance-settings snapshot: all
// defaults are 0 (disabled); after an L3 override, both value and source update
// in sync (OPEN-ISSUES #53).
func TestPerformanceSettings_DefaultsAndL3(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	snap := l.PerformanceSettings()
	assert.Equal(t, 0, snap.MaxCpuPct)
	assert.Equal(t, 0, snap.MaxConcurrent)
	assert.Equal(t, int64(0), snap.CacheSize)
	assert.Equal(t, "default", snap.Sources["maxCpuPct"])

	set := func(key string, raw string) {
		require.NoError(t, store.Set(context.Background(), key, json.RawMessage(raw), "tester"))
	}
	set(KeyPerfMaxCpuPct, `85`)
	set(KeyPerfCacheSize, `268435456`)
	set(KeyPerfMaxThreadCount, `"16"`) // tolerate string-encoded numbers
	l.Reload(context.Background(), store)

	snap = l.PerformanceSettings()
	assert.Equal(t, 85, snap.MaxCpuPct)
	assert.Equal(t, "database", snap.Sources["maxCpuPct"])
	assert.Equal(t, int64(268435456), snap.CacheSize)
	assert.Equal(t, 16, snap.MaxThreadCount)
	assert.Equal(t, "default", snap.Sources["maxDiskPct"], "未覆盖键仍标 default")
}

// TestPerformanceSettings_IntSafeOverflow integer narrowing boundary: when a
// configured value is outside the int32 range, fall back to the default 0 (no
// silent truncation — on 32-bit platforms int(v) wraps around; this anchors
// the behavior fixed by CodeQL go/incorrect-integer-conversion); values within
// the int32 range are preserved.
func TestPerformanceSettings_IntSafeOverflow(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	set := func(key string, raw string) {
		require.NoError(t, store.Set(context.Background(), key, json.RawMessage(raw), "tester"))
	}
	set(KeyPerfMaxCpuPct, `8589934592`)      // 2^33: inside int64, outside int32 → fall back to 0
	set(KeyPerfMaxMemoryPct, `-2147483649`)  // negative overflow (1 below the int32 lower bound) → fall back to 0
	set(KeyPerfMaxThreadCount, `2147483647`) // int32 upper bound → value preserved
	l.Reload(context.Background(), store)

	snap := l.PerformanceSettings()
	assert.Equal(t, 0, snap.MaxCpuPct, "超 int32 的配置回退默认，不截断")
	assert.Equal(t, 0, snap.MaxMemoryPct, "负向越界同样回退默认")
	assert.Equal(t, 2147483647, snap.MaxThreadCount)
	assert.Equal(t, "database", snap.Sources["maxCpuPct"], "来源仍标 database（值来自库、被收窄）")
}
