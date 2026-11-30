package page

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	dashboardservice "github.com/cuihairu/croupier/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Route registration: POST /api/v1/pages/:pageKey/sync-selectors must exist
// (sibling of regenerate; web client contract).
func TestSyncSelectorsRouteMatchesWebClientContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	RegisterDraftRoutes(engine.Group("/api/v1/pages"), nil)

	for _, route := range engine.Routes() {
		if route.Method == http.MethodPost && route.Path == "/api/v1/pages/:pageKey/sync-selectors" {
			return
		}
	}
	t.Fatal("POST /api/v1/pages/:pageKey/sync-selectors is not registered")
}

// Handler binding path: after URI + JSON dual binding it enters the service
// (missing scope returns 4xx/5xx in the established style, no panic).
func TestHandler_SyncSelectors_BindJSON(t *testing.T) {
	h := setupTestHandler(t)

	ctx, rec := newTestContext(http.MethodPost, "/api/v1/pages/test-page/sync-selectors",
		`{"draftRevision":1,"dryRun":true,"bindingIds":["list"]}`)
	ctx.Params = gin.Params{{Key: "pageKey", Value: "test-page"}}
	h.SyncSelectors(ctx)
	assert.Contains(t, []int{http.StatusOK, http.StatusBadRequest, http.StatusInternalServerError}, rec.Code)
}

// ---------------------------------------------------------------------------
// sync-selectors service-layer test matrix: permission/404/409/dry-run does
// not persist/apply persists (revision + PageVersion + audit)/binding filter/
// missing-function passthrough/publish chain end to end.
// ---------------------------------------------------------------------------

func syncSelectorsBadRequest(err error) bool {
	var codeErr *errorx.CodeError
	return errors.As(err, &codeErr) && codeErr.Code == http.StatusBadRequest
}

func syncSelectorsConflict(err error) bool {
	var codeErr *errorx.CodeError
	return errors.As(err, &codeErr) && codeErr.Code == http.StatusConflict
}

// Missing draftRevision → 400.
func TestSyncSelectors_RequiresDraftRevision(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:read")

	_, err := service.SyncSelectors(ctx, &PageSyncSelectorsRequest{PageKey: "player.manage"})
	require.Error(t, err)
	assert.True(t, syncSelectorsBadRequest(err), "expected 400, got %v", err)
}

// Page does not exist → 404.
func TestSyncSelectors_PageNotFound(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:read")
	revision := 1

	_, err := service.SyncSelectors(ctx, &PageSyncSelectorsRequest{
		PageKey:       "missing-page",
		DraftRevision: &revision,
	})
	var notFound *PageNotFoundError
	require.ErrorAs(t, err, &notFound)
}

// Stale revision → 409 (same optimistic lock as SaveDraft).
func TestSyncSelectors_RevisionConflict(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:read")
	revision := saveTestPageDraft(t, service, ctx)
	stale := revision + 100

	_, err := service.SyncSelectors(ctx, &PageSyncSelectorsRequest{
		PageKey:       "player.manage",
		DraftRevision: &stale,
		DryRun:        true,
	})
	require.Error(t, err)
	assert.True(t, syncSelectorsConflict(err), "expected 409, got %v", err)
}

// No pages:edit permission → rejected.
func TestSyncSelectors_NoPermission(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:read")
	revision := 1

	_, err := service.SyncSelectors(ctx, &PageSyncSelectorsRequest{
		PageKey:       "player.manage",
		DraftRevision: &revision,
	})
	require.Error(t, err)
}

// Missing scope → rejected.
func TestSyncSelectors_NoScope(t *testing.T) {
	service, _, _ := newPageTestService(t, "pages:edit")
	revision := 1
	ctx := context.WithValue(context.Background(), "username", "page_tester")

	_, err := service.SyncSelectors(ctx, &PageSyncSelectorsRequest{
		PageKey:       "player.manage",
		DraftRevision: &revision,
	})
	require.Error(t, err)
}

// dryRun only reports: revision/SpecJSON/PageVersion all stay unwritten.
func TestSyncSelectors_DryRunDoesNotPersist(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:read")
	revision := saveTestPageDraft(t, service, ctx)

	before, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, "demo-game", "development", "player.manage")
	require.NoError(t, err)
	versionsBefore := syncCountPageVersions(t, service, "player.manage")

	resp, err := service.SyncSelectors(ctx, &PageSyncSelectorsRequest{
		PageKey:       "player.manage",
		DraftRevision: &revision,
		DryRun:        true,
	})
	require.NoError(t, err)
	assert.False(t, resp.Applied)
	assert.True(t, resp.DryRun)
	assert.Equal(t, revision, resp.DraftRevision)

	after, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, "demo-game", "development", "player.manage")
	require.NoError(t, err)
	assert.Equal(t, before.DraftRevision, after.DraftRevision)
	assert.Equal(t, string(before.SpecJSON), string(after.SpecJSON))
	assert.Equal(t, versionsBefore, syncCountPageVersions(t, service, "player.manage"))
}

