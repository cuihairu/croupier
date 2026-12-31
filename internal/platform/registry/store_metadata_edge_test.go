package registry_test

// #11 Additional coverage patrol tests for the metadata EAV (external test
// package): cache hit / missing-table degradation / zero-value and nil-receiver
// guards. Error paths only warn without blocking (metadata is observational
// data); these tests verify the degradation behavior itself.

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

// newMetadataPartialTestDB migrates only agent_sessions and deliberately omits
// provider_metadata: it simulates the degradation path for aggregation and
// registration projection when an existing database has not been migrated or
// the table is missing.
func newMetadataPartialTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/meta-partial.db"), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, db.AutoMigrate(&registry.AgentSessionDB{}))
	return db
}

// Nil receiver: the method guards s == nil and returns nil instead of panicking.
func TestProviderMetaOptionsNilReceiverReturnsNil(t *testing.T) {
	var s *registry.Store
	assert.Nil(t, s.ProviderMetaOptions("game-a", "dev"))
}

// Zero-value Store (not built via NewStore): lazy metaOptions initialization
// plus the DB-less in-memory empty-aggregation path.
func TestProviderMetaOptionsZeroValueStoreYieldsEmpty(t *testing.T) {
	s := &registry.Store{}
	items := s.ProviderMetaOptions("game-a", "dev")
	assert.Empty(t, items)
	// A lookup after initialization is still empty (cache write/read round trip).
	assert.Empty(t, s.ProviderMetaOptions("game-a", "dev"))
}

// Cache hit within the 30s TTL: after the table is emptied, an immediate
// re-query still returns the first result (served from cache, no database
// recomputation).
func TestProviderMetaOptionsCacheHitWithinTTL(t *testing.T) {
	db := newMetadataTestDB(t)
	store := registry.NewStoreWithDB(db)

	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID: "agent-1",
		GameID:  "game-a",
		Env:     "dev",
		Providers: []registry.ProviderSession{
			{ProviderID: "svc-1", Metadata: map[string]string{"serverId": "s-1"}},
		},
	}))

	first := store.ProviderMetaOptions("game-a", "dev")
	require.Len(t, metaOptionValues(first, "serverId"), 1)

	// Clear the table directly, bypassing the registration path: a re-query within the TTL must hit the cache instead of recomputing.
	require.NoError(t, db.Where("1 = 1").Delete(&model.ProviderMetadata{}).Error)
	cached := store.ProviderMetaOptions("game-a", "dev")
	require.Len(t, metaOptionValues(cached, "serverId"), 1,
		"within TTL the cached aggregation must be served even if table is emptied")
}

// Missing provider_metadata table (migration never ran on the existing
// database): both registration projection and aggregation degrade to a warning
// plus empty results, without panicking or blocking the main registration path.
func TestProviderMetaOptionsMissingTableDegradesGracefully(t *testing.T) {
	db := newMetadataPartialTestDB(t)
	store := registry.NewStoreWithDB(db)

	// Registration succeeds (agent_sessions is healthy); a metadata projection failure only warns.
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID: "agent-1",
		GameID:  "game-a",
		Env:     "dev",
		Providers: []registry.ProviderSession{
			{ProviderID: "svc-1", Metadata: map[string]string{"serverId": "s-1"}},
		},
	}))

	items := store.ProviderMetaOptions("game-a", "dev")
	assert.Empty(t, items, "missing table must degrade to empty options, not panic")
}
