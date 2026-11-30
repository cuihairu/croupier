package service

// This file only fills coverage holes (gap-fill): it adds cases for reachable branches not yet covered
// in contract_service.go / proposal_service.go. It does not modify product code.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// --- helpers ---------------------------------------------------------------

// matchTable resolves a statement's target table at gorm:query / gorm:create callback trigger points:
// in the Query chain Statement.Table may not be parsed yet (Scan/Model parse lazily).
func matchTable(tx *gorm.DB, table string) bool {
	if tx.Statement == nil {
		return false
	}
	if tx.Statement.Table == "" && tx.Statement.Model != nil {
		_ = tx.Statement.Parse(tx.Statement.Model)
	}
	return tx.Statement.Table == table
}

// injectWriteFailCallback makes gorm writes (create/update) on the given table fail, reads pass through.
func injectWriteFailCallback(db *gorm.DB, table string) (remove func()) {
	name := "test.failwrite." + table
	fail := func(tx *gorm.DB) {
		if matchTable(tx, table) {
			_ = tx.AddError(errors.New("injected failure for " + table))
		}
	}
	_ = db.Callback().Create().Before("gorm:create").Register(name, fail)
	_ = db.Callback().Update().Before("gorm:update").Register(name, fail)
	return func() {
		_ = db.Callback().Create().Remove(name)
		_ = db.Callback().Update().Remove(name)
	}
}

// injectFailCallback makes gorm statements (create/update/query/delete) on the given table fail.
func injectFailCallback(db *gorm.DB, table string) (remove func()) {
	name := "test.fail." + table
	fail := func(tx *gorm.DB) {
		if matchTable(tx, table) {
			_ = tx.AddError(errors.New("injected failure for " + table))
		}
	}
	_ = db.Callback().Create().Before("gorm:create").Register(name, fail)
	_ = db.Callback().Update().Before("gorm:update").Register(name, fail)
	// gorm's Scan goes through the Row callback chain (not Query) while Find goes through Query: block both.
	_ = db.Callback().Query().Before("gorm:query").Register(name, fail)
	_ = db.Callback().Row().Before("gorm:row").Register(name, fail)
	_ = db.Callback().Delete().Before("gorm:delete").Register(name, fail)
	return func() {
		_ = db.Callback().Create().Remove(name)
		_ = db.Callback().Update().Remove(name)
		_ = db.Callback().Query().Remove(name)
		_ = db.Callback().Row().Remove(name)
		_ = db.Callback().Delete().Remove(name)
	}
}

func mustPersistProposal(t *testing.T, svc *ProposalService, page spec.PageSpec, quality string) {
	t.Helper()
	pageJSON, err := json.Marshal(page)
	require.NoError(t, err)
	require.NoError(t, svc.proposalModel.UpsertProposal(context.Background(), &model.PageProposal{
		GameID:      "demo-game",
		Env:         "development",
		ProposalKey: "key-" + page.PageKey,
		PageKey:     page.PageKey,
		PageType:    string(page.Type),
		Quality:     quality,
		Status:      dbenum.ProposalStatusPending,
		PageSpec:    pageJSON,
	}))
}

// setupPublishableProposal builds a publishable operation proposal (an action binding + an
// enabled mail.send contract) and returns the pageKey.
func setupPublishableProposal(t *testing.T, db *gorm.DB, svc *ProposalService, pageKey string) spec.PageSpec {
	t.Helper()
	ctx := proposalTestContext()
	contract := &model.FunctionContract{
		GameID: "demo-game", Env: "development",
		FunctionID: "mail.send", Version: "1.0.0", Enabled: true,
		Capability:  dbenum.CapabilityAction,
		Execution:   "sync",
		ResourceKey: "mail",
		InputSchema: model.JSON(`{"type":"object"}`),
	}
	require.NoError(t, model.NewFunctionContractModel(db).UpsertContract(ctx, contract))

	page := spec.PageSpec{
		PageKey:     pageKey,
		Type:        spec.PageTypeOperation,
		ResourceKey: "mail",
		Title:       spec.LocalizedText{"zh-CN": "发送邮件"},
		Category: spec.PageCategorySpec{
			Key: "mail",
		},
		Operation: &spec.OperationPageSpec{
			Form: &spec.FormPresentationSpec{JSONSchema: spec.JSONSchema(`{"type":"object"}`)},
		},
		Bindings: []spec.PageFunctionBinding{{
			ID:         "main",
			FunctionID: "mail.send",
			Usage:      spec.BindingUsageAction,
			Execution:  spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
		}},
	}
	mustPersistProposal(t, svc, page, "ready")
	return page
}

