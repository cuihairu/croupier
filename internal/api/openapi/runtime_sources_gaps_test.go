package openapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// RuntimeSources guard and filter extras: unauthenticated callers rejected,
// missing scope rejected, sessions without the provider: prefix hidden,
// and an empty list when RegistryStore is not injected.
func TestRuntimeSourcesServiceGuardsAndFilters(t *testing.T) {
	// No permission
	noPerm, ctx := setupOpenAPITestServiceWithPermissions(t)
	_, err := noPerm.RuntimeSources(ctx, &RuntimeSourcesListRequest{})
	require.Error(t, err)

	// Missing scope
	service, scopedCtx := setupOpenAPITestServiceWithPermissions(t, "openapi_sources:read")
	_, err = service.RuntimeSources(context.Background(), &RuntimeSourcesListRequest{})
	require.Error(t, err)

	// Provider sessions without the provider: prefix (plain local registrations)
	// stay out of the runtime import list
	store := service.svcCtx.RegistryStore
	now := time.Now()
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID:  "local-registry-agent",
		GameID:   "demo-game",
		Env:      "development",
		LastSeen: now,
		Providers: []registry.ProviderSession{
			{ProviderID: "custom:thing", FunctionIDs: []string{"fn.a"}, LastSeenUnix: now.Unix()},
			{ProviderID: "provider:shown", FunctionIDs: []string{"fn.b"}, LastSeenUnix: now.Unix()},
		},
	}))
	resp, err := service.RuntimeSources(scopedCtx, &RuntimeSourcesListRequest{})
	require.NoError(t, err)
	require.Len(t, resp.Items, 1)
	assert.Equal(t, "provider:shown", resp.Items[0].ProviderID)

	// RegistryStore not injected: empty list without error
	service.svcCtx.RegistryStore = nil
	resp, err = service.RuntimeSources(scopedCtx, &RuntimeSourcesListRequest{})
	require.NoError(t, err)
	assert.Empty(t, resp.Items)
	assert.Equal(t, 0, resp.Total)
}

// RuntimeSources handler: 200 on success; 400 via the unified error object when scope is missing.
func TestRuntimeSourcesHandler(t *testing.T) {
	service, scopedCtx := setupOpenAPITestServiceWithPermissions(t, "openapi_sources:read")
	handler := NewHandler(service)
	gin.SetMode(gin.TestMode)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/runtime-sources", nil).WithContext(scopedCtx)
	handler.RuntimeSources(c)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"total":0`)

	rec2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(rec2)
	// Permission check runs before the scope check: authenticated user with game scope stripped
	userNoScope := context.WithValue(context.Background(), "username", "openapi_tester")
	c2.Request = httptest.NewRequest(http.MethodGet, "/runtime-sources", nil).WithContext(userNoScope)
	handler.RuntimeSources(c2)
	assert.Equal(t, http.StatusBadRequest, rec2.Code, rec2.Body.String())
}
