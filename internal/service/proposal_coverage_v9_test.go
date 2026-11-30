package service

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ginParamsV9(key, value string) gin.Params {
	return gin.Params{{Key: key, Value: value}}
}

// ListProposalDTOs: invalid PageSpec -> DTO conversion error; page already materialized -> PageExists.
func TestListProposalDTOsBranchesV9(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewProposalService(db)

	require.NoError(t, svc.proposalModel.UpsertProposal(ctx, &model.PageProposal{
		GameID: "g9", Env: "e9", ProposalKey: "bad:spec",
		PageKey: "op--bad", PageType: "operation", Quality: "ready",
		Status:   dbenum.ProposalStatusPending,
		PageSpec: model.JSON(`{"pageKey":`),
	}))
	_, err := svc.ListProposalDTOs(ctx, "g9", "e9", ProposalListFilter{})
	assert.Error(t, err)

	page := testProposalPageSpec("resource--player")
	pageJSON, err := json.Marshal(page)
	require.NoError(t, err)
	require.NoError(t, svc.proposalModel.UpsertProposal(ctx, &model.PageProposal{
		GameID: "g9", Env: "e9", ProposalKey: "resource:player",
		PageKey: "resource--player", PageType: "operation", ResourceKey: "player",
		Quality: "ready", Status: dbenum.ProposalStatusPending, PageSpec: pageJSON,
	}))
	require.NoError(t, model.NewPageSpecModel(db).Upsert(ctx, &model.PageSpec{
		GameID: "g9", Env: "e9", PageKey: "resource--player", Type: "operation", Status: "draft",
	}))

	dtos, err := svc.ListProposalDTOs(ctx, "g9", "e9", ProposalListFilter{Status: "pending", ResourceKey: "player"})
	require.NoError(t, err)
	require.Len(t, dtos, 1)
	assert.True(t, dtos[0].PageExists)
}

// Inbox: blocked issue query failure and contract list query failure each return an error upward.
func TestInboxErrorBranchesV9(t *testing.T) {
	ctx := context.Background()

	t.Run("blocked issue query error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewProposalService(db)
		svc.SetProposalDraftPublisher(acceptAndPublishFallback{db: db})
		stubTableV9(t, db, &model.BlockedProposalIssue{})
		_, err := svc.Inbox(ctx, "g9", "e9", ProposalListFilter{})
		assert.Error(t, err)
	})

	t.Run("contract change query error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewProposalService(db)
		stubTableV9(t, db, &model.FunctionContract{})
		_, err := svc.Inbox(ctx, "g9", "e9", ProposalListFilter{})
		assert.Error(t, err)
	})
}

// AcceptProposal: PageSpec validation failure (missing zh-CN title/bindings) returns a validation error.
func TestAcceptProposalValidationFailedV9(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := proposalTestContext()
	svc := NewProposalService(db)

	require.NoError(t, svc.proposalModel.UpsertProposal(ctx, &model.PageProposal{
		GameID: "demo-game", Env: "development", ProposalKey: "resource:invalid",
		PageKey: "op--invalid", PageType: "operation", Quality: "ready",
		Status:   dbenum.ProposalStatusPending,
		PageSpec: model.JSON(`{"pageKey":"op--invalid","type":"operation"}`),
	}))
	_, err := svc.AcceptProposal(ctx, "demo-game", "development", "resource:invalid")
	assert.ErrorContains(t, err, "validation")
}

// AcceptAndPublishProposal: invalid PageSpec JSON -> parse error.
func TestAcceptAndPublishInvalidPageSpecV9(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewProposalService(db)

	require.NoError(t, svc.proposalModel.UpsertProposal(ctx, &model.PageProposal{
		GameID: "g9", Env: "e9", ProposalKey: "op:broken",
		PageKey: "op--broken", PageType: "operation", Quality: "ready",
		Status:   dbenum.ProposalStatusPending,
		PageSpec: model.JSON(`{"pageKey":`),
	}))
	_, err := svc.AcceptAndPublishProposal(ctx, "g9", "e9", "op:broken")
	assert.ErrorContains(t, err, "invalid JSON")
}

// Error branches of listContractChanges and its sub-queries.
func TestListContractChangesErrorBranchesV9(t *testing.T) {
	ctx := context.Background()

	t.Run("function specs error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewProposalService(db)
		stubTableV9(t, db, &model.FunctionContract{})
		_, err := svc.listContractChanges(ctx, "g9", "e9", "")
		assert.Error(t, err)
	})

	t.Run("published query error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewProposalService(db)
		stubTableV9(t, db, &model.PublishedPageSpec{})
		_, err := svc.publishedContractChanges(ctx, "g9", "e9", "", nil)
		assert.Error(t, err)
	})

	t.Run("draft query error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewProposalService(db)
		stubTableV9(t, db, &model.PageSpec{})
		_, err := svc.draftContractChanges(ctx, "g9", "e9", "", nil, nil)
		assert.Error(t, err)
	})
}

