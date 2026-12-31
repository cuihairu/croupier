package page

// This file closes coverage gaps in the internal/api/page package (see
// /tmp/gaps_D.txt for the list, 11 functions):
//   - stale_heal.go: StartStaleHealLoop (default interval/ticker firing),
//     healScopes (binding enumeration failure),
//     healStalePublishedPagesOnce (error/skip/auto-publish branches),
//     scopeDBContext (Resolve failure), healSafeReports (full pure-function
//     matrix);
//   - service.go: SetPageMenu (missing scope/MenuModel unwired/FindByID error
//     injection/UpdateMenuID error injection), autoPublishAfterSync (guard
//     short-circuits/no publish permission/publish failure),
//     AutoPublishComposite (five error branches), BulkRepublish (Inbox
//     failure/regeneration failure/currentUsername failure/publish failure),
//     BulkSyncSelectors (currentUsername failure/Inbox failure/dry-run
//     failure);
//   - handler.go: BulkSyncSelectors (service error passthrough branch).
//
// Error-injection techniques (all deterministic, no timing dependencies):
//   - gorm Query After callbacks inject errors by table name + SQL fragment
//     (distinguishing ListByScope from FindByScopeAndPageKey);
//   - sqlite RAISE triggers block UPDATE/INSERT (as in the existing
//     bulk_sync_selectors_test precedent);
//   - DROP TABLE injects non-NotFound query errors;
//   - the currentUsername package-level seam (same as coverage_gapfix_test),
//     injecting by sequential call count.

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/db/router"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	dashboardservice "github.com/cuihairu/croupier/internal/service"
	"github.com/cuihairu/croupier/internal/svc"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// ---------------------------------------------------------------------------
// stale_heal.go — healSafeReports pure-function table-driven matrix
// ---------------------------------------------------------------------------

// TestHealSafeReports_GuardMatrix: full matrix of the strict gate for
// system-heal auto-publish —
// input side allows only kept/removed; output side allows
// kept/removed/shape_updated; non-empty Manual and
// renamed/added/type_changed/manual_required are always blocked.
func TestHealSafeReports_GuardMatrix(t *testing.T) {
	inputEntry := func(action spec.SelectorSyncAction) spec.SelectorSyncInputEntry {
		return spec.SelectorSyncInputEntry{Target: "/f", Action: action}
	}
	outputEntry := func(action spec.SelectorSyncAction) spec.SelectorSyncOutputEntry {
		return spec.SelectorSyncOutputEntry{StateKey: "s", Source: "/f", Action: action}
	}
	cases := []struct {
		name    string
		reports []spec.BindingSelectorSyncReport
		want    bool
	}{
		{"空报告列表放行", nil, true},
		{"无 selector 的报告放行", []spec.BindingSelectorSyncReport{{BindingID: "b1"}}, true},
		{"输入 kept 放行", []spec.BindingSelectorSyncReport{{Input: []spec.SelectorSyncInputEntry{inputEntry(spec.SelectorSyncKept)}}}, true},
		{"输入 removed 放行", []spec.BindingSelectorSyncReport{{Input: []spec.SelectorSyncInputEntry{inputEntry(spec.SelectorSyncRemoved)}}}, true},
		{
			"输出 kept/removed/shape_updated 混合放行",
			[]spec.BindingSelectorSyncReport{{Output: []spec.SelectorSyncOutputEntry{
				outputEntry(spec.SelectorSyncKept),
				outputEntry(spec.SelectorSyncRemoved),
				outputEntry(spec.SelectorSyncShapeUpdated),
			}}},
			true,
		},
		{
			"输入输出全放行组合",
			[]spec.BindingSelectorSyncReport{{
				Input:  []spec.SelectorSyncInputEntry{inputEntry(spec.SelectorSyncKept), inputEntry(spec.SelectorSyncRemoved)},
				Output: []spec.SelectorSyncOutputEntry{outputEntry(spec.SelectorSyncKept)},
			}},
			true,
		},
		{
			"Manual 诊断非空拦截（即使 selector 全 kept）",
			[]spec.BindingSelectorSyncReport{{
				Input:  []spec.SelectorSyncInputEntry{inputEntry(spec.SelectorSyncKept)},
				Manual: []spec.Diagnostic{{Code: "binding_governance_stale"}},
			}},
			false,
		},
		{"输入 renamed 拦截", []spec.BindingSelectorSyncReport{{Input: []spec.SelectorSyncInputEntry{inputEntry(spec.SelectorSyncRenamed)}}}, false},
		{"输入 added 拦截", []spec.BindingSelectorSyncReport{{Input: []spec.SelectorSyncInputEntry{inputEntry(spec.SelectorSyncAdded)}}}, false},
		{"输入 type_changed 拦截", []spec.BindingSelectorSyncReport{{Input: []spec.SelectorSyncInputEntry{inputEntry(spec.SelectorSyncTypeChanged)}}}, false},
		{"输入 manual_required 拦截", []spec.BindingSelectorSyncReport{{Input: []spec.SelectorSyncInputEntry{inputEntry(spec.SelectorSyncManual)}}}, false},
		{"输出 renamed 拦截", []spec.BindingSelectorSyncReport{{Output: []spec.SelectorSyncOutputEntry{outputEntry(spec.SelectorSyncRenamed)}}}, false},
		{"输出 added 拦截", []spec.BindingSelectorSyncReport{{Output: []spec.SelectorSyncOutputEntry{outputEntry(spec.SelectorSyncAdded)}}}, false},
		{"输出 type_changed 拦截", []spec.BindingSelectorSyncReport{{Output: []spec.SelectorSyncOutputEntry{outputEntry(spec.SelectorSyncTypeChanged)}}}, false},
		{"输出 manual_required 拦截", []spec.BindingSelectorSyncReport{{Output: []spec.SelectorSyncOutputEntry{outputEntry(spec.SelectorSyncManual)}}}, false},
		{
			"多报告：首个干净、第二个 renamed 仍整体拦截",
			[]spec.BindingSelectorSyncReport{
				{Input: []spec.SelectorSyncInputEntry{inputEntry(spec.SelectorSyncKept)}},
				{Output: []spec.SelectorSyncOutputEntry{outputEntry(spec.SelectorSyncRenamed)}},
			},
			false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, healSafeReports(tc.reports))
		})
	}
}

// ---------------------------------------------------------------------------
// stale_heal.go — StartStaleHealLoop
// ---------------------------------------------------------------------------

// TestStartStaleHealLoop_NilSvcCtxAndDefaultInterval:
//   - with svcCtx unwired (zero-value Service) the loop does not start and
//     returns immediately;
//   - interval<=0 falls back to the 5-minute default; an already-canceled ctx
//     makes select take the Done branch and return immediately.
func TestStartStaleHealLoop_NilSvcCtxAndDefaultInterval(t *testing.T) {
	// svcCtx nil: no panic, no ticker entered
	(&Service{}).StartStaleHealLoop(healCtx(), time.Second, healStaleOptions{})

	// svcCtx non-nil (zero-value ServiceContext) + interval<=0: takes the
	// default 5-minute branch; ctx already canceled → select immediately hits
	// Done and the loop returns synchronously.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() {
		NewService(&svc.ServiceContext{}).StartStaleHealLoop(ctx, 0, healStaleOptions{})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("已取消 ctx 下 loop 必须立即退出")
	}
}

