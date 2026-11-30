package page

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// ---------------------------------------------------------------------------
// gorm injection helpers (by Dest type + occurrence number)
// ---------------------------------------------------------------------------

func pageDestIs[T any](tx *gorm.DB) bool {
	if tx.Statement == nil || tx.Statement.Dest == nil {
		return false
	}
	switch tx.Statement.Dest.(type) {
	case *T, *[]T, *[]*T:
		return true
	}
	return false
}

func injectFinalQueryFailure(t *testing.T, db *gorm.DB, name string, match func(*gorm.DB) bool, occurrence int) {
	t.Helper()
	var n int
	require.NoError(t, db.Callback().Query().Before("gorm:query").
		Register(name, func(tx *gorm.DB) {
			if !match(tx) {
				return
			}
			n++
			if n >= occurrence {
				_ = tx.AddError(errors.New("injected query failure"))
			}
		}))
	t.Cleanup(func() { _ = db.Callback().Query().Remove(name) })
}

func injectFinalCreateFailure(t *testing.T, db *gorm.DB, name string, match func(*gorm.DB) bool) {
	t.Helper()
	require.NoError(t, db.Callback().Create().Before("gorm:create").
		Register(name, func(tx *gorm.DB) {
			if match(tx) {
				_ = tx.AddError(errors.New("injected create failure"))
			}
		}))
	t.Cleanup(func() { _ = db.Callback().Create().Remove(name) })
}

func injectFinalUpdateFailure(t *testing.T, db *gorm.DB, name string, match func(*gorm.DB) bool) {
	t.Helper()
	require.NoError(t, db.Callback().Update().Before("gorm:update").
		Register(name, func(tx *gorm.DB) {
			if match(tx) {
				_ = tx.AddError(errors.New("injected update failure"))
			}
		}))
	t.Cleanup(func() { _ = db.Callback().Update().Remove(name) })
}

func tableIs(tx *gorm.DB, name string) bool {
	return tx.Statement != nil && tx.Statement.Schema != nil && tx.Statement.Schema.Table == name
}

func isPageSpecDest(tx *gorm.DB) bool { return pageDestIs[model.PageSpec](tx) }
func isPageVersionDest(tx *gorm.DB) bool {
	return pageDestIs[model.PageVersion](tx)
}

// ---------------------------------------------------------------------------
// SaveDraft / RegenerateDraft error branches
// ---------------------------------------------------------------------------

// SaveDraft: invalid JSONSchema (RawMessage) makes marshalPageSpec fail.
func TestFinalSaveDraft_InvalidSchemaMarshal(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit")
	rev := 0
	resp, err := service.SaveDraft(ctx, &PageSaveRequest{
		PageKey:       "bad-schema-page",
		DraftRevision: &rev,
		Type:          spec.PageTypeResource,
		Title:         map[string]string{"zh-CN": "页面", "en-US": "页面 en"},
		Category:      spec.PageCategorySpec{Key: "player"},
		Resource: &spec.ResourcePageSpec{
			ListView: &spec.ListViewSpec{RowSchema: spec.JSONSchema("{invalid")},
		},
	})
	require.Error(t, err)
	assert.Nil(t, resp)
}

// SaveDraft: pageModel.Upsert fails inside the transaction.
func TestFinalSaveDraft_UpsertError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit")
	injectFinalCreateFailure(t, service.svcCtx.DB, "test.fail.ps.create", isPageSpecDest)

	rev := 0
	resp, err := service.SaveDraft(ctx, &PageSaveRequest{
		PageKey:       "upsert-fail-page",
		DraftRevision: &rev,
		Type:          spec.PageTypeOperation,
		Title:         map[string]string{"zh-CN": "页面", "en-US": "页面 en"},
		Category:      spec.PageCategorySpec{Key: "player"},
		Operation:     testOperationPageSpec(),
		Bindings:      testPageBindings(),
	})
	require.Error(t, err)
	assert.Nil(t, resp)
}

