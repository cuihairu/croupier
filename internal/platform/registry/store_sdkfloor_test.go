package registry_test

import (
	"testing"

	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/registry"
)

// setupSDKFloorDB builds an in-memory sqlite database with
// sdk_version_highwatermarks migrated.
func setupSDKFloorDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open("file:"+t.Name()+"?mode=memory&cache=private"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.SDKVersionHighwatermark{}))
	return db
}

func TestSDKVersionFloor_MemoryMode(t *testing.T) {
	s := registry.NewStore()

	// No observations: empty floor (gate not in effect)
	assert.Empty(t, s.GetSDKVersionFloor("demo", "prod", "go"))

	// Raise + read back (isolated per (game_id, env, language))
	s.ObserveSDKVersion("demo", "prod", "go", "0.3.1")
	assert.Equal(t, "0.3.1", s.GetSDKVersionFloor("demo", "prod", "go"))
	assert.Empty(t, s.GetSDKVersionFloor("demo", "staging", "go"))
	assert.Empty(t, s.GetSDKVersionFloor("demo", "prod", "python"))

	// Lower versions do not lower the floor; same version is idempotent
	s.ObserveSDKVersion("demo", "prod", "go", "0.2.9")
	assert.Equal(t, "0.3.1", s.GetSDKVersionFloor("demo", "prod", "go"))
	s.ObserveSDKVersion("demo", "prod", "go", "0.3.1")
	assert.Equal(t, "0.3.1", s.GetSDKVersionFloor("demo", "prod", "go"))

	// Higher versions keep raising it
	s.ObserveSDKVersion("demo", "prod", "go", "0.4.0")
	assert.Equal(t, "0.4.0", s.GetSDKVersionFloor("demo", "prod", "go"))

	// Unparseable versions (unknown/empty/garbage) neither raise the floor nor
	// get recorded
	s.ObserveSDKVersion("demo", "prod", "python", "unknown")
	s.ObserveSDKVersion("demo", "prod", "python", "")
	s.ObserveSDKVersion("demo", "prod", "python", "v1.2")
	assert.Empty(t, s.GetSDKVersionFloor("demo", "prod", "python"))

	// Empty language is an invalid observation
	s.ObserveSDKVersion("demo", "prod", "", "1.0.0")
	assert.Empty(t, s.GetSDKVersionFloor("demo", "prod", ""))
}

func TestSDKVersionFloor_DBMode(t *testing.T) {
	db := setupSDKFloorDB(t)
	s := registry.NewStoreWithDB(db)

	assert.Empty(t, s.GetSDKVersionFloor("demo", "prod", "cpp"))

	s.ObserveSDKVersion("demo", "prod", "cpp", "0.3.0")
	assert.Equal(t, "0.3.0", s.GetSDKVersionFloor("demo", "prod", "cpp"))

	// Lower versions do not overwrite; higher versions raise
	s.ObserveSDKVersion("demo", "prod", "cpp", "0.1.4")
	assert.Equal(t, "0.3.0", s.GetSDKVersionFloor("demo", "prod", "cpp"))
	s.ObserveSDKVersion("demo", "prod", "cpp", "1.0.0")
	assert.Equal(t, "1.0.0", s.GetSDKVersionFloor("demo", "prod", "cpp"))

	// Unparseable versions do not insert a row
	s.ObserveSDKVersion("demo", "prod", "csharp", "unknown")
	assert.Empty(t, s.GetSDKVersionFloor("demo", "prod", "csharp"))

	// Row count: only the cpp row
	var count int64
	require.NoError(t, db.Table("sdk_version_highwatermarks").Count(&count).Error)
	assert.Equal(t, int64(1), count)
}
