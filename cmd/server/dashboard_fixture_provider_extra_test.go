package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/model"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	gsqlite "gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// doJSON sends a request to the handler and returns the status code and decoded response body.
func doJSON(t *testing.T, h http.Handler, method, path, body string) (int, map[string]any) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	out := map[string]any{}
	if w.Body.Len() > 0 {
		_ = json.Unmarshal(w.Body.Bytes(), &out)
	}
	return w.Code, out
}

// playersProvider handler() covers the full REST semantics: list/get/create/update/delete/kick
// plus their respective 404s, 400s for create/update, method-not-allowed, and openapi.json.
func TestPlayersProviderHandlerCRUD(t *testing.T) {
	h := newPlayersProvider().handler()

	// openapi.json is fetchable and is a valid OpenAPI document
	code, doc := doJSON(t, h, http.MethodGet, "/openapi.json", "")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "3.0.3", doc["openapi"])

	// List defaults to pagination
	code, list := doJSON(t, h, http.MethodGet, "/players", "")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, float64(2), list["total"])
	items := list["items"].([]any)
	require.Len(t, items, 2)
	assert.Equal(t, "Ada", items[0].(map[string]any)["name"])

	// Out-of-range pagination parameters are clamped
	code, list = doJSON(t, h, http.MethodGet, "/players?page=99&page_size=1", "")
	require.Equal(t, http.StatusOK, code)
	assert.Empty(t, list["items"].([]any))
	code, list = doJSON(t, h, http.MethodGet, "/players?page=0&page_size=-1", "")
	require.Equal(t, http.StatusOK, code)
	require.Len(t, list["items"].([]any), 2)

	// Get: hit and miss
	code, one := doJSON(t, h, http.MethodGet, "/players/p-001", "")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "p-001", one["id"])
	code, _ = doJSON(t, h, http.MethodGet, "/players/none", "")
	assert.Equal(t, http.StatusNotFound, code)

	// Create: success / missing name / invalid JSON
	code, created := doJSON(t, h, http.MethodPost, "/players", `{"name":"Cid","level":30}`)
	require.Equal(t, http.StatusCreated, code)
	assert.Equal(t, "p-003", created["id"])
	code, _ = doJSON(t, h, http.MethodPost, "/players", `{"name":"  "}`)
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = doJSON(t, h, http.MethodPost, "/players", `{bad`)
	assert.Equal(t, http.StatusBadRequest, code)

	// Update: partial fields / miss / invalid JSON
	code, updated := doJSON(t, h, http.MethodPut, "/players/p-001", `{"level":11}`)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, float64(11), updated["level"])
	assert.Equal(t, "Ada", updated["name"])
	code, _ = doJSON(t, h, http.MethodPut, "/players/none", `{}`)
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = doJSON(t, h, http.MethodPut, "/players/p-001", `{bad`)
	assert.Equal(t, http.StatusBadRequest, code)

	// Delete: success (204 no body) / miss
	code, _ = doJSON(t, h, http.MethodDelete, "/players/p-003", "")
	require.Equal(t, http.StatusNoContent, code)
	code, list = doJSON(t, h, http.MethodGet, "/players", "")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, float64(2), list["total"])
	code, _ = doJSON(t, h, http.MethodDelete, "/players/p-003", "")
	assert.Equal(t, http.StatusNotFound, code)

	// Action kick: hit and miss
	code, kicked := doJSON(t, h, http.MethodPost, "/players/p-001/kick", `{"reason":"test"}`)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, true, kicked["success"])
	code, _ = doJSON(t, h, http.MethodPost, "/players/none/kick", `{}`)
	assert.Equal(t, http.StatusNotFound, code)

	// Method not allowed (collection-level and item-level)
	code, _ = doJSON(t, h, http.MethodPut, "/players", "")
	assert.Equal(t, http.StatusMethodNotAllowed, code)
	code, _ = doJSON(t, h, http.MethodPatch, "/players/p-001", "")
	assert.Equal(t, http.StatusMethodNotAllowed, code)

	// After reset: back to seed state and the call log is cleared
	p := newPlayersProvider()
	doJSON(t, p.handler(), http.MethodGet, "/players", "")
	require.NotEmpty(t, p.calls())
	p.reset()
	assert.Empty(t, p.calls())
	code, list = doJSON(t, p.handler(), http.MethodGet, "/players", "")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, float64(2), list["total"])
}