// RegenerateDraft: save a draft first, then inject a create failure.
func TestFinalRegenerate_UpsertError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit")
	seedResourceProposal(t, service)

	const (
		gameID = "demo-game"
		env    = "development"
		key    = "resource:player"
	)
	proposal, err := model.NewPageProposalModel(service.svcCtx.DB).FindByScopeAndKey(ctx, gameID, env, key)
	require.NoError(t, err)
	var replacement struct {
		PageKey string `json:"pageKey"`
	}
	require.NoError(t, json.Unmarshal(proposal.PageSpec, &replacement))
	require.NotEmpty(t, replacement.PageKey)

	require.NoError(t, service.svcCtx.DB.Create(&model.PageSpec{
		GameID:          gameID,
		Env:             env,
		PageKey:         replacement.PageKey,
		CategoryKey:     "player",
		SpecJSON:        string(proposal.PageSpec),
		Status:          "draft",
		DraftRevision:   1,
		BaseProposalKey: key,
	}).Error)

	injectFinalUpdateFailure(t, service.svcCtx.DB, "test.fail.ps.update0", isPageSpecDest)

	resp, err := service.RegenerateDraft(ctx, &PageRegenerateRequest{PageKey: replacement.PageKey, DraftRevision: intPtrFinal(1)})
	require.Error(t, err)
	assert.Nil(t, resp)
}

// ---------------------------------------------------------------------------
// Publish error branches
// ---------------------------------------------------------------------------

func finalPublishedDraft(t *testing.T, service *Service, ctx context.Context) int {
	t.Helper()
	rev := saveTestPageDraft(t, service, ctx)
	_, err := service.Publish(ctx, &PagePublishRequest{PageKey: "player.manage", DraftRevision: intPtrFinal(rev)})
	require.NoError(t, err)
	return rev
}

// Publish: the second function-contract read fails, so buildBindingContracts cannot find the function.
func TestFinalPublish_ContractReloadFailure(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish", "pages:edit")
	rev := saveTestPageDraft(t, service, ctx)

	var contractQueries int
	injectFinalQueryFailure(t, service.svcCtx.DB, "test.fail.fc.query", func(tx *gorm.DB) bool {
		return pageDestIs[model.FunctionContract](tx)
	}, 2)

	// Need to know when the first function-contract query happens: #1 is inside
	// validatePageSpec, so inject the error at normalizedFunctions (#2) to reach
	// the buildBindingContracts error.
	_ = contractQueries
	resp, err := service.Publish(ctx, &PagePublishRequest{PageKey: "player.manage", DraftRevision: intPtrFinal(rev)})
	require.Error(t, err)
	assert.Nil(t, resp)
}

// Publish transaction: reading the latest draft fails.
func TestFinalPublish_TxFindFailure(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish", "pages:edit")
	rev := saveTestPageDraft(t, service, ctx)

	var pageSpecQueries int
	name := "test.fail.ps.query"
	require.NoError(t, service.svcCtx.DB.Callback().Query().Before("gorm:query").
		Register(name, func(tx *gorm.DB) {
			if !isPageSpecDest(tx) {
				return
			}
			pageSpecQueries++
			if pageSpecQueries >= 2 {
				_ = tx.AddError(errors.New("injected query failure"))
			}
		}))
	t.Cleanup(func() { _ = service.svcCtx.DB.Callback().Query().Remove(name) })

	resp, err := service.Publish(ctx, &PagePublishRequest{PageKey: "player.manage", DraftRevision: intPtrFinal(rev)})
	require.Error(t, err)
	assert.Nil(t, resp)
}

// Publish transaction: advance draft_revision after the read within the same
// transaction to reach the conflict branch.
func TestFinalPublish_TxRevisionConflict(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish", "pages:edit")
	rev := saveTestPageDraft(t, service, ctx)

	var pageSpecQueries int
	name := "test.bump.ps.revision"
	require.NoError(t, service.svcCtx.DB.Callback().Query().Before("gorm:query").
		Register(name, func(tx *gorm.DB) {
			if !isPageSpecDest(tx) {
				return
			}
			pageSpecQueries++
			if pageSpecQueries == 2 {
				_ = tx.Session(&gorm.Session{NewDB: true}).
					Exec("UPDATE page_specs SET draft_revision = draft_revision + 1").Error
			}
		}))
	t.Cleanup(func() { _ = service.svcCtx.DB.Callback().Query().Remove(name) })

	resp, err := service.Publish(ctx, &PagePublishRequest{PageKey: "player.manage", DraftRevision: intPtrFinal(rev)})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "草稿版本冲突")
	assert.Nil(t, resp)
}