// TestStartStaleHealLoop_TickerFiresHealRound: ticker-firing branch —
// first INSERT a page_specs row with a published snapshot directly (so the
// healScopes distinct enumeration hits that scope), then use a gorm Query
// callback to capture a ListByScope query as a deterministic signal that "a
// scan round reached page level" (no sleep-based timing), and cancel ctx on
// receipt to verify the loop exits.
func TestStartStaleHealLoop_TickerFiresHealRound(t *testing.T) {
	service, _, _ := newPageTestService(t, "pages:edit")
	require.NoError(t, service.svcCtx.DB.Exec(
		`INSERT INTO page_specs (game_id, env, page_key, spec_json, published_version, draft_revision, created_at, updated_at)
		 VALUES ('demo-game', 'development', 'ticker-probe', '{}', 1, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`).Error)

	fired := make(chan struct{}, 1)
	require.NoError(t, service.svcCtx.DB.Callback().Query().After("gorm:query").Register(
		"coverage_d:heal_ticker_fire", func(tx *gorm.DB) {
			if tx.Statement == nil || tx.Statement.Table != "page_specs" {
				return
			}
			// Ordering clause specific to ListByScope (distinguishes it from
			// FindByScopeAndPageKey).
			if strings.Contains(tx.Statement.SQL.String(), "category_order") {
				select {
				case fired <- struct{}{}:
				default:
				}
			}
		}))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		service.StartStaleHealLoop(ctx, time.Millisecond, healStaleOptions{})
		close(done)
	}()
	select {
	case <-fired:
	case <-time.After(5 * time.Second):
		t.Fatal("ticker 必须触发并执行一轮 heal 扫描")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("loop 必须随 ctx 取消退出")
	}
}

// ---------------------------------------------------------------------------
// stale_heal.go — healScopes / scopeDBContext / healStalePublishedPagesOnce
// error paths
// ---------------------------------------------------------------------------

// newMultiGameRouter wires real SQLite files and closes all game pools before TempDir cleanup.
func newMultiGameRouter(t *testing.T, service *Service) *router.Router {
	t.Helper()
	dir := t.TempDir()
	r := router.New(router.Config{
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
	}, service.svcCtx.DB)
	t.Cleanup(func() { require.NoError(t, r.Close()) })
	service.svcCtx.Router = r
	return r
}

// TestHealScopes_ErrorPaths: scope-enumeration failure branches —
//   - single-DB mode: page_specs table missing (non-NotFound query error);
//   - multi-DB mode: meta DB game_envs binding-table enumeration failure.
func TestHealScopes_ErrorPaths(t *testing.T) {
	t.Run("单库 page_specs 查询失败", func(t *testing.T) {
		service, _, _ := newPageTestService(t, "pages:edit")
		require.NoError(t, service.svcCtx.DB.Exec("DROP TABLE page_specs").Error)
		_, err := service.healScopes(context.Background(), service.svcCtx.DB)
		require.Error(t, err)
	})

	t.Run("分库绑定表枚举失败", func(t *testing.T) {
		service, _, _ := newPageTestService(t, "pages:edit")
		newMultiGameRouter(t, service)
		require.NoError(t, service.svcCtx.DB.Exec("DROP TABLE game_envs").Error)
		_, err := service.healScopes(context.Background(), service.svcCtx.DB)
		require.Error(t, err, "Router 已装配时 scope 事实源是 game_envs 绑定表")
	})
}

// TestScopeDBContext_ResolveError: in multi-DB mode a Router.Resolve failure
// (EnsureDatabase error injection) must propagate as-is, not return a
// half-built ctx.
func TestScopeDBContext_ResolveError(t *testing.T) {
	service, _, _ := newPageTestService(t, "pages:edit")
	dir := t.TempDir()
	injected := errors.New("injected ensure database failure")
	service.svcCtx.Router = router.New(router.Config{
		Driver:         "sqlite",
		NameForGame:    func(gameID, env string) string { return filepath.Join(dir, gameID+"_"+env+".db") },
		DSNForDatabase: func(_, dbName string) string { return dbName },
		EnsureDatabase: func(_ context.Context, _, _, _ string) (string, error) { return "", injected },
		Open:           func(_, dsn string) (*gorm.DB, error) { return gorm.Open(gsqlite.Open(dsn), &gorm.Config{}) },
		MigrateGame:    func(_ context.Context, db *gorm.DB) error { return model.AutoMigrateGame(db) },
	}, service.svcCtx.DB)

	ctx, err := service.scopeDBContext(healCtx(), "demo-game", "development")
	require.Error(t, err)
	assert.Nil(t, ctx)
	assert.True(t, errors.Is(err, injected), "scopeDBContext() error = %v, want injected", err)
}

// TestHealOnce_ScopeListFails: when healScopes fails the round returns
// directly, without reaching page-level processing.
func TestHealOnce_ScopeListFails(t *testing.T) {
	service, _, _ := newPageTestService(t, "pages:edit")
	require.NoError(t, service.svcCtx.DB.Exec("DROP TABLE page_specs").Error)
	// Only verifies "early return without panic": the table is missing, so any
	// page-level access would crash; completing proves the return happened at
	// scope enumeration.
	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{})
}

// TestHealOnce_ResolveScopeFailsContinues: a Router.Resolve failure for one
// scope only skips that scope (continue), without breaking the loop or
// bubbling the error.
func TestHealOnce_ResolveScopeFailsContinues(t *testing.T) {
	service, _, _ := newPageTestService(t, "pages:edit")
	metaDB := service.svcCtx.DB
	dir := t.TempDir()
	injected := errors.New("injected ensure database failure")
	service.svcCtx.Router = router.New(router.Config{
		Driver:         "sqlite",
		NameForGame:    func(gameID, env string) string { return filepath.Join(dir, gameID+"_"+env+".db") },
		DSNForDatabase: func(_, dbName string) string { return dbName },
		EnsureDatabase: func(_ context.Context, _, _, _ string) (string, error) { return "", injected },
		Open:           func(_, dsn string) (*gorm.DB, error) { return gorm.Open(gsqlite.Open(dsn), &gorm.Config{}) },
		MigrateGame:    func(_ context.Context, db *gorm.DB) error { return model.AutoMigrateGame(db) },
	}, metaDB)
	// Register the binding on the meta side (scope enumeration must succeed so
	// Resolve is actually reached)
	require.NoError(t, model.NewGameModel(metaDB).AddEnvBinding(healCtx(), "demo-game", "development", "game_demo_development", "", ""))

	// Completing (no panic, no error) proves the loop finishes normally after
	// the Resolve failure takes the continue path.
	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{})
}

