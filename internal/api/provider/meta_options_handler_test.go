// MetaOptions / SdkStats handler-layer regression (coverage audit: the
// MetaOptions handler was previously at 0%, the service at 75%).
//
// Known unreachable defensive branches (no need to force a path): 1) the
// ShouldBindQuery error branch in SdkStats -- the request struct only has
// string fields, so the HTTP layer cannot trigger a binding failure;
// 2) the items==nil->[] normalization in service.MetaOptions -- both store
// in-memory/DB aggregation paths always return non-empty slices
// (groupMetaOptions always makes one), and nil can only come from a nil
// store (where the service already errors early).
package provider

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
)

// metaOptionsBody is the response body of GET /api/v1/providers/meta-options.
type metaOptionsBody struct {
	Items []registry.ProviderMetaKeyOption `json:"items"`
}

// seedMetaProvider writes a metadata-carrying provider registration into the DB-less registry.
func seedMetaProvider(t *testing.T, store *registry.Store, agentID, gameID, env, providerID string, metadata map[string]string) {
	t.Helper()
	err := store.UpsertAgent(&registry.AgentSession{
		AgentID: agentID,
		GameID:  gameID,
		Env:     env,
		Providers: []registry.ProviderSession{
			{ProviderID: providerID, Metadata: metadata},
		},
	})
	if err != nil {
		t.Fatalf("UpsertAgent(%s): %v", agentID, err)
	}
}

// MetaOptions HTTP layer (#2/#11 coverage gap, previously 0%): the scoped
// aggregation returns 200 with deduplicated key/values; key/values from
// other scopes must not leak; empty data yields [] rather than null for
// items.
func TestMetaOptionsHandlerReturnsScopedAggregation(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	store := registry.NewStore()
	seedMetaProvider(t, store, "agent-1", "demo", "dev", "svc-1",
		map[string]string{"serverId": "s-1"})
	seedMetaProvider(t, store, "agent-2", "demo", "dev", "svc-2",
		map[string]string{"serverId": "s-2", "region": "cn-north"})
	// other scope: must not leak into the demo/dev aggregation
	seedMetaProvider(t, store, "agent-3", "other", "prod", "svc-3",
		map[string]string{"serverId": "s-other"})

	h := NewHandler(NewService(&svc.ServiceContext{RegistryStore: store}))
	ctx, rec := newProviderTestContext(http.MethodGet, "/api/v1/providers/meta-options", "")
	req := ctx.Request.WithContext(svc.WithGameScope(
		ctx.Request.Context(), svc.GameScope{GameID: "demo", Env: "dev"}))
	ctx.Request = req

	h.MetaOptions(ctx)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body metaOptionsBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	byKey := map[string]map[string]int{}
	for _, key := range body.Items {
		byKey[key.Key] = map[string]int{}
		for _, v := range key.Values {
			byKey[key.Key][v.Value] = v.Count
		}
	}
	serverID, ok := byKey["serverId"]
	if !ok {
		t.Fatalf("missing serverId key, got %v", body.Items)
	}
	if serverID["s-1"] != 1 || serverID["s-2"] != 1 {
		t.Fatalf("serverId values = %v, want s-1:1 s-2:1", serverID)
	}
	if _, leak := byKey["region"]; !leak {
		// the region key only exists on svc-2, so it must be present within the demo/dev scope
		t.Fatalf("missing region key in scope aggregation, got %v", body.Items)
	}
	for _, key := range body.Items {
		for _, v := range key.Values {
			if v.Value == "s-other" {
				t.Fatalf("other-scope value s-other leaked: %v", body.Items)
			}
		}
	}
}

// when the scope has no instance metadata, the aggregation is an empty array (the service nil->[] normalization branch).
func TestMetaOptionsHandlerEmptyScopeYieldsEmptyItems(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	h := NewHandler(NewService(&svc.ServiceContext{RegistryStore: registry.NewStore()}))
	ctx, rec := newProviderTestContext(http.MethodGet, "/api/v1/providers/meta-options", "")
	ctx.Request = ctx.Request.WithContext(svc.WithGameScope(
		ctx.Request.Context(), svc.GameScope{GameID: "empty", Env: "dev"}))

	h.MetaOptions(ctx)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body metaOptionsBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Items == nil || len(body.Items) != 0 {
		t.Fatalf("items = %v, want empty non-nil slice", body.Items)
	}
}

// ctx without a scope (direct internal call): keeps the full-scope behavior (existing service semantics), still 200.
func TestMetaOptionsHandlerWithoutScopeStillSucceeds(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	store := registry.NewStore()
	seedMetaProvider(t, store, "agent-1", "demo", "dev", "svc-1",
		map[string]string{"serverId": "s-1"})

	h := NewHandler(NewService(&svc.ServiceContext{RegistryStore: store}))
	ctx, rec := newProviderTestContext(http.MethodGet, "/api/v1/providers/meta-options", "")

	h.MetaOptions(ctx)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body metaOptionsBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Items) == 0 {
		t.Fatalf("items = %v, want unscoped full aggregation", body.Items)
	}
}

// ensureRegistryStore errors on a nil store: the handler goes through response.Error.
// Note: no t.Parallel, to isolate from store-related global mocks.
func TestMetaOptionsHandlerNilStoreReturnsError(t *testing.T) {
	gin.SetMode(gin.TestMode)

	h := NewHandler(NewService(&svc.ServiceContext{}))
	ctx, rec := newProviderTestContext(http.MethodGet, "/api/v1/providers/meta-options", "")

	h.MetaOptions(ctx)

	if rec.Code == http.StatusOK {
		t.Fatalf("nil store must not succeed, body = %s", rec.Body.String())
	}
	var errBody struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody.Error == "" {
		t.Fatalf("body = %s, want unified error object", rec.Body.String())
	}
}

// the service error branch of the SdkStats handler (nil store -> response.Error).
func TestSdkStatsHandlerNilStoreReturnsError(t *testing.T) {
	gin.SetMode(gin.TestMode)

	h := NewHandler(NewService(&svc.ServiceContext{}))
	ctx, rec := newProviderTestContext(http.MethodGet, "/api/v1/providers/sdk-stats", "")

	h.SdkStats(ctx)

	if rec.Code == http.StatusOK {
		t.Fatalf("nil store must not succeed, body = %s", rec.Body.String())
	}
}

// empty DB + no scope: the normalization branch when the store returns nil (items=[]).
func TestMetaOptionsHandlerEmptyUnscopedYieldsEmptyItems(t *testing.T) {
	gin.SetMode(gin.TestMode)

	h := NewHandler(NewService(&svc.ServiceContext{RegistryStore: registry.NewStore()}))
	ctx, rec := newProviderTestContext(http.MethodGet, "/api/v1/providers/meta-options", "")

	h.MetaOptions(ctx)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body metaOptionsBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Items == nil || len(body.Items) != 0 {
		t.Fatalf("items = %v, want empty non-nil slice", body.Items)
	}
}