// listContractChanges: the sort comparator (same time -> Kind -> PageKey) and the
// published/draft skip branches that carry no stale diagnostics.
func TestListContractChangesSortAndSkipsV9(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewProposalService(db)
	stale := time.Time{}

	// stale published (binding missing its contract snapshot).
	require.NoError(t, db.Create(&model.PublishedPageSpec{
		GameID: "g9", Env: "e9", PageKey: "pb", Version: 1, Active: true, PublishedAt: stale,
		SpecJSON: `{"pageKey":"pb","type":"operation","bindings":[{"id":"x","functionId":"ghost.fn"}]}`,
	}).Error)
	// fresh published (no bindings) -> continue.
	require.NoError(t, db.Create(&model.PublishedPageSpec{
		GameID: "g9", Env: "e9", PageKey: "pfresh", Version: 1, Active: true, PublishedAt: stale,
		SpecJSON: `{"pageKey":"pfresh","type":"operation","bindings":[]}`,
	}).Error)
	// stale drafts (bindings pointing at nonexistent functions).
	require.NoError(t, db.Create(&model.PageSpec{
		GameID: "g9", Env: "e9", PageKey: "pa", Type: "operation", Status: "draft",
		SpecJSON: `{"pageKey":"pa","type":"operation","bindings":[{"id":"x","functionId":"ghost.fn"}]}`,
	}).Error)
	require.NoError(t, db.Create(&model.PageSpec{
		GameID: "g9", Env: "e9", PageKey: "pz", Type: "operation", Status: "draft",
		SpecJSON: `{"pageKey":"pz","type":"operation","bindings":[{"id":"x","functionId":"ghost.fn"}]}`,
	}).Error)
	// fresh draft (no bindings) -> continue.
	require.NoError(t, db.Create(&model.PageSpec{
		GameID: "g9", Env: "e9", PageKey: "pd", Type: "operation", Status: "draft",
		SpecJSON: `{"pageKey":"pd","type":"operation","bindings":[]}`,
	}).Error)
	// On slow machines, multi-row Create calls may straddle a second boundary; UpdatedAt landing in
	// different seconds would bypass the Kind/PageKey tie-breaker, so an explicit uniform timestamp
	// locks in the same-second sort branch. The published-side sort key PublishedAt is already explicitly zero and needs no adjustment.
	require.NoError(t, db.Exec("UPDATE page_specs SET updated_at = '2026-01-01 00:00:00' WHERE game_id = 'g9'").Error)

	changes, err := svc.listContractChanges(ctx, "g9", "e9", "")
	require.NoError(t, err)
	require.Len(t, changes, 3)
	// Same time: draft < published (Kind); drafts order by PageKey ascending.
	assert.Equal(t, "pa", changes[0].PageKey)
	assert.Equal(t, "draft", changes[0].Kind)
	assert.Equal(t, "pz", changes[1].PageKey)
	assert.Equal(t, "pb", changes[2].PageKey)
	assert.Equal(t, "published", changes[2].Kind)
}

// validateDirectPublishPageSpec: contract query failure; query binding missing output selectors.
func TestValidateDirectPublishPageSpecBranchesV9(t *testing.T) {
	ctx := context.Background()

	t.Run("function specs error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewProposalService(db)
		stubTableV9(t, db, &model.FunctionContract{})
		err := svc.validateDirectPublishPageSpec(ctx, "g9", "e9", &model.PageProposal{PageKey: "op--x"}, testProposalPageSpec("op--x"))
		assert.Error(t, err)
	})

	t.Run("missing output selectors", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewProposalService(db)
		require.NoError(t, model.NewFunctionContractModel(db).UpsertContract(ctx, &model.FunctionContract{
			GameID: "g9", Env: "e9", FunctionID: "player.query", Version: "1.0.0", Enabled: true,
			Capability:   dbenum.CapabilityCollectionQuery,
			Execution:    "sync",
			InputSchema:  model.JSON(`{"type":"object","properties":{"q":{"type":"string"}}}`),
			OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array"}}}`),
		}))
		page := spec.PageSpec{
			PageKey: "resource--player", Type: spec.PageTypeResource, ResourceKey: "player",
			Title:    spec.LocalizedText{"zh-CN": "玩家"},
			Category: spec.PageCategorySpec{Key: "player"},
			Resource: &spec.ResourcePageSpec{},
			Bindings: []spec.PageFunctionBinding{{
				ID: "query", FunctionID: "player.query", Usage: spec.BindingUsageQuery,
				Execution: spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
				Selectors: &spec.BindingSelectors{},
			}},
		}
		err := svc.validateDirectPublishPageSpec(ctx, "g9", "e9", &model.PageProposal{PageKey: "resource--player"}, page)
		assert.ErrorContains(t, err, "selectors.output")
	})
}

