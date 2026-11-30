package page

import (
	"context"
	"net/http"
	"testing"

	reg "github.com/cuihairu/croupier/internal/platform/registry"
	contractsvc "github.com/cuihairu/croupier/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// redriftPlayerQuery rewrites the player.query contract after page publication.
// version and risk are controlled by the test: a pure schema drift with an unchanged
// version is repairable by selector sync; a version/risk drift still lands in Manual
// during post-sync freshness (the published snapshot is unchanged), so bulk sync skips
// it by design. The schema uses a realistic pagination contract shape (page+page_size
// present, with a new keyword filter), matching the bulk-republish drift baseline.
func redriftPlayerQuery(t *testing.T, service *Service, version, risk string) {
	t.Helper()
	db := service.svcCtx.DB
	ctx := context.Background()
	rebuildFunctionContract(t, db, ctx, "player.query", reg.FunctionMeta{
		Enabled:      true,
		Version:      version,
		Risk:         risk,
		Permission:   "player:query",
		Resource:     "player",
		Operation:    "list",
		Capability:   "collection_query",
		InputSchema:  `{"type":"object","properties":{"page":{"type":"integer"},"page_size":{"type":"integer"},"keyword":{"type":"string"}}}`,
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"createdAt":{"type":"string"},"keyword":{"type":"string"}}}},"total":{"type":"number"}}}`,
	})
	require.NoError(t, contractsvc.NewContractService(db).RebuildResourceCapability(ctx, "demo-game", "development", "player"))
	require.NoError(t, contractsvc.NewContractService(db).RebuildProposalsForResource(ctx, "demo-game", "development", "player"))
}

// F: bulk selector sync for contract changes — the default set (all pageKeys in Inbox
// ContractChanges) is applied page by page: selectors aligned + DraftRevision+1; the
// published snapshot is untouched (sync only writes drafts, going live uses bulk-republish).
func TestBulkSyncSelectors_SyncsSchemaDriftPages(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish")
	seedResourceProposal(t, service)

	pub, err := service.BulkPublish(ctx, &PageBulkRequest{})
	require.NoError(t, err)
	require.NotEmpty(t, pub.Published)

	const pageKey = "resource--player"
	draftBefore, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	publishedBefore, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)

	// Pure schema drift with an unchanged version: selector-repairable, post-sync freshness is clean.
	redriftPlayerQuery(t, service, "1.0.0", "safe")

	resp, err := service.BulkSyncSelectors(ctx, &PageBulkSyncSelectorsRequest{})
	require.NoError(t, err)
	assert.Equal(t, 1, resp.Total)
	assert.Equal(t, []string{pageKey}, resp.Synced)
	assert.Empty(t, resp.Skipped)
	assert.Empty(t, resp.Failed)

	draftAfter, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, draftBefore.DraftRevision+1, draftAfter.DraftRevision, "apply 必须递增 DraftRevision")

	publishedAfter, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, publishedBefore.SpecJSON, publishedAfter.SpecJSON, "同步只写 draft，published 快照不动")
	assert.Equal(t, publishedBefore.Version, publishedAfter.Version)
}

// F: governance drift (risk change) cannot be repaired by selector sync — dry-run
// yields non-empty Manual → the whole page is Skipped with diagnostics passed through,
// and the draft is untouched.
func TestBulkSyncSelectors_SkipsGovernanceDrift(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish")
	seedResourceProposal(t, service)

	pub, err := service.BulkPublish(ctx, &PageBulkRequest{})
	require.NoError(t, err)
	require.NotEmpty(t, pub.Published)

	const pageKey = "resource--player"
	draftBefore, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)

	// risk must be a legal enum value (an illegal value falls back to safe via mustParseRisk,
	// so the drift would not take effect).
	redriftPlayerQuery(t, service, "1.0.0", "high")

	resp, err := service.BulkSyncSelectors(ctx, &PageBulkSyncSelectorsRequest{PageKeys: []string{pageKey}})
	require.NoError(t, err)
	assert.Equal(t, 1, resp.Total)
	assert.Empty(t, resp.Synced)
	assert.Empty(t, resp.Failed)
	require.Len(t, resp.Skipped, 1)
	assert.Equal(t, pageKey, resp.Skipped[0].PageKey)
	assert.Equal(t, "manual_required", resp.Skipped[0].Reason)
	foundGovernance := false
	for _, d := range resp.Skipped[0].Manual {
		if d.Code == "binding_governance_stale" {
			foundGovernance = true
		}
	}
	assert.True(t, foundGovernance, "Manual 必须透传 governance 漂移诊断，got %+v", resp.Skipped[0].Manual)

	draftAfter, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, draftBefore.DraftRevision, draftAfter.DraftRevision, "Skipped 页面草稿不动")
}

// F: explicit pageKeys process only the specified pages; missing pages go to failed
// without interrupting the batch.
func TestBulkSyncSelectors_ExplicitKeys_ReportFailures(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish")
	seedResourceProposal(t, service)

	pub, err := service.BulkPublish(ctx, &PageBulkRequest{})
	require.NoError(t, err)
	require.NotEmpty(t, pub.Published)

	redriftPlayerQuery(t, service, "1.0.0", "safe")

	resp, err := service.BulkSyncSelectors(ctx, &PageBulkSyncSelectorsRequest{PageKeys: []string{"resource:missing", " ", "resource--player"}})
	require.NoError(t, err)
	// Blank keys are filtered out and not counted
	assert.Equal(t, 2, resp.Total)
	assert.Contains(t, resp.Synced, "resource--player")
	require.Len(t, resp.Failed, 1)
	assert.Equal(t, "resource:missing", resp.Failed[0]["pageKey"])
}

// F: bulk sync requires the pages:edit permission (edit semantics, not publish).
func TestBulkSyncSelectors_RequiresEditPermission(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:read")
	_, err := service.BulkSyncSelectors(ctx, &PageBulkSyncSelectorsRequest{})
	require.Error(t, err)
}

// F: a per-page apply failure (a sqlite trigger RAISE blocks UPDATE) only counts as
// failed; the bulk entry point does not bubble up the error.
func TestBulkSyncSelectors_TxUpsertErrorContinues(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish")
	seedResourceProposal(t, service)

	pub, err := service.BulkPublish(ctx, &PageBulkRequest{})
	require.NoError(t, err)
	require.NotEmpty(t, pub.Published)

	redriftPlayerQuery(t, service, "1.0.0", "safe")

	require.NoError(t, service.svcCtx.DB.Exec(
		"CREATE TRIGGER bulk_sync_block_page_specs_update BEFORE UPDATE ON page_specs "+
			"BEGIN SELECT RAISE(ABORT, 'injected upsert failure bulk-sync'); END").Error)

	resp, err := service.BulkSyncSelectors(ctx, &PageBulkSyncSelectorsRequest{})
	require.NoError(t, err, "单页失败不冒泡")
	require.Len(t, resp.Failed, 1)
	assert.Equal(t, "resource--player", resp.Failed[0]["pageKey"])
	assert.Contains(t, resp.Failed[0]["error"], "injected upsert failure bulk-sync")
}

// Route registration: POST /api/v1/pages/bulk-sync-selectors must exist (at the same
// level as bulk-republish; a web client contract).
func TestBulkSyncSelectorsRouteMatchesWebClientContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	RegisterDraftRoutes(engine.Group("/api/v1/pages"), nil)

	for _, route := range engine.Routes() {
		if route.Method == http.MethodPost && route.Path == "/api/v1/pages/bulk-sync-selectors" {
			return
		}
	}
	t.Fatal("POST /api/v1/pages/bulk-sync-selectors is not registered")
}