// TestHealOnce_ListPagesFailsContinues: a page-level ListByScope failure for
// a scope only skips that scope. In multi-DB mode, warm up DB creation first,
// then DROP the game DB's page_specs — the Router connection is already
// cached and will not re-run migrations, so ListByScope gets a non-NotFound
// query error.
func TestHealOnce_ListPagesFailsContinues(t *testing.T) {
	service, _, _ := newPageTestService(t, "pages:edit")
	metaDB := service.svcCtx.DB
	newMultiGameRouter(t, service)
	require.NoError(t, model.NewGameModel(metaDB).AddEnvBinding(healCtx(), "demo-game", "development", "game_demo_development", "", ""))

	// Warm-up: the first Resolve lazily creates the game DB (including the
	// page_specs migration), yielding a cached connection.
	gctx := healCtx()
	_, gdb, err := service.svcCtx.Router.Resolve(gctx, "demo-game", "development")
	require.NoError(t, err)
	require.NoError(t, gdb.Exec("DROP TABLE page_specs").Error)

	// Use the game DB query count as the deterministic signal that "heal
	// attempted page-level enumeration".
	var listAttempts int32
	require.NoError(t, gdb.Callback().Query().After("gorm:query").Register(
		"coverage_d:heal_list_attempt", func(tx *gorm.DB) {
			if tx.Statement != nil && tx.Statement.Table == "page_specs" {
				atomic.AddInt32(&listAttempts, 1)
			}
		}))

	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{})
	assert.GreaterOrEqual(t, atomic.LoadInt32(&listAttempts), int32(1),
		"heal 必须已尝试该 scope 的页级枚举（失败后 continue）")
}

// seedHealSafeDriftPage seeds a published page with "heal-safe drift":
// gift.send v1 (uid+count required) goes through proposal accept + publish,
// then contract v2 drifts by removing
// uid (count stays required) — selector /uid becomes removed, /count stays
// kept; no rename/added/manual, so healSafeReports lets auto-publish through.
func seedHealSafeDriftPage(t *testing.T, service *Service, ctx context.Context) string {
	t.Helper()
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

	rebuildFunctionContract(t, db, ctx, functionID, syncGiftMeta(
		`{"type":"object","properties":{"count":{"type":"integer"}},"required":["count"]}`,
	))
	return published.PageKey
}

// editDraftAsHuman simulates "a human edited the title, layout, and button in
// the editor but did not publish":
// only page_specs changes (spec_json/title_json + draftRevision increment), no
// published snapshot, no proposal — exactly the human-workspace state that
// auto-heal must steer around.
func editDraftAsHuman(t *testing.T, service *Service, pageKey, title string) *model.PageSpec {
	t.Helper()
	p, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	pageSpec, err := pageSpecFromModel(p)
	require.NoError(t, err)
	pageSpec.Title = map[string]string{"zh-CN": title, "en-US": title}
	const layoutTitle = "人工未发布布局"
	if pageSpec.Navigation == nil {
		pageSpec.Navigation = &spec.NavigationSpec{}
	}
	pageSpec.Navigation.Title = map[string]string{"zh-CN": layoutTitle, "en-US": layoutTitle}
	pageSpec.Navigation.Breadcrumb = []spec.BreadcrumbItem{{
		Title: map[string]string{"zh-CN": layoutTitle, "en-US": layoutTitle},
		Path:  "/console/manual-layout",
	}}
	const buttonText = "人工未发布按钮"
	require.NotEmpty(t, pageSpec.Bindings, "自愈测试页必须至少有一个可绑定动作")
	if pageSpec.Operation == nil {
		pageSpec.Operation = &spec.OperationPageSpec{}
	}
	pageSpec.Operation.Confirm = &spec.ConfirmActionSpec{
		Title:       map[string]string{"zh-CN": buttonText, "en-US": buttonText},
		ConfirmText: map[string]string{"zh-CN": buttonText, "en-US": buttonText},
		BindingID:   pageSpec.Bindings[0].ID,
	}
	specJSON, err := marshalPageSpec(pageSpec)
	require.NoError(t, err)
	p.SpecJSON = specJSON
	require.NoError(t, p.SetTitle(map[string]string{"zh-CN": title, "en-US": title}))
	p.DraftRevision++
	require.NoError(t, service.svcCtx.PageSpecModel.Upsert(healCtx(), p))
	edited, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	require.Contains(t, edited.SpecJSON, title, "播种的人工草稿必须真的改到了标题")
	require.Contains(t, edited.SpecJSON, layoutTitle, "播种的人工草稿必须真的改到了布局")
	require.Contains(t, edited.SpecJSON, buttonText, "播种的人工草稿必须真的改到了按钮")
	require.Equal(t, p.DraftRevision, edited.DraftRevision)
	return edited
}

// TestHealOnce_HealSafeDriftProposesAndKeepsHumanDraft: the production path
// (zero-value options) only generates a pending change proposal when facing
// heal-safe drift — it does not read, sync, or publish the unpublished human
// draft; the published snapshot does not advance and stale stays visible; a
// second scan does not rebuild an identical proposal (a human accept/reject
// decision is not flipped back to pending).
func TestHealOnce_HealSafeDriftProposesAndKeepsHumanDraft(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	pageKey := seedHealSafeDriftPage(t, service, ctx)

	// Decoy page 1: draft-only (published_version=0) — heal only handles
	// published pages;
	// decoy page 2: published_version=1 but no published snapshot — freshness
	// evaluates empty and skips.
	db := service.svcCtx.DB
	require.NoError(t, db.Exec(`INSERT INTO page_specs (game_id, env, page_key, spec_json, published_version, draft_revision, created_at, updated_at) VALUES
		('demo-game', 'development', 'zz-draft-only', '{}', 0, 7, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
		('demo-game', 'development', 'zz-no-snapshot', '{}', 1, 9, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`).Error)

	const humanTitle = "人工未发布标题"
	const humanLayout = "人工未发布布局"
	const humanButton = "人工未发布按钮"
	human := editDraftAsHuman(t, service, pageKey, humanTitle)
	require.NotEmpty(t, service.bindingFreshnessForPublishedDraft(ctx, human), "播种漂移后必须先评估为 stale")
	beforePublished, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)

	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{})

	// 1) The human draft is untouched: revision/content/title all unchanged.
	after, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, human.DraftRevision, after.DraftRevision, "默认愈合路径不得改动人工草稿 revision")
	assert.Equal(t, human.SpecJSON, after.SpecJSON, "默认愈合路径不得改写人工草稿内容")
	assert.Contains(t, after.SpecJSON, humanTitle)
	assert.Contains(t, after.SpecJSON, humanLayout)
	assert.Contains(t, after.SpecJSON, humanButton)

	// 2) The published snapshot does not advance and stale stays visible
	// (awaiting proposal review or a manual sync).
	publishedRow, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, beforePublished.Version, publishedRow.Version, "默认路径不得自动发布")
	assert.NotEmpty(t, service.bindingFreshnessForPublishedDraft(healCtx(), after), "未发布前 stale 必须保持可见")

	// 3) The change proposal is generated from the published snapshot: the uid
	//    selector was synced away and count kept, and it does not contain the
	//    human draft title (proving the draft did not participate in heal
	//    input).
	proposalModel := model.NewPageProposalModel(db)
	proposal, err := proposalModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err, "默认路径必须留下变更提案")
	assert.Equal(t, dbenum.ProposalStatusPending, proposal.Status)
	assert.Equal(t, string(spec.GeneratedPageQualityReady), proposal.Quality)
	proposalSpec := string(proposal.PageSpec)
	assert.NotContains(t, proposalSpec, "/uid", "提案应携带已同步的 selector")
	assert.Contains(t, proposalSpec, "/count", "保留字段的 selector 不得被丢弃")
	assert.NotContains(t, proposalSpec, humanTitle, "人工未发布标题不得进入自动修复产物")
	for _, manualChange := range []string{humanTitle, humanLayout, humanButton} {
		assert.NotContains(t, proposalSpec, manualChange, "人工未发布草稿不得进入自动修复提案")
	}
	proposalID := proposal.ID

	// 4) Decoy page drafts untouched (neither skip branch persists anything).
	draftOnly, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", "zz-draft-only")
	require.NoError(t, err)
	assert.Equal(t, 7, draftOnly.DraftRevision, "draft-only 页不得被 heal 改写")
	noSnap, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", "zz-no-snapshot")
	require.NoError(t, err)
	assert.Equal(t, 9, noSnap.DraftRevision, "无快照页不得被 heal 改写")

	// 5) Second-round idempotence: no identical proposal rebuilt; draft and
	// snapshot still untouched.
	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{})
	again, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, human.DraftRevision, again.DraftRevision, "二轮扫描不得改动草稿")
	againProposal, err := proposalModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, proposalID, againProposal.ID, "二轮扫描不得重建同内容提案")
	var proposalCount int64
	require.NoError(t, db.Model(&model.PageProposal{}).
		Where("game_id = ? AND env = ? AND page_key = ? AND proposal_key LIKE 'stale-heal:%'", "demo-game", "development", pageKey).
		Count(&proposalCount).Error)
	assert.EqualValues(t, 1, proposalCount, "同一漂移只应存在一个愈合提案")
}