// Handler success paths: GetContract / GetProposal / Accept / AcceptAndPublish / Reject.
func TestHandlerSuccessPathsV9(t *testing.T) {
	ctx := proposalTestContext()

	t.Run("contract handler get success", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		registerPlayerListV9(t, svc, ctx, "demo-game", "development", "player", "player.list")
		handler := NewContractHandler(svc)

		c, w := newHandlerTestContext(http.MethodGet, "/api/contracts/player.list")
		c.Params = ginParamsV9("functionId", "player.list")
		c.Request = c.Request.WithContext(ctx)
		handler.GetContract(c)
		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("proposal handler flows", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewProposalService(db)
		handler := NewProposalHandler(svc)
		svc.SetProposalDraftPublisher(acceptAndPublishFallback{db: db})

		// GetProposal succeeds.
		page := testProposalPageSpec("resource--player")
		pageJSON, err := json.Marshal(page)
		require.NoError(t, err)
		require.NoError(t, svc.proposalModel.UpsertProposal(ctx, &model.PageProposal{
			GameID: "demo-game", Env: "development", ProposalKey: "resource:player",
			PageKey: "resource--player", PageType: "operation", ResourceKey: "player",
			Quality: "ready", Status: dbenum.ProposalStatusPending, PageSpec: pageJSON,
		}))
		c, w := newHandlerTestContext(http.MethodGet, "/api/proposals/resource:player")
		c.Params = ginParamsV9("proposalKey", "resource:player")
		c.Request = c.Request.WithContext(ctx)
		handler.GetProposal(c)
		assert.Equal(t, http.StatusOK, w.Code)

		// AcceptProposal succeeds.
		c, w = newHandlerTestContext(http.MethodPost, "/api/proposals/resource:player/accept")
		c.Params = ginParamsV9("proposalKey", "resource:player")
		c.Request = c.Request.WithContext(ctx)
		handler.AcceptProposal(c)
		assert.Equal(t, http.StatusOK, w.Code)

		// RejectProposal succeeds (new proposal).
		require.NoError(t, svc.proposalModel.UpsertProposal(ctx, &model.PageProposal{
			GameID: "demo-game", Env: "development", ProposalKey: "resource:reject",
			PageKey: "resource--reject", PageType: "operation", ResourceKey: "player",
			Quality: "ready", Status: dbenum.ProposalStatusPending, PageSpec: pageJSON,
		}))
		c, w = newHandlerTestContext(http.MethodPost, "/api/proposals/resource:reject/reject")
		c.Params = ginParamsV9("proposalKey", "resource:reject")
		c.Request = c.Request.WithContext(ctx)
		handler.RejectProposal(c)
		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("accept and publish success", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewProposalService(db)
		handler := NewProposalHandler(svc)
		publishCtx := newPublishAuthorizedContext(t, db, "handler_publisher")
		svc.SetProposalDraftPublisher(acceptAndPublishFallback{db: db})

		require.NoError(t, model.NewFunctionContractModel(db).UpsertContract(ctx, &model.FunctionContract{
			GameID: "demo-game", Env: "development", FunctionID: "mail.send", Version: "2.3.4", Enabled: true,
			Capability:   dbenum.CapabilityAction,
			Execution:    "sync",
			InputSchema:  model.JSON(`{"type":"object"}`),
			OutputSchema: model.JSON(`{"type":"object"}`),
		}))
		page := spec.PageSpec{
			PageKey: "operation--mail.send", Type: spec.PageTypeOperation,
			Title:     spec.LocalizedText{"zh-CN": "发送邮件"},
			Category:  spec.PageCategorySpec{Key: "mail"},
			Operation: &spec.OperationPageSpec{Form: &spec.FormPresentationSpec{JSONSchema: spec.JSONSchema(`{"type":"object"}`)}},
			Bindings: []spec.PageFunctionBinding{{
				ID: "main", FunctionID: "mail.send", Usage: spec.BindingUsageAction,
				Execution: spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
			}},
		}
		pageJSON, err := json.Marshal(page)
		require.NoError(t, err)
		require.NoError(t, svc.proposalModel.UpsertProposal(ctx, &model.PageProposal{
			GameID: "demo-game", Env: "development", ProposalKey: "operation:mail.send",
			PageKey: page.PageKey, PageType: string(page.Type), Quality: "basic",
			Status: dbenum.ProposalStatusPending, PageSpec: pageJSON,
		}))

		c, w := newHandlerTestContext(http.MethodPost, "/api/proposals/operation:mail.send/accept-and-publish")
		c.Params = ginParamsV9("proposalKey", "operation:mail.send")
		c.Request = c.Request.WithContext(publishCtx)
		handler.AcceptAndPublishProposal(c)
		assert.Equal(t, http.StatusOK, w.Code)
	})
}

// ExportAllPages: published page query failure branch.
func TestExportAllPagesPublishedErrorV9(t *testing.T) {
	db := setupTestDBFileV9(t)
	svc := NewDataExportService(db)
	require.NoError(t, db.Migrator().DropTable(&model.PublishedPageSpec{}))
	_, err := svc.ExportAllPages(context.Background(), "g9", "e9")
	assert.ErrorContains(t, err, "export published pages")
}
