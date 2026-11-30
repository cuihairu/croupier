package page

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scopedPageRequest builds a gin context with a scope (the handler reads the
// game scope from the request context).
func scopedPageRequest(method, target, body string, scopeCtx context.Context) (*gin.Context, *httptest.ResponseRecorder) {
	ctx, rec := newTestContext(method, target, body)
	ctx.Request = ctx.Request.WithContext(scopeCtx)
	return ctx, rec
}

// SetMenu handler: URI binding failure, JSON binding failure, successful mount,
// unmount, and missing menu -> 404.
func TestPageHandlerSetMenuBranches(t *testing.T) {
	service, scopeCtx, _ := newPageTestService(t, "pages:edit")
	handler := NewHandler(service)
	saveTestPageDraft(t, service, scopeCtx)

	menu := &model.MenuItem{
		GameID:    "demo-game",
		Env:       "development",
		MenuKey:   "player",
		SortOrder: 1,
		IsVisible: true,
	}
	require.NoError(t, menu.SetLabels(map[string]string{"zh-CN": "玩家"}))
	require.NoError(t, service.svcCtx.MenuModel.Create(scopeCtx, menu))

	// URI binding failure (missing pageKey param) -> 400
	ctx, rec := scopedPageRequest(http.MethodPut, "/api/v1/pages//menu", `{}`, scopeCtx)
	handler.SetMenu(ctx)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	// JSON binding failure -> 400
	ctx, rec = scopedPageRequest(http.MethodPut, "/api/v1/pages/player.manage/menu", `{`, scopeCtx)
	ctx.Params = gin.Params{{Key: "pageKey", Value: "player.manage"}}
	handler.SetMenu(ctx)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	// Successful mount
	ctx, rec = scopedPageRequest(http.MethodPut, "/api/v1/pages/player.manage/menu",
		`{"menuId":`+strconv.FormatInt(int64(menu.ID), 10)+`}`, scopeCtx)
	ctx.Params = gin.Params{{Key: "pageKey", Value: "player.manage"}}
	handler.SetMenu(ctx)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"menuId":`+strconv.FormatInt(int64(menu.ID), 10))

	// menuId=0 unmounts the menu
	ctx, rec = scopedPageRequest(http.MethodPut, "/api/v1/pages/player.manage/menu", `{"menuId":0}`, scopeCtx)
	ctx.Params = gin.Params{{Key: "pageKey", Value: "player.manage"}}
	handler.SetMenu(ctx)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"menuId":null`)

	// Missing menu -> 404
	ctx, rec = scopedPageRequest(http.MethodPut, "/api/v1/pages/player.manage/menu", `{"menuId":424242}`, scopeCtx)
	ctx.Params = gin.Params{{Key: "pageKey", Value: "player.manage"}}
	handler.SetMenu(ctx)
	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())

	// Missing page: SetMenu follows the other handlers through PageNotFoundError -> 404 (AUD-047).
	ctx, rec = scopedPageRequest(http.MethodPut, "/api/v1/pages/nope/menu", `{"menuId":null}`, scopeCtx)
	ctx.Params = gin.Params{{Key: "pageKey", Value: "nope"}}
	handler.SetMenu(ctx)
	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "page not found: nope")
}

// BulkRepublish/BulkSyncSelectors handlers: an empty body (io.EOF tolerated)
// reaches the service; invalid JSON -> 400.
func TestPageHandlerBulkRoutesBindAndEmptyBody(t *testing.T) {
	service, scopeCtx, _ := newPageTestService(t, "pages:publish", "pages:edit")
	handler := NewHandler(service)

	// Empty target scope: an empty body executes normally and returns 200
	ctx, rec := scopedPageRequest(http.MethodPost, "/api/v1/pages/bulk-republish", "", scopeCtx)
	handler.BulkRepublish(ctx)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"total":0`)

	ctx, rec = scopedPageRequest(http.MethodPost, "/api/v1/pages/bulk-sync-selectors", "", scopeCtx)
	handler.BulkSyncSelectors(ctx)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// Invalid JSON -> 400
	ctx, rec = scopedPageRequest(http.MethodPost, "/api/v1/pages/bulk-republish", `{`, scopeCtx)
	handler.BulkRepublish(ctx)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	ctx, rec = scopedPageRequest(http.MethodPost, "/api/v1/pages/bulk-sync-selectors", `{`, scopeCtx)
	handler.BulkSyncSelectors(ctx)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	// Missing scope -> 400 (the service's requireScope propagates through the
	// handler; permission checks run before scope checks, so use the authorized
	// user page_tester but strip the game scope)
	noScope, rec2 := newTestContext(http.MethodPost, "/api/v1/pages/bulk-republish", "")
	noScope.Request = noScope.Request.WithContext(
		context.WithValue(context.Background(), "username", "page_tester"))
	handler.BulkRepublish(noScope)
	assert.Equal(t, http.StatusBadRequest, rec2.Code, rec2.Body.String())
}