// TestHealOnce_AutoPublishRevisionsFromPublishedBase: with auto-publish
// explicitly enabled, the system lands an independent revision based only on
// the current published snapshot (next global page_versions version) and
// publishes it; the unpublished human title neither enters the revision nor
// gets published along; after publishing the pointer column matches the
// snapshot and stale clears; a second scan does not advance the version.
func TestHealOnce_AutoPublishRevisionsFromPublishedBase(t *testing.T) {
	service, ctx, auditStore := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	pageKey := seedHealSafeDriftPage(t, service, ctx)
	const humanTitle = "人工未发布标题"
	const humanLayout = "人工未发布布局"
	const humanButton = "人工未发布按钮"
	human := editDraftAsHuman(t, service, pageKey, humanTitle)
	before, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)

	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{AllowAutoPublish: true})

	publishedAfter, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Greater(t, publishedAfter.Version, before.Version, "自动发布必须落在新的独立修订上")
	assert.Equal(t, staleHealActor, publishedAfter.PublishedBy)
	assert.NotContains(t, publishedAfter.SpecJSON, humanTitle, "人工未发布标题不得被连带发布")
	for _, manualChange := range []string{humanTitle, humanLayout, humanButton} {
		assert.NotContains(t, publishedAfter.SpecJSON, manualChange, "人工未发布草稿不得被连带发布")
	}
	publishedSpec, err := pageSpecFromPublishedModel(*publishedAfter)
	require.NoError(t, err)
	require.NotNil(t, publishedSpec.Navigation)
	require.NotNil(t, publishedSpec.Operation)
	assert.Empty(t, publishedSpec.Navigation.Breadcrumb, "人工布局修改不得连带发布")
	assert.Nil(t, publishedSpec.Operation.Confirm, "人工按钮修改不得连带发布")
	assert.NotContains(t, publishedSpec.Title["zh-CN"], humanTitle)
	assert.NotContains(t, publishedAfter.SpecJSON, "/uid", "自动发布必须携带 selector 同步结果")
	assert.Contains(t, publishedAfter.SpecJSON, "/count")

	// The human draft keeps its own revision and title.
	after, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, human.DraftRevision, after.DraftRevision, "自动发布不得推进人工草稿 revision")
	assert.Contains(t, after.SpecJSON, humanTitle)
	assert.Contains(t, after.SpecJSON, humanLayout)
	assert.Contains(t, after.SpecJSON, humanButton)
	// The publish pointer column must match the snapshot (source of truth for
	// list/version views).
	assert.Equal(t, publishedAfter.Version, after.PublishedVersion)
	assert.Empty(t, service.bindingFreshnessForPublishedDraft(healCtx(), after), "自动发布后 stale 必须清零")

	// Idempotence: a second scan does not advance the published version and
	// leaves no proposal.
	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{AllowAutoPublish: true})
	again, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, publishedAfter.Version, again.Version, "二轮扫描不得再发一版")
	var proposalCount int64
	require.NoError(t, service.svcCtx.DB.Model(&model.PageProposal{}).
		Where("game_id = ? AND env = ? AND page_key = ? AND proposal_key LIKE 'stale-heal:%'", "demo-game", "development", pageKey).
		Count(&proposalCount).Error)
	assert.EqualValues(t, 0, proposalCount, "自动发布成功时不应再留愈合提案")

	// The system's independent revision must leave traceable audit:
	// actor/action/base version/new version all consistent.
	records, total, err := auditStore.List(audit.AuditFilter{
		EventType: []audit.AuditEventType{audit.EventPagePublish},
	}, audit.AuditPage{PageSize: 10})
	require.NoError(t, err)
	require.GreaterOrEqual(t, total, 1)
	var healAudit *audit.AuditRecord
	for _, record := range records {
		if record.Actor.ID == staleHealActor && record.Details["action"] == "stale_heal" {
			healAudit = record
			break
		}
	}
	require.NotNil(t, healAudit, "自动愈合发布必须写系统审计记录")
	details := healAudit.Details
	assert.Equal(t, "stale_heal", details["action"])
	assert.Equal(t, before.Version, details["base_published_version"])
	assert.Equal(t, publishedAfter.Version, details["published_version"])
	assert.NotEmpty(t, details["safe_bindings"])
}

