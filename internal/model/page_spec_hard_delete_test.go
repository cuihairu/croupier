package model

import (
	"context"
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Soft delete + physical unique index regression: after the delete path changed to hard delete (Unscoped),
// recreating the same key must succeed with no residual rows. A soft-deleted row occupying the unique index
// makes the recreate INSERT fail with duplicate-key 500 (observed in production after DELETE /versioning/pages/:key then recreate).

var hardDeleteSeq int

func setupHardDeleteDB(t *testing.T) *gorm.DB {
	t.Helper()
	hardDeleteSeq++
	db, err := gorm.Open(
		sqlite.Open(fmt.Sprintf("file:harddel%d?mode=memory&cache=shared", hardDeleteSeq)),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)},
	)
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&PageSpec{}, &PublishedPageSpec{}, &PageProposal{}))
	return db
}

// TestPageSpecDeleteThenRecreateSameKey draft page: after Delete, recreating with the same (game,env,pageKey)
// via Upsert must succeed with no soft-deleted residue in the DB.
func TestPageSpecDeleteThenRecreateSameKey(t *testing.T) {
	db := setupHardDeleteDB(t)
	m := NewPageSpecModel(db)
	ctx := context.Background()

	first := &PageSpec{GameID: "demo", Env: "dev", PageKey: "hard-del-page", Type: "composite", SpecJSON: "{}"}
	require.NoError(t, m.Upsert(ctx, first))
	require.NoError(t, m.Delete(ctx, "demo", "dev", "hard-del-page"))

	reborn := &PageSpec{GameID: "demo", Env: "dev", PageKey: "hard-del-page", Type: "composite", SpecJSON: `{"v":2}`}
	require.NoError(t, m.Upsert(ctx, reborn), "recreating the same pageKey after delete must not hit the unique index")

	var rawCount int64
	require.NoError(t, db.Unscoped().Model(&PageSpec{}).Where("page_key = ?", "hard-del-page").Count(&rawCount).Error)
	assert.Equal(t, int64(1), rawCount, "soft-deleted residue must not linger")
}

// TestPublishedPageSpecDeleteThenRepublishSameVersion published page:
// after DeleteByScopeAndPageKey, re-Create with the same (game,env,pageKey,version) must
// succeed - the publish chain's unique index includes version. PublishedPageSpec has no DeletedAt
// (delete is naturally a hard delete); this case locks that boundary down to prevent a future soft-delete field from introducing placeholder regressions.
func TestPublishedPageSpecDeleteThenRepublishSameVersion(t *testing.T) {
	db := setupHardDeleteDB(t)
	m := NewPublishedPageSpecModel(db)
	ctx := context.Background()

	v1 := &PublishedPageSpec{
		GameID: "demo", Env: "dev", PageKey: "hard-del-page", Version: 1,
		SpecJSON: "{}", RendererSchemaVersion: "page-spec:1",
	}
	require.NoError(t, m.Create(ctx, v1))
	require.NoError(t, m.DeleteByScopeAndPageKey(ctx, "demo", "dev", "hard-del-page"))

	reborn := &PublishedPageSpec{
		GameID: "demo", Env: "dev", PageKey: "hard-del-page", Version: 1,
		SpecJSON: `{"v":2}`, RendererSchemaVersion: "page-spec:1",
	}
	require.NoError(t, m.Create(ctx, reborn), "republishing the same pageKey+version after delete must not hit the unique index")

	var rawCount int64
	require.NoError(t, db.Unscoped().Model(&PublishedPageSpec{}).Where("page_key = ?", "hard-del-page").Count(&rawCount).Error)
	assert.Equal(t, int64(1), rawCount, "soft-deleted residue must not linger")
}

// TestPageProposalDeleteThenRecreate proposal: after either delete entry point (by proposalKey /
// by pageKey), recreating the same key via UpsertProposal must succeed with no residue.
func TestPageProposalDeleteThenRecreate(t *testing.T) {
	db := setupHardDeleteDB(t)
	m := NewPageProposalModel(db)
	ctx := context.Background()

	first := &PageProposal{
		GameID: "demo", Env: "dev", ProposalKey: "composite--p1",
		PageKey: "p1", PageType: "composite", Quality: "ready",
	}
	require.NoError(t, m.UpsertProposal(ctx, first))
	require.NoError(t, m.DeleteByScopeAndKey(ctx, "demo", "dev", "composite--p1"))

	reborn := &PageProposal{
		GameID: "demo", Env: "dev", ProposalKey: "composite--p1",
		PageKey: "p1", PageType: "composite", Quality: "ready",
	}
	require.NoError(t, m.UpsertProposal(ctx, reborn), "recreating the same proposalKey after delete must not hit the unique index")

	var rawCount int64
	require.NoError(t, db.Unscoped().Model(&PageProposal{}).Where("proposal_key = ?", "composite--p1").Count(&rawCount).Error)
	assert.Equal(t, int64(1), rawCount, "soft-deleted residue must not linger")

	// The pageKey cleanup entry point also leaves no residue and allows recreation.
	require.NoError(t, m.DeleteByScopeAndPageKey(ctx, "demo", "dev", "p1"))
	again := &PageProposal{
		GameID: "demo", Env: "dev", ProposalKey: "composite--p1",
		PageKey: "p1", PageType: "composite", Quality: "ready",
	}
	require.NoError(t, m.UpsertProposal(ctx, again))
	require.NoError(t, db.Unscoped().Model(&PageProposal{}).Where("proposal_key = ?", "composite--p1").Count(&rawCount).Error)
	assert.Equal(t, int64(1), rawCount)
}
