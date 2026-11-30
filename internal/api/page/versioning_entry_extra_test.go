package page

// Extra tests for the versioning/entry publishing surface in service.go
// 2050-2290: PublishVersioningDraft's internal-only interception arm,
// ValidateVersioningRollbackTarget's reachable arms, publishEntryCore's
// caller dispatch/scope/actor/req error arms, RepublishDraftFromEntry's full
// error surface and success path, PublishExistingDraftForProposal's success
// path, and pagePublishSource's shape arms.
//
// Honestly skipped:
//   - PublishVersioningDraft success arm (2073-2077): the public surface never
//     sets InternalCaller, publishEntryCore enforces internal-only for
//     versioning.republish (2155-2157), so public calls always take the error
//     return; the success path is reachable only by internal callers and has
//     no test entry.
//   - ValidateVersioningRollbackTarget's buildBindingContracts error arm
//     (2095-2097) and pageJSONMarshal error arm (2098-2100):
//     buildBindingContracts fails only when a binding references a missing
//     function, but validateBinding already diagnoses that as
//     binding_function_not_found, landing in the diags>0 branch first (the two
//     are mutually exclusive); contracts are serializable structs, so marshal
//     always succeeds.
//   - publishEntryCore's empty VersionRollback case (2159) has no statement
//     body; falling through to scope resolution is immediately covered by the
//     later branches, leaving no independently testable behavior.

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/datatypes"
)

// noScopeCtx is a bare context with no GameScope/username (the
// requireScope/currentUsername failure arms).
func noScopeCtx() context.Context { return context.Background() }

// scopeOnlyCtx has a scope but no username (the currentUsername failure arm).
func scopeOnlyCtx() context.Context {
	return svc.WithGameScope(context.Background(), svc.GameScope{GameID: "demo-game", Env: "development"})
}

// PublishVersioningDraft's internal-only interception (2058-2072 + 2155-2157).
func TestPublishVersioningDraft_InternalOnly(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	rev := saveTestPageDraft(t, service, ctx)

	_, err := service.PublishVersioningDraft(ctx, "demo-game", "development", "page_tester", "player.manage", rev, "test reason")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `entry "versioning.republish" is internal-only`)
}

// ValidateVersioningRollbackTarget: success, missing target version, and
// validation-failure arms.
func TestValidateVersioningRollbackTarget_Arms(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	db := service.svcCtx.DB
	rev := saveTestPageDraft(t, service, ctx)
	_, err := service.Publish(ctx, &PagePublishRequest{PageKey: "player.manage", DraftRevision: &rev})
	require.NoError(t, err)

	// Success arm (2081-2086, 2095, 2101)
	require.NoError(t, service.ValidateVersioningRollbackTarget(ctx, "demo-game", "development", "player.manage", rev))

	// Missing target version → FindByScopePageKeyAndVersion error (2083-2085)
	err = service.ValidateVersioningRollbackTarget(ctx, "demo-game", "development", "player.manage", 999)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "published page version not found")

	// Validation-failure arm (2091-2093): after deleting function contracts the
	// binding references a missing function →
	// binding_function_not_found diagnostic → diags>0 → validation error
	require.NoError(t, db.Where("game_id = ? AND env = ?", "demo-game", "development").
		Delete(&model.FunctionContract{}).Error)
	err = service.ValidateVersioningRollbackTarget(ctx, "demo-game", "development", "player.manage", rev)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "page validation failed")
}

// publishEntryCore's caller dispatch error arms.
func TestPublishFromEntry_CallerArms(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	rev := saveTestPageDraft(t, service, ctx)
	req := &PagePublishRequest{PageKey: "player.manage", DraftRevision: &rev}

	// ProposalAccept + InternalCaller → bypass forbidden (2148-2150)
	_, err := service.PublishFromEntry(ctx, pagePublishEntry{Caller: pagePublishCallerProposalAccept, InternalCaller: true}, req)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "proposal accept cannot bypass")

	// AutoPublish + not internal → internal-only (2155-2157)
	_, err = service.PublishFromEntry(ctx, pagePublishEntry{Caller: pagePublishCallerAutoPublish}, req)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is internal-only")

	// Unknown caller (2160-2161)
	_, err = service.PublishFromEntry(ctx, pagePublishEntry{Caller: "bogus.caller"}, req)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown publish entry")

	// API + all fields → success (2154, 2166-2179, publishCore)
	resp, err := service.PublishFromEntry(ctx, pagePublishEntry{
		Caller: pagePublishCallerAPI, GameID: "demo-game", Env: "development", Actor: "page_tester",
	}, req)
	require.NoError(t, err)
	assert.True(t, resp.Published)
}