// TestHealOnce_GovernanceAndFunctionVersionDriftStaysManual: the schema has
// no selector gaps anymore, but governance-level and function-version drift
// are human risk judgments; even with auto-publish explicitly allowed they
// must stop at a change proposal, and neither the published snapshot nor the
// system publish audit may advance.
func TestHealOnce_GovernanceAndFunctionVersionDriftStaysManual(t *testing.T) {
	service, ctx, auditStore := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	pageKey := seedHealSafeDriftPage(t, service, ctx)

	meta := syncGiftMeta(`{"type":"object","properties":{"count":{"type":"integer"}},"required":["count"]}`)
	meta.Version = "2.0.0"
	meta.Risk = "warning"
	rebuildFunctionContract(t, service.svcCtx.DB, ctx, "gift.send", meta)

	before, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)

	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{AllowAutoPublish: true})

	publishedAfter, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, before.Version, publishedAfter.Version, "治理/版本漂移必须保留人工处理")

	pageAfter, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, before.Version, pageAfter.PublishedVersion, "治理/版本漂移不得推进发布指针")
	codes := map[string]bool{}
	for _, freshness := range service.bindingFreshnessForPublishedDraft(healCtx(), pageAfter) {
		codes[freshness.Diagnostic.Code] = true
	}
	assert.True(t, codes["binding_governance_stale"], "治理漂移必须对人工显式可见")
	assert.True(t, codes["binding_function_version_stale"], "函数版本漂移必须对人工显式可见")

	proposal, err := model.NewPageProposalModel(service.svcCtx.DB).FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err, "治理/版本漂移必须留下待人工审核的变更提案")
	assert.Equal(t, dbenum.ProposalStatusPending, proposal.Status)
	assert.Contains(t, string(proposal.Diagnostics), "binding_governance_stale")
	assert.Contains(t, string(proposal.Diagnostics), "binding_function_version_stale")

	_, total, err := auditStore.List(audit.AuditFilter{
		EventType:  []audit.AuditEventType{audit.EventPagePublish},
		ResourceID: pageKey,
	}, audit.AuditPage{PageSize: 10})
	require.NoError(t, err)
	assert.EqualValues(t, 2, total, "只保留种子发布 core 与入口审计；治理/版本漂移不得新增发布审计")
}

// TestHealOnce_ConcurrentAutoPublishSingleWinner: when two heal workers
// submit independent revisions based on the same published baseline at the
// same time, the unique constraint plus the in-transaction baseline recheck
// must let only one publish succeed; the unpublished human draft keeps its
// original revision/content, and the audit records the single success.
func TestHealOnce_ConcurrentAutoPublishSingleWinner(t *testing.T) {
	service, ctx, auditStore := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	pageKey := seedHealSafeDriftPage(t, service, ctx)
	human := editDraftAsHuman(t, service, pageKey, "人工并发未发布标题")

	// Both workers finish planning before entering the publish transaction at
	// the same time, reproducing the same-baseline concurrency race.
	revisions := make([]*staleHealRevision, 2)
	for i := range revisions {
		fresh, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
		require.NoError(t, err)
		revision, err := service.planStaleHealRevision(ctx, "demo-game", "development", fresh)
		require.NoError(t, err)
		require.NotNil(t, revision)
		require.True(t, revision.Safe)
		revisions[i] = revision
	}

	planned, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	require.Equal(t, human.DraftRevision, planned.DraftRevision, "规划不得写入人工草稿")
	require.Equal(t, human.SpecJSON, planned.SpecJSON)

	actorCtx := context.WithValue(healCtx(), "username", staleHealActor)
	results := make(chan struct {
		resp *PagePublishResponse
		err  error
	}, len(revisions))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, revision := range revisions {
		wg.Add(1)
		go func(revision *staleHealRevision) {
			defer wg.Done()
			<-start
			resp, err := service.publishStaleHealRevision(actorCtx, "demo-game", "development", revision)
			results <- struct {
				resp *PagePublishResponse
				err  error
			}{resp, err}
		}(revision)
	}
	close(start)
	wg.Wait()
	close(results)

	var successes []*PagePublishResponse
	conflicts := 0
	for result := range results {
		if result.err == nil {
			successes = append(successes, result.resp)
		} else {
			conflicts++
		}
	}
	require.Len(t, successes, 1, "同一发布基线只能有一个独立修订成功")
	assert.Equal(t, 1, conflicts, "并发竞争必须返回冲突而非静默重复发布")

	winnerVersion := successes[0].PublishedVersion
	publishedAfter, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, winnerVersion, publishedAfter.Version)
	versions, err := service.svcCtx.PageVersionModel.ListByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Len(t, versions, 2, "并发发布不得产生第三个页面版本")

	after, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, human.DraftRevision, after.DraftRevision, "自动发布不得推进人工草稿 revision")
	assert.Equal(t, human.SpecJSON, after.SpecJSON, "自动发布不得覆盖人工草稿内容")

	healAudit, total, err := auditStore.List(audit.AuditFilter{
		EventType: []audit.AuditEventType{audit.EventPagePublish},
		ActorID:   staleHealActor,
	}, audit.AuditPage{PageSize: 10})
	require.NoError(t, err)
	assert.Equal(t, 1, total, "只有一次成功并发自动发布可留下系统审计")
	require.Len(t, healAudit, 1)
	assert.Equal(t, "stale_heal", healAudit[0].Details["action"])
	assert.Equal(t, winnerVersion, healAudit[0].Details["published_version"])
}

// TestHealOnce_PublishFailureKeepsStale: when the auto-publish path fails to
// persist the published snapshot the whole transaction must roll back —
// neither the published snapshot nor the pointer column advances, stale stays
// visible, and the human draft remains as-is (not passively modified by the
// failure rollback).
func TestHealOnce_PublishFailureKeepsStale(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	pageKey := seedHealSafeDriftPage(t, service, ctx)
	db := service.svcCtx.DB

	human := editDraftAsHuman(t, service, pageKey, "人工未发布标题")
	before, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)

	require.NoError(t, db.Exec(
		"CREATE TRIGGER cov_d_block_published_insert BEFORE INSERT ON published_page_specs "+
			"BEGIN SELECT RAISE(ABORT, 'injected publish failure heal'); END").Error)

	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{AllowAutoPublish: true})

	after, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, human.DraftRevision, after.DraftRevision, "发布失败不得改写人工草稿")
	assert.Equal(t, human.PublishedVersion, after.PublishedVersion, "发布失败不得推进发布指针")
	publishedRow, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, before.Version, publishedRow.Version, "发布失败时线上快照不得前进")
	assert.NotEmpty(t, service.bindingFreshnessForPublishedDraft(healCtx(), after), "发布失败后 stale 必须保持可见")
}

// TestHealOnce_SyncConflictContinues: a syncSelectorsCore persistence failure
// (optimistic lock/transaction error injection; simulated here with a trigger
// blocking page_specs UPDATE) only skips that page — no panic, no bubbling;
// stale stays for the next round.
func TestHealOnce_SyncConflictContinues(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	pageKey := seedHealSafeDriftPage(t, service, ctx)

	page, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	require.NotEmpty(t, service.bindingFreshnessForPublishedDraft(ctx, page))

	require.NoError(t, service.svcCtx.DB.Exec(
		"CREATE TRIGGER cov_d_block_pagespec_update BEFORE UPDATE ON page_specs "+
			"BEGIN SELECT RAISE(ABORT, 'injected sync failure heal'); END").Error)

	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{})

	after, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, page.DraftRevision, after.DraftRevision, "同步失败时草稿不得前进")
	assert.NotEmpty(t, service.bindingFreshnessForPublishedDraft(healCtx(), after), "失败页保持 stale 待下轮")
}