// Publish transaction: DeactivatePage fails (published table update).
func TestFinalPublish_DeactivateFailure(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish", "pages:edit")
	rev := saveTestPageDraft(t, service, ctx)
	// Publish once successfully first so a published record exists.
	_, err := service.Publish(ctx, &PagePublishRequest{PageKey: "player.manage", DraftRevision: intPtrFinal(rev)})
	require.NoError(t, err)
	// Save the draft again to form a new version, then publish.
	rev2 := rev
	_, err2 := service.SaveDraft(ctx, &PageSaveRequest{
		PageKey:       "player.manage",
		DraftRevision: &rev2,
		Type:          spec.PageTypeOperation,
		Title:         map[string]string{"zh-CN": "页面", "en-US": "页面 en"},
		Category:      spec.PageCategorySpec{Key: "player"},
		Operation:     testOperationPageSpec(),
		Bindings:      testPageBindings(),
	})
	require.NoError(t, err2)

	require.NoError(t, service.svcCtx.DB.Callback().Update().Before("gorm:update").
		Register("test.fail.pub.update", func(tx *gorm.DB) {
			if tableIs(tx, "published_page_specs") {
				_ = tx.AddError(errors.New("injected update failure"))
			}
		}))
	t.Cleanup(func() { _ = service.svcCtx.DB.Callback().Update().Remove("test.fail.pub.update") })

	resp, err := service.Publish(ctx, &PagePublishRequest{PageKey: "player.manage", DraftRevision: intPtrFinal(rev2 + 1)})
	require.Error(t, err)
	assert.Nil(t, resp)
}

// Publish transaction: pageModel.Upsert (page_specs update) fails.
func TestFinalPublish_PageUpsertFailure(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish", "pages:edit")
	rev := saveTestPageDraft(t, service, ctx)
	injectFinalUpdateFailure(t, service.svcCtx.DB, "test.fail.ps.update2", isPageSpecDest)

	resp, err := service.Publish(ctx, &PagePublishRequest{PageKey: "player.manage", DraftRevision: intPtrFinal(rev)})
	require.Error(t, err)
	assert.Nil(t, resp)
}

// ---------------------------------------------------------------------------
// Unpublish / Rollback error branches
// ---------------------------------------------------------------------------

func TestFinalUnpublish_UpsertError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish", "pages:edit")
	finalPublishedDraft(t, service, ctx)
	injectFinalUpdateFailure(t, service.svcCtx.DB, "test.fail.ps.update3", isPageSpecDest)

	resp, err := service.Unpublish(ctx, &PageUnpublishRequest{PageKey: "player.manage"})
	require.Error(t, err)
	assert.Nil(t, resp)
}

// Rollback: pageKey is empty in the target version's SpecJSON, so buildPageSpecJSON fails.
func TestFinalRollback_BuildSpecError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish", "pages:edit", "pages:rollback")
	rev := saveTestPageDraft(t, service, ctx)

	// Directly change version 1 to valid JSON with an empty pageKey.
	broken := `{"pageKey":"","type":"operation","title":{"zh-CN":"t"},"category":{"key":"player","labels":{"zh-CN":"玩家"}},"bindings":[]}`
	require.NoError(t, service.svcCtx.DB.Exec(
		"UPDATE page_versions SET spec_json = ? WHERE game_id = ? AND env = ? AND page_key = ? AND version = 1",
		broken, "demo-game", "development", "player.manage").Error)

	expected := rev
	resp, err := service.Rollback(ctx, &PageRollbackRequest{
		PageKey: "player.manage", VersionID: "1", ExpectedDraftRevision: &expected,
	})
	require.Error(t, err)
	assert.Nil(t, resp)
}

// Rollback: pageModel.Upsert fails.
func TestFinalRollback_UpsertError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish", "pages:edit", "pages:rollback")
	rev := saveTestPageDraft(t, service, ctx)
	injectFinalUpdateFailure(t, service.svcCtx.DB, "test.fail.ps.update1", isPageSpecDest)

	expected := rev
	resp, err := service.Rollback(ctx, &PageRollbackRequest{
		PageKey: "player.manage", VersionID: "1", ExpectedDraftRevision: &expected,
	})
	require.Error(t, err)
	assert.Nil(t, resp)
}