// TestPlayersProviderBatchRecharge covers the D2 batch-selection contract:
// playerIds (required array) + optional per-target amount; the provider
// credits each selected player and returns the affected count.
func TestPlayersProviderBatchRecharge(t *testing.T) {
	p := newPlayersProvider()
	h := p.handler()

	// The OpenAPI document carries D2/D5 field semantics (unit/enum/per-target/identity)
	code, doc := doJSON(t, h, http.MethodGet, "/openapi.json", "")
	require.Equal(t, http.StatusOK, code)
	raw, _ := json.Marshal(doc)
	assert.Contains(t, string(raw), "balanceGold")
	assert.Contains(t, string(raw), "x-field-unit")
	assert.Contains(t, string(raw), "x-enum-options")
	assert.Contains(t, string(raw), "x-field-per-target")
	assert.Contains(t, string(raw), "player.batchRecharge")

	// Batch recharge: two targets + 50 each → +50 for both
	code, out := doJSON(t, h, http.MethodPost, "/players/batch-recharge", `{"playerIds":["p-001","p-002"],"amount":50}`)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, true, out["success"])
	assert.Equal(t, float64(2), out["affected"])
	_, one := doJSON(t, h, http.MethodGet, "/players/p-001", "")
	assert.Equal(t, float64(150), one["balanceGold"])
	_, two := doJSON(t, h, http.MethodGet, "/players/p-002", "")
	assert.Equal(t, float64(250), two["balanceGold"])

	// Empty targets are rejected
	code, _ = doJSON(t, h, http.MethodPost, "/players/batch-recharge", `{"playerIds":[]}`)
	assert.Equal(t, http.StatusBadRequest, code)

	// Unknown targets only count toward the hit count
	code, out = doJSON(t, h, http.MethodPost, "/players/batch-recharge", `{"playerIds":["p-001","nope"]}`)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, float64(1), out["affected"])
}