// TestHealOnce_FindFreshDraftFailsContinues: a precise reload
// (FindByScopeAndPageKey) query failure only skips that page. A gorm Query
// callback injects by "page_specs + page_key condition"
// (one-shot: it disarms after firing, blocking inside heal while the test's
// verification queries are unaffected) —
// distinguishing it from ListByScope (no page_key condition) and scope
// enumeration (which does not go through Query callbacks).
func TestHealOnce_FindFreshDraftFailsContinues(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish", "pages:read")
	pageKey := seedHealSafeDriftPage(t, service, ctx)

	page, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	require.NotEmpty(t, service.bindingFreshnessForPublishedDraft(ctx, page))

	// Register the injection callback after seeding completes; the one-shot
	// injection guarantees the Find inside heal is blocked while later
	// verification queries (which also carry a page_key condition) run
	// normally.
	var blocked int32
	require.NoError(t, service.svcCtx.DB.Callback().Query().After("gorm:query").Register(
		"coverage_d:block_find_by_key", func(tx *gorm.DB) {
			if tx.Error != nil || tx.Statement == nil || tx.Statement.Table != "page_specs" {
				return
			}
			if strings.Contains(tx.Statement.SQL.String(), "page_key =") &&
				atomic.CompareAndSwapInt32(&blocked, 0, 1) {
				tx.AddError(errors.New("injected find fresh draft failure"))
			}
		}))

	service.healStalePublishedPagesOnce(context.Background(), healStaleOptions{})
	require.Equal(t, int32(1), atomic.LoadInt32(&blocked), "heal 内必须发生一次被拦的精确重载")

	after, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(healCtx(), "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, page.DraftRevision, after.DraftRevision, "精确重载失败时该页本轮不动")
}

// ---------------------------------------------------------------------------
// service.go — SetPageMenu error branches
// ---------------------------------------------------------------------------

// TestSetPageMenu_MissingScope: permission passes but ctx has no GameScope →
// requireScope rejects.
func TestSetPageMenu_MissingScope(t *testing.T) {
	service, _, _ := newPageTestService(t, "pages:edit")
	// Has identity (the permission chain needs it) but no scope.
	ctx := context.WithValue(context.Background(), "username", "page_tester")
	menuID := int64(1)
	_, err := service.SetPageMenu(ctx, &PageMenuUpdateRequest{PageKey: "player.manage", MenuID: &menuID})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "X-Game-ID")
}

// TestSetPageMenu_NilMenuModel: with MenuModel unwired (svcCtx field nil), a
// mount request reports an internal error instead of panicking.
func TestSetPageMenu_NilMenuModel(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit")
	saveTestPageDraft(t, service, ctx)
	// Wiring-gap simulation: MenuModel missing (other svcCtx models kept, the
	// page chain still usable).
	service.svcCtx.MenuModel = nil
	menuID := int64(1)
	_, err := service.SetPageMenu(ctx, &PageMenuUpdateRequest{PageKey: "player.manage", MenuID: &menuID})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "菜单模型未初始化")
}

// TestSetPageMenu_FindByIDQueryError: when the menu query returns a
// non-NotFound error (gorm callback injecting on the menu_items table,
// one-shot) it propagates as-is.
func TestSetPageMenu_FindByIDQueryError(t *testing.T) {
	service, ctx, menuModel := newMenuAwarePageService(t, "pages:edit")
	menu := createTestMenu(t, menuModel, ctx, "resource")
	saveTestPageDraft(t, service, ctx)

	require.NoError(t, service.svcCtx.DB.Callback().Query().After("gorm:query").Register(
		"coverage_d:block_menu_find", func(tx *gorm.DB) {
			if tx.Error != nil || tx.Statement == nil || tx.Statement.Table != "menu_items" {
				return
			}
			tx.AddError(errors.New("injected menu find failure"))
		}))

	_, err := service.SetPageMenu(ctx, &PageMenuUpdateRequest{PageKey: "player.manage", MenuID: ptrInt64(int64(menu.ID))})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "injected menu find failure")
}

// TestSetPageMenu_UpdateMenuIDError: when persisting the menu association
// fails (trigger blocking page_specs UPDATE), the error passes through.
func TestSetPageMenu_UpdateMenuIDError(t *testing.T) {
	service, ctx, menuModel := newMenuAwarePageService(t, "pages:edit", "pages:read")
	menu := createTestMenu(t, menuModel, ctx, "resource")
	saveTestPageDraft(t, service, ctx)

	require.NoError(t, service.svcCtx.DB.Exec(
		"CREATE TRIGGER cov_d_block_menu_update BEFORE UPDATE ON page_specs "+
			"BEGIN SELECT RAISE(ABORT, 'injected menu update failure'); END").Error)

	resp, err := service.SetPageMenu(ctx, &PageMenuUpdateRequest{PageKey: "player.manage", MenuID: ptrInt64(int64(menu.ID))})
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Contains(t, err.Error(), "injected menu update failure")
}

// ---------------------------------------------------------------------------
// service.go — autoPublishAfterSync guards and degradation branches
// ---------------------------------------------------------------------------

// TestAutoPublishAfterSync_GuardShortCircuits: the four pre-guards (nil resp,
// not Applied, page never published, manual leftovers present) return
// directly, with no side effects.
func TestAutoPublishAfterSync_GuardShortCircuits(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish")

	// nil resp does not panic.
	service.autoPublishAfterSync(ctx, nil, "demo-game", "development", "page_tester", 1, 1)

	// Not Applied.
	resp := &PageSyncSelectorsResponse{PageKey: "player.manage", Applied: false}
	service.autoPublishAfterSync(ctx, resp, "demo-game", "development", "page_tester", 1, 1)
	assert.False(t, resp.AutoPublished)
	assert.Empty(t, resp.AutoPublishError)

	// Page never published (publishedVersion=0).
	resp = &PageSyncSelectorsResponse{PageKey: "player.manage", Applied: true}
	service.autoPublishAfterSync(ctx, resp, "demo-game", "development", "page_tester", 0, 1)
	assert.False(t, resp.AutoPublished)
	assert.Empty(t, resp.AutoPublishError, "未发布页不触发权限/发布分支")

	// Manual leftovers present (governance drift): never auto-publish.
	resp = &PageSyncSelectorsResponse{
		PageKey:        "player.manage",
		Applied:        true,
		SyncedBindings: []spec.BindingSelectorSyncReport{{Manual: []spec.Diagnostic{{Code: "binding_governance_stale"}}}},
	}
	service.autoPublishAfterSync(ctx, resp, "demo-game", "development", "page_tester", 1, 1)
	assert.False(t, resp.AutoPublished)
	assert.Empty(t, resp.AutoPublishError)
}