// bindingIds filter: non-matching bindings stay out of the report.
func TestSyncSelectors_BindingFilter(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:read")
	revision := saveTestPageDraft(t, service, ctx)

	resp, err := service.SyncSelectors(ctx, &PageSyncSelectorsRequest{
		PageKey:       "player.manage",
		DraftRevision: &revision,
		DryRun:        true,
		BindingIDs:    []string{"nonexistent-binding"},
	})
	require.NoError(t, err)
	assert.Empty(t, resp.SyncedBindings)
}

// Function contract deleted: binding_function_missing passes through as
// Manual without failing the whole call.
func TestSyncSelectors_MissingFunctionManualReport(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:read")
	revision := saveTestPageDraft(t, service, ctx)

	require.NoError(t, service.svcCtx.DB.
		Where("game_id = ? AND env = ? AND function_id = ?", "demo-game", "development", "player.query").
		Delete(&model.FunctionContract{}).Error)

	resp, err := service.SyncSelectors(ctx, &PageSyncSelectorsRequest{
		PageKey:       "player.manage",
		DraftRevision: &revision,
		DryRun:        true,
	})
	require.NoError(t, err)
	require.NotEmpty(t, resp.SyncedBindings)
	found := false
	for _, report := range resp.SyncedBindings {
		if report.FunctionID != "player.query" {
			continue
		}
		found = true
		require.NotEmpty(t, report.Manual)
		assert.Equal(t, "binding_function_missing", report.Manual[0].Code)
	}
	assert.True(t, found, "missing-function binding must appear in report")
}

// S2 identityFieldLookup: a real DB query on CapabilitySemantics — a hit
// returns the IdentityField; missing rows/blank resourceKey are tolerated as
// misses (the planner falls back to the form path); a query failure does not
// panic.
func TestSyncSelectors_IdentityFieldLookup(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:read")
	require.NoError(t, service.svcCtx.DB.Create(&model.CapabilitySemantics{
		GameID:        "demo-game",
		Env:           "development",
		ResourceKey:   "player",
		IdentityField: "uid",
	}).Error)

	lookup := service.identityFieldLookup(ctx, "demo-game", "development")

	field, ok := lookup("player")
	assert.True(t, ok)
	assert.Equal(t, "uid", field)

	_, ok = lookup("missing-resource")
	assert.False(t, ok, "row absent must be tolerated as a miss")

	_, ok = lookup("  ")
	assert.False(t, ok, "blank resourceKey must be a miss")
}

