package page

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedPageDraft saves a draft with the given resourceKey (not published).
func seedPageDraft(t *testing.T, service *Service, ctx context.Context, pageKey, resourceKey string, categoryKeys ...string) {
	t.Helper()
	categoryKey := resourceKey
	if len(categoryKeys) > 0 && categoryKeys[0] != "" {
		categoryKey = categoryKeys[0]
	}
	revision := 0
	_, err := service.SaveDraft(ctx, &PageSaveRequest{
		PageKey:       pageKey,
		DraftRevision: &revision,
		Type:          spec.PageTypeOperation,
		ResourceKey:   resourceKey,
		Title:         map[string]string{"zh-CN": pageKey, "en-US": pageKey},
		Category:      spec.PageCategorySpec{Key: categoryKey},
		Operation:     testOperationPageSpec(),
		Bindings:      nil,
	})
	require.NoError(t, err)
}

// listDraftSummaries pulls the draft list through the handler layer with the
// given query and decodes items.
func listDraftSummaries(t *testing.T, service *Service, ctx context.Context, query string) []spec.PageSpecDraftSummary {
	t.Helper()
	return decodeListResponse(t, service, ctx, query).Items
}

// decodeListResponse decodes the full paginated response (#30: items +
// total/page/pageSize).
func decodeListResponse(t *testing.T, service *Service, ctx context.Context, query string) PageDraftListResponse {
	t.Helper()
	ginCtx, rec := newTestContext(http.MethodGet, "/api/v1/pages"+query, "")
	ginCtx.Request = ginCtx.Request.WithContext(ctx)
	NewHandler(service).ListDrafts(ginCtx)
	require.Equal(t, http.StatusOK, rec.Code)

	var body PageDraftListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	return body
}

// seedBoundPage saves a page carrying player function bindings: resourceKey
// may be empty on the column, with associated resources derived from the
// binding function contracts (#30 multi-resource page shape).
func seedBoundPage(t *testing.T, service *Service, ctx context.Context, pageKey, resourceKey string, categoryKeys ...string) {
	t.Helper()
	categoryKey := resourceKey
	if len(categoryKeys) > 0 && categoryKeys[0] != "" {
		categoryKey = categoryKeys[0]
	}
	revision := 0
	_, err := service.SaveDraft(ctx, &PageSaveRequest{
		PageKey:       pageKey,
		DraftRevision: &revision,
		Type:          spec.PageTypeOperation,
		ResourceKey:   resourceKey,
		Title:         map[string]string{"zh-CN": pageKey, "en-US": pageKey},
		Category:      spec.PageCategorySpec{Key: categoryKey},
		Operation:     testOperationPageSpec(),
		Bindings:      testPageBindings(),
	})
	require.NoError(t, err)
}

// TestHandler_ListDrafts_ResourceKeyQueryFilters was red before the fix: the
// handler never bound the query into PageDraftListRequest, so the resourceKey
// parameter was silently ignored (the OPEN-ISSUES #13/#30 defect). After the
// fix: ?resourceKey= returns only that resource's pages.
func TestHandler_ListDrafts_ResourceKeyQueryFilters(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:read", "pages:edit")
	seedPageDraft(t, service, ctx, "player.manage", "player")
	seedPageDraft(t, service, ctx, "guild.manage", "guild")

	items := listDraftSummaries(t, service, ctx, "?resourceKey=player")
	require.Len(t, items, 1, "resourceKey 过滤必须生效：仅 player 资源页面命中")
	assert.Equal(t, "player.manage", items[0].PageKey)
	assert.Equal(t, "player", items[0].ResourceKey)
}

// TestHandler_ListDrafts_StatusQueryFilters is the same-shape regression for
// the status parameter binding.
func TestHandler_ListDrafts_StatusQueryFilters(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:read", "pages:edit", "pages:publish")
	seedPageDraft(t, service, ctx, "guild.manage", "guild")

	// player.manage is saved then published; the draft status filter should
	// leave only guild.manage
	revision := 0
	saveResp, err := service.SaveDraft(ctx, &PageSaveRequest{
		PageKey:       "player.manage",
		DraftRevision: &revision,
		Type:          spec.PageTypeOperation,
		ResourceKey:   "player",
		Title:         map[string]string{"zh-CN": "玩家管理", "en-US": "Player Management"},
		Category:      spec.PageCategorySpec{Key: "player"},
		Operation:     testOperationPageSpec(),
		Bindings:      testPageBindings(),
	})
	require.NoError(t, err)
	_, err = service.Publish(ctx, &PagePublishRequest{PageKey: "player.manage", DraftRevision: &saveResp.DraftRevision})
	require.NoError(t, err)

	items := listDraftSummaries(t, service, ctx, "?status=draft")
	require.Len(t, items, 1)
	assert.Equal(t, "guild.manage", items[0].PageKey)
}