// TestAutoPublishAfterSync_PublishPermissionMissing: the sync adaptation is
// complete but ctx lacks pages:publish → degradation hint; the draft stays
// synced.
func TestAutoPublishAfterSync_PublishPermissionMissing(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit")
	resp := &PageSyncSelectorsResponse{PageKey: "player.manage", Applied: true}
	service.autoPublishAfterSync(ctx, resp, "demo-game", "development", "page_tester", 1, 1)
	assert.False(t, resp.AutoPublished)
	assert.Equal(t, "publish_permission_required", resp.AutoPublishError)
}

// TestAutoPublishAfterSync_PublishFailure: publish fails (page missing) → the
// error text degrades into AutoPublishError, no panic, AutoPublished not set.
func TestAutoPublishAfterSync_PublishFailure(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish")
	resp := &PageSyncSelectorsResponse{PageKey: "no.such.page", Applied: true}
	service.autoPublishAfterSync(ctx, resp, "demo-game", "development", "page_tester", 1, 1)
	assert.False(t, resp.AutoPublished)
	assert.Contains(t, resp.AutoPublishError, "no.such.page")
}

// ---------------------------------------------------------------------------
// service.go — AutoPublishComposite error branches
// ---------------------------------------------------------------------------

// TestAutoPublishComposite_LoadDraftQueryError: when the existing-page check
// query returns a non-NotFound error (gorm callback injecting by page_specs +
// page_key condition; the page must really exist — the callback injects at
// the After phase only on successful queries, NotFound queries are handled by
// the existing branch)
// → wrapped and propagated.
func TestAutoPublishComposite_LoadDraftQueryError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish")
	seedResourceProposal(t, service)
	// Publish first to create an "existing page", so the query under test hits
	// an existing row (tx.Error==nil) and gets injected.
	_, err := service.newInternalProposalService().
		AcceptAndPublishProposal(ctx, "demo-game", "development", "resource:player")
	require.NoError(t, err)

	require.NoError(t, service.svcCtx.DB.Callback().Query().After("gorm:query").Register(
		"coverage_d:block_apc_load_draft", func(tx *gorm.DB) {
			if tx.Error != nil || tx.Statement == nil || tx.Statement.Table != "page_specs" {
				return
			}
			if strings.Contains(tx.Statement.SQL.String(), "page_key =") {
				tx.AddError(errors.New("injected load draft failure"))
			}
		}))

	err = service.AutoPublishComposite(ctx, "demo-game", "development", "resource:player")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "load page draft")
	assert.Contains(t, err.Error(), "injected load draft failure")
}

// TestAutoPublishComposite_AcceptAndPublishError: a new page (no draft) goes
// through the proposal accept-publish chain; blocking the published snapshot
// insert with a trigger → the error propagates, leaving no half-published
// state.
func TestAutoPublishComposite_AcceptAndPublishError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish")
	seedResourceProposal(t, service)

	require.NoError(t, service.svcCtx.DB.Exec(
		"CREATE TRIGGER cov_d_block_apc_publish BEFORE INSERT ON published_page_specs "+
			"BEGIN SELECT RAISE(ABORT, 'injected accept publish failure'); END").Error)

	err := service.AutoPublishComposite(ctx, "demo-game", "development", "resource:player")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "injected accept publish failure")
}

// TestAutoPublishComposite_CurrentUsernameError: identity resolution fails on
// the existing-page path (currentUsername seam injection) → propagates as-is.
func TestAutoPublishComposite_CurrentUsernameError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish")
	seedResourceProposal(t, service)
	// Publish first with a normal identity to create the "existing page" path.
	_, err := service.newInternalProposalService().
		AcceptAndPublishProposal(ctx, "demo-game", "development", "resource:player")
	require.NoError(t, err)

	injected := errors.New("injected username failure apc")
	withCurrentUsernameError(t, injected)
	err = service.AutoPublishComposite(ctx, "demo-game", "development", "resource:player")
	require.Error(t, err)
	assert.True(t, errors.Is(err, injected), "AutoPublishComposite() error = %v, want injected", err)
}

// TestAutoPublishComposite_RegenerateError: draft regeneration fails on the
// existing-page path (trigger blocking page_specs UPDATE) → propagates; the
// page keeps its original published state.
func TestAutoPublishComposite_RegenerateError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish")
	seedResourceProposal(t, service)
	_, err := service.newInternalProposalService().
		AcceptAndPublishProposal(ctx, "demo-game", "development", "resource:player")
	require.NoError(t, err)

	require.NoError(t, service.svcCtx.DB.Exec(
		"CREATE TRIGGER cov_d_block_apc_regen BEFORE UPDATE ON page_specs "+
			"BEGIN SELECT RAISE(ABORT, 'injected regenerate failure apc'); END").Error)

	err = service.AutoPublishComposite(ctx, "demo-game", "development", "resource:player")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "injected regenerate failure apc")
}

// TestAutoPublishComposite_PublishError: on the existing-page path
// regeneration succeeds but publishing fails (published snapshot INSERT
// blocked) → propagates.
func TestAutoPublishComposite_PublishError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish")
	seedResourceProposal(t, service)
	_, err := service.newInternalProposalService().
		AcceptAndPublishProposal(ctx, "demo-game", "development", "resource:player")
	require.NoError(t, err)
	// Regeneration needs a fresh proposal and a drifted contract.
	driftFunctionContract(t, service)

	// Block only the published snapshot: regeneration
	// (page_specs/page_versions) is unaffected.
	require.NoError(t, service.svcCtx.DB.Exec(
		"CREATE TRIGGER cov_d_block_apc_publish2 BEFORE INSERT ON published_page_specs "+
			"BEGIN SELECT RAISE(ABORT, 'injected publish failure apc'); END").Error)

	err = service.AutoPublishComposite(ctx, "demo-game", "development", "resource:player")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "injected publish failure apc")
}

// ---------------------------------------------------------------------------
// service.go — BulkRepublish error branches
// ---------------------------------------------------------------------------

// TestBulkRepublish_InboxError: without explicit pageKeys the target set comes
// from the approval inbox; an Inbox query failure (page_proposals table
// missing) → overall failure.
func TestBulkRepublish_InboxError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish")
	require.NoError(t, service.svcCtx.DB.Exec("DROP TABLE page_proposals").Error)

	resp, err := service.BulkRepublish(ctx, &PageBulkRepublishRequest{})
	require.Error(t, err)
	assert.Nil(t, resp)
}

// TestBulkRepublish_RegenerateFailure: a single-page regeneration failure
// (trigger blocking page_specs UPDATE) is recorded in Failed and the batch
// continues, without interrupting the bulk entry point.
func TestBulkRepublish_RegenerateFailure(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish")
	seedResourceProposal(t, service)
	pub, err := service.BulkPublish(ctx, &PageBulkRequest{})
	require.NoError(t, err)
	require.NotEmpty(t, pub.Published)
	driftFunctionContract(t, service)

	require.NoError(t, service.svcCtx.DB.Exec(
		"CREATE TRIGGER cov_d_block_repub_regen BEFORE UPDATE ON page_specs "+
			"BEGIN SELECT RAISE(ABORT, 'injected regenerate failure bulk-republish'); END").Error)

	resp, err := service.BulkRepublish(ctx, &PageBulkRepublishRequest{})
	require.NoError(t, err, "单页失败不冒泡")
	require.Len(t, resp.Failed, 1)
	assert.Equal(t, "resource--player", resp.Failed[0]["pageKey"])
	assert.Contains(t, resp.Failed[0]["error"], "injected regenerate failure bulk-republish")
	assert.Empty(t, resp.Published)
}

