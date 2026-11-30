package catalog

// Service-layer coverage for write and version paths (coverage sweep): ListByExtensionIDs / Create /
// UpdateFields / Remove / PublishRelease / ReleaseByVersion / RemoveReleases
// were entirely at 0% before (38.2%). Three shapes per method: nil receiver / missing repo guard /
// real DB main path, plus repo error propagation (missing table, unique key conflict, ErrRecordNotFound).

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	extensiongorm "github.com/cuihairu/croupier/internal/repo/gorm/extension"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// cwSeed creates one catalog row.
func cwSeed(t *testing.T, db *gorm.DB, id string) {
	t.Helper()
	require.NoError(t, db.Create(&model.ExtensionCatalog{
		ExtensionID: id, Name: "n-" + id, DisplayName: "d-" + id, Vendor: "v",
		Kind: "source", Status: "active",
	}).Error)
}

// cwNoRepos returns three Services with missing repos: all empty / catalog only / release only.
// Guard branches are checked separately according to the repo each method depends on.
func cwNoRepos() (empty, onlyCatalog, onlyRelease *Service) {
	empty = &Service{}
	onlyCatalog = NewService(extensiongorm.NewCatalogRepo(nil), nil)
	onlyRelease = NewService(nil, extensiongorm.NewReleaseRepo(nil))
	return
}

// TestCatalogService_NilReceiver checks the nil-receiver guard semantics for all seven methods:
// read paths return an empty shape, write paths return gorm.ErrInvalidDB (each method checks s == nil before repos).
func TestCatalogService_NilReceiver(t *testing.T) {
	var s *Service
	ctx := context.Background()

	items, err := s.ListByExtensionIDs(ctx, []string{"e1"})
	require.NoError(t, err)
	assert.Nil(t, items)
	require.ErrorIs(t, s.Create(ctx, &model.ExtensionCatalog{}), gorm.ErrInvalidDB)
	require.ErrorIs(t, s.UpdateFields(ctx, "e1", map[string]any{"status": "active"}), gorm.ErrInvalidDB)
	require.ErrorIs(t, s.Remove(ctx, "e1"), gorm.ErrInvalidDB)
	require.ErrorIs(t, s.PublishRelease(ctx, &model.ExtensionRelease{}), gorm.ErrInvalidDB)
	_, err = s.ReleaseByVersion(ctx, "e1", "1.0.0")
	require.ErrorIs(t, err, gorm.ErrInvalidDB)
	require.ErrorIs(t, s.RemoveReleases(ctx, "e1"), gorm.ErrInvalidDB)
}

// TestCatalogService_NilRepoGuards covers guards when repos are missing: write methods depending on the
// catalog repo return ErrInvalidDB, methods depending on the release repo likewise return ErrInvalidDB,
// while ListByExtensionIDs follows the read-path contract and returns nil,nil.
func TestCatalogService_NilRepoGuards(t *testing.T) {
	ctx := context.Background()
	empty, onlyCatalog, onlyRelease := cwNoRepos()

	for name, s := range map[string]*Service{"empty": empty, "onlyRelease": onlyRelease} {
		require.ErrorIs(t, s.Create(ctx, &model.ExtensionCatalog{}), gorm.ErrInvalidDB, name)
		require.ErrorIs(t, s.UpdateFields(ctx, "e1", map[string]any{"status": "x"}), gorm.ErrInvalidDB, name)
		require.ErrorIs(t, s.Remove(ctx, "e1"), gorm.ErrInvalidDB, name)
		items, err := s.ListByExtensionIDs(ctx, []string{"e1"})
		require.NoError(t, err, name)
		assert.Nil(t, items, name)
	}
	for name, s := range map[string]*Service{"empty": empty, "onlyCatalog": onlyCatalog} {
		require.ErrorIs(t, s.PublishRelease(ctx, &model.ExtensionRelease{}), gorm.ErrInvalidDB, name)
		require.ErrorIs(t, s.RemoveReleases(ctx, "e1"), gorm.ErrInvalidDB, name)
		_, err := s.ReleaseByVersion(ctx, "e1", "1.0.0")
		require.ErrorIs(t, err, gorm.ErrInvalidDB, name)
	}
}

