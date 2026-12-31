package registry

// #11 extra coverage for metadata EAV unexported guards/error paths
// (coverage sweep). Same-package tests but without importing internal/model
// (registry package import boundary: model depends back on this package, and a
// same-package _test.go importing model is also a cycle). Precedent for the
// same cleanup path: store_metadata_cleanup_test.go.

import (
	"testing"

	"github.com/cuihairu/croupier/internal/testdb"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// Degraded DB: agent_sessions only, provider_metadata not created.
func newEdgePartialDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/meta-edge.db"), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, db.AutoMigrate(&AgentSessionDB{}))
	return db
}

// Full DB: agent_sessions + provider_metadata (tables created via same-package
// anonymous row types, not through internal/model — import boundary).
func newMetadataTestDBInternal(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/meta-internal.db"), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, db.AutoMigrate(&AgentSessionDB{}, &providerMetadataRow{}))
	return db
}

// invalidateMetaOptions must return safely on a zero-value Store (map not initialized).
func TestInvalidateMetaOptionsNilMapGuard(t *testing.T) {
	s := &Store{}
	s.invalidateMetaOptions("game-a", "dev") // passing = no panic
}

// The three guard tiers of deleteProviderMetadataForServices: nil receiver /
// nil session / no providers — all should return directly.
func TestDeleteProviderMetadataForServicesGuards(t *testing.T) {
	var nilStore *Store
	nilStore.deleteProviderMetadataForServices(nil) // nil receiver

	s := &Store{}
	s.deleteProviderMetadataForServices(nil) // nil session

	s.deleteProviderMetadataForServices(&AgentSession{ // session without providers
		AgentID: "agent-1", GameID: "game-a", Env: "dev",
	})
}

// Session expiry cleanup with the provider_metadata table missing: the delete
// failure only warns and the options cache is still invalidated afterwards —
// no panic, no impact on the main cleanup flow.
func TestDeleteProviderMetadataForServicesMissingTableWarnsNotPanics(t *testing.T) {
	store := NewStoreWithDB(newEdgePartialDB(t))
	store.deleteProviderMetadataForServices(&AgentSession{
		AgentID: "agent-1",
		GameID:  "game-a",
		Env:     "dev",
		Providers: []ProviderSession{
			{ProviderID: "svc-1", Metadata: map[string]string{"serverId": "s-1"}},
		},
	})
}

// Cross-scope re-registration (agent moves to another game): the same-scope
// old-row cleanup is skipped (false branch) while the new scope projects
// normally — not clearing old-scope rows on a cross-scope move is the current
// behavior (session expiry cleanup deletes by the current scope).
func TestRefreshProviderMetadataCrossScopeReRegisters(t *testing.T) {
	db := newMetadataTestDBInternal(t)
	store := NewStoreWithDB(db)

	require.NoError(t, store.UpsertAgent(&AgentSession{
		AgentID: "agent-1",
		GameID:  "game-a",
		Env:     "dev",
		Providers: []ProviderSession{
			{ProviderID: "svc-1", Metadata: map[string]string{"serverId": "s-1"}},
		},
	}))

	// Same agent re-registers under game-b: the value changes too, guaranteeing a
	// real delta (triggers the refresh).
	require.NoError(t, store.UpsertAgent(&AgentSession{
		AgentID: "agent-1",
		GameID:  "game-b",
		Env:     "dev",
		Providers: []ProviderSession{
			{ProviderID: "svc-1", Metadata: map[string]string{"serverId": "s-2"}},
		},
	}))

	newScope := store.ProviderMetaOptions("game-b", "dev")
	found := false
	for _, key := range newScope {
		for _, v := range key.Values {
			if key.Key == "serverId" && v.Value == "s-2" {
				found = true
			}
		}
	}
	require.True(t, found, "new-scope projection missing, got %v", newScope)
}

// Empty/blank metadata keys are not projected (Create skipped when rows are empty).
func TestRefreshProviderMetadataSkipsBlankKeys(t *testing.T) {
	db := newMetadataTestDBInternal(t)
	store := NewStoreWithDB(db)

	require.NoError(t, store.UpsertAgent(&AgentSession{
		AgentID: "agent-1",
		GameID:  "game-a",
		Env:     "dev",
		Providers: []ProviderSession{
			{ProviderID: "svc-1", Metadata: map[string]string{"": "blank", "  ": "blank2"}},
		},
	}))

	items := store.ProviderMetaOptions("game-a", "dev")
	for _, key := range items {
		if key.Key == "" {
			t.Fatalf("blank key must not be projected, got %v", items)
		}
	}
}

// Same-scope re-registration with the table dropped midway (simulating a
// legacy DB touched externally): both the old-row deletion for the vanished
// service and this projection upsert fail with only warnings; the main
// registration path is unaffected.
func TestRefreshProviderMetadataTableDroppedMidwayWarnsNotPanics(t *testing.T) {
	db := newMetadataTestDBInternal(t)
	store := NewStoreWithDB(db)

	require.NoError(t, store.UpsertAgent(&AgentSession{
		AgentID: "agent-1",
		GameID:  "game-a",
		Env:     "dev",
		Providers: []ProviderSession{
			{ProviderID: "svc-1", Metadata: map[string]string{"serverId": "s-1"}},
			{ProviderID: "svc-2", Metadata: map[string]string{"serverId": "s-2"}},
		},
	}))

	// Re-register after dropping the table midway (svc-2 gone → old-row cleanup
	// branch; table missing → both delete/upsert fail).
	require.NoError(t, db.Migrator().DropTable("provider_metadata"))
	require.NoError(t, store.UpsertAgent(&AgentSession{
		AgentID: "agent-1",
		GameID:  "game-a",
		Env:     "dev",
		Providers: []ProviderSession{
			{ProviderID: "svc-1", Metadata: map[string]string{"serverId": "s-1"}},
		},
	}))
}
