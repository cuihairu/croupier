// Coverage: binding transaction rollback on failure, filter branches and store-error branches of each repo's List.
package extensiongorm

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBindingRepo_ReplaceForInstallation_Success(t *testing.T) {
	db := setupTestDB(t)
	repo := NewBindingRepo(db)
	ctx := context.Background()

	require.NoError(t, repo.ReplaceForInstallation(ctx, 1, []model.ExtensionRuntimeBinding{
		{BindingType: "source", BindingKey: "cfg", Status: "active"},
		{BindingType: "sink", BindingKey: "evt", Status: "active"},
	}))
	items, err := repo.ListByInstallationID(ctx, 1)
	require.NoError(t, err)
	assert.Len(t, items, 2)

	// Old bindings are cleared after replacement
	require.NoError(t, repo.ReplaceForInstallation(ctx, 1, []model.ExtensionRuntimeBinding{
		{BindingType: "source", BindingKey: "cfg2", Status: "active"},
	}))
	items, err = repo.ListByInstallationID(ctx, 1)
	require.NoError(t, err)
	assert.Len(t, items, 1)
	assert.Equal(t, "cfg2", items[0].BindingKey)
}

func TestBindingRepo_ReplaceForInstallation_CreateConflictRollsBack(t *testing.T) {
	db := setupTestDB(t)
	repo := NewBindingRepo(db)
	ctx := context.Background()

	// duplicate bindingKey within one installation triggers a unique index conflict -> transaction rollback
	err := repo.ReplaceForInstallation(ctx, 2, []model.ExtensionRuntimeBinding{
		{BindingType: "source", BindingKey: "dup", Status: "active"},
		{BindingType: "sink", BindingKey: "dup", Status: "active"},
	})
	require.Error(t, err)

	// No records should remain after rollback
	items, listErr := repo.ListByInstallationID(ctx, 2)
	require.NoError(t, listErr)
	assert.Empty(t, items)
}

func TestBindingRepo_ListByInstallationID_StoreError(t *testing.T) {
	db := setupTestDB(t)
	repo := NewBindingRepo(db)
	require.NoError(t, db.Migrator().DropTable("extension_runtime_bindings"))

	_, err := repo.ListByInstallationID(context.Background(), 1)
	require.Error(t, err)
}

func TestCatalogRepo_List_StoreError(t *testing.T) {
	db := setupTestDB(t)
	repo := NewCatalogRepo(db)
	require.NoError(t, db.Migrator().DropTable("extension_catalogs"))

	_, _, err := repo.List(context.Background(), CatalogListQuery{})
	require.Error(t, err)
}

func TestEventRepo_List_FiltersAndError(t *testing.T) {
	db := setupTestDB(t)
	repo := NewEventRepo(db)
	ctx := context.Background()

	require.NoError(t, db.Create(&model.ExtensionEvent{InstallationID: 1, EventType: "install", Level: "info", Message: "m1"}).Error)
	require.NoError(t, db.Create(&model.ExtensionEvent{InstallationID: 2, EventType: "error", Level: "error", Message: "boom happened"}).Error)

	items, total, err := repo.List(ctx, EventListQuery{Level: "error", Keyword: "boom"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, items, 1)
	assert.Equal(t, "boom happened", items[0].Message)

	// ListByInstallationID combined path
	items2, total2, err := repo.ListByInstallationID(ctx, 1, 10, 0)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total2)
	require.Len(t, items2, 1)

	require.NoError(t, db.Migrator().DropTable("extension_events"))
	_, _, err = repo.List(ctx, EventListQuery{})
	require.Error(t, err)
}

func TestInstallationRepo_List_FiltersAndError(t *testing.T) {
	db := setupTestDB(t)
	repo := NewInstallationRepo(db)
	ctx := context.Background()

	enabled := true
	require.NoError(t, db.Create(&model.ExtensionInstallation{InstallationKey: "k1", ExtensionID: "e1", ReleaseVersion: "1.0", ScopeType: "global", ScopeID: "g", TargetType: "cluster", TargetID: "t1", Status: "active", DesiredState: "installed", Enabled: enabled}).Error)
	require.NoError(t, db.Create(&model.ExtensionInstallation{InstallationKey: "k2", ExtensionID: "e2", ReleaseVersion: "1.0", ScopeType: "game", ScopeID: "demo", TargetType: "cluster", TargetID: "t2", Status: "disabled", DesiredState: "installed"}).Error)

	items, total, err := repo.List(ctx, InstallationListQuery{
		ExtensionID: "e1",
		ScopeType:   "global",
		ScopeID:     "g",
		TargetType:  "cluster",
		TargetID:    "t1",
		Status:      "active",
		Enabled:     &enabled,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, items, 1)
	assert.Equal(t, "e1", items[0].ExtensionID)

	// Scope filter has no matches
	_, total2, err := repo.List(ctx, InstallationListQuery{Status: "pending"})
	require.NoError(t, err)
	assert.Equal(t, int64(0), total2)

	require.NoError(t, db.Migrator().DropTable("extension_installations"))
	_, _, err = repo.List(ctx, InstallationListQuery{})
	require.Error(t, err)
}

func TestReleaseRepo_ListByExtensionID_FoundAndError(t *testing.T) {
	db := setupTestDB(t)
	repo := NewReleaseRepo(db)
	ctx := context.Background()

	require.NoError(t, db.Create(&model.ExtensionRelease{ExtensionID: "ext-a", Version: "1.0.0", ReleaseChannel: "stable", ManifestJSON: model.JSON(`{}`)}).Error)
	require.NoError(t, db.Create(&model.ExtensionRelease{ExtensionID: "ext-a", Version: "1.1.0", ReleaseChannel: "stable", ManifestJSON: model.JSON(`{}`)}).Error)

	items, err := repo.ListByExtensionID(ctx, "ext-a")
	require.NoError(t, err)
	assert.Len(t, items, 2)

	_, err = repo.ListByExtensionID(ctx, "missing")
	require.NoError(t, err)

	require.NoError(t, db.Migrator().DropTable("extension_releases"))
	_, err = repo.ListByExtensionID(ctx, "ext-a")
	require.Error(t, err)
}
