package page

// Additional tests for stale_heal.go and service.go (failpoint/guard
// coverage): the heal loop's plan-failure and proposal-failure skip arms,
// planStaleHealRevision's no-change nil arm and snapshot-read-failure arm,
// publishStaleHealRevision's nil-validation arm, publishPublishedBaseRevision's
// five model-error arms, upsertStaleHealProposal's nil/query-failure/
// quality-downgrade/write-failure arms; plus service.go's validatePageSpec
// missing scope, functionsForScope query failure, syncSelectorsCore's heal
// idempotence guard, versioning adapter forwarding, PublishFromEntry's
// permission-failure and successful scope/actor-resolution arms, and
// ValidateVersioningRollbackTarget's malformed-snapshot parse-failure arm.
//
// Honest skips:
//   - the heal loop's revision==nil continue arm (147): only pages whose
//     bindingFreshness reports drift reach planStaleHealRevision, and drift
//     always yields changed/manual entries, so nil is a defensive state only.
//   - planStaleHealRevision's planSelectorSync error arm (252): its only error
//     source is pageSpecFromModel(baseModel) hitting invalid SpecJSON, while
//     applyPageSpecToModel always produces valid JSON — mutually exclusive.
//   - planStaleHealRevision's applyPageSpecToModel error arm (242),
//     marshalPageSpec error arm (259), buildBindingContracts error arm (263),
//     pageJSONMarshal error arm (267), and the upsert marshal arms
//     (394/405/424/428): the inputs are all serializable structs or snapshots
//     already parsed successfully by parsePublishedPageForFreshness, so
//     marshal/apply always succeed; buildBindingContracts fails only when a
//     binding references a nonexistent function, but the planning side already
//     rebuilt bindings from current contracts — mutually exclusive.
//   - publishEntryCore's buildBindingContracts/pageJSONMarshal error arms
//     (2096-2097/2099-2100): same mutual exclusion with validateBinding's
//     up-front diagnostics.

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	dashboardservice "github.com/cuihairu/croupier/internal/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// pageDBFailpoint injects a deterministic error on the n-th occurrence of a
// given operation against a table.
type pageDBFailpoint struct {
	table string
	op    string // query / update / create
	n     int
	err   error
}

func applyPageFailpoint(t *testing.T, db *gorm.DB, fp pageDBFailpoint) {
	t.Helper()
	var hits int64
	reg := func(tx *gorm.DB) {
		if tx.Statement == nil || tx.Statement.Table != fp.table {
			return
		}
		hits++
		if hits == int64(fp.n) {
			_ = tx.AddError(fp.err)
		}
	}
	name := fmt.Sprintf("test:heal_%s_%s", fp.table, fp.op)
	switch fp.op {
	case "query":
		require.NoError(t, db.Callback().Query().After("gorm:query").Register(name, reg))
	case "update":
		require.NoError(t, db.Callback().Update().After("gorm:update").Register(name, reg))
	case "create":
		require.NoError(t, db.Callback().Create().After("gorm:create").Register(name, reg))
	default:
		t.Fatalf("unknown failpoint op %q", fp.op)
	}
}

var errHealFailpoint = errors.New("failpoint: heal storage down")

// seedStaleHealPage sets up the "gift.send contract → published page"
// baseline; with drift=true the contract is then changed (uid→player_id) to
// make the published page stale.
func seedStaleHealPage(t *testing.T, drift bool) (*Service, context.Context, string, *gorm.DB) {
	t.Helper()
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
	if drift {
		rebuildFunctionContract(t, db, ctx, functionID, syncGiftMeta(
			`{"type":"object","properties":{"player_id":{"type":"string"},"count":{"type":"integer"}},"required":["player_id","count"]}`,
		))
	}
	return service, ctx, published.PageKey, db
}

// Heal loop: planStaleHealRevision snapshot-read failure → continue
// (144, 235). Note published_page_specs query n=2:
// bindingFreshnessForPublishedDraft (1647) queries first; the second query
// happens inside planStaleHealRevision (233).
func TestHealLoop_PlanRevisionError(t *testing.T) {
	service, _, _, db := seedStaleHealPage(t, true)
	applyPageFailpoint(t, db, pageDBFailpoint{table: "published_page_specs", op: "query", n: 2, err: errHealFailpoint})
	require.NotPanics(t, func() {
		service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{})
	})
}

