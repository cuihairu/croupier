package registry

// Coverage audit follow-up tests (store_metadata.go 97.3%, 4 blocks): the
// "equal set size but different content" branch of provider metadata delta
// detection, the prev duplicate dedup in stale service collection, the env
// filter branch of the in-memory aggregate, and the instance-count
// descending comparison branch of option grouping.
// Same-package tests (operate on the unexported agents field and the
// unexported metaKeyValueCount type); do not import internal/model (existing
// package boundary rule).

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Even when sets are equal in size, compare per ID: differing IDs (the !ok
// branch) or a different key count for the same ID (the len branch) must both
// be treated as "changed", otherwise repeated registration would miss the DB
// write.
func TestProviderMetadataDelta_EqualSizeContentDrift(t *testing.T) {
	prev := []ProviderSession{
		{ProviderID: "svc-a", Metadata: map[string]string{"k1": "v1"}},
	}
	cur := []ProviderSession{
		{ProviderID: "svc-b", Metadata: map[string]string{"k1": "v1"}},
	}
	assert.True(t, providerMetadataDelta(prev, cur), "等长但 ID 集合不同应为增量")

	cur = []ProviderSession{
		{ProviderID: "svc-a", Metadata: map[string]string{"k1": "v1", "k2": "v2"}},
	}
	assert.True(t, providerMetadataDelta(prev, cur), "同 ID 键数变化应为增量")

	same := []ProviderSession{{ProviderID: "svc-a", Metadata: map[string]string{"k1": "v1"}}}
	assert.False(t, providerMetadataDelta(same, same), "完全一致应判无增量（跳过写放大）")
}

// A vanished service that appears repeatedly in prev is collected only once (the seen dedup branch).
func TestStaleServiceIDs_DedupsPrevDuplicates(t *testing.T) {
	prev := []ProviderSession{
		{ProviderID: "svc-a"},
		{ProviderID: "svc-a"}, // duplicate-registration shape: the same service appears twice
		{ProviderID: "svc-b"},
	}
	cur := []ProviderSession{{ProviderID: "svc-b"}}

	gone := staleServiceIDs(prev, cur)
	require.Len(t, gone, 1, "重复的消失 service 只删一次: %v", gone)
	assert.Equal(t, "svc-a", gone[0])
}

// Env filter branch of the DB-less in-memory aggregate: snapshots from another env must not leak into the current scope's aggregate.
func TestProviderMetaOptions_MemoryAggregateEnvFilter(t *testing.T) {
	store := &Store{agents: map[string]*AgentSession{
		"agent-dev": {AgentID: "agent-dev", GameID: "game-a", Env: "dev",
			Providers: []ProviderSession{{ProviderID: "svc-dev", Metadata: map[string]string{"region": "cn"}}}},
		"agent-prod": {AgentID: "agent-prod", GameID: "game-a", Env: "prod",
			Providers: []ProviderSession{{ProviderID: "svc-prod", Metadata: map[string]string{"region": "us"}}}},
	}}

	items := store.ProviderMetaOptions("game-a", "dev")
	require.Len(t, items, 1, "prod 快照被 env 过滤后仅剩 dev: %+v", items)
	require.Len(t, items[0].Values, 1)
	assert.Equal(t, "region", items[0].Key)
	assert.Equal(t, "cn", items[0].Values[0].Value)
	assert.Equal(t, 1, items[0].Values[0].Count)
}

// Option grouping: values within a key are sorted by instance count descending (3>2>1); ties are ordered by value lexicographically.
func TestGroupMetaOptions_SortsValuesByCountDesc(t *testing.T) {
	rows := []metaKeyValueCount{
		{key: "region", value: "rare", count: 1},
		{key: "region", value: "major", count: 3},
		{key: "lang", value: "go", count: 5},
		{key: "region", value: "mid", count: 2},
	}
	items := groupMetaOptions(rows)
	require.Len(t, items, 2)
	assert.Equal(t, "lang", items[0].Key, "键按字典序")
	assert.Equal(t, "region", items[1].Key)

	values := items[1].Values
	require.Len(t, values, 3)
	assert.Equal(t, []string{"major", "mid", "rare"},
		[]string{values[0].Value, values[1].Value, values[2].Value}, "实例数降序")
	assert.Equal(t, []int{3, 2, 1}, []int{values[0].Count, values[1].Count, values[2].Count})
}