// Rollback: versionModel.Upsert (page_versions create) fails.
func TestFinalRollback_VersionUpsertError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish", "pages:edit", "pages:rollback")
	rev := saveTestPageDraft(t, service, ctx)
	injectFinalCreateFailure(t, service.svcCtx.DB, "test.fail.pv.create", isPageVersionDest)

	expected := rev
	resp, err := service.Rollback(ctx, &PageRollbackRequest{
		PageKey: "player.manage", VersionID: "1", ExpectedDraftRevision: &expected,
	})
	require.Error(t, err)
	assert.Nil(t, resp)
}

// ---------------------------------------------------------------------------
// applyPageSpecToModel / marshalPageSpec unit branches
// ---------------------------------------------------------------------------

func TestFinalApplyPageSpecToModel_MarshalError(t *testing.T) {
	p := &model.PageSpec{}
	ps := spec.PageSpec{
		PageKey:  "k",
		Type:     spec.PageTypeResource,
		Title:    spec.LocalizedText{"zh-CN": "标题", "en-US": "标题 en"},
		Category: spec.PageCategorySpec{Key: "player"},
		Resource: &spec.ResourcePageSpec{
			ListView: &spec.ListViewSpec{RowSchema: spec.JSONSchema("{invalid")},
		},
	}
	err := applyPageSpecToModel(p, ps)
	require.Error(t, err)
}

func TestFinalMarshalPageSpec_InvalidSchema(t *testing.T) {
	_, err := marshalPageSpec(spec.PageSpec{
		PageKey:  "k",
		Type:     spec.PageTypeResource,
		Title:    spec.LocalizedText{"zh-CN": "标题", "en-US": "标题 en"},
		Category: spec.PageCategorySpec{Key: "player"},
		Resource: &spec.ResourcePageSpec{
			ListView: &spec.ListViewSpec{RowSchema: spec.JSONSchema("{invalid")},
		},
	})
	require.Error(t, err)
}

// ---------------------------------------------------------------------------
// Bulk / Seed error branches
// ---------------------------------------------------------------------------

func TestFinalRebuildAllProposals_CapabilityTableMissing(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit")
	require.NoError(t, service.svcCtx.DB.Migrator().DropTable("resource_capabilities"))

	resp, err := service.RebuildAllProposals(ctx)
	require.Error(t, err)
	assert.Nil(t, resp)
}

func TestFinalBulkPublish_RebuildError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish")
	require.NoError(t, service.svcCtx.DB.Migrator().DropTable("resource_capabilities"))

	resp, err := service.BulkPublish(ctx, &PageBulkRequest{})
	require.Error(t, err)
	assert.Nil(t, resp)
}

func TestFinalBulkPublish_ListProposalsError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish", "pages:edit")
	// ListProposalsByStatus fails after Rebuild: inject an error on the first
	// page_proposals query.
	injectFinalQueryFailure(t, service.svcCtx.DB, "test.fail.pp.query", func(tx *gorm.DB) bool {
		return pageDestIs[model.PageProposal](tx)
	}, 1)

	resp, err := service.BulkPublish(ctx, &PageBulkRequest{})
	// If Rebuild also reads page_proposals, the error comes from Rebuild instead,
	// which is equally one of the target branches.
	require.Error(t, err)
	assert.Nil(t, resp)
}

func TestFinalBulkUnpublish_ListError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish", "pages:edit")
	require.NoError(t, service.svcCtx.DB.Migrator().DropTable("page_specs"))

	resp, err := service.BulkUnpublish(ctx, &PageBulkRequest{})
	require.Error(t, err)
	assert.Nil(t, resp)
}

func TestFinalBulkUnpublish_UnpublishFailure(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish", "pages:edit")
	finalPublishedDraft(t, service, ctx)
	injectFinalUpdateFailure(t, service.svcCtx.DB, "test.fail.ps.update4", isPageSpecDest)

	resp, err := service.BulkUnpublish(ctx, &PageBulkRequest{})
	require.NoError(t, err)
	require.Len(t, resp.Failed, 1)
	assert.Equal(t, "player.manage", resp.Failed[0]["pageKey"])
}

func TestFinalSeedDemoData_TermUpsertError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish", "pages:edit")
	v9bEnableTermDict(service)
	require.NoError(t, service.svcCtx.DB.Migrator().DropTable("term_dictionary"))

	resp, err := service.SeedDemoData(ctx, &PageSeedDemoRequest{})
	require.Error(t, err)
	assert.Nil(t, resp)
}

func intPtrFinal(v int) *int { return &v }
