package versioning

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/common/errorx"
	dashboardmerge "github.com/cuihairu/croupier/internal/dashboard/merge"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/cuihairu/croupier/internal/testdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	// Use a unique temp file per test to guarantee full isolation.
	// In-memory SQLite can share state across GORM connections.
	tmpFile := filepath.Join(t.TempDir(), "test.db")
	db, err := gorm.Open(sqlite.Open(tmpFile), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)

	err = db.AutoMigrate(
		&model.FunctionContract{},
		&model.ResourceCapability{},
		&model.CapabilitySemantics{},
		&model.CapabilitySemanticVersion{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.BlockedProposalIssue{},
		&model.PageSpec{},
		&model.PublishedPageSpec{},
		&model.PageVersion{},
	)
	require.NoError(t, err)

	return db
}

type localVersioningPublisher struct {
	service *Service
}

func (p localVersioningPublisher) PublishVersioningDraft(ctx context.Context, gameID, env, actor, pageKey string, expectedDraftRevision int, reason string) (int, error) {
	page, err := p.service.pageModel.FindByScopeAndPageKey(ctx, gameID, env, pageKey)
	if err != nil {
		return 0, err
	}
	if page.DraftRevision != expectedDraftRevision {
		return 0, fmt.Errorf("page draft revision conflict: expected %d, current %d", expectedDraftRevision, page.DraftRevision)
	}
	pageSpec, err := pageSpecFromModel(page)
	if err != nil {
		return 0, err
	}
	contracts, err := p.service.buildBindingContracts(ctx, gameID, env, pageSpec.Bindings)
	if err != nil {
		return 0, err
	}
	specJSON, err := marshalPageSpec(pageSpec)
	if err != nil {
		return 0, err
	}
	contractsJSON, err := json.Marshal(contracts)
	if err != nil {
		return 0, err
	}
	now := time.Now()
	publishedModel := model.NewPublishedPageSpecModel(p.service.db)
	pageVersionModel := model.NewPageVersionModel(p.service.db)
	nextVersion, err := pageVersionModel.GetNextVersion(ctx, gameID, env, pageKey)
	if err != nil {
		return 0, err
	}
	if err := publishedModel.DeactivatePage(ctx, gameID, env, pageKey, now); err != nil {
		return 0, err
	}
	if err := publishedModel.Create(ctx, &model.PublishedPageSpec{
		GameID: gameID, Env: env, PageKey: pageKey, Version: nextVersion,
		SpecJSON: specJSON, BindingContractsJSON: string(contractsJSON),
		RendererSchemaVersion: rendererSchemaVersion, BaseProposalKey: page.BaseProposalKey,
		BaseProposalVersion: page.BaseProposalVersion, Active: true, PublishedAt: now, PublishedBy: actor,
	}); err != nil {
		return 0, err
	}
	page.Status = "published"
	page.PublishedActive = true
	page.PublishedVersion = nextVersion
	page.DraftRevision = nextVersion
	page.UpdatedAt = now
	page.UpdatedBy = actor
	if err := model.NewPageSpecModel(p.service.db).Upsert(ctx, page); err != nil {
		return 0, err
	}
	if err := pageVersionModel.UpsertByScopePageKeyVersion(ctx, &model.PageVersion{
		GameID: gameID, Env: env, PageKey: pageKey, Version: nextVersion,
		SpecJSON: specJSON, Status: "published", Message: reason, CreatedBy: actor, CreatedAt: now,
	}); err != nil {
		return 0, err
	}
	return nextVersion, nil
}

func createVersioningTestPage(db *gorm.DB, gameID, env string, page spec.PageSpec) error {
	raw, err := json.Marshal(page)
	if err != nil {
		return err
	}
	modelPage := &model.PageSpec{
		GameID:        gameID,
		Env:           env,
		PageKey:       page.PageKey,
		Type:          string(page.Type),
		ResourceKey:   page.ResourceKey,
		CategoryKey:   page.Category.Key,
		CategoryOrder: page.Category.Order,
		Order:         page.Order,
		SpecJSON:      string(raw),
		Status:        "draft",
		DraftRevision: 1,
		UpdatedAt:     time.Now(),
	}
	if err := modelPage.SetTitle(page.Title); err != nil {
		return err
	}
	return model.NewPageSpecModel(db).Upsert(context.Background(), modelPage)
}

func createVersioningTestPageVersion(
	db *gorm.DB,
	gameID, env string,
	page spec.PageSpec,
	version int,
	message string,
) error {
	raw, err := marshalPageSpec(page)
	if err != nil {
		return err
	}
	return model.NewPageVersionModel(db).UpsertByScopePageKeyVersion(context.Background(), &model.PageVersion{
		GameID:    gameID,
		Env:       env,
		PageKey:   page.PageKey,
		Version:   version,
		SpecJSON:  raw,
		Status:    "draft",
		Message:   message,
		CreatedBy: "tester",
		CreatedAt: time.Now(),
	})
}