// Heal loop: upsertStaleHealProposal write failure → continue (161, 435).
func TestHealLoop_UpsertProposalError(t *testing.T) {
	service, _, _, db := seedStaleHealPage(t, true)
	applyPageFailpoint(t, db, pageDBFailpoint{table: "page_proposals", op: "create", n: 1, err: errHealFailpoint})
	require.NotPanics(t, func() {
		service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{})
	})
}

// planStaleHealRevision: unchanged page returns nil (255).
func TestPlanStaleHealRevision_NoChangeNil(t *testing.T) {
	service, ctx, pageKey, _ := seedStaleHealPage(t, false)
	draft, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	rev, err := service.planStaleHealRevision(ctx, "demo-game", "development", draft)
	require.NoError(t, err)
	assert.Nil(t, rev, "无漂移页面规划结果必须为 nil（不落草稿/提案）")
}

// planStaleHealRevision: snapshot-read failure is passed through (235).
func TestPlanStaleHealRevision_ReadError(t *testing.T) {
	service, ctx, pageKey, db := seedStaleHealPage(t, false)
	draft, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	applyPageFailpoint(t, db, pageDBFailpoint{table: "published_page_specs", op: "query", n: 1, err: errHealFailpoint})
	_, err = service.planStaleHealRevision(ctx, "demo-game", "development", draft)
	require.ErrorIs(t, err, errHealFailpoint)
}

// publishStaleHealRevision: nil revision → bad request (293).
func TestPublishStaleHealRevision_NilRevision(t *testing.T) {
	service, ctx, _, _ := seedStaleHealPage(t, false)
	_, err := service.publishStaleHealRevision(ctx, "demo-game", "development", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stale heal revision is required")
}

// publishPublishedBaseRevision: five model-error arms
// (315/325/328/360/363).
func TestPublishPublishedBaseRevision_Arms(t *testing.T) {
	cases := []struct {
		name    string
		fp      *pageDBFailpoint
		dropTbl string
	}{
		{"findLatest", &pageDBFailpoint{table: "published_page_specs", op: "query", n: 1, err: errHealFailpoint}, ""},
		{"nextVersion", nil, "page_versions"}, // Scan's table position is unstable; DropTable triggers it deterministically
		{"deactivate", &pageDBFailpoint{table: "published_page_specs", op: "update", n: 1, err: errHealFailpoint}, ""},
		{"create", &pageDBFailpoint{table: "published_page_specs", op: "create", n: 1, err: errHealFailpoint}, ""},
		{"createVersion", &pageDBFailpoint{table: "page_versions", op: "create", n: 1, err: errHealFailpoint}, ""},
		{"updatePointer", &pageDBFailpoint{table: "page_specs", op: "update", n: 1, err: errHealFailpoint}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service, ctx, pageKey, db := seedStaleHealPage(t, false)
			published, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
			require.NoError(t, err)
			rev := &staleHealRevision{
				BaseVersion:   published.Version,
				Page:          spec.PageSpec{PageKey: pageKey},
				SpecJSON:      `{}`,
				ContractsJSON: `[]`,
				Reports:       []spec.BindingSelectorSyncReport{},
				Remaining:     []spec.Diagnostic{},
			}
			if tc.dropTbl != "" {
				require.NoError(t, db.Migrator().DropTable(tc.dropTbl))
			} else {
				applyPageFailpoint(t, db, *tc.fp)
			}
			_, err = service.publishPublishedBaseRevision(ctx, "demo-game", "development", staleHealActor, rev)
			require.Error(t, err)
		})
	}
}

// publishPublishedBaseRevision: base version conflict (319-321 branch).
func TestPublishPublishedBaseRevision_BaseConflict(t *testing.T) {
	service, ctx, pageKey, _ := seedStaleHealPage(t, false)
	rev := &staleHealRevision{
		BaseVersion:   999,
		Page:          spec.PageSpec{PageKey: pageKey},
		SpecJSON:      `{}`,
		ContractsJSON: `[]`,
		Reports:       []spec.BindingSelectorSyncReport{},
		Remaining:     []spec.Diagnostic{},
	}
	_, err := service.publishPublishedBaseRevision(ctx, "demo-game", "development", staleHealActor, rev)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "published base changed")
}