// --- contract_service.go ---------------------------------------------------

// L971-975: RebuildProposalsForResource with a digest change + UpsertSemantics failure.
func TestRebuildProposalsForResource_UpsertSemanticsError(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	// Rebuild normally once first to establish semantics.
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID: "player.list", Version: "1.0.0", Enabled: true,
		Resource: "player", Operation: "list",
		Capability: "collection_query", Execution: "sync",
		InputSchema:  `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`,
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"}}}}}}`,
	}))
	require.NoError(t, svc.RebuildResourceCapability(ctx, "demo-game", "development", "player"))
	require.NoError(t, svc.RebuildProposalsForResource(ctx, "demo-game", "development", "player"))

	// Modify the contract to change the digest, then inject a capability_semantics write failure.
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID: "player.list", Version: "1.1.0", Enabled: true,
		Resource: "player", Operation: "list",
		Capability: "collection_query", Execution: "sync",
		InputSchema:  `{"type":"object","properties":{"id":{"type":"string"},"q":{"type":"string"}},"required":["id"]}`,
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"q":{"type":"string"}}}}}}`,
	}))

	remove := injectWriteFailCallback(db, "capability_semantics")
	defer remove()
	err := svc.RebuildProposalsForResource(ctx, "demo-game", "development", "player")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "update semantics digest")
}

// L1082-1084: GenerateResourcePageProposal returns !ok (CollectionQueryID=0)
// and removeResourceProposal fails.
func TestUpsertResourceProposal_GenerateNotOKRemoveError(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	remove := injectFailCallback(db, "page_proposals")
	defer remove()
	sem := &model.CapabilitySemantics{
		GameID: "demo-game", Env: "development", ResourceKey: "player",
		IdentityField: "id",
	}
	_, err := svc.upsertResourceProposal(ctx, "demo-game", "development", sem, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "delete resource proposal")
}

// L1085: GenerateResourcePageProposal returns !ok, clearing the resource proposal.
func TestUpsertResourceProposal_GenerateNotOK(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	sem := &model.CapabilitySemantics{
		GameID: "demo-game", Env: "development", ResourceKey: "player",
		IdentityField: "id",
	}
	consumed, err := svc.upsertResourceProposal(ctx, "demo-game", "development", sem, nil)
	require.NoError(t, err)
	assert.Empty(t, consumed)
}

// Note: the ShouldBlockProposal branch of upsertResourceProposal
// (contract_service.go L1087-1094) is argued unreachable --
// the diagnostic code set of GenerateResourcePageProposal is closed over
// {resource_semantics_missing, identity_missing, collection_query_missing,
// semantic_conflicts_invalid, semantic_conflict_unresolved,
// resource_identity_column_missing, resource_action_*,
// json_schema_generation_subset_*}, while ShouldBlockProposal returns true only for
// function_id_missing / function_disabled; the two sets are disjoint.

// L1118/L1124: upsertStandaloneProposals skips nil contracts and empty FunctionIDs.
func TestUpsertStandaloneProposals_SkipsNilAndEmptyContracts(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	err := svc.upsertStandaloneProposals(ctx, "demo-game", "development",
		[]*model.FunctionContract{nil, {GameID: "demo-game", Env: "development", FunctionID: "  "}},
		nil, nil)
	require.NoError(t, err)
}

// L1141-1145: standalone generation is blocked by an error diagnostic (function disabled).
func TestUpsertStandaloneProposals_BlockedByDisabledFunction(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	contract := &model.FunctionContract{
		GameID: "demo-game", Env: "development",
		FunctionID: "mail.send", Version: "1.0.0", Enabled: false,
		Capability:  dbenum.CapabilityAction,
		Execution:   "sync",
		ResourceKey: "mail",
		InputSchema: model.JSON(`{"type":"object"}`),
	}
	require.NoError(t, model.NewFunctionContractModel(db).UpsertContract(ctx, contract))

	err := svc.upsertStandaloneProposals(ctx, "demo-game", "development", []*model.FunctionContract{contract}, nil, nil)
	require.NoError(t, err)

	issues, err := model.NewBlockedProposalIssueModel(db).ListByScopeAndResourceKey(ctx, "demo-game", "development", "mail")
	require.NoError(t, err)
	require.NotEmpty(t, issues)
	assert.Equal(t, "mail.send", issues[0].FunctionID)
}

// L1142-1144: the standalone block branch's upsertBlockedIssue fails.
func TestUpsertStandaloneProposals_BlockedUpsertIssueError(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	contract := &model.FunctionContract{
		GameID: "demo-game", Env: "development",
		FunctionID: "mail.send", Version: "1.0.0", Enabled: false,
		Capability:  dbenum.CapabilityAction,
		Execution:   "sync",
		ResourceKey: "mail",
		InputSchema: model.JSON(`{"type":"object"}`),
	}
	require.NoError(t, model.NewFunctionContractModel(db).UpsertContract(ctx, contract))

	remove := injectFailCallback(db, "blocked_proposal_issues")
	defer remove()
	err := svc.upsertStandaloneProposals(ctx, "demo-game", "development", []*model.FunctionContract{contract}, nil, nil)
	require.Error(t, err)
}

// L1183: removeStandaloneProposalsForFunction delete fails.
func TestRemoveStandaloneProposalsForFunction_DeleteError(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	remove := injectFailCallback(db, "page_proposals")
	defer remove()
	err := svc.removeStandaloneProposalsForFunction(ctx, "demo-game", "development", "mail.send")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "delete standalone proposal")
}

// L1065-1067: upsertGeneratedProposal inside RebuildProposalForFunction fails.
func TestRebuildProposalForFunction_UpsertProposalError(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID: "mail.send", Version: "1.0.0", Enabled: true,
		Resource: "mail", Operation: "send",
		Capability: "action", Execution: "sync",
		InputSchema: `{"type":"object","properties":{"to":{"type":"string"}}}`,
	}))

	remove := injectFailCallback(db, "page_proposals")
	defer remove()
	err := svc.RebuildProposalForFunction(ctx, "demo-game", "development", "mail.send")
	require.Error(t, err)
}

// L1477-1479 / L1480-1482: composite static section key missing / duplicate.
func TestCreateCompositeProposal_StaticSectionKeyErrors(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	_, err := svc.CreateCompositeProposal(ctx, "demo-game", "development", "composite--x", []CompositeSectionRequest{
		{Static: true, Form: &spec.FormPresentationSpec{JSONSchema: spec.JSONSchema(`{"type":"object"}`)}},
		{Static: true, Key: "b", Form: &spec.FormPresentationSpec{JSONSchema: spec.JSONSchema(`{"type":"object"}`)}},
	}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "static section requires key")

	_, err = svc.CreateCompositeProposal(ctx, "demo-game", "development", "composite--x", []CompositeSectionRequest{
		{Static: true, Key: "a", Form: &spec.FormPresentationSpec{JSONSchema: spec.JSONSchema(`{"type":"object"}`)}},
		{Static: true, Key: "a", Form: &spec.FormPresentationSpec{JSONSchema: spec.JSONSchema(`{"type":"object"}`)}},
	}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "duplicate section key")
}

// --- proposal_service.go ---------------------------------------------------

// L315-317: AcceptProposal fails to write back the proposal status inside the transaction.
func TestAcceptProposal_UpdateProposalStatusError(t *testing.T) {
	db := setupTestDB(t)
	ctx := proposalTestContext()
	svc := NewProposalService(db)
	ctx = newPublishAuthorizedContext(t, db, "gapfill_failure_publisher")
	svc.SetProposalDraftPublisher(erringDraftPublisher{message: "injected published failure"})

	page := testProposalPageSpec("resource--player-acc4")
	mustPersistProposal(t, svc, page, "ready")

	remove := injectWriteFailCallback(db, "page_proposals")
	defer remove()
	_, err := svc.AcceptProposal(ctx, "demo-game", "development", "key-"+page.PageKey)
	require.Error(t, err)
}

// L282-284: AcceptProposal fails to find the existing page draft inside the transaction.
func TestAcceptProposal_FindExistingDraftError(t *testing.T) {
	db := setupTestDB(t)
	ctx := proposalTestContext()
	svc := NewProposalService(db)
	svc.SetProposalDraftPublisher(erringDraftPublisher{message: "injected published failure"})

	page := testProposalPageSpec("resource--player-acc1")
	mustPersistProposal(t, svc, page, "ready")

	remove := injectFailCallback(db, "page_specs")
	defer remove()
	_, err := svc.AcceptProposal(ctx, "demo-game", "development", "key-"+page.PageKey)
	require.Error(t, err)
}

// L533-535: json.Marshal(proposal) inside createProposalVersionSnapshot fails
// (Diagnostics is stored as invalid JSON; hasBlockingDiagnostics does not block on parse failure).
func TestAcceptProposal_SnapshotMarshalError(t *testing.T) {
	db := setupTestDB(t)
	ctx := proposalTestContext()
	svc := NewProposalService(db)

	page := testProposalPageSpec("resource--player-acc2")
	pageJSON, err := json.Marshal(page)
	require.NoError(t, err)
	require.NoError(t, svc.proposalModel.UpsertProposal(ctx, &model.PageProposal{
		GameID:      "demo-game",
		Env:         "development",
		ProposalKey: "key-" + page.PageKey,
		PageKey:     page.PageKey,
		PageType:    string(page.Type),
		Quality:     "ready",
		Status:      dbenum.ProposalStatusPending,
		PageSpec:    pageJSON,
		Diagnostics: model.JSON(`not-json`),
	}))

	_, err = svc.AcceptProposal(ctx, "demo-game", "development", "key-"+page.PageKey)
	require.Error(t, err)
}

// L328-330: AcceptProposal fails to write the page version.
func TestAcceptProposal_UpsertVersionError(t *testing.T) {
	db := setupTestDB(t)
	ctx := proposalTestContext()
	svc := NewProposalService(db)

	page := testProposalPageSpec("resource--player-acc3")
	mustPersistProposal(t, svc, page, "ready")

	remove := injectFailCallback(db, "page_versions")
	defer remove()
	_, err := svc.AcceptProposal(ctx, "demo-game", "development", "key-"+page.PageKey)
	require.Error(t, err)
}

// Note: the buildBindingContracts failure branch of AcceptAndPublishProposal
// (proposal_service.go L363-365) is argued unreachable --
// validateDirectPublishPageSpec runs CollectBindingSelectorIssues up front; it reports
// "bound function contract does not exist" / "bound function is disabled" for missing/disabled
// functions respectively, so any input that could fail buildBindingContracts
// is rejected (422) by that validation first and never reaches the pre-transaction snapshot build.

// L388-390: AcceptAndPublishProposal fails to find the page draft inside the transaction.
func TestAcceptAndPublishProposal_FindDraftError(t *testing.T) {
	db := setupTestDB(t)
	ctx := proposalTestContext()
	svc := NewProposalService(db)

	page := setupPublishableProposal(t, db, svc, "operation--mail-pub1")

	remove := injectFailCallback(db, "page_specs")
	defer remove()
	_, err := svc.AcceptAndPublishProposal(ctx, "demo-game", "development", "key-"+page.PageKey)
	require.Error(t, err)
}

// L395-397: AcceptAndPublishProposal GetNextVersion fails.
func TestAcceptAndPublishProposal_NextVersionError(t *testing.T) {
	db := setupTestDB(t)
	ctx := proposalTestContext()
	svc := NewProposalService(db)

	page := setupPublishableProposal(t, db, svc, "operation--mail-pub2")

	remove := injectFailCallback(db, "page_versions")
	defer remove()
	_, err := svc.AcceptAndPublishProposal(ctx, "demo-game", "development", "key-"+page.PageKey)
	require.Error(t, err)
}

// L402-404: AcceptAndPublishProposal proposal snapshot fails.
func TestAcceptAndPublishProposal_SnapshotError(t *testing.T) {
	db := setupTestDB(t)
	ctx := proposalTestContext()
	svc := NewProposalService(db)

	page := setupPublishableProposal(t, db, svc, "operation--mail-pub3")

	remove := injectFailCallback(db, "page_proposal_versions")
	defer remove()
	_, err := svc.AcceptAndPublishProposal(ctx, "demo-game", "development", "key-"+page.PageKey)
	require.Error(t, err)
}

// L432-434: AcceptAndPublishProposal DeactivatePage fails.
func TestAcceptAndPublishProposal_DeactivateError(t *testing.T) {
	db := setupTestDB(t)
	ctx := proposalTestContext()
	svc := NewProposalService(db)
	svc.SetProposalDraftPublisher(erringDraftPublisher{message: "injected published failure"})

	page := setupPublishableProposal(t, db, svc, "operation--mail-pub4")

	remove := injectWriteFailCallback(db, "published_page_specs")
	defer remove()
	_, err := svc.AcceptAndPublishProposal(ctx, "demo-game", "development", "key-"+page.PageKey)
	require.Error(t, err)
}

// L451-453: AcceptAndPublishProposal published snapshot Create fails.
func TestAcceptAndPublishProposal_PublishedCreateError(t *testing.T) {
	db := setupTestDB(t)
	ctx := proposalTestContext()
	svc := NewProposalService(db)
	svc.SetProposalDraftPublisher(erringDraftPublisher{message: "injected published create failure"})

	page := setupPublishableProposal(t, db, svc, "operation--mail-pub5")

	// DeactivatePage is an UPDATE; Create is an INSERT: fail only on create.
	name := "test.fail.published.create"
	_ = db.Callback().Create().Before("gorm:create").Register(name, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "published_page_specs" {
			_ = tx.AddError(errors.New("injected published create failure"))
		}
	})
	defer func() { _ = db.Callback().Create().Remove(name) }()
	_, err := svc.AcceptAndPublishProposal(ctx, "demo-game", "development", "key-"+page.PageKey)
	require.Error(t, err)
}

// L454-456: AcceptAndPublishProposal page draft upsert fails.
func TestAcceptAndPublishProposal_DraftUpsertError(t *testing.T) {
	db := setupTestDB(t)
	ctx := proposalTestContext()
	svc := NewProposalService(db)
	ctx = newPublishAuthorizedContext(t, db, "draft_failure_publisher")

	page := setupPublishableProposal(t, db, svc, "operation--mail-pub6")

	// Queries pass through; only writes to page_specs fail.
	name := "test.fail.pages.create"
	_ = db.Callback().Create().Before("gorm:create").Register(name, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "page_specs" {
			_ = tx.AddError(errors.New("injected page_specs create failure"))
		}
	})
	defer func() { _ = db.Callback().Create().Remove(name) }()
	_, err := svc.AcceptAndPublishProposal(ctx, "demo-game", "development", "key-"+page.PageKey)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create page draft from proposal")
}

// L467-469: AcceptAndPublishProposal fails to write the published version.
func TestAcceptAndPublishProposal_VersionUpsertError(t *testing.T) {
	db := setupTestDB(t)
	ctx := proposalTestContext()
	svc := NewProposalService(db)
	ctx = newPublishAuthorizedContext(t, db, "version_failure_publisher")

	page := setupPublishableProposal(t, db, svc, "operation--mail-pub7")

	// GetNextVersion is a SELECT (passes through); only writes to page_versions fail.
	name := "test.fail.pageversions.create"
	_ = db.Callback().Create().Before("gorm:create").Register(name, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "page_versions" {
			_ = tx.AddError(errors.New("injected page_versions create failure"))
		}
	})
	defer func() { _ = db.Callback().Create().Remove(name) }()
	_, err := svc.AcceptAndPublishProposal(ctx, "demo-game", "development", "key-"+page.PageKey)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create page published version from proposal")
}

// L1272-1274: json.Marshal(PageSpec) inside upsertGeneratedProposal fails
// (generated.PageSpec carries an invalid JSONSchema RawMessage).
func TestUpsertGeneratedProposal_MarshalError(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	generated := spec.GeneratedPageSpec{
		PageSpec: spec.PageSpec{
			PageKey: "operation--bad",
			Type:    spec.PageTypeOperation,
			Operation: &spec.OperationPageSpec{
				Form: &spec.FormPresentationSpec{JSONSchema: spec.JSONSchema(`{invalid`)},
			},
		},
	}
	err := svc.upsertGeneratedProposal(ctx, "demo-game", "development",
		"operation--bad", nil, nil, generated)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "marshal generated page spec")
}

// L652-654: publishedContractChanges inside listContractChanges fails (a non missing-table error).
func TestListContractChanges_PublishedQueryError(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewProposalService(db)

	remove := injectFailCallback(db, "published_page_specs")
	defer remove()
	_, err := svc.listContractChanges(ctx, "demo-game", "development", "")
	require.Error(t, err)
}

// L656-658: draftContractChanges inside listContractChanges fails.
func TestListContractChanges_DraftQueryError(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewProposalService(db)

	remove := injectFailCallback(db, "page_specs")
	defer remove()
	_, err := svc.listContractChanges(ctx, "demo-game", "development", "")
	require.Error(t, err)
}

// L664-666: listContractChanges sort branch where Kind differs at equal times.
func TestListContractChanges_SortKindTieBreaker(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewProposalService(db)

	now := "2024-01-01 00:00:00+00:00"
	publishedAt := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

	// published stale: the bound function does not exist.
	pub := &model.PublishedPageSpec{
		GameID: "demo-game", Env: "development", PageKey: "resource--pub", Version: 1,
		SpecJSON:    `{"pageKey":"resource--pub","type":"operation","bindings":[{"id":"b1","functionId":"gone.fn","usage":"action","execution":{"mode":"sync"}}]}`,
		Active:      true,
		PublishedAt: publishedAt,
		PublishedBy: "tester",
	}
	require.NoError(t, model.NewPublishedPageSpecModel(db).Create(ctx, pub))

	// draft stale: the bound function does not exist.
	draft := &model.PageSpec{
		GameID: "demo-game", Env: "development", PageKey: "resource--draft",
		Type: "operation", Status: "draft", DraftRevision: 1,
		SpecJSON: `{"pageKey":"resource--draft","type":"operation","bindings":[{"id":"b1","functionId":"gone.fn2","usage":"action","execution":{"mode":"sync"}}]}`,
	}
	require.NoError(t, draft.SetTitle(map[string]string{"zh-CN": "草稿"}))
	require.NoError(t, model.NewPageSpecModel(db).Upsert(ctx, draft))

	// Force both UpdatedAt/PublishedAt to be equal.
	require.NoError(t, db.Exec("UPDATE published_page_specs SET published_at = ? WHERE page_key = ?", now, "resource--pub").Error)
	require.NoError(t, db.Exec("UPDATE page_specs SET updated_at = ? WHERE page_key = ?", now, "resource--draft").Error)

	changes, err := svc.listContractChanges(ctx, "demo-game", "development", "")
	require.NoError(t, err)
	require.Len(t, changes, 2)
	// draft < published (alphabetical); with equal times, sort by Kind.
	assert.Equal(t, "draft", changes[0].Kind)
	assert.Equal(t, "published", changes[1].Kind)
}

// L1115-1122: upsertResourceProposal's ShouldBlockProposal blocking branch, driven by
// injecting true through the shouldBlockResourceProposal seam (the resource generator's
// diagnostic codes are disjoint from the block list and unreachable in production; see the contract_service.go note).
func TestUpsertResourceProposal_ShouldBlockViaSeam(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	// Build contracts and semantics that can generate a resource page (same as the
	// RebuildProposalsForResource success case: collection_query + identityField=id).
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID: "player.list", Version: "1.0.0", Enabled: true,
		Resource: "player", Operation: "list",
		Capability: "collection_query", Execution: "sync",
		InputSchema:  `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`,
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"}}}}}}`,
	}))
	require.NoError(t, svc.RebuildResourceCapability(ctx, "demo-game", "development", "player"))

	sem, err := model.NewCapabilitySemanticsModel(db).FindByScopeAndResourceKey(ctx, "demo-game", "development", "player")
	require.NoError(t, err)
	contracts, err := model.NewFunctionContractModel(db).ListByScope(ctx, "demo-game", "development")
	require.NoError(t, err)

	orig := shouldBlockResourceProposal
	shouldBlockResourceProposal = func(diags []spec.Diagnostic) bool { return true }
	t.Cleanup(func() { shouldBlockResourceProposal = orig })

	consumed, err := svc.upsertResourceProposal(ctx, "demo-game", "development", sem, contracts)
	require.NoError(t, err)
	assert.Empty(t, consumed)
}