// TestCatalogService_ListByExtensionIDs batch read main path: hits, misses, empty input.
func TestCatalogService_ListByExtensionIDs(t *testing.T) {
	svc, db := newCatalogService(t)
	ctx := context.Background()
	cwSeed(t, db, "e1")
	cwSeed(t, db, "e2")

	items, err := svc.ListByExtensionIDs(ctx, []string{"e1", "e2", "ghost"})
	require.NoError(t, err)
	assert.Len(t, items, 2)

	items, err = svc.ListByExtensionIDs(ctx, nil)
	require.NoError(t, err)
	assert.Nil(t, items, "空入参短路，不打 DB")

	require.NoError(t, db.Migrator().DropTable(&model.ExtensionCatalog{}))
	_, err = svc.ListByExtensionIDs(ctx, []string{"e1"})
	require.Error(t, err, "仓储错误应透传")
}

// TestCatalogService_Create main path + unique key conflict + missing table.
func TestCatalogService_Create(t *testing.T) {
	svc, db := newCatalogService(t)
	ctx := context.Background()

	item := &model.ExtensionCatalog{
		ExtensionID: "w1", Name: "W1", DisplayName: "显示一", Vendor: "acme",
		Kind: "middleware", Status: "active",
	}
	require.NoError(t, svc.Create(ctx, item))
	assert.NotZero(t, item.ID)

	got, _, err := svc.Get(ctx, "w1")
	require.NoError(t, err)
	assert.Equal(t, "显示一", got.DisplayName)

	require.Error(t, svc.Create(ctx, &model.ExtensionCatalog{
		ExtensionID: "w1", Name: "dup", Kind: "source", Status: "active",
	}), "extension_id 唯一索引应拒绝重复登记")

	require.NoError(t, db.Migrator().DropTable(&model.ExtensionCatalog{}))
	require.Error(t, svc.Create(ctx, &model.ExtensionCatalog{
		ExtensionID: "w2", Name: "W2", Kind: "source", Status: "active",
	}))
}

// TestCatalogService_UpdateFields main path + row not found + missing table.
func TestCatalogService_UpdateFields(t *testing.T) {
	svc, db := newCatalogService(t)
	ctx := context.Background()
	cwSeed(t, db, "u1")

	require.NoError(t, svc.UpdateFields(ctx, "u1", map[string]any{
		"status": "deprecated", "latest_version": "3.1.0",
	}))
	got, _, err := svc.Get(ctx, "u1")
	require.NoError(t, err)
	assert.Equal(t, "deprecated", got.Status)
	assert.Equal(t, "3.1.0", got.LatestVersion)
	assert.Equal(t, "n-u1", got.Name, "未列出的列不应被改")

	require.ErrorIs(t, svc.UpdateFields(ctx, "ghost", map[string]any{"status": "active"}),
		gorm.ErrRecordNotFound)

	require.NoError(t, db.Migrator().DropTable(&model.ExtensionCatalog{}))
	require.Error(t, svc.UpdateFields(ctx, "u1", map[string]any{"status": "active"}))
}

// TestCatalogService_Remove main path (id can be registered again after hard delete) + row not found + missing table.
func TestCatalogService_Remove(t *testing.T) {
	svc, db := newCatalogService(t)
	ctx := context.Background()
	cwSeed(t, db, "r1")

	require.NoError(t, svc.Remove(ctx, "r1"))
	_, _, err := svc.Get(ctx, "r1")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)

	// Only a hard delete frees the extension_id unique index (soft-deleted rows still occupy it)
	cwSeed(t, db, "r1")
	got, _, err := svc.Get(ctx, "r1")
	require.NoError(t, err)
	assert.Equal(t, "n-r1", got.Name)

	require.ErrorIs(t, svc.Remove(ctx, "ghost"), gorm.ErrRecordNotFound)

	require.NoError(t, db.Migrator().DropTable(&model.ExtensionCatalog{}))
	require.Error(t, svc.Remove(ctx, "r1"))
}