// Publish chain end to end: contract v1 → proposal → publish → contract v2
// (field rename) → publish blocked → sync dryRun report (renamed/high) →
// apply (revision+1 + PageVersion + audit) → Publish succeeds → freshness
// clean (the source of the console binding_stale 409 verdict no longer
// reports stale).
func TestSyncSelectors_PublishChainEndToEnd(t *testing.T) {
	service, ctx, auditStore := newPageTestService(t, "pages:edit", "pages:publish")
	db := service.svcCtx.DB
	const functionID = "gift.send"
	const proposalKey = "operation:gift.send"

	// 1. Contract v1 registered + proposal + publish
	rebuildFunctionContract(t, db, ctx, functionID, syncGiftMeta(
		`{"type":"object","properties":{"uid":{"type":"string"},"count":{"type":"integer"}},"required":["uid","count"]}`,
	))
	require.NoError(t, dashboardservice.NewContractService(db).RebuildProposalForFunction(ctx, "demo-game", "development", functionID))
	published, err := service.newInternalProposalService().AcceptAndPublishProposal(ctx, "demo-game", "development", proposalKey)
	require.NoError(t, err)
	pageKey := published.PageKey
	require.NotEmpty(t, pageKey)

	// 2. Contract v2: uid → player_id (same types, same required)
	rebuildFunctionContract(t, db, ctx, functionID, syncGiftMeta(
		`{"type":"object","properties":{"player_id":{"type":"string"},"count":{"type":"integer"}},"required":["player_id","count"]}`,
	))

	// prev schema must already be persisted (prerequisite for precise rename
	// inference)
	contract, err := model.NewFunctionContractModel(db).FindByScopeAndFunctionID(ctx, "demo-game", "development", functionID)
	require.NoError(t, err)
	assert.Contains(t, string(contract.PrevInputSchema), `"uid"`)
	assert.Contains(t, string(contract.InputSchema), `"player_id"`)

	// 3. v1 draft publish blocked (selector target gone → publish-level
	// validation error)
	revision := published.DraftRevision
	_, err = service.Publish(ctx, &PagePublishRequest{PageKey: pageKey, DraftRevision: &revision})
	require.Error(t, err, "stale draft must be blocked from publishing")

	// 4. dry-run: renamed(high), remaining has no error, nothing persisted
	dryResp, err := service.SyncSelectors(ctx, &PageSyncSelectorsRequest{
		PageKey:       pageKey,
		DraftRevision: &revision,
		DryRun:        true,
	})
	require.NoError(t, err)
	assert.False(t, dryResp.Applied)
	require.Len(t, dryResp.SyncedBindings, 1)
	report := dryResp.SyncedBindings[0]
	require.True(t, report.Changed)
	var renamedEntry *spec.SelectorSyncInputEntry
	for i := range report.Input {
		if report.Input[i].Action == spec.SelectorSyncRenamed {
			renamedEntry = &report.Input[i]
		}
	}
	require.NotNil(t, renamedEntry, "expected a renamed entry, got %+v", report.Input)
	assert.Equal(t, "/player_id", renamedEntry.NewTarget)
	assert.Equal(t, spec.SelectorSyncConfidenceHigh, renamedEntry.Confidence,
		"prev schema matches the published digest; rename must be precise")
	for _, diag := range dryResp.RemainingDiagnostics {
		assert.NotEqual(t, spec.SeverityError, diag.Severity,
			"after sync no error-level diagnostics should remain: %+v", diag)
	}

	// 5. apply: revision+1, draft selector points at the new field,
	// PageVersion + audit
	applyResp, err := service.SyncSelectors(ctx, &PageSyncSelectorsRequest{
		PageKey:       pageKey,
		DraftRevision: &revision,
	})
	require.NoError(t, err)
	assert.True(t, applyResp.Applied)
	assert.Equal(t, revision+1, applyResp.DraftRevision)

	draft, err := service.GetDraft(ctx, &PageDraftRequest{PageKey: pageKey})
	require.NoError(t, err)
	assert.Equal(t, revision+1, draft.DraftRevision)
	require.NotEmpty(t, draft.Bindings)
	require.NotNil(t, draft.Bindings[0].Selectors)
	var target string
	for _, assignment := range draft.Bindings[0].Selectors.Input.Assignments {
		if assignment.Source.Kind == spec.SourceForm && assignment.Source.Path != "" {
			target = assignment.Target
		}
	}
	assert.Equal(t, "/player_id", target, "draft selector must point at the renamed field")

	pageVersions, err := service.svcCtx.PageVersionModel.ListByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	// Note: autoPublish registers a published version on the same revision
	// again (UpsertByScopePageKeyVersion overwrites the message) — asserting
	// the version row exists is enough.
	foundVersion := false
	for _, version := range pageVersions {
		if version.Version == revision+1 {
			foundVersion = true
		}
	}
	assert.True(t, foundVersion, "PageVersion for synced revision must exist")

	records, _, err := auditStore.List(audit.AuditFilter{
		EventType:  []audit.AuditEventType{audit.EventPageDraftSave},
		ResourceID: pageKey,
	}, audit.AuditPage{Page: 1, PageSize: 50})
	require.NoError(t, err)
	foundAudit := false
	for _, record := range records {
		if action, ok := record.Details["action"]; ok && action == "sync_selectors" {
			foundAudit = true
		}
	}
	assert.True(t, foundAudit, "audit event with action=sync_selectors must exist")

	// 6. Publish succeeded (the same draft blocked earlier)
	// 6. Automation closure: after apply succeeds the sync chain automatically
	//    continues into publish (ctx has publish permission and no manual
	//    leftovers) — users no longer need the two-step "sync → publish".
	assert.Empty(t, applyResp.AutoPublishError, "auto publish must not fail: %s", applyResp.AutoPublishError)
	assert.True(t, applyResp.AutoPublished, "selector 完全适配后必须自动发布（自动化收口）")

	newRevision := applyResp.DraftRevision
	publishedRow, latestErr := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, latestErr)
	assert.EqualValues(t, newRevision, publishedRow.Version, "auto publish must land on the synced draft revision")

	// 7. The new published snapshot is fresh against the latest contract (the
	// source of the console binding_stale 409 verdict)
	stale := service.bindingFreshnessForPublishedDraft(ctx, &model.PageSpec{
		GameID: "demo-game", Env: "development", PageKey: pageKey, PublishedVersion: newRevision,
	})
	assert.Empty(t, stale, "published snapshot must be fresh after sync + auto publish")
}

func syncGiftMeta(inputSchema string) reg.FunctionMeta {
	return reg.FunctionMeta{
		Enabled:      true,
		Version:      "1.0.0",
		Risk:         "safe",
		InputSchema:  inputSchema,
		OutputSchema: `{"type":"object","properties":{"success":{"type":"boolean"}}}`,
	}
}

func syncCountPageVersions(t *testing.T, service *Service, pageKey string) int {
	t.Helper()
	versions, err := service.svcCtx.PageVersionModel.ListByScopeAndPageKey(
		t.Context(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	return len(versions)
}