func TestReadBody(t *testing.T) {
	// Empty body → json decode reports EOF
	raw, err := readBody(httptest.NewRequest(http.MethodPost, "/x", nil))
	assert.Error(t, err)
	assert.Nil(t, raw)

	raw, err = readBody(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"a":1}`)))
	require.NoError(t, err)
	assert.JSONEq(t, `{"a":1}`, string(raw))
}

func TestFixtureAddrWithPort(t *testing.T) {
	// Empty → loopback with a random port
	addr, err := fixtureAddrWithPort("")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(addr, "127.0.0.1:"), addr)

	// Port 0 → replaced with an acquired free port
	addr, err = fixtureAddrWithPort("127.0.0.1:0")
	require.NoError(t, err)
	assert.False(t, strings.HasSuffix(addr, ":0"), addr)

	// 0.0.0.0 / empty host is normalized to loopback
	addr, err = fixtureAddrWithPort("0.0.0.0:18999")
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1:18999", addr)
	addr, err = fixtureAddrWithPort(":18999")
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1:18999", addr)

	// Missing port → parse error
	_, err = fixtureAddrWithPort("no-port-here")
	assert.Error(t, err)

	// The free-port primitive itself works
	port, err := fixtureFreePort()
	require.NoError(t, err)
	assert.NotZero(t, port)
}

func TestDefaultFixtureBootstrapDir(t *testing.T) {
	// The repo-root configs (including admins.json) can be located from the cmd/server working directory
	dir := defaultFixtureBootstrapDir()
	require.NotEmpty(t, dir)
	_, err := os.Stat(filepath.Join(dir, "admins.json"))
	assert.NoError(t, err)
}

// newFixtureAPIFixture builds a lightweight fixture with only provider/storage handles;
// all startFixtureAPI endpoints are verified over a real loopback listener.
func newFixtureAPIFixture(t *testing.T) *DashboardFixture {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "fx.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrate(db))
	require.NoError(t, reg.MigrateAgentSessions(db))
	// audit_records is not in the model.AutoMigrate list (svc creates it at startup), but the endpoint query needs it.
	require.NoError(t, db.AutoMigrate(&audit.AuditModel{}))

	store := reg.NewStoreWithDB(db)
	now := time.Now()
	require.NoError(t, store.UpsertAgent(&reg.AgentSession{
		AgentID:  "real-dashboard-agent",
		GameID:   "e2e-game",
		Env:      "e2e",
		ExpireAt: now.Add(time.Minute),
		LastSeen: now,
		Functions: map[string]reg.FunctionMeta{
			"mail.send": {Enabled: true},
		},
	}))

	fixtureAddr, err := fixtureAddrWithPort("") // a manually built fixture called directly needs a concrete port (written back to the same value after bind)
	require.NoError(t, err)
	f := &DashboardFixture{
		GameID:      "e2e-game",
		Env:         "e2e",
		FixtureAddr: fixtureAddr,
		BaseDir:     t.TempDir(),
		svcCtx:      &svc.ServiceContext{DB: db, RegistryStore: store},
		provider:    newPlayersProvider(),
	}
	require.NoError(t, f.startFixtureAPI())
	t.Cleanup(func() { _ = f.Close(context.Background()) })
	return f
}

func TestStartFixtureAPI_Endpoints(t *testing.T) {
	f := newFixtureAPIFixture(t)
	base := "http://" + f.FixtureAddr

	get := func(path string) (int, map[string]any) {
		t.Helper()
		resp, err := http.Get(base + path)
		require.NoError(t, err)
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		out := map[string]any{}
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &out)
		}
		return resp.StatusCode, out
	}
	call := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		resp, err := http.NewRequest(method, base+path, strings.NewReader(body))
		require.NoError(t, err)
		got, err := http.DefaultClient.Do(resp)
		require.NoError(t, err)
		defer got.Body.Close()
		raw, err := io.ReadAll(got.Body)
		require.NoError(t, err)
		out := map[string]any{}
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &out)
		}
		return got.StatusCode, out
	}

	// health: svcCtx + registry has an agent → agentConnected + function list
	code, health := get("/__fixture__/health")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "ok", health["status"])
	assert.Equal(t, true, health["agentConnected"])
	assert.Contains(t, health["functions"], "mail.send")

	// provider calls/reset: make one provider call, read it back, then reset
	doJSON(t, f.provider.handler(), http.MethodGet, "/players", "")
	code, calls := get("/__fixture__/provider/calls")
	require.Equal(t, http.StatusOK, code)
	require.NotEmpty(t, calls["calls"].([]any))
	code, _ = call(http.MethodGet, "/__fixture__/provider/reset", "")
	assert.Equal(t, http.StatusMethodNotAllowed, code)
	code, _ = call(http.MethodPost, "/__fixture__/provider/reset", "")
	require.Equal(t, http.StatusOK, code)
	code, calls = get("/__fixture__/provider/calls")
	require.Equal(t, http.StatusOK, code)
	assert.Empty(t, calls["calls"].([]any))

	// sdk/calls: POST records / GET reads back / DELETE clears / invalid JSON 400 / other methods 405
	code, _ = call(http.MethodPost, "/__fixture__/sdk/calls", `{"functionId":"mail.send","payload":{"a":1}}`)
	require.Equal(t, http.StatusOK, code)
	code, calls = get("/__fixture__/sdk/calls")
	require.Equal(t, http.StatusOK, code)
	require.Len(t, calls["calls"].([]any), 1)
	code, _ = call(http.MethodPost, "/__fixture__/sdk/calls", `{bad`)
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = call(http.MethodPut, "/__fixture__/sdk/calls", `{}`)
	assert.Equal(t, http.StatusMethodNotAllowed, code)
	code, _ = call(http.MethodDelete, "/__fixture__/sdk/calls", "")
	require.Equal(t, http.StatusOK, code)
	code, calls = get("/__fixture__/sdk/calls")
	require.Equal(t, http.StatusOK, code)
	assert.Empty(t, calls["calls"].([]any))

	// sdk/functions: GET 405 / invalid JSON 400 / POST delegated to the /bin/true fake provider
	code, _ = get("/__fixture__/sdk/functions")
	assert.Equal(t, http.StatusMethodNotAllowed, code)
	code, _ = call(http.MethodPost, "/__fixture__/sdk/functions", `{bad`)
	assert.Equal(t, http.StatusBadRequest, code)
	t.Setenv("CROUPIER_E2E_PROVIDER_BIN", "/bin/true")
	code, replaced := call(http.MethodPost, "/__fixture__/sdk/functions",
		`{"functions":[{"id":"mail.send","enabled":true}]}`)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, float64(1), replaced["count"])
	assert.Equal(t, []FixtureSDKFunction{{ID: "mail.send", Enabled: true}}, f.SDKFunctions())

	// audit/page-execute: DB present with no rows → 404; method not allowed → 405
	code, _ = get("/__fixture__/audit/page-execute")
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = call(http.MethodPost, "/__fixture__/audit/page-execute", "")
	assert.Equal(t, http.StatusMethodNotAllowed, code)

	// Fixture without a DB → 503 (database_unavailable)
	f2Addr, err := fixtureAddrWithPort("")
	require.NoError(t, err)
	f2 := &DashboardFixture{FixtureAddr: f2Addr, provider: newPlayersProvider()}
	require.NoError(t, f2.startFixtureAPI())
	t.Cleanup(func() { _ = f2.Close(context.Background()) })
	resp, err := http.Get("http://" + f2.FixtureAddr + "/__fixture__/audit/page-execute")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
}

// startFixtureAPI errors on an invalid listen address (the net.Listen failure branch).
func TestStartFixtureAPI_ListenError(t *testing.T) {
	f := &DashboardFixture{FixtureAddr: "bad-addr-without-port", provider: newPlayersProvider()}
	assert.Error(t, f.startFixtureAPI())
}

// Lightweight helper surface: defensive semantics of DB/WaitReady/ready/SDKCalls on an unstarted fixture.
func TestDashboardFixture_UnstartedHelpers(t *testing.T) {
	f := &DashboardFixture{}
	assert.Nil(t, f.DB())
	assert.False(t, f.ready())
	assert.Empty(t, f.SDKFunctions())
	assert.Empty(t, f.SDKCalls())

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	assert.ErrorIs(t, f.WaitReady(ctx), context.Canceled)

	// ready branch when svcCtx lacks a RegistryStore
	f.svcCtx = &svc.ServiceContext{}
	assert.False(t, f.ready())

	// ReplaceSDKFunctions: falls back to WithoutCancel when rootCtx is absent;
	// the external provider binary is /bin/true (exits immediately; Start succeeding is enough).
	t.Setenv("CROUPIER_E2E_PROVIDER_BIN", "/bin/true")
	f2 := &DashboardFixture{BaseDir: t.TempDir(), FixtureAddr: "127.0.0.1:1", AgentLocalAddr: "127.0.0.1:1"}
	require.NoError(t, f2.ReplaceSDKFunctions(context.Background(), []FixtureSDKFunction{{ID: "x", Enabled: true}}))
	assert.Equal(t, []FixtureSDKFunction{{ID: "x", Enabled: true}}, f2.SDKFunctions())
}