func seedVersioningMergeFixture(
	t *testing.T,
	db *gorm.DB,
	basePage spec.PageSpec,
	draftPage spec.PageSpec,
	latestPage spec.PageSpec,
) {
	t.Helper()

	ctx := context.Background()
	proposalModel := model.NewPageProposalModel(db)
	proposalVersionModel := model.NewPageProposalVersionModel(db)
	pageModel := model.NewPageSpecModel(db)

	proposalKey := proposalKeyForPage(basePage.Type, basePage.Bindings[0].FunctionID)
	proposal := &model.PageProposal{
		GameID:           "demo-game",
		Env:              "development",
		ProposalKey:      proposalKey,
		PageKey:          basePage.PageKey,
		PageType:         string(basePage.Type),
		ResourceKey:      basePage.ResourceKey,
		Quality:          "basic",
		GeneratorVersion: "test",
		FunctionDigest:   "digest-v1",
		Title:            localizedTextToJSONMap(basePage.Title),
		Description:      localizedTextToJSONMap(basePage.Description),
		CategoryKey:      basePage.Category.Key,
		PageSpec:         jsonValue(basePage),
		Status:           dbenum.ProposalStatusPending,
		UpdatedAt:        time.Now(),
		UpdatedBy:        "tester",
	}
	require.NoError(t, proposalModel.UpsertProposal(ctx, proposal))
	_, err := createProposalVersionSnapshot(ctx, proposalVersionModel, proposal, "seed base proposal", "tester")
	require.NoError(t, err)

	proposal.FunctionDigest = "digest-v2"
	proposal.Title = localizedTextToJSONMap(latestPage.Title)
	proposal.Description = localizedTextToJSONMap(latestPage.Description)
	proposal.CategoryKey = latestPage.Category.Key
	proposal.PageSpec = jsonValue(latestPage)
	proposal.UpdatedAt = time.Now().Add(time.Second)
	proposal.UpdatedBy = "tester"
	require.NoError(t, proposalModel.UpsertProposal(ctx, proposal))
	_, err = createProposalVersionSnapshot(ctx, proposalVersionModel, proposal, "seed latest proposal", "tester")
	require.NoError(t, err)

	require.NoError(t, createVersioningTestPage(db, "demo-game", "development", draftPage))
	pageRecord, err := pageModel.FindByScopeAndPageKey(ctx, "demo-game", "development", draftPage.PageKey)
	require.NoError(t, err)
	pageRecord.BaseProposalKey = proposalKey
	pageRecord.BaseProposalVersion = 1
	pageRecord.DraftRevision = 1
	pageRecord.UpdatedBy = "tester"
	pageRecord.UpdatedAt = time.Now()
	require.NoError(t, pageModel.Upsert(ctx, pageRecord))
	require.NoError(t, createVersioningTestPageVersion(db, "demo-game", "development", draftPage, 1, "seed draft"))
}

func boolPtr(value bool) *bool {
	return &value
}

func TestVersioningService_GetChangeChain(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewService(db)

	// Create some contracts
	contractModel := model.NewFunctionContractModel(db)
	err := contractModel.UpsertContract(ctx, &model.FunctionContract{
		GameID:      "demo-game",
		Env:         "development",
		FunctionID:  "player.list",
		Version:     "1.0.0",
		Enabled:     true,
		ResourceKey: "player",
		Capability:  dbenum.CapabilityCollectionQuery,
		UpdatedAt:   time.Now(),
	})
	require.NoError(t, err)
	require.NoError(t, createVersioningTestPage(db, "demo-game", "development", spec.PageSpec{
		PageKey:     "resource--player",
		Type:        spec.PageTypeResource,
		ResourceKey: "player",
		Title:       spec.LocalizedText{"zh-CN": "Player"},
		Category:    spec.PageCategorySpec{Key: "player"},
		Bindings: []spec.PageFunctionBinding{{
			ID:         "query",
			FunctionID: "player.list",
			Usage:      spec.BindingUsageQuery,
			Execution:  spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
		}},
	}))

	// Get change chain
	chain, err := service.GetChangeChain(ctx, &GetChangeChainRequest{
		GameID:  "demo-game",
		Env:     "development",
		PageKey: "resource--player",
	})
	require.NoError(t, err)
	assert.NotNil(t, chain)
	assert.Equal(t, "resource--player", chain.PageKey)
	assert.Equal(t, "player", chain.ResourceKey)
	assert.Len(t, chain.Items, 1)
}