// L1122/L1125: error propagation of removeResourceProposal / upsertBlockedIssue inside
// the blocking branch (driven by write-failure callbacks after the seam injects true).
func TestUpsertResourceProposal_ShouldBlockErrorsViaSeam(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID: "player.list", Version: "1.0.0", Enabled: true,
		Resource: "player", Operation: "list",
		Capability: "collection_query", Execution: "sync",
		InputSchema:  `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`,
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"}}}}}}`,
	}))
	require.NoError(t, svc.RebuildResourceCapability(ctx, "demo-game", "development", "player"))
	sem, err := model.NewCapabilitySemanticsModel(db).FindByScopeAndResourceKey(ctx, "demo-game", "development", "player")
	require.NoError(t, err)
	contracts, err := model.NewFunctionContractModel(db).ListByScope(ctx, "demo-game", "development")
	require.NoError(t, err)

	orig := shouldBlockResourceProposal
	shouldBlockResourceProposal = func(diags []spec.Diagnostic) bool { return true }
	t.Cleanup(func() { shouldBlockResourceProposal = orig })

	// removeResourceProposal fails (the page_proposals delete is rejected).
	removeDel := injectFailCallback(db, "page_proposals")
	_, err = svc.upsertResourceProposal(ctx, "demo-game", "development", sem, contracts)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "delete resource proposal")
	removeDel()

	// Run once without injection first: resolveBlockedIssue closes the open issue left
	// behind by RebuildResourceCapability, so the next removeResourceProposal succeeds fully.
	_, err = svc.upsertResourceProposal(ctx, "demo-game", "development", sem, contracts)
	require.NoError(t, err)

	// upsertBlockedIssue fails: block only the Create chain -- the resolveBlockedIssue inside
	// removeResourceProposal goes through Update to close the open issue created in the previous
	// round (passes), while upsertBlockedIssue goes First(NotFound)->Create (rejected), hitting exactly this branch.
	name := "test.failcreate.blocked_proposal_issues"
	failCreate := func(tx *gorm.DB) {
		if matchTable(tx, "blocked_proposal_issues") {
			_ = tx.AddError(errors.New("injected failure for blocked_proposal_issues"))
		}
	}
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register(name, failCreate))
	t.Cleanup(func() { _ = db.Callback().Create().Remove(name) })
	_, err = svc.upsertResourceProposal(ctx, "demo-game", "development", sem, contracts)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "injected failure for blocked_proposal_issues")
}
