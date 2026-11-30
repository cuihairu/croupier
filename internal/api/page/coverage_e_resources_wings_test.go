package page

// Coverage inspection round 13 (wt-api): closing 5 residual error wings in
// api/page/service.go — Resources two guard error wings (no read permission,
// missing game scope) and ListByScope storage error wing;
// functionResourceIndex nil-chain early-return wing (Service/svcCtx/DB) and
// function_contracts read-failure wing. Reuses newPageTestService fixture.

import (
	"context"
	"net/http"
	"testing"

	"github.com/cuihairu/croupier/internal/svc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResources_GuardWings(t *testing.T) {
	// No page permission at all: requirePageRead rejects directly (wing at 226)
	service, ctx, _ := newPageTestService(t)
	_, err := service.Resources(ctx)
	require.Error(t, err, "无 pages:read 族权限应被拒")

	// Read permission present but the request context lacks game scope (wing at 230):
	// the fixture's admin must still load (username is in the DB); only the scope
	// values are stripped
	service2, _, _ := newPageTestService(t, "pages:read")
	noScope := context.WithValue(context.Background(), "username", "page_tester")
	_, err = service2.Resources(noScope)
	require.ErrorContains(t, err, "X-Game-ID")

	// Scope and permission ready but page_specs table missing: ListByScope storage
	// error is passed through (wing at 235)
	service3, ctx3, _ := newPageTestService(t, "pages:read")
	require.NoError(t, service3.svcCtx.DB.Migrator().DropTable("page_specs"))
	_, err = service3.Resources(ctx3)
	require.Error(t, err, "缺表时应直传存储错误")
}

func TestFunctionResourceIndex_Wings(t *testing.T) {
	// nil Service / no DB wiring: early return with an empty map (wing at 91)
	var nilSvc *Service
	assert.Empty(t, nilSvc.functionResourceIndex(context.Background(), "demo", "dev"))
	bare := NewService(&svc.ServiceContext{})
	assert.Empty(t, bare.functionResourceIndex(context.Background(), "demo", "dev"))

	// function_contracts table missing: ListByScope error degrades to an empty index (wing at 95)
	service, ctx, _ := newPageTestService(t, "pages:read")
	require.NoError(t, service.svcCtx.DB.Migrator().DropTable("function_contracts"))
	assert.Empty(t, service.functionResourceIndex(ctx, "demo-game", "development"))
}

// TestResourcesHandler_ErrorWing covers the handler-layer error wing: when the
// service returns an error, response.Error writes a 4xx status rather than panicking.
func TestResourcesHandler_ErrorWing(t *testing.T) {
	service, _, _ := newPageTestService(t, "pages:read")
	noScope := context.WithValue(context.Background(), "username", "page_tester")

	ginCtx, rec := newTestContext(http.MethodGet, "/api/v1/pages/resources", "")
	ginCtx.Request = ginCtx.Request.WithContext(noScope)
	NewHandler(service).Resources(ginCtx)
	assert.Equal(t, http.StatusBadRequest, rec.Code, "缺 scope 应 400")
}