func TestVersioningService_Diff(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewService(db)

	// Create semantics
	semanticsModel := model.NewCapabilitySemanticsModel(db)
	_, err := semanticsModel.UpsertSemantics(ctx, &model.CapabilitySemantics{
		GameID:        "demo-game",
		Env:           "development",
		ResourceKey:   "player",
		IdentityField: "player_id",
	})
	require.NoError(t, err)
	require.NoError(t, createVersioningTestPage(db, "demo-game", "development", spec.PageSpec{
		PageKey:     "resource--player",
		Type:        spec.PageTypeResource,
		ResourceKey: "player",
		Title:       spec.LocalizedText{"zh-CN": "Player"},
		Category:    spec.PageCategorySpec{Key: "player"},
	}))

	// Get diff
	diff, err := service.Diff(ctx, &DiffRequest{
		GameID:      "demo-game",
		Env:         "development",
		PageKey:     "resource--player",
		FromVersion: 1,
		ToVersion:   1,
	})
	require.NoError(t, err)
	assert.NotNil(t, diff)
	assert.Contains(t, diff.Summary, "changes")
}

func TestVersioningService_MergeReject(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewService(db)

	// Test reject merge (should work without any data)
	result, err := service.Merge(ctx, &MergeRequest{
		GameID:   "demo-game",
		Env:      "development",
		PageKey:  "resource--player",
		Strategy: MergeStrategyReject,
	})
	require.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "all changes rejected", result.Message)
}

func TestVersioningService_MergeAutoNoDraft(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewService(db)

	// Test auto merge without draft should fail
	_, err := service.Merge(ctx, &MergeRequest{
		GameID:                "demo-game",
		Env:                   "development",
		PageKey:               "resource--player",
		ExpectedDraftRevision: 1,
		Strategy:              MergeStrategyAuto,
	})
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "page draft not found")
}