// publishEntryCore's scope/actor/req error arms.
func TestPublishFromEntry_ScopeActorReqArms(t *testing.T) {
	service, _, _ := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	rev := 1
	req := &PagePublishRequest{PageKey: "player.manage", DraftRevision: &rev}

	// Empty GameID/Env + no scope → requireScope failure (2164-2167)
	_, err := service.PublishFromEntry(noScopeCtx(), pagePublishEntry{Caller: pagePublishCallerVersionRollback}, req)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "X-Game-ID is required")

	// Empty Actor + scope without username → currentUsername failure (2171-2174)
	_, err = service.PublishFromEntry(scopeOnlyCtx(), pagePublishEntry{
		Caller: pagePublishCallerVersionRollback, GameID: "demo-game", Env: "development",
	}, req)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "未找到登录用户")

	// req nil → bad request（2177-2179）
	_, err = service.PublishFromEntry(scopeOnlyCtx(), pagePublishEntry{Caller: pagePublishCallerAPI, GameID: "demo-game", Env: "development", Actor: "a"}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "publish request is required")
}

// RepublishDraftFromEntry's full error surface and success path.
func TestRepublishDraftFromEntry_Arms(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	db := service.svcCtx.DB
	rev := saveTestPageDraft(t, service, ctx)

	// req nil (2192-2194)
	_, err := service.RepublishDraftFromEntry(ctx, pagePublishEntry{Caller: pagePublishCallerRepublish}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "republish request is required")

	// Empty pageKey (2201-2203)
	_, err = service.RepublishDraftFromEntry(ctx, pagePublishEntry{Caller: pagePublishCallerRepublish, GameID: "demo-game", Env: "development", Actor: "a"},
		&RepublishDraftRequest{PageKey: "   "})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pageKey is required")

	// Empty GameID/Env + no scope → requireScope failure (2206-2208)
	_, err = service.RepublishDraftFromEntry(noScopeCtx(), pagePublishEntry{Caller: pagePublishCallerRepublish},
		&RepublishDraftRequest{PageKey: "player.manage"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "X-Game-ID is required")

	// Empty Actor + scope without username → currentUsername failure (2212-2214)
	_, err = service.RepublishDraftFromEntry(scopeOnlyCtx(), pagePublishEntry{Caller: pagePublishCallerRepublish, GameID: "demo-game", Env: "development"},
		&RepublishDraftRequest{PageKey: "player.manage"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "未找到登录用户")

	// Caller not allowed to republish (2220-2221)
	_, err = service.RepublishDraftFromEntry(ctx, pagePublishEntry{Caller: pagePublishCallerAPI, GameID: "demo-game", Env: "development", Actor: "a"},
		&RepublishDraftRequest{PageKey: "player.manage"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot republish a draft")

	// FindByScopeAndPageKey failure → page not found (2225-2227)
	_, err = service.RepublishDraftFromEntry(ctx, pagePublishEntry{Caller: pagePublishCallerRepublish, GameID: "demo-game", Env: "development", Actor: "a"},
		&RepublishDraftRequest{PageKey: "no.such.page"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "page not found: no.such.page")

	// Draft revision conflict (2228-2233)
	stale := 5
	_, err = service.RepublishDraftFromEntry(ctx, pagePublishEntry{Caller: pagePublishCallerRepublish, GameID: "demo-game", Env: "development", Actor: "a"},
		&RepublishDraftRequest{PageKey: "player.manage", ExpectedDraftRevision: &stale})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "草稿版本冲突")

	// publishCore failure (2238-2240): delete contracts → binding references a
	// missing function → validation failure
	require.NoError(t, db.Where("game_id = ? AND env = ?", "demo-game", "development").
		Delete(&model.FunctionContract{}).Error)
	_, err = service.RepublishDraftFromEntry(ctx, pagePublishEntry{Caller: pagePublishCallerRepublish, GameID: "demo-game", Env: "development", Actor: "a"},
		&RepublishDraftRequest{PageKey: "player.manage", ExpectedDraftRevision: &rev})
	require.Error(t, err)

	// Success + audit (2241-2247): republish in a fresh service (contracts
	// intact)
	service2, ctx2, auditStore2 := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	rev2 := saveTestPageDraft(t, service2, ctx2)
	resp, err := service2.RepublishDraftFromEntry(ctx2, pagePublishEntry{Caller: pagePublishCallerRepublish, GameID: "demo-game", Env: "development", Actor: "page_tester"},
		&RepublishDraftRequest{PageKey: "player.manage", ExpectedDraftRevision: &rev2})
	require.NoError(t, err)
	assert.True(t, resp.Published)
	records, total, err := auditStore2.List(audit.AuditFilter{EventType: []audit.AuditEventType{audit.EventPagePublish}}, audit.AuditPage{PageSize: 10})
	require.NoError(t, err)
	require.GreaterOrEqual(t, total, 1)
	found := false
	for _, r := range records {
		if r.Details["action"] == "republish_draft" {
			found = true
			break
		}
	}
	assert.True(t, found, "republish 须记录独立审计（publishCore 基底 + 本方法明细）")
}

// RepublishDraftFromEntry's RequiresPublish permission failure arm (2196-2198).
func TestRepublishDraftFromEntry_RequiresPublishPermission(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit") // no pages:publish
	saveTestPageDraft(t, service, ctx)

	_, err := service.RepublishDraftFromEntry(ctx, pagePublishEntry{
		Caller: pagePublishCallerRepublish, RequiresPublish: true, GameID: "demo-game", Env: "development", Actor: "a",
	}, &RepublishDraftRequest{PageKey: "player.manage"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "无权发布页面")
}

// PublishExistingDraftForProposal success path (passes 2155 + 2250-2263
// audit).
func TestPublishExistingDraftForProposal_Success(t *testing.T) {
	service, ctx, auditStore := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	rev := saveTestPageDraft(t, service, ctx)

	resp, err := service.PublishExistingDraftForProposal(ctx, "demo-game", "development", "page_tester", "player.manage", rev, "proposal-1")
	require.NoError(t, err)
	assert.True(t, resp.Published)
	assert.Equal(t, rev, resp.PublishedVersion)

	records, total, err := auditStore.List(audit.AuditFilter{EventType: []audit.AuditEventType{audit.EventPagePublish}}, audit.AuditPage{PageSize: 10})
	require.NoError(t, err)
	require.GreaterOrEqual(t, total, 1)
	found := false
	for _, r := range records {
		if r.Details["action"] == "auto_publish_composite" && r.Details["proposal"] == "proposal-1" {
			found = true
			break
		}
	}
	assert.True(t, found, "auto publish 须记录独立审计（publishCore 基底 + 本方法明细）")
}

// pagePublishSource's five shapes: nil receiver / nil page / no proposal key /
// proposal not found / proposal found fills the digests (2273-2288).
func TestPagePublishSource_Arms(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	db := service.svcCtx.DB

	// nil receiver
	var nilS *Service
	assert.Equal(t, pagePublishSource{}, nilS.pagePublishSource(ctx, "demo-game", "development", &model.PageSpec{}))

	// nil page
	assert.Equal(t, pagePublishSource{}, service.pagePublishSource(ctx, "demo-game", "development", nil))

	// Empty BaseProposalKey → early return (2277-2280)
	src := service.pagePublishSource(ctx, "demo-game", "development", &model.PageSpec{PageKey: "p"})
	assert.Empty(t, src.BaseProposalKey)

	// BaseProposalKey set but proposal missing → returned as-is (2282-2283)
	src = service.pagePublishSource(ctx, "demo-game", "development", &model.PageSpec{BaseProposalKey: "no-such"})
	assert.Equal(t, "no-such", src.BaseProposalKey)
	assert.Empty(t, src.FunctionDigest)

	// Proposal exists → digests filled (2285-2288)
	require.NoError(t, db.Create(&model.PageProposal{
		GameID: "demo-game", Env: "development", ProposalKey: "proposal-9", PageKey: "player.manage",
		FunctionDigest: "fd-1", SemanticsDigest: "sd-1", GeneratorVersion: "gv-1",
		Title:       datatypes.JSONMap{"zh-CN": "玩家管理"},
		PageSpec:    model.JSON(`{}`),
		Diagnostics: model.JSON(`[]`),
		Status:      dbenum.ProposalStatusPending,
		UpdatedBy:   "tester",
	}).Error)
	src = service.pagePublishSource(ctx, "demo-game", "development", &model.PageSpec{BaseProposalKey: "proposal-9", BaseProposalVersion: 1})
	assert.Equal(t, "fd-1", src.FunctionDigest)
	assert.Equal(t, "sd-1", src.SemanticsDigest)
	assert.Equal(t, "gv-1", src.GeneratorVersion)
	assert.Equal(t, "proposal-9", src.BaseProposalKey)
}
