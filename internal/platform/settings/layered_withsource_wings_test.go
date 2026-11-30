package settings

// Coverage sweep round 12 (wt-api): closing the last 7 branches in
// layered.go — 2 in getBoolWithSource (the parse-failure wing for non-bool
// L3 raw values and the L2-hit wing) and 5 in getIntWithSource (the invalid
// key/nil receiver wing, the parse-failure wing where raw is neither a
// number nor a numeric string, and the L2-hit wing).
// Note on the L2-hit wing: resolveL2 currently only produces strings and
// boolean keys in five domains; there is no producer for integer keys —
// the getIntWithSource L2 wing locks down the layer contract via a white-box
// direct construction (the behavior is already fixed for when L2 produces
// integer keys in the future); the getBoolWithSource L2 wing is reached
// through real production by ConfigInput.FeatureFlags.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetBoolWithSource_Wings(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{
		FeatureFlags: map[string]bool{"dev": false},
	}, store)

	// L2 hit: features.dev reaches L2 via ConfigInput, parses as bool → config source
	v, src, found := l.getBoolWithSource(featureKey("dev"), true)
	assert.False(t, v, "L2 显式 false 应压过默认值")
	assert.Equal(t, "config", src)
	assert.True(t, found)

	// Non-bool L3 raw (string form) → parse-failure wing; no L2 value for
	// this key → falls back to default.
	require.NoError(t, store.Set(context.Background(), KeySecurityMFARequired, json.RawMessage(`"yes"`), "t"))
	l.Reload(context.Background(), store)
	v, src, found = l.getBoolWithSource(KeySecurityMFARequired, false)
	assert.False(t, v)
	assert.Equal(t, "default", src)
	assert.False(t, found)
}

func TestGetIntWithSource_Wings(t *testing.T) {
	resetForTest()
	store := newStore(t)
	l := InitLayered(context.Background(), &ConfigInput{}, store)

	// Invalid key → (def, "default").
	n, src := l.getIntWithSource("bogus.key", 7)
	assert.Equal(t, int64(7), n)
	assert.Equal(t, "default", src)

	// L3 raw is neither a number nor a numeric string (bool form; both
	// Unmarshal steps fail) → falls back to default.
	require.NoError(t, store.Set(context.Background(), KeyPerfMaxCpuPct, json.RawMessage(`true`), "t"))
	l.Reload(context.Background(), store)
	n, src = l.getIntWithSource(KeyPerfMaxCpuPct, 33)
	assert.Equal(t, int64(33), n)
	assert.Equal(t, "default", src)

	// L2 hit (white-box direct construction: resolveL2 has no producer for
	// integer keys yet, so this locks down the layer contract).
	direct := &Layered{l2Values: map[string]json.RawMessage{
		KeyPerfMaxCpuPct: json.RawMessage(`42`),
	}}
	n, src = direct.getIntWithSource(KeyPerfMaxCpuPct, 0)
	assert.Equal(t, int64(42), n)
	assert.Equal(t, "config", src)
}