// upsertStaleHealProposal: nil revision (390).
func TestUpsertStaleHealProposal_NilRevision(t *testing.T) {
	service, ctx, _, _ := seedStaleHealPage(t, false)
	_, err := service.upsertStaleHealProposal(ctx, "demo-game", "development", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stale heal revision is required")
}

// upsertStaleHealProposal: FindByScopeAndKey non-not-found error is passed
// through (401).
func TestUpsertStaleHealProposal_FindError(t *testing.T) {
	service, ctx, pageKey, db := seedStaleHealPage(t, false)
	rev := healRevisionFixture(pageKey)
	applyPageFailpoint(t, db, pageDBFailpoint{table: "page_proposals", op: "query", n: 1, err: errHealFailpoint})
	_, err := service.upsertStaleHealProposal(ctx, "demo-game", "development", rev)
	require.ErrorIs(t, err, errHealFailpoint)
}

// upsertStaleHealProposal: remaining diagnostics >0 → quality downgraded to
// needs_review (432).
func TestUpsertStaleHealProposal_NeedsReview(t *testing.T) {
	service, ctx, pageKey, _ := seedStaleHealPage(t, false)
	rev := healRevisionFixture(pageKey)
	rev.Remaining = []spec.Diagnostic{{Code: "selector_required_stale", Severity: spec.SeverityError}}
	created, err := service.upsertStaleHealProposal(ctx, "demo-game", "development", rev)
	require.NoError(t, err)
	assert.True(t, created)
	proposal, err := model.NewPageProposalModel(service.svcCtx.DB).
		FindByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, "needs_review", proposal.Quality)
}

// upsertStaleHealProposal: UpsertProposal write failure (435).
func TestUpsertStaleHealProposal_UpsertError(t *testing.T) {
	service, ctx, pageKey, db := seedStaleHealPage(t, false)
	rev := healRevisionFixture(pageKey)
	applyPageFailpoint(t, db, pageDBFailpoint{table: "page_proposals", op: "create", n: 1, err: errHealFailpoint})
	_, err := service.upsertStaleHealProposal(ctx, "demo-game", "development", rev)
	require.ErrorIs(t, err, errHealFailpoint)
}

// upsertStaleHealProposal: version-snapshot write failure (445-446).
func TestUpsertStaleHealProposal_VersionError(t *testing.T) {
	service, ctx, pageKey, db := seedStaleHealPage(t, false)
	rev := healRevisionFixture(pageKey)
	applyPageFailpoint(t, db, pageDBFailpoint{table: "page_proposal_versions", op: "create", n: 1, err: errHealFailpoint})
	_, err := service.upsertStaleHealProposal(ctx, "demo-game", "development", rev)
	require.ErrorIs(t, err, errHealFailpoint)
}

func healRevisionFixture(pageKey string) *staleHealRevision {
	return &staleHealRevision{
		BaseVersion: 1,
		Page: spec.PageSpec{
			PageKey:     pageKey,
			Type:        spec.PageTypeOperation,
			ResourceKey: "player",
			Title:       map[string]string{"zh-CN": "玩家管理", "en-US": "Player Management"},
			Category:    spec.PageCategorySpec{Key: "player"},
		},
		SpecJSON:      `{}`,
		ContractsJSON: `[]`,
		Reports:       []spec.BindingSelectorSyncReport{},
		Remaining:     []spec.Diagnostic{},
	}
}

// validatePageSpec: missing scope → scope_missing diagnostic (1393).
func TestValidatePageSpec_ScopeMissing(t *testing.T) {
	service, _, _, _ := seedStaleHealPage(t, false)
	diags := service.validatePageSpec(context.Background(), spec.PageSpec{}, false)
	require.Len(t, diags, 1)
	assert.Equal(t, "scope_missing", diags[0].Code)
}

// functionsForScope: contract query failure → empty function set
// (1808-1809); a nil receiver hits the guard and returns the empty set
// (1803-1804).
func TestFunctionsForScope_QueryError(t *testing.T) {
	service, _, _, db := seedStaleHealPage(t, false)
	applyPageFailpoint(t, db, pageDBFailpoint{table: "function_contracts", op: "query", n: 1, err: errHealFailpoint})
	fns := service.functionsForScope(context.Background(), "demo-game", "development")
	assert.Empty(t, fns)
	var nilS *Service
	assert.Empty(t, nilS.functionsForScope(context.Background(), "demo-game", "development"))
}

