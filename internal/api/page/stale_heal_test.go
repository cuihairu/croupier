package page

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/db/router"
	gsqlite "github.com/glebarez/sqlite"

	"github.com/cuihairu/croupier/internal/model"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	dashboardservice "github.com/cuihairu/croupier/internal/service"
	"github.com/cuihairu/croupier/internal/svc"
)

func healCtx() context.Context {
	return svc.WithGameScope(context.Background(), svc.GameScope{GameID: "demo-game", Env: "development"})
}

// TestStaleHeal_RenameProposesOnlyThenUserAutoPublishes: contract drift
// (uid→player_id rename) is a semantic judgment; automatic healing leaves a
// proposal by default: no draft sync, no publish, stale stays visible. After a
// one-click sync in the editor with publish permission, publishing resumes and
// stale is cleared; a second scan is a no-op.
func TestStaleHeal_RenameProposesOnlyThenUserAutoPublishes(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	db := service.svcCtx.DB
	const functionID = "gift.send"
	const proposalKey = "operation:gift.send"

	rebuildFunctionContract(t, db, ctx, functionID, syncGiftMeta(
		`{"type":"object","properties":{"uid":{"type":"string"},"count":{"type":"integer"}},"required":["uid","count"]}`,
	))
	require.NoError(t, dashboardservice.NewContractService(db).RebuildProposalForFunction(ctx, "demo-game", "development", functionID))
	published, err := service.newInternalProposalServiceForContext(db).
		AcceptAndPublishProposal(ctx, "demo-game", "development", proposalKey)
	require.NoError(t, err)
	pageKey := published.PageKey

	// v2 drift: uid → player_id (published page goes stale)
	rebuildFunctionContract(t, db, ctx, functionID, syncGiftMeta(
		`{"type":"object","properties":{"player_id":{"type":"string"},"count":{"type":"integer"}},"required":["player_id","count"]}`,
	))
	page, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	require.NotEmpty(t, service.bindingFreshnessForPublishedDraft(ctx, page), "seeded drift must be stale before heal")

	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{})

	pageAfter, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, page.DraftRevision, pageAfter.DraftRevision, "系统愈合不得改写人工草稿（rename 属语义决策）")
	assert.Equal(t, page.SpecJSON, pageAfter.SpecJSON)
	assert.Equal(t, page.PublishedVersion, pageAfter.PublishedVersion, "rename 属语义决策：系统愈合不得自动发布")
	assert.NotEmpty(t, service.bindingFreshnessForPublishedDraft(healCtx(), pageAfter), "published 未前进前 stale 保持可见")
	proposal, err := model.NewPageProposalModel(db).FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err, "rename 漂移必须留下待人工审核的提案")
	assert.Contains(t, string(proposal.PageSpec), "/player_id", "提案必须携带 rename 推断结果")

	// One-click user sync (ctx has publish permission) → publishing resumes automatically, stale cleared
	rev := pageAfter.DraftRevision
	syncResp, err := service.SyncSelectors(ctx, &PageSyncSelectorsRequest{PageKey: pageKey, DraftRevision: &rev})
	require.NoError(t, err)
	assert.True(t, syncResp.AutoPublished, "user sync with publish permission must auto-publish: %s", syncResp.AutoPublishError)
	pagePublished, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Empty(t, service.bindingFreshnessForPublishedDraft(healCtx(), pagePublished), "sync+auto publish must clear stale")

	// Idempotence: a second scan with no changes must not bump the revision again (guardrail).
	revAfter := pagePublished.DraftRevision
	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{})
	pageAgain, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, revAfter, pageAgain.DraftRevision, "second round must be a no-op")
}

// TestStaleHeal_LeavesManualRequiredAlone: when the new schema has a required
// field that selectors cannot map automatically, the healing loop must not
// auto-publish (stale stays visible in the editor).
func TestStaleHeal_LeavesManualRequiredAlone(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	db := service.svcCtx.DB
	const functionID = "gift.send"
	const proposalKey = "operation:gift.send"

	rebuildFunctionContract(t, db, ctx, functionID, syncGiftMeta(
		`{"type":"object","properties":{"uid":{"type":"string"}},"required":["uid"]}`,
	))
	require.NoError(t, dashboardservice.NewContractService(db).RebuildProposalForFunction(ctx, "demo-game", "development", functionID))
	published, err := service.newInternalProposalServiceForContext(db).
		AcceptAndPublishProposal(ctx, "demo-game", "development", proposalKey)
	require.NoError(t, err)
	pageKey := published.PageKey

	// v2: uid is gone; the new required couponCode has no same-named form field to map to
	rebuildFunctionContract(t, db, ctx, functionID, reg.FunctionMeta{
		Enabled:      true,
		Version:      "1.0.0",
		Risk:         "safe",
		InputSchema:  `{"type":"object","properties":{"couponCode":{"type":"string"}},"required":["couponCode"]}`,
		OutputSchema: `{"type":"object","properties":{"success":{"type":"boolean"}}}`,
	})

	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{})

	after, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	// Bottom line: never auto-publish — the published snapshot still points to the old version, so stale must stay visible
	stale := service.bindingFreshnessForPublishedDraft(healCtx(), after)
	require.NotEmpty(t, stale, "manual-required drift must never be healed silently")
	var hasRequired bool
	for _, s := range stale {
		if s.Diagnostic.Code == "selector_required_stale" {
			hasRequired = true
		}
	}
	assert.True(t, hasRequired, "required gap must stay visible for manual mapping")
}