func TestVersioningService_MergeManualRequiresExactConflictResolutions(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewService(db)

	basePage := spec.PageSpec{
		PageKey:  "operation--player.ban",
		Type:     spec.PageTypeOperation,
		Title:    spec.LocalizedText{"zh-CN": "封禁玩家"},
		Category: spec.PageCategorySpec{Key: "player"},
		Bindings: []spec.PageFunctionBinding{{
			ID:         "run",
			FunctionID: "player.ban",
			Usage:      spec.BindingUsageAction,
			Execution:  spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
		}},
		Operation: &spec.OperationPageSpec{
			Form: &spec.FormPresentationSpec{
				JSONSchema: spec.JSONSchema(`{"type":"object","properties":{"playerId":{"type":"string"}}}`),
				Fields: []spec.FormFieldSpec{{
					Key:      "playerId",
					Label:    spec.LocalizedText{"zh-CN": "玩家ID"},
					Required: boolPtr(true),
				}},
			},
			Confirm: &spec.ConfirmActionSpec{
				Title:       spec.LocalizedText{"zh-CN": "确认封禁"},
				ConfirmText: spec.LocalizedText{"zh-CN": "确认"},
				BindingID:   "run",
			},
		},
	}
	draftPage := basePage
	draftPage.Operation = &spec.OperationPageSpec{
		Form: basePage.Operation.Form,
		Confirm: &spec.ConfirmActionSpec{
			Title:       spec.LocalizedText{"zh-CN": "人工确认封禁"},
			ConfirmText: spec.LocalizedText{"zh-CN": "确认"},
			BindingID:   "run",
		},
	}
	latestPage := basePage
	latestPage.Title = spec.LocalizedText{"zh-CN": "封禁玩家操作"}
	latestPage.Operation = &spec.OperationPageSpec{
		Form: basePage.Operation.Form,
		Confirm: &spec.ConfirmActionSpec{
			Title:       spec.LocalizedText{"zh-CN": "封禁前确认"},
			ConfirmText: spec.LocalizedText{"zh-CN": "确认"},
			BindingID:   "run",
		},
	}
	seedVersioningMergeFixture(t, db, basePage, draftPage, latestPage)

	_, err := service.Merge(ctx, &MergeRequest{
		GameID:                "demo-game",
		Env:                   "development",
		PageKey:               "operation--player.ban",
		ExpectedDraftRevision: 1,
		Strategy:              MergeStrategyManual,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "manual merge must resolve exactly the current conflicts")
	assert.Contains(t, err.Error(), "operation.confirm")
}

func TestVersioningService_MergeManualDryRunReturnsPreview(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewService(db)

	basePage := spec.PageSpec{
		PageKey:  "operation--player.ban",
		Type:     spec.PageTypeOperation,
		Title:    spec.LocalizedText{"zh-CN": "封禁玩家"},
		Category: spec.PageCategorySpec{Key: "player"},
		Bindings: []spec.PageFunctionBinding{{
			ID:         "run",
			FunctionID: "player.ban",
			Usage:      spec.BindingUsageAction,
			Execution:  spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
		}},
		Operation: &spec.OperationPageSpec{
			Form: &spec.FormPresentationSpec{
				JSONSchema: spec.JSONSchema(`{"type":"object","properties":{"playerId":{"type":"string"}}}`),
				Fields: []spec.FormFieldSpec{{
					Key:      "playerId",
					Label:    spec.LocalizedText{"zh-CN": "玩家ID"},
					Required: boolPtr(true),
				}},
			},
			Confirm: &spec.ConfirmActionSpec{
				Title:       spec.LocalizedText{"zh-CN": "确认封禁"},
				ConfirmText: spec.LocalizedText{"zh-CN": "确认"},
				BindingID:   "run",
			},
		},
	}
	draftPage := basePage
	draftPage.Operation = &spec.OperationPageSpec{
		Form: basePage.Operation.Form,
		Confirm: &spec.ConfirmActionSpec{
			Title:       spec.LocalizedText{"zh-CN": "人工确认封禁"},
			ConfirmText: spec.LocalizedText{"zh-CN": "确认"},
			BindingID:   "run",
		},
	}
	latestPage := basePage
	latestPage.Title = spec.LocalizedText{"zh-CN": "封禁玩家操作"}
	latestPage.Operation = &spec.OperationPageSpec{
		Form: basePage.Operation.Form,
		Confirm: &spec.ConfirmActionSpec{
			Title:       spec.LocalizedText{"zh-CN": "封禁前确认"},
			ConfirmText: spec.LocalizedText{"zh-CN": "确认"},
			BindingID:   "run",
		},
	}
	seedVersioningMergeFixture(t, db, basePage, draftPage, latestPage)

	result, err := service.Merge(ctx, &MergeRequest{
		GameID:   "demo-game",
		Env:      "development",
		PageKey:  "operation--player.ban",
		Strategy: MergeStrategyManual,
		DryRun:   true,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, result.Merged)
	assert.Equal(t, 1, result.Conflicts)
	require.Len(t, result.AutoMergeItems, 1)
	require.Len(t, result.ConflictItems, 1)
	assert.Equal(t, "operation.confirm", result.ConflictItems[0].Field)

	pageRecord, err := model.NewPageSpecModel(db).FindByScopeAndPageKey(ctx, "demo-game", "development", "operation--player.ban")
	require.NoError(t, err)
	assert.Equal(t, 1, pageRecord.DraftRevision)
	assert.Equal(t, 1, pageRecord.BaseProposalVersion)
}

func TestVersioningService_MergeManualAppliesAutoAndConflictResolutions(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewService(db)

	basePage := spec.PageSpec{
		PageKey:  "operation--player.ban",
		Type:     spec.PageTypeOperation,
		Title:    spec.LocalizedText{"zh-CN": "封禁玩家"},
		Category: spec.PageCategorySpec{Key: "player"},
		Bindings: []spec.PageFunctionBinding{{
			ID:         "run",
			FunctionID: "player.ban",
			Usage:      spec.BindingUsageAction,
			Execution:  spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
		}},
		Operation: &spec.OperationPageSpec{
			Form: &spec.FormPresentationSpec{
				JSONSchema: spec.JSONSchema(`{"type":"object","properties":{"playerId":{"type":"string"}}}`),
				Fields: []spec.FormFieldSpec{{
					Key:      "playerId",
					Label:    spec.LocalizedText{"zh-CN": "玩家ID"},
					Required: boolPtr(true),
				}},
			},
			Confirm: &spec.ConfirmActionSpec{
				Title:       spec.LocalizedText{"zh-CN": "确认封禁"},
				ConfirmText: spec.LocalizedText{"zh-CN": "确认"},
				BindingID:   "run",
			},
		},
	}
	draftPage := basePage
	draftPage.Operation = &spec.OperationPageSpec{
		Form: basePage.Operation.Form,
		Confirm: &spec.ConfirmActionSpec{
			Title:       spec.LocalizedText{"zh-CN": "人工确认封禁"},
			ConfirmText: spec.LocalizedText{"zh-CN": "确认"},
			BindingID:   "run",
		},
	}
	latestPage := basePage
	latestPage.Title = spec.LocalizedText{"zh-CN": "封禁玩家操作"}
	latestPage.Operation = &spec.OperationPageSpec{
		Form: basePage.Operation.Form,
		Confirm: &spec.ConfirmActionSpec{
			Title:       spec.LocalizedText{"zh-CN": "封禁前确认"},
			ConfirmText: spec.LocalizedText{"zh-CN": "确认"},
			BindingID:   "run",
		},
	}
	seedVersioningMergeFixture(t, db, basePage, draftPage, latestPage)

	result, err := service.Merge(ctx, &MergeRequest{
		GameID:                "demo-game",
		Env:                   "development",
		PageKey:               "operation--player.ban",
		ExpectedDraftRevision: 1,
		Strategy:              MergeStrategyManual,
		Conflicts: []ConflictResolution{{
			Path:      "operation.confirm",
			AcceptNew: true,
		}},
		Reason: "manual review",
	})
	require.NoError(t, err)
	assert.Equal(t, 0, result.Conflicts)
	assert.Equal(t, 2, result.DraftRevision)
	assert.Contains(t, result.Message, "resolved 1 conflicts")

	pageRecord, err := model.NewPageSpecModel(db).FindByScopeAndPageKey(ctx, "demo-game", "development", "operation--player.ban")
	require.NoError(t, err)
	assert.Equal(t, 2, pageRecord.DraftRevision)
	assert.Equal(t, 2, pageRecord.BaseProposalVersion)

	pageSpec, err := pageSpecFromModel(pageRecord)
	require.NoError(t, err)
	assert.Equal(t, latestPage.Title["zh-CN"], pageSpec.Title["zh-CN"])
	require.NotNil(t, pageSpec.Operation)
	require.NotNil(t, pageSpec.Operation.Confirm)
	assert.Equal(t, latestPage.Operation.Confirm.Title["zh-CN"], pageSpec.Operation.Confirm.Title["zh-CN"])

	versions, err := model.NewPageVersionModel(db).ListByScopeAndPageKey(ctx, "demo-game", "development", "operation--player.ban")
	require.NoError(t, err)
	require.Len(t, versions, 2)
	assert.Equal(t, 2, versions[0].Version)
	assert.Equal(t, "manual review", versions[0].Message)
}

func TestVersioningService_RollbackDraftRejectsStaleRevision(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewService(db)
	page := spec.PageSpec{
		PageKey:     "resource--player",
		Type:        spec.PageTypeResource,
		ResourceKey: "player",
		Title:       spec.LocalizedText{"zh-CN": "玩家"},
		Category:    spec.PageCategorySpec{Key: "player"},
	}
	restored := page
	restored.Title = spec.LocalizedText{"zh-CN": "旧版玩家"}
	require.NoError(t, createVersioningTestPage(db, "demo-game", "development", page))
	require.NoError(t, createVersioningTestPageVersion(db, "demo-game", "development", restored, 2, "old draft"))

	_, err := service.RollbackDraft(ctx, &RollbackRequest{
		GameID:                "demo-game",
		Env:                   "development",
		PageKey:               "resource--player",
		ExpectedDraftRevision: 2,
		Version:               2,
		Reason:                "test rollback",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "page draft revision conflict")

	current, findErr := model.NewPageSpecModel(db).FindByScopeAndPageKey(ctx, "demo-game", "development", "resource--player")
	require.NoError(t, findErr)
	assert.Equal(t, 1, current.DraftRevision)
	assert.Equal(t, page.Title["zh-CN"], current.GetTitle()["zh-CN"])
}

func TestVersioningService_RollbackPublishRejectsStaleRevision(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewService(db)
	page := spec.PageSpec{
		PageKey:     "resource--player",
		Type:        spec.PageTypeResource,
		ResourceKey: "player",
		Title:       spec.LocalizedText{"zh-CN": "玩家"},
		Category:    spec.PageCategorySpec{Key: "player"},
	}
	published := page
	published.Title = spec.LocalizedText{"zh-CN": "已发布旧版玩家"}
	require.NoError(t, createVersioningTestPage(db, "demo-game", "development", page))
	publishedJSON, err := marshalPageSpec(published)
	require.NoError(t, err)
	require.NoError(t, model.NewPublishedPageSpecModel(db).Create(ctx, &model.PublishedPageSpec{
		GameID:                "demo-game",
		Env:                   "development",
		PageKey:               "resource--player",
		Version:               1,
		SpecJSON:              publishedJSON,
		RendererSchemaVersion: "page-spec:1",
		Active:                true,
		PublishedAt:           time.Now(),
		PublishedBy:           "tester",
	}))

	_, err = service.RollbackPublish(ctx, &RollbackRequest{
		GameID:                "demo-game",
		Env:                   "development",
		PageKey:               "resource--player",
		ExpectedDraftRevision: 2,
		Version:               1,
		Reason:                "test rollback",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "page draft revision conflict")

	current, findErr := model.NewPageSpecModel(db).FindByScopeAndPageKey(ctx, "demo-game", "development", "resource--player")
	require.NoError(t, findErr)
	assert.Equal(t, 1, current.DraftRevision)
	assert.Equal(t, page.Title["zh-CN"], current.GetTitle()["zh-CN"])
}

func TestVersioningService_PublishEntriesRequirePublishPermission(t *testing.T) {
	db := setupTestDB(t)
	service := NewService(db)
	service.SetPermissionGuard(func(context.Context, string) error {
		return errorx.NewForbidden("无权发布页面")
	})

	rollback, rollbackErr := service.RollbackPublish(context.Background(), &RollbackRequest{
		GameID:                "demo-game",
		Env:                   "development",
		PageKey:               "player.manage",
		Version:               1,
		ExpectedDraftRevision: 1,
	})
	require.Nil(t, rollback)
	require.ErrorContains(t, rollbackErr, "无权发布页面")

	republish, republishErr := service.Republish(context.Background(), &RepublishRequest{
		GameID:  "demo-game",
		Env:     "development",
		PageKey: "player.manage",
	})
	require.Nil(t, republish)
	require.ErrorContains(t, republishErr, "无权发布页面")
}

func TestVersioningService_RepublishRequiresCanonicalPublisher(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	pageCtx := svc.WithGameScope(ctx, svc.GameScope{GameID: "demo-game", Env: "development"})
	require.NoError(t, createVersioningTestPage(db, "demo-game", "development", spec.PageSpec{
		PageKey:  "operation--canonical-missing",
		Type:     spec.PageTypeOperation,
		Title:    spec.LocalizedText{"zh-CN": "canonical missing"},
		Category: spec.PageCategorySpec{Key: "player"},
	}))

	service := NewService(db)
	result, err := service.Republish(pageCtx, &RepublishRequest{
		GameID: "demo-game", Env: "development", PageKey: "operation--canonical-missing",
	})
	require.Nil(t, result)
	require.ErrorContains(t, err, "canonical versioning publisher is not configured")
}

func TestVersioningService_MergeRejectsStaleRevision(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewService(db)

	basePage := spec.PageSpec{
		PageKey:  "operation--player.ban",
		Type:     spec.PageTypeOperation,
		Title:    spec.LocalizedText{"zh-CN": "封禁玩家"},
		Category: spec.PageCategorySpec{Key: "player"},
		Bindings: []spec.PageFunctionBinding{{
			ID: "run", FunctionID: "player.ban", Usage: spec.BindingUsageAction,
			Execution: spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
		}},
		Operation: &spec.OperationPageSpec{},
	}
	draftPage := basePage
	latestPage := basePage
	latestPage.Title = spec.LocalizedText{"zh-CN": "新版封禁玩家"}
	seedVersioningMergeFixture(t, db, basePage, draftPage, latestPage)

	_, err := service.Merge(ctx, &MergeRequest{
		GameID:                "demo-game",
		Env:                   "development",
		PageKey:               basePage.PageKey,
		ExpectedDraftRevision: 2,
		Strategy:              MergeStrategyAuto,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "page draft revision conflict")
}

func TestVersioningService_RegenerateProposal(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewService(db)

	// Create semantics and contracts first
	semanticsModel := model.NewCapabilitySemanticsModel(db)
	_, err := semanticsModel.UpsertSemantics(ctx, &model.CapabilitySemantics{
		GameID:      "demo-game",
		Env:         "development",
		ResourceKey: "player",
	})
	require.NoError(t, err)

	contractModel := model.NewFunctionContractModel(db)
	err = contractModel.UpsertContract(ctx, &model.FunctionContract{
		GameID:      "demo-game",
		Env:         "development",
		FunctionID:  "player.list",
		Version:     "1.0.0",
		Enabled:     true,
		ResourceKey: "player",
		Capability:  dbenum.CapabilityCollectionQuery,
		UpdatedAt:   time.Now(),
	})
	require.NoError(t, err)
	require.NoError(t, createVersioningTestPage(db, "demo-game", "development", spec.PageSpec{
		PageKey:     "resource--player",
		Type:        spec.PageTypeResource,
		ResourceKey: "player",
		Title:       spec.LocalizedText{"zh-CN": "Player"},
		Category:    spec.PageCategorySpec{Key: "player"},
		Bindings: []spec.PageFunctionBinding{{
			ID:         "query",
			FunctionID: "player.list",
			Usage:      spec.BindingUsageQuery,
			Execution:  spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
		}},
	}))

	// Regenerate proposal
	result, err := service.RegenerateProposal(ctx, &RegenerateProposalRequest{
		GameID:  "demo-game",
		Env:     "development",
		PageKey: "resource--player",
	})
	require.NoError(t, err)
	assert.NotNil(t, result)
	assert.Contains(t, result.Message, "regenerated")
}

func TestVersioningService_RepublishNoDraft(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewService(db)

	// Republish without draft should fail
	_, err := service.Republish(ctx, &RepublishRequest{
		GameID:  "demo-game",
		Env:     "development",
		PageKey: "resource--player",
		Reason:  "test republish",
	})
	assert.Error(t, err)
}

func TestProposalKeyForPage(t *testing.T) {
	assert.Equal(t, "operation:mail.send", proposalKeyForPage(spec.PageTypeOperation, "mail.send"))
	assert.Equal(t, "task:reward.batch", proposalKeyForPage(spec.PageTypeTask, "reward.batch"))
	assert.Equal(t, "report:analytics.retention", proposalKeyForPage(spec.PageTypeReport, "analytics.retention"))
	assert.Empty(t, proposalKeyForPage(spec.PageTypeOperation, ""))
}

func TestMergeMessage(t *testing.T) {
	msg := mergeMessage(0, 0, false)
	assert.Equal(t, "no contract changes require merge", msg)

	msg2 := mergeMessage(1, 0, false)
	assert.Contains(t, msg2, "found 1 safe changes")

	msg3 := mergeMessage(0, 2, false)
	assert.Contains(t, msg3, "2 conflicts")

	msg4 := mergeMessage(1, 0, true)
	assert.Contains(t, msg4, "auto-merged 1")

	msg5 := mergeMessage(1, 1, true)
	assert.Contains(t, msg5, "auto-merged 1")
	assert.Contains(t, msg5, "1 conflicts")
}

func TestJsonString(t *testing.T) {
	assert.Equal(t, json.RawMessage(`"hello"`), jsonString("hello"))
	assert.Equal(t, json.RawMessage(`""`), jsonString(""))
	assert.Equal(t, json.RawMessage(`"test"`), jsonString("test"))
}

func TestFirstNonEmpty(t *testing.T) {
	assert.Equal(t, "a", firstNonEmpty("a", "b", "c"))
	assert.Equal(t, "b", firstNonEmpty("", "b", "c"))
	assert.Equal(t, "c", firstNonEmpty("", "", "c"))
	assert.Empty(t, firstNonEmpty("", "", ""))
}

func TestSamePageSpec(t *testing.T) {
	// Test empty specs
	spec1 := spec.PageSpec{}
	spec2 := spec.PageSpec{}
	assert.True(t, samePageSpec(spec1, spec2))

	// Test with same page key
	spec3 := spec.PageSpec{PageKey: "test"}
	spec4 := spec.PageSpec{PageKey: "test"}
	assert.True(t, samePageSpec(spec3, spec4))

	// Test with different page key
	spec5 := spec.PageSpec{PageKey: "test1"}
	spec6 := spec.PageSpec{PageKey: "test2"}
	assert.False(t, samePageSpec(spec5, spec6))
}

func TestDigestRaw(t *testing.T) {
	digest1 := digestRaw([]byte("test"))
	digest2 := digestRaw([]byte("test"))
	assert.Equal(t, digest1, digest2)

	digest3 := digestRaw([]byte("different"))
	assert.NotEqual(t, digest1, digest3)
}

func TestPageSpecFromProposalSnapshot(t *testing.T) {
	tests := []struct {
		merged    int
		conflicts int
		changed   bool
		expected  string
	}{
		{0, 0, false, "no contract changes require merge"},
		{1, 0, false, "found 1 safe changes and 0 conflicts; no draft change written"},
		{0, 2, false, "found 0 safe changes and 2 conflicts; no draft change written"},
		{1, 0, true, "auto-merged 1 safe changes"},
		{1, 1, true, "auto-merged 1 safe changes; 1 conflicts still require manual review"},
	}

	for _, tt := range tests {
		result := mergeMessage(tt.merged, tt.conflicts, tt.changed)
		assert.Equal(t, tt.expected, result)
	}
}

func TestDigestRawV3(t *testing.T) {
	// Test same input
	d1 := digestRaw([]byte("test"))
	d2 := digestRaw([]byte("test"))
	assert.Equal(t, d1, d2)

	// Test different input
	d3 := digestRaw([]byte("different"))
	assert.NotEqual(t, d1, d3)
}

func TestFirstNonEmptyV3(t *testing.T) {
	assert.Equal(t, "a", firstNonEmpty("a", "b", "c"))
	assert.Equal(t, "b", firstNonEmpty("", "b", "c"))
	assert.Equal(t, "c", firstNonEmpty("", "", "c"))
	assert.Empty(t, firstNonEmpty("", "", ""))
}

func TestSamePageSpecV3(t *testing.T) {
	// Test empty specs
	spec1 := spec.PageSpec{}
	spec2 := spec.PageSpec{}
	assert.True(t, samePageSpec(spec1, spec2))

	// Test same page key
	spec3 := spec.PageSpec{PageKey: "test"}
	spec4 := spec.PageSpec{PageKey: "test"}
	assert.True(t, samePageSpec(spec3, spec4))

	// Test different page key
	spec5 := spec.PageSpec{PageKey: "test1"}
	spec6 := spec.PageSpec{PageKey: "test2"}
	assert.False(t, samePageSpec(spec5, spec6))
}

func TestApplyAutoMergeItemsAppliesResourceDefaultSort(t *testing.T) {
	page := spec.PageSpec{
		Type: spec.PageTypeResource,
		Resource: &spec.ResourcePageSpec{ListView: &spec.ListViewSpec{
			DefaultSort: &spec.SortSpec{Field: "name", Order: "asc"},
		}},
	}
	merged, err := applyAutoMergeItems(page, []dashboardmerge.MergeItem{{
		Field:       "resource.listView.defaultSort",
		MergedValue: json.RawMessage(`{"field":"level","order":"desc"}`),
	}})
	require.NoError(t, err)
	require.NotNil(t, merged.Resource)
	require.NotNil(t, merged.Resource.ListView)
	require.NotNil(t, merged.Resource.ListView.DefaultSort)
	assert.Equal(t, "level", merged.Resource.ListView.DefaultSort.Field)
	assert.Equal(t, "desc", merged.Resource.ListView.DefaultSort.Order)
}

func TestNewService(t *testing.T) {
	db := setupTestDB(t)
	service := NewService(db)
	assert.NotNil(t, service)
	assert.NotNil(t, service.db)
	assert.NotNil(t, service.contractModel)
	assert.NotNil(t, service.semanticsModel)
	assert.NotNil(t, service.proposalModel)
	assert.NotNil(t, service.proposalVersionModel)
}

// TestVersioningService_MergeApplyAutoMergeErrorViaSeam injects AutoMerge items
// carrying out-of-whitelist fields through the threeWayMerge seam, driving the
// fail-fast branch of applyAutoMergeItems under both strategies (ThreeWayMerge
// output is always whitelisted; unreachable in production; see service.go call sites).
func TestVersioningService_MergeApplyAutoMergeErrorViaSeam(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewService(db)

	basePage := spec.PageSpec{
		PageKey:  "operation--player.ban",
		Type:     spec.PageTypeOperation,
		Title:    spec.LocalizedText{"zh-CN": "封禁玩家"},
		Category: spec.PageCategorySpec{Key: "player"},
		Bindings: []spec.PageFunctionBinding{{
			ID:         "run",
			FunctionID: "player.ban",
			Usage:      spec.BindingUsageAction,
			Execution:  spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
		}},
		Operation: &spec.OperationPageSpec{
			Form: &spec.FormPresentationSpec{JSONSchema: spec.JSONSchema(`{"type":"object"}`)},
		},
	}
	draftPage := basePage
	latestPage := basePage
	latestPage.Title = spec.LocalizedText{"zh-CN": "改版标题"}
	seedVersioningMergeFixture(t, db, basePage, draftPage, latestPage)

	orig := threeWayMerge
	threeWayMerge = func(base, draft, latest spec.PageSpec) dashboardmerge.MergeResult {
		return dashboardmerge.MergeResult{
			AutoMerge: []dashboardmerge.MergeItem{{Field: "bogus.unsupported.field"}},
		}
	}
	t.Cleanup(func() { threeWayMerge = orig })

	// Manual strategy: with no conflicts the resolution check passes and apply fails.
	_, err := service.Merge(ctx, &MergeRequest{
		GameID:                "demo-game",
		Env:                   "development",
		PageKey:               "operation--player.ban",
		ExpectedDraftRevision: 1,
		Strategy:              MergeStrategyManual,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported auto-merge field")

	// Auto strategy: the same fail-fast.
	_, err = service.Merge(ctx, &MergeRequest{
		GameID:                "demo-game",
		Env:                   "development",
		PageKey:               "operation--player.ban",
		ExpectedDraftRevision: 1,
		Strategy:              MergeStrategyAuto,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported auto-merge field")
}
