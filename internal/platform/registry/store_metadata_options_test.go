package registry_test

// #11 regression: provider metadata EAV persistence + deduplicated key/value
// aggregation. Metadata used to be memory-only (lost on restart); these tests
// cover: persisting the registration projection, querying aggregation after a
// restart (new Store on the same DB), cleanup of gone service rows, value
// overwrite updates, scope isolation, and the DB-less live-session aggregation
// fallback path.

import (
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	registry "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/testdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newMetadataTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/meta.db"), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, db.AutoMigrate(
		&registry.AgentSessionDB{},
		&model.ProviderMetadata{},
	))
	return db
}

func metaOptionValues(items []registry.ProviderMetaKeyOption, key string) []registry.ProviderMetaValueOption {
	for _, item := range items {
		if item.Key == key {
			return item.Values
		}
	}
	return nil
}

func TestProviderMetadataRefreshPersistsAcrossRestart(t *testing.T) {
	db := newMetadataTestDB(t)
	store := registry.NewStoreWithDB(db)

	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID: "agent-1",
		GameID:  "game-a",
		Env:     "dev",
		Providers: []registry.ProviderSession{
			{ProviderID: "svc-1", Metadata: map[string]string{"serverId": "s-1", "region": "cn"}},
			{ProviderID: "svc-2", Metadata: map[string]string{"serverId": "s-1"}},
		},
	}))

	// Simulate a server restart: new Store on the same DB, in-memory sessions empty.
	restarted := registry.NewStoreWithDB(db)
	items := restarted.ProviderMetaOptions("game-a", "dev")
	require.NotEmpty(t, items, "options must survive restart via EAV table")

	serverID := metaOptionValues(items, "serverId")
	require.Len(t, serverID, 1)
	assert.Equal(t, "s-1", serverID[0].Value)
	// Two instances report the same serverId → distinct service_id count is 2.
	assert.Equal(t, 2, serverID[0].Count)

	region := metaOptionValues(items, "region")
	require.Len(t, region, 1)
	assert.Equal(t, "cn", region[0].Value)
	assert.Equal(t, 1, region[0].Count)
}

func TestProviderMetadataRefreshUpdatesValuesAndCleansGoneServices(t *testing.T) {
	db := newMetadataTestDB(t)
	store := registry.NewStoreWithDB(db)

	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID: "agent-1",
		GameID:  "game-a",
		Env:     "dev",
		Providers: []registry.ProviderSession{
			{ProviderID: "svc-1", Metadata: map[string]string{"serverId": "old-1"}},
			{ProviderID: "svc-gone", Metadata: map[string]string{"serverId": "gone"}},
		},
	}))

	// Second registration: svc-1 changes value, svc-gone disappears, svc-new appears.
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID: "agent-1",
		GameID:  "game-a",
		Env:     "dev",
		Providers: []registry.ProviderSession{
			{ProviderID: "svc-1", Metadata: map[string]string{"serverId": "new-1"}},
			{ProviderID: "svc-new", Metadata: map[string]string{"serverId": "old-1"}},
		},
	}))

	items := store.ProviderMetaOptions("game-a", "dev")
	serverID := metaOptionValues(items, "serverId")
	require.Len(t, serverID, 2, "values should collapse to new-1/old-1 after refresh")
	assert.Equal(t, "new-1", serverID[0].Value)
	assert.Equal(t, "old-1", serverID[1].Value)

	// svc-gone rows must be cleaned up: no lingering "gone" value under any key.
	for _, item := range items {
		for _, v := range item.Values {
			assert.NotEqual(t, "gone", v.Value, "removed service row must be deleted")
		}
	}
}

func TestProviderMetadataOptionsScopeIsolation(t *testing.T) {
	db := newMetadataTestDB(t)
	store := registry.NewStoreWithDB(db)

	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID:   "agent-a",
		GameID:    "game-a",
		Env:       "dev",
		Providers: []registry.ProviderSession{{ProviderID: "svc-a", Metadata: map[string]string{"serverId": "s-a"}}},
	}))
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID:   "agent-b",
		GameID:    "game-b",
		Env:       "prod",
		Providers: []registry.ProviderSession{{ProviderID: "svc-b", Metadata: map[string]string{"serverId": "s-b"}}},
	}))

	aItems := store.ProviderMetaOptions("game-a", "dev")
	require.Len(t, metaOptionValues(aItems, "serverId"), 1)
	assert.Equal(t, "s-a", metaOptionValues(aItems, "serverId")[0].Value)

	bItems := store.ProviderMetaOptions("game-b", "prod")
	assert.Equal(t, "s-b", metaOptionValues(bItems, "serverId")[0].Value)

	// No scope → full aggregation (summed across scopes).
	all := store.ProviderMetaOptions("", "")
	assert.Len(t, metaOptionValues(all, "serverId"), 2)
}

func TestProviderMetadataDBLessFallsBackToLiveSessions(t *testing.T) {
	store := registry.NewStore()
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID:   "agent-a",
		GameID:    "game-a",
		Env:       "dev",
		Providers: []registry.ProviderSession{{ProviderID: "svc-a", Metadata: map[string]string{"serverId": "s-a"}}},
	}))

	items := store.ProviderMetaOptions("game-a", "dev")
	serverID := metaOptionValues(items, "serverId")
	require.Len(t, serverID, 1)
	assert.Equal(t, "s-a", serverID[0].Value)

	// The other scope must not leak.
	assert.Empty(t, metaOptionValues(store.ProviderMetaOptions("game-b", "dev"), "serverId"))
}

func TestProviderMetadataNoChangeRegistrationSkipsRewrite(t *testing.T) {
	db := newMetadataTestDB(t)
	store := registry.NewStoreWithDB(db)

	sess := &registry.AgentSession{
		AgentID:   "agent-1",
		GameID:    "game-a",
		Env:       "dev",
		Providers: []registry.ProviderSession{{ProviderID: "svc-1", Metadata: map[string]string{"serverId": "s-1"}}},
	}
	require.NoError(t, store.UpsertAgent(sess))
	require.NoError(t, store.UpsertAgent(sess))

	var count int64
	require.NoError(t, db.Table("provider_metadata").Count(&count).Error)
	assert.Equal(t, int64(1), count, "no-change re-registration must not duplicate rows")
}