// TestCatalogService_PublishRelease main path + missing table.
func TestCatalogService_PublishRelease(t *testing.T) {
	svc, db := newCatalogService(t)
	ctx := context.Background()
	cwSeed(t, db, "p1")

	rel := &model.ExtensionRelease{
		ExtensionID: "p1", Version: "1.0.0", ReleaseChannel: "stable",
		ManifestJSON: model.JSON(`{"k":"v"}`), PackageRef: "sha256:aa",
	}
	require.NoError(t, svc.PublishRelease(ctx, rel))
	assert.NotZero(t, rel.ID)

	got, err := svc.ReleaseByVersion(ctx, "p1", "1.0.0")
	require.NoError(t, err)
	assert.Equal(t, "sha256:aa", got.PackageRef)

	require.NoError(t, db.Migrator().DropTable(&model.ExtensionRelease{}))
	require.Error(t, svc.PublishRelease(ctx, &model.ExtensionRelease{
		ExtensionID: "p1", Version: "2.0.0", ReleaseChannel: "stable",
		ManifestJSON: model.JSON(`{}`),
	}))
}

// TestCatalogService_ReleaseByVersion hit / version not found / missing table.
func TestCatalogService_ReleaseByVersion(t *testing.T) {
	svc, db := newCatalogService(t)
	ctx := context.Background()
	cwSeed(t, db, "v1")
	require.NoError(t, svc.PublishRelease(ctx, &model.ExtensionRelease{
		ExtensionID: "v1", Version: "1.0.0", ReleaseChannel: "stable",
		ManifestJSON: model.JSON(`{}`),
	}))

	got, err := svc.ReleaseByVersion(ctx, "v1", "1.0.0")
	require.NoError(t, err)
	assert.Equal(t, "1.0.0", got.Version)

	_, err = svc.ReleaseByVersion(ctx, "v1", "9.9.9")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = svc.ReleaseByVersion(ctx, "ghost", "1.0.0")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)

	require.NoError(t, db.Migrator().DropTable(&model.ExtensionRelease{}))
	_, err = svc.ReleaseByVersion(ctx, "v1", "1.0.0")
	require.Error(t, err)
}

// TestCatalogService_RemoveReleases cascades version cleanup: only the target extension is cleared,
// re-registering the same version after clearing causes no conflict, and a missing table returns an error.
func TestCatalogService_RemoveReleases(t *testing.T) {
	svc, db := newCatalogService(t)
	ctx := context.Background()
	cwSeed(t, db, "x1")
	cwSeed(t, db, "x2")
	for _, v := range []string{"1.0.0", "2.0.0"} {
		require.NoError(t, svc.PublishRelease(ctx, &model.ExtensionRelease{
			ExtensionID: "x1", Version: v, ReleaseChannel: "stable",
			ManifestJSON: model.JSON(`{}`),
		}))
	}
	require.NoError(t, svc.PublishRelease(ctx, &model.ExtensionRelease{
		ExtensionID: "x2", Version: "1.0.0", ReleaseChannel: "stable",
		ManifestJSON: model.JSON(`{}`),
	}))

	require.NoError(t, svc.RemoveReleases(ctx, "x1"))
	_, releases, err := svc.Get(ctx, "x1")
	require.NoError(t, err)
	assert.Empty(t, releases)
	_, other, err := svc.Get(ctx, "x2")
	require.NoError(t, err)
	assert.Len(t, other, 1, "他扩展版本不应被牵连")

	// The same version can be published again after clearing (hard delete leaves no placeholder)
	require.NoError(t, svc.PublishRelease(ctx, &model.ExtensionRelease{
		ExtensionID: "x1", Version: "1.0.0", ReleaseChannel: "stable",
		ManifestJSON: model.JSON(`{}`),
	}))

	require.NoError(t, db.Migrator().DropTable(&model.ExtensionRelease{}))
	require.Error(t, svc.RemoveReleases(ctx, "x1"))
}