// TestService_Resources_AggregatesPageCounts covers the server-side aggregation
// behind the dropdown options: resources touched by in-scope pages + page
// counts; an empty resource does not become an item (OPEN-ISSUES #13).
func TestService_Resources_AggregatesPageCounts(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:read", "pages:edit")
	seedPageDraft(t, service, ctx, "player.manage", "player")
	seedPageDraft(t, service, ctx, "player.stats", "player")
	seedPageDraft(t, service, ctx, "guild.manage", "guild")
	// Pages without a resource (composite pages, etc.) are not aggregated
	seedPageDraft(t, service, ctx, "mixed.board", "", "mixed")

	resp, err := service.Resources(ctx)
	require.NoError(t, err)
	require.Len(t, resp.Items, 2)
	// Stable ordering: ascending resourceKey
	assert.Equal(t, "guild", resp.Items[0].ResourceKey)
	assert.Equal(t, 1, resp.Items[0].PageCount)
	assert.Equal(t, "player", resp.Items[1].ResourceKey)
	assert.Equal(t, 2, resp.Items[1].PageCount)
}

// TestService_Resources_ScopeIsolated keeps pages from other scopes out of the
// aggregation.
// (SaveDraft's permission check is scope-based, so a cross-scope row is
// inserted straight into the model layer.)
func TestService_Resources_ScopeIsolated(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:read", "pages:edit")
	seedPageDraft(t, service, ctx, "player.manage", "player")

	otherScope := svc.WithGameScope(ctx, svc.GameScope{GameID: "other-game", Env: "development"})
	require.NoError(t, service.svcCtx.PageSpecModel.Upsert(otherScope, &model.PageSpec{
		GameID:      "other-game",
		Env:         "development",
		PageKey:     "guild.manage",
		Type:        string(spec.PageTypeOperation),
		ResourceKey: "guild",
		Status:      "draft",
	}))

	resp, err := service.Resources(ctx)
	require.NoError(t, err)
	require.Len(t, resp.Items, 1)
	assert.Equal(t, "player", resp.Items[0].ResourceKey)
}

// TestResourcesRouteRegistered static-segment routes exist and take priority
// over /:pageKey.
func TestResourcesRouteRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	RegisterDraftRoutes(engine.Group("/api/v1/pages"), &svc.ServiceContext{})

	for _, route := range engine.Routes() {
		if route.Method == http.MethodGet && route.Path == "/api/v1/pages/resources" {
			return
		}
	}
	t.Fatal("GET /api/v1/pages/resources is not registered")
}

// TestService_ListDrafts_PaginationServerSide pagination runs server-side
// (#30): default window of 20, total is the filtered hit count, invalid
// parameters clamped, out-of-range pages return an empty set.
func TestService_ListDrafts_PaginationServerSide(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:read", "pages:edit")
	for i := 1; i <= 25; i++ {
		seedPageDraft(t, service, ctx, fmt.Sprintf("bulk.%02d", i), "bulk")
	}

	// Default: page=1 / pageSize=20, total is the full hit count
	resp := decodeListResponse(t, service, ctx, "")
	assert.Equal(t, 25, resp.Total)
	assert.Equal(t, 1, resp.Page)
	assert.Equal(t, 20, resp.PageSize)
	require.Len(t, resp.Items, 20)
	assert.Equal(t, "bulk.01", resp.Items[0].PageKey)

	// Explicit window and paging
	resp = decodeListResponse(t, service, ctx, "?page=2&pageSize=10")
	assert.Equal(t, 25, resp.Total)
	require.Len(t, resp.Items, 10)
	assert.Equal(t, "bulk.11", resp.Items[0].PageKey)

	resp = decodeListResponse(t, service, ctx, "?page=3&pageSize=10")
	assert.Equal(t, 25, resp.Total)
	require.Len(t, resp.Items, 5)

	// Out-of-range page: empty set but total survives
	resp = decodeListResponse(t, service, ctx, "?page=99")
	assert.Equal(t, 25, resp.Total)
	assert.Empty(t, resp.Items)

	// Invalid/over-limit parameters are clamped, not rejected
	resp = decodeListResponse(t, service, ctx, "?page=0&pageSize=-5")
	assert.Equal(t, 1, resp.Page)
	assert.Equal(t, 20, resp.PageSize)
	resp = decodeListResponse(t, service, ctx, "?pageSize=99999")
	assert.Equal(t, 200, resp.PageSize)
	require.Len(t, resp.Items, 25)
}

