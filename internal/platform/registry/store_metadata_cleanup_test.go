package registry

// Regression for #11 (expired-session cleanup path): cleanupExpiredSessions
// is a package-private method, and this case needs to create the
// provider_metadata table directly (an external test package would create
// tables via model, but in-package code cannot import model — so the table is
// built from an in-package anonymous row struct whose column set mirrors the
// model).

import (
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/testdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestStore_cleanupExpiredSessionsPurgesProviderMetadata(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/meta-cleanup.db"), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, db.AutoMigrate(&AgentSessionDB{}, &providerMetadataRow{}))

	store := NewStoreWithDB(db)
	expired := time.Now().Add(-time.Minute)
	require.NoError(t, store.UpsertAgent(&AgentSession{
		AgentID:   "agent-1",
		GameID:    "game-a",
		Env:       "dev",
		ExpireAt:  expired,
		Providers: []ProviderSession{{ProviderID: "svc-1", Metadata: map[string]string{"serverId": "s-1"}}},
	}))

	require.NotEmpty(t, store.ProviderMetaOptions("game-a", "dev"))

	store.cleanupExpiredSessions()

	items := store.ProviderMetaOptions("game-a", "dev")
	assert.Empty(t, metaOptionValuesForTest(items, "serverId"), "expired session metadata rows must be purged")
}

func metaOptionValuesForTest(items []ProviderMetaKeyOption, key string) []ProviderMetaValueOption {
	for _, item := range items {
		if item.Key == key {
			return item.Values
		}
	}
	return nil
}