// syncSelectorsCore: heal actor + no changes → idempotence guard returns
// early (659-666).
func TestSyncSelectorsCore_StaleHealGuard(t *testing.T) {
	service, ctx, pageKey, _ := seedStaleHealPage(t, false)
	draft, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	resp, err := service.syncSelectorsCore(ctx, "demo-game", "development", staleHealActor, draft, nil, false, draft.DraftRevision)
	require.NoError(t, err)
	assert.False(t, resp.Applied, "系统愈合无变化页不得 bump revision")
}

// Versioning adapter forwarding (2107/2113/2121/2129).
func TestVersioningAdapters_Forward(t *testing.T) {
	service, ctx, pageKey, _ := seedStaleHealPage(t, false)
	// PublishVersioningDraftForService: the public surface is always blocked as
	// internal-only.
	_, err := service.PublishVersioningDraftForService().
		PublishVersioningDraft(ctx, "demo-game", "development", "page_tester", pageKey, 1, "reason")
	require.Error(t, err)
	// ValidateVersioningRollbackTargetForService: the snapshot success path.
	require.NoError(t, service.ValidateVersioningRollbackTargetForService().
		ValidateVersioningRollbackTarget(ctx, "demo-game", "development", pageKey, 1))
}

// PublishFromEntry: RequiresPublish permission failure (2141-2143).
func TestPublishFromEntry_RequiresPublishError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit") // no pages:publish
	rev := saveTestPageDraft(t, service, ctx)
	_, err := service.PublishFromEntry(ctx, pagePublishEntry{
		Caller: pagePublishCallerAPI, RequiresPublish: true, GameID: "demo-game", Env: "development", Actor: "a",
	}, &PagePublishRequest{PageKey: "player.manage", DraftRevision: &rev})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "无权发布页面")
}

// PublishFromEntry: scope/actor resolved successfully from context
// (2168/2175).
func TestPublishFromEntry_ScopeActorResolve(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	rev := saveTestPageDraft(t, service, ctx)
	// Empty GameID/Env + a ctx carrying scope → resolved from scope (2168).
	resp, err := service.PublishFromEntry(ctx, pagePublishEntry{Caller: pagePublishCallerAPI},
		&PagePublishRequest{PageKey: "player.manage", DraftRevision: &rev})
	require.NoError(t, err)
	assert.True(t, resp.Published)
}

// ValidateVersioningRollbackTarget: malformed snapshot parse failure (2088).
func TestValidateVersioningRollbackTarget_MalformedPublished(t *testing.T) {
	service, ctx, pageKey, db := seedStaleHealPage(t, false)
	// Insert a published snapshot with invalid (non-JSON) SpecJSON directly,
	// bypassing publish validation. Use version 2 (the seed already occupies
	// version 1) to avoid a unique-index conflict.
	require.NoError(t, db.Create(&model.PublishedPageSpec{
		GameID: "demo-game", Env: "development", PageKey: pageKey,
		Version: 2, SpecJSON: "not-json", Active: true,
	}).Error)
	err := service.ValidateVersioningRollbackTarget(ctx, "demo-game", "development", pageKey, 2)
	require.Error(t, err)
}

// newInternalProposalServiceForContext's permission-guard denial arm
// (2448-2449): after inserting a pending/ready proposal directly, a user
// without pages:publish is blocked by the guard before publishing (the guard
// sits after proposal lookup/status/quality validation).
func TestInternalProposalService_PermissionGuardDenied(t *testing.T) {
	_, _, _, db := seedStaleHealPage(t, false)
	limited, ctxLimited, _ := newPageTestService(t, "pages:edit")
	require.NoError(t, db.Create(&model.PageProposal{
		GameID: "demo-game", Env: "development", ProposalKey: "proposal-guard", PageKey: "player.manage",
		Title:       datatypes.JSONMap{"zh-CN": "玩家管理"},
		PageSpec:    model.JSON(`{}`),
		Diagnostics: model.JSON(`[]`),
		Status:      dbenum.ProposalStatusPending,
		Quality:     "ready",
		UpdatedBy:   "tester",
	}).Error)
	_, err := limited.newInternalProposalServiceForContext(db).
		AcceptAndPublishProposal(ctxLimited, "demo-game", "development", "proposal-guard")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "无权发布页面")
}