// TestService_ListDrafts_KeywordPushdown the keyword is filtered server-side
// (#30): case-insensitive, matching pageKey / titles in each locale /
// associated resources.
func TestService_ListDrafts_KeywordPushdown(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:read", "pages:edit")
	seedPageDraft(t, service, ctx, "player.manage", "player")
	revision := 0
	_, err := service.SaveDraft(ctx, &PageSaveRequest{
		PageKey:       "guild.board",
		DraftRevision: &revision,
		Type:          spec.PageTypeOperation,
		ResourceKey:   "guild",
		Title:         map[string]string{"zh-CN": "公会面板", "en-US": "Guild Board"},
		Category:      spec.PageCategorySpec{Key: "guild"},
		Operation:     testOperationPageSpec(),
		Bindings:      testPageBindings(),
	})
	require.NoError(t, err)

	cases := []struct {
		keyword string
		wantAll []string
	}{
		// player matches player.manage (pageKey/resource) and guild.board
		// (its binding-associated resource includes player — #30 association
		// semantics participate in keyword matching)
		{"player", []string{"guild.board", "player.manage"}},
		{"PLAYER", []string{"guild.board", "player.manage"}}, // case-insensitive
		{"公会", []string{"guild.board"}},                      // zh-CN title
		{"GUILD", []string{"guild.board"}},                   // en-US title casing
	}
	for _, tc := range cases {
		resp := decodeListResponse(t, service, ctx, "?keyword="+url.QueryEscape(tc.keyword))
		require.Len(t, resp.Items, len(tc.wantAll), "keyword=%s", tc.keyword)
		got := make([]string, 0, len(resp.Items))
		for _, item := range resp.Items {
			got = append(got, item.PageKey)
		}
		assert.ElementsMatch(t, tc.wantAll, got, "keyword=%s", tc.keyword)
		assert.Equal(t, len(tc.wantAll), resp.Total)
	}

	resp := decodeListResponse(t, service, ctx, "?keyword=zzz-no-hit")
	assert.Equal(t, 0, resp.Total)
	assert.Empty(t, resp.Items)
}

// TestService_ListDrafts_ResourceFilterFollowsBindings the resource filter
// matches via the associated set (#30): a page with an empty resourceKey on the
// column and bindings pointing at player resource functions matches under
// ?resourceKey=player; guild does not match.
func TestService_ListDrafts_ResourceFilterFollowsBindings(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:read", "pages:edit")
	seedBoundPage(t, service, ctx, "mixed.board", "", "mixed")

	resp := decodeListResponse(t, service, ctx, "?resourceKey=player")
	require.Len(t, resp.Items, 1)
	assert.Equal(t, "mixed.board", resp.Items[0].PageKey)
	assert.Equal(t, []string{"player"}, resp.Items[0].Resources)

	resp = decodeListResponse(t, service, ctx, "?resourceKey=guild")
	assert.Equal(t, 0, resp.Total)
	assert.Empty(t, resp.Items)
}

// TestService_Resources_CountsMultiResourcePages aggregation semantics (#30):
// a multi-resource page counts once under each involved resource; pages with
// no associations do not become items.
func TestService_Resources_CountsMultiResourcePages(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:read", "pages:edit")
	seedPageDraft(t, service, ctx, "player.manage", "player")
	// mixed.board has an empty resourceKey on the column and bindings bring in
	// player → involves only player
	seedBoundPage(t, service, ctx, "mixed.board", "", "mixed")
	// order.board's column is order and bindings bring in player → involves
	// both order+player
	seedBoundPage(t, service, ctx, "order.board", "order")

	resp, err := service.Resources(ctx)
	require.NoError(t, err)
	byKey := map[string]int{}
	for _, item := range resp.Items {
		byKey[item.ResourceKey] = item.PageCount
	}
	assert.Equal(t, 1, byKey["order"], "仅 order.board 自身")
	assert.Equal(t, 3, byKey["player"], "player.manage + mixed.board + order.board(binding)")
	assert.NotContains(t, byKey, "", "空关联页面不成项")
}

// TestHandler_Resources_AggregatesScopedOptions fills the handler-layer gap
// (coverage triage found the Resources handler at 0% before): the HTTP surface
// of GET /pages/resources — in-scope aggregation, direct JSON without an
// envelope, ascending by resourceKey (OPEN-ISSUES #13/#30).
func TestHandler_Resources_AggregatesScopedOptions(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:read", "pages:edit")
	seedPageDraft(t, service, ctx, "guild.manage", "guild")
	seedPageDraft(t, service, ctx, "player.manage", "player")
	// order.board's column is order and bindings bring in player → the
	// two-resource page counts in both places
	seedBoundPage(t, service, ctx, "order.board", "order")

	ginCtx, rec := newTestContext(http.MethodGet, "/api/v1/pages/resources", "")
	ginCtx.Request = ginCtx.Request.WithContext(ctx)
	NewHandler(service).Resources(ginCtx)
	require.Equal(t, http.StatusOK, rec.Code)

	var body PageResourcesResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Items, 3)
	assert.Equal(t, "guild", body.Items[0].ResourceKey)
	assert.Equal(t, 1, body.Items[0].PageCount)
	assert.Equal(t, "order", body.Items[1].ResourceKey)
	assert.Equal(t, 1, body.Items[1].PageCount)
	assert.Equal(t, "player", body.Items[2].ResourceKey)
	assert.Equal(t, 2, body.Items[2].PageCount, "player.manage 列 + order.board binding 关联")
}