// TestBulkRepublish_CurrentUsernameFailure: per-page identity resolution
// failure (ordered seam injection: the first call inside regenerateDraft
// succeeds, BulkRepublish's own call fails) is recorded in Failed.
// This branch is unreachable under real requests (the permission chain
// validates username first), so seam injection is the only deterministic way
// to drive it.
func TestBulkRepublish_CurrentUsernameFailure(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish")
	seedResourceProposal(t, service)
	pub, err := service.BulkPublish(ctx, &PageBulkRequest{})
	require.NoError(t, err)
	require.NotEmpty(t, pub.Published)
	driftFunctionContract(t, service)

	injected := errors.New("injected username failure bulk-republish")
	orig := currentUsername
	var calls int32
	currentUsername = func(c context.Context) (string, error) {
		// Call 1 happens inside regenerateDraft (must succeed); call 2 is
		// BulkRepublish itself (injected failure) — single-threaded ordered
		// calls, so the count is deterministic.
		if atomic.AddInt32(&calls, 1) >= 2 {
			return "", injected
		}
		return orig(c)
	}
	t.Cleanup(func() { currentUsername = orig })

	resp, err := service.BulkRepublish(ctx, &PageBulkRepublishRequest{PageKeys: []string{"resource--player"}})
	require.NoError(t, err)
	require.Len(t, resp.Failed, 1)
	assert.Equal(t, "resource--player", resp.Failed[0]["pageKey"])
	assert.Contains(t, resp.Failed[0]["error"], "injected username failure bulk-republish")
}

// TestBulkRepublish_PublishFailure: a single-page publish failure (published
// snapshot INSERT blocked) is recorded in Failed and the batch continues.
func TestBulkRepublish_PublishFailure(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish")
	seedResourceProposal(t, service)
	pub, err := service.BulkPublish(ctx, &PageBulkRequest{})
	require.NoError(t, err)
	require.NotEmpty(t, pub.Published)
	driftFunctionContract(t, service)

	require.NoError(t, service.svcCtx.DB.Exec(
		"CREATE TRIGGER cov_d_block_repub_publish BEFORE INSERT ON published_page_specs "+
			"BEGIN SELECT RAISE(ABORT, 'injected publish failure bulk-republish'); END").Error)

	resp, err := service.BulkRepublish(ctx, &PageBulkRepublishRequest{PageKeys: []string{"resource--player"}})
	require.NoError(t, err)
	require.Len(t, resp.Failed, 1)
	assert.Equal(t, "resource--player", resp.Failed[0]["pageKey"])
	assert.Contains(t, resp.Failed[0]["error"], "injected publish failure bulk-republish")
	assert.Empty(t, resp.Published)
}

// ---------------------------------------------------------------------------
// service.go — BulkSyncSelectors error branches
// ---------------------------------------------------------------------------

// TestBulkSyncSelectors_MissingScope: permission passes but ctx has no
// GameScope → requireScope rejects (X-Game-ID missing).
func TestBulkSyncSelectors_MissingScope(t *testing.T) {
	service, _, _ := newPageTestService(t, "pages:edit")
	// Has identity (the permission chain needs it) but no scope.
	ctx := context.WithValue(context.Background(), "username", "page_tester")
	resp, err := service.BulkSyncSelectors(ctx, &PageBulkSyncSelectorsRequest{})
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Contains(t, err.Error(), "X-Game-ID")
}

// TestBulkSyncSelectors_CurrentUsernameError: identity resolution fails (seam
// injection; the permission chain goes through logicutils.CurrentUsername and
// bypasses this seam, so it can be injected unconditionally) → overall
// failure.
func TestBulkSyncSelectors_CurrentUsernameError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit")
	injected := errors.New("injected username failure bulk-sync")
	withCurrentUsernameError(t, injected)

	resp, err := service.BulkSyncSelectors(ctx, &PageBulkSyncSelectorsRequest{})
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.True(t, errors.Is(err, injected))
}

// TestBulkSyncSelectors_InboxError: with empty pageKeys the target set comes
// from the approval inbox; an Inbox query failure → overall failure.
func TestBulkSyncSelectors_InboxError(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit")
	require.NoError(t, service.svcCtx.DB.Exec("DROP TABLE page_proposals").Error)

	resp, err := service.BulkSyncSelectors(ctx, &PageBulkSyncSelectorsRequest{})
	require.Error(t, err)
	assert.Nil(t, resp)
}

// TestBulkSyncSelectors_DryRunFailure: a dry-run verdict failure (broken
// draft spec_json; pageSpecFromModel parse failure) is recorded in Failed
// without entering apply.
func TestBulkSyncSelectors_DryRunFailure(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish")
	seedResourceProposal(t, service)
	pub, err := service.BulkPublish(ctx, &PageBulkRequest{})
	require.NoError(t, err)
	require.NotEmpty(t, pub.Published)
	const pageKey = "resource--player"

	draftBefore, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)

	// Corrupt the draft's canonical PageSpec: dry-run's pageSpecFromModel
	// fails directly.
	require.NoError(t, service.svcCtx.DB.Exec(
		"UPDATE page_specs SET spec_json = 'not-json' WHERE game_id = ? AND env = ? AND page_key = ?",
		"demo-game", "development", pageKey).Error)

	resp, err := service.BulkSyncSelectors(ctx, &PageBulkSyncSelectorsRequest{PageKeys: []string{pageKey}})
	require.NoError(t, err)
	require.Len(t, resp.Failed, 1)
	assert.Equal(t, pageKey, resp.Failed[0]["pageKey"])

	draftAfter, err := service.svcCtx.PageSpecModel.FindByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	assert.Equal(t, draftBefore.DraftRevision, draftAfter.DraftRevision, "dry-run 失败不得落库")
}

// ---------------------------------------------------------------------------
// handler.go — BulkSyncSelectors error passthrough branch
// ---------------------------------------------------------------------------

// TestHandler_BulkSyncSelectors_ServiceError: the request body is valid (empty
// JSON) but the service layer fails (request ctx has no identity; the
// permission chain rejects) → unified error response (non-2xx).
func TestHandler_BulkSyncSelectors_ServiceError(t *testing.T) {
	service, _, _ := newPageTestService(t, "pages:edit")
	handler := NewHandler(service)

	ctx, rec := newTestContext(http.MethodPost, "/api/v1/pages/bulk-sync-selectors", "{}")
	handler.BulkSyncSelectors(ctx)

	assert.GreaterOrEqual(t, rec.Code, http.StatusBadRequest,
		"service 失败必须走错误分支而非 Success，body=%s", rec.Body.String())
	assert.Contains(t, rec.Body.String(), "error")
}