func TestStaleHeal_LoopLifecycle(t *testing.T) {
	service, _, _ := newPageTestService(t, "pages:edit")
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(healCtx())
	go func() {
		service.StartStaleHealLoop(ctx, time.Millisecond, healStaleOptions{})
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("loop must exit on ctx cancel")
	}
	var nilSvc *Service
	nilSvc.StartStaleHealLoop(healCtx(), time.Second, healStaleOptions{}) // must not panic
}

// TestStaleHeal_MultiGameHealsAcrossGameDBs (U1): in multi-DB mode, page_specs
// live in the game DB with no rows in the meta DB — the old implementation
// queried meta directly, got zero scopes, and silently skipped, so healing
// never ran. After the fix, scopes are enumerated from game_envs bindings and
// page queries go through Router to the game DB: by default only the proposal
// is written to the game DB (the manual draft is untouched); with explicit
// auto-publish, the separate revision likewise lands in the game DB and stale
// is cleared.
func TestStaleHeal_MultiGameHealsAcrossGameDBs(t *testing.T) {
	service, gctx, _ := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	metaDB := service.svcCtx.DB

	dir := t.TempDir()
	service.svcCtx.Router = router.New(router.Config{
		Driver: "sqlite",
		NameForGame: func(gameID, env string) string {
			return filepath.Join(dir, "game_"+gameID+"_"+env+".db")
		},
		DSNForDatabase: func(_, dbName string) string { return dbName },
		EnsureDatabase: func(_ context.Context, _, _, dbName string) (string, error) { return dbName, nil },
		Open: func(_, dsn string) (*gorm.DB, error) {
			return gorm.Open(gsqlite.Open(dsn), &gorm.Config{})
		},
		MigrateGame: func(_ context.Context, db *gorm.DB) error { return model.AutoMigrateGame(db) },
	}, metaDB)

	// Register the binding on the meta side (source for scope enumeration in multi-DB mode)
	require.NoError(t, model.NewGameModel(metaDB).AddEnvBinding(gctx, "demo-game", "development", "game_demo_development", "", ""))

	// Seed inside the game DB: publish the gift.send page → contract drift
	// (uid→player_id rename). seedCtx is isomorphic to the heal loop (scope +
	// dbctx game DB override), so both seeding and assertions land in the game DB.
	seedCtx, err := service.scopeDBContext(gctx, "demo-game", "development")
	require.NoError(t, err)
	_, gdb, err := service.svcCtx.Router.Resolve(gctx, "demo-game", "development")
	require.NoError(t, err)
	const functionID = "gift.send"
	const proposalKey = "operation:gift.send"
	rebuildFunctionContract(t, gdb, seedCtx, functionID, syncGiftMeta(
		`{"type":"object","properties":{"uid":{"type":"string"},"count":{"type":"integer"}},"required":["uid","count"]}`,
	))
	require.NoError(t, dashboardservice.NewContractService(gdb).RebuildProposalForFunction(seedCtx, "demo-game", "development", functionID))
	published, err := service.newInternalProposalServiceForContext(gdb).
		AcceptAndPublishProposal(seedCtx, "demo-game", "development", proposalKey)
	require.NoError(t, err)
	pageKey := published.PageKey

	rebuildFunctionContract(t, gdb, seedCtx, functionID, syncGiftMeta(
		`{"type":"object","properties":{"player_id":{"type":"string"},"count":{"type":"integer"}},"required":["player_id","count"]}`,
	))

	pageBefore, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(seedCtx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	require.NotEmpty(t, service.bindingFreshnessForPublishedDraft(seedCtx, pageBefore), "seeded drift must be stale before heal")

	// Default path: the proposal must be written to the game DB; draft and published snapshot stay unchanged.
	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{})
	pageAfter, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(seedCtx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, pageBefore.DraftRevision, pageAfter.DraftRevision, "默认路径不得改写人工草稿")
	assert.Equal(t, pageBefore.PublishedVersion, pageAfter.PublishedVersion, "rename 属语义决策：系统愈合不得自动发布")
	proposal, err := model.NewPageProposalModel(gdb).FindByScopeAndPageKey(seedCtx, "demo-game", "development", pageKey)
	require.NoError(t, err, "分库模式下提案必须落在 game 库")
	assert.Contains(t, string(proposal.PageSpec), "/player_id")

	// Explicit auto-publish (safe drift): the separate revision lands in the game
	// DB and stale is cleared. First swap the rename for a heal-safe removed+kept
	// drift.
	rebuildFunctionContract(t, gdb, gctx, functionID, syncGiftMeta(
		`{"type":"object","properties":{"count":{"type":"integer"}},"required":["count"]}`,
	))
	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{AllowAutoPublish: true})
	pagePublished, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(seedCtx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Greater(t, pagePublished.PublishedVersion, pageBefore.PublishedVersion, "分库模式下自动发布必须写回 game 库的发布指针")
	assert.Empty(t, service.bindingFreshnessForPublishedDraft(seedCtx, pagePublished), "自动发布后 stale 必须清零")
}

// Single-DB path does not regress: with a nil Router, scopes (including multiple ones) are still enumerated from page_specs.
func TestStaleHealScopes_SingleDBEnumeratesFromPageSpecs(t *testing.T) {
	service, _, _ := newPageTestService(t, "pages:edit")
	db := service.svcCtx.DB
	require.NoError(t, db.Exec(`INSERT INTO page_specs (game_id, env, page_key, spec_json, published_version, draft_revision, created_at, updated_at) VALUES
		('g1', 'prod', 'p1', '{}', 1, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
		('g2', 'dev',  'p2', '{}', 0, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`).Error)

	scopes, err := service.healScopes(context.Background(), db)
	require.NoError(t, err)
	require.Len(t, scopes, 1, "只枚举有发布快照的 scope")
	assert.Equal(t, "g1", scopes[0].GameID)
	assert.Equal(t, "prod", scopes[0].Env)
}
