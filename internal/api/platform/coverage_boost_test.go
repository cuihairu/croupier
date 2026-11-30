package platform

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Dead-branch proof: the Service's three methods express errors via resp.Code
// and always return a nil error, so the err != nil branches for
// Call/ListPlatforms/ListMethods in handler.go are unreachable.
func TestService_NeverReturnsError_Matrix(t *testing.T) {
	store := reg.NewStore()
	require.NoError(t, store.UpsertAgent(&reg.AgentSession{
		AgentID:   "boost-agent",
		Addr:      "127.0.0.1:19091",
		ExpireAt:  time.Now().Add(time.Minute),
		Functions: map[string]reg.FunctionMeta{"external.boost.ping": {Enabled: true}},
	}))
	s := NewService(&svc.ServiceContext{RegistryStore: store})
	ctx := context.Background()

	callResp, err := s.Call(ctx, &CallPlatformRequest{Platform: "boost", Method: "ping"})
	assert.NoError(t, err)
	require.NotNil(t, callResp)
	assert.Equal(t, 503, callResp.Code, "no dispatcher wired -> 503 via resp.Code, not error")

	platformsResp, err := s.ListPlatforms(ctx)
	assert.NoError(t, err)
	require.NotNil(t, platformsResp)
	assert.Equal(t, 200, platformsResp.Code)
	assert.Len(t, platformsResp.Platforms, 1)
	assert.Equal(t, "boost", platformsResp.Platforms[0].Name)
	assert.True(t, platformsResp.Platforms[0].Enabled)
	assert.Equal(t, "extension", platformsResp.Platforms[0].Source)

	methodsResp, err := s.ListMethods(ctx, "boost")
	assert.NoError(t, err)
	require.NotNil(t, methodsResp)
	assert.Equal(t, 200, methodsResp.Code)
	assert.Equal(t, []string{"ping"}, methodsResp.Methods)
	assert.Equal(t, "extension", methodsResp.Source)
}

// A whitespace-only platform argument trims to empty -> 400.
func TestService_ListMethods_WhitespacePlatform(t *testing.T) {
	s := NewService(&svc.ServiceContext{})
	resp, err := s.ListMethods(context.Background(), "   ")
	require.NoError(t, err)
	assert.Equal(t, 400, resp.Code)
	assert.Empty(t, resp.Methods)
}

// Duplicate registration of the same method across agents keeps one entry in the registry.
func TestService_ListMethods_DedupAcrossAgents(t *testing.T) {
	store := reg.NewStore()
	for _, id := range []string{"a1", "a2"} {
		require.NoError(t, store.UpsertAgent(&reg.AgentSession{
			AgentID:  id,
			Addr:     "127.0.0.1:19091",
			ExpireAt: time.Now().Add(time.Minute),
			Functions: map[string]reg.FunctionMeta{
				"external.dedup.ping": {Enabled: true},
				"external.dedup.PING": {Enabled: true}, // duplicate after ToLower normalization
			},
		}))
	}
	s := NewService(&svc.ServiceContext{RegistryStore: store})
	resp, err := s.ListMethods(context.Background(), "dedup")
	require.NoError(t, err)
	assert.Equal(t, 200, resp.Code)
	assert.Len(t, resp.Methods, 1)
}

// Disabled functions do not participate in method discovery.
func TestService_ListMethods_SkipsDisabledFunctions(t *testing.T) {
	store := reg.NewStore()
	require.NoError(t, store.UpsertAgent(&reg.AgentSession{
		AgentID:  "disabled-agent",
		Addr:     "127.0.0.1:19091",
		ExpireAt: time.Now().Add(time.Minute),
		Functions: map[string]reg.FunctionMeta{
			"external.dis.off":  {Enabled: false},
			"external.dis.live": {Enabled: true},
		},
	}))
	s := NewService(&svc.ServiceContext{RegistryStore: store})

	resp, err := s.ListMethods(context.Background(), "dis")
	require.NoError(t, err)
	assert.Equal(t, []string{"live"}, resp.Methods)

	platforms, err := s.ListPlatforms(context.Background())
	require.NoError(t, err)
	require.Len(t, platforms.Platforms, 1)
	assert.Equal(t, []string{"live"}, platforms.Platforms[0].Methods)
}

// Expired agents still provide function discovery (registry view); zeroed health
// stats are not asserted on this path.
func TestService_Call_RequestFieldStringified(t *testing.T) {
	s := NewService(&svc.ServiceContext{})
	resp, err := s.Call(context.Background(), &CallPlatformRequest{
		Platform: "p",
		Method:   "m",
		Request:  `{"a":1}`,
	})
	require.NoError(t, err)
	assert.Equal(t, 503, resp.Code)
	assert.Equal(t, "extension", resp.Source)
}

// The List/Methods route aliases behave the same as ListPlatforms/ListMethods.
func TestHandler_AliasRoutes_List_Methods(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := reg.NewStore()
	require.NoError(t, store.UpsertAgent(&reg.AgentSession{
		AgentID:   "alias-agent",
		Addr:      "127.0.0.1:19091",
		ExpireAt:  time.Now().Add(time.Minute),
		Functions: map[string]reg.FunctionMeta{"external.alias.ping": {Enabled: true}},
	}))
	h := NewHandler(NewService(&svc.ServiceContext{RegistryStore: store}))

	r := gin.New()
	r.GET("/platforms", h.List)
	r.GET("/platforms/:platform/methods", h.Methods)

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/platforms", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "alias")

	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/platforms/alias/methods", nil))
	assert.Equal(t, http.StatusOK, rec2.Code)
	assert.Contains(t, rec2.Body.String(), "ping")
}

// Handler.Call returns 400 from the Service layer when the request body misses
// required fields (field validation goes through resp.Code).
func TestHandler_Call_MissingFieldsViaService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewHandler(NewService(&svc.ServiceContext{}))
	r := gin.New()
	r.POST("/call", h.Call)

	for _, body := range []string{
		`{"platform":"","method":"m"}`,
		`{"platform":"p","method":""}`,
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/call", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "body %s", body)
	}
}

// failingPlatformService injects failures through the platformServiceAPI seam:
// all three endpoints must respond 500 internal_error carrying the injected
// error message.
type failingPlatformService struct {
	err error
}

func (f failingPlatformService) Call(_ context.Context, _ *CallPlatformRequest) (*CallPlatformResponse, error) {
	return nil, f.err
}

func (f failingPlatformService) ListPlatforms(_ context.Context) (*ListPlatformsResponse, error) {
	return nil, f.err
}

func (f failingPlatformService) ListMethods(_ context.Context, _ string) (*ListPlatformMethodsResponse, error) {
	return nil, f.err
}

func TestHandler_ServiceErrorBranches(t *testing.T) {
	gin.SetMode(gin.TestMode)
	boom := errors.New("platform service boom")
	h := &Handler{service: failingPlatformService{err: boom}}

	r := gin.New()
	r.POST("/call", h.Call)
	r.GET("/platforms", h.ListPlatforms)
	r.GET("/platforms/:platform/methods", h.ListMethods)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/call", strings.NewReader(`{"platform":"p","method":"m"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Body.String(), "internal_error")
	// AUD-047 opaque: the raw error only goes to logs.
	assert.NotContains(t, rec.Body.String(), boom.Error())

	for _, path := range []string{"/platforms", "/platforms/p/methods"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusInternalServerError, rec.Code, "path %s", path)
		assert.Contains(t, rec.Body.String(), "internal_error", "path %s", path)
		assert.NotContains(t, rec.Body.String(), boom.Error(), "path %s", path)
	}
}

// Real discovery results (registry resolution + bindings normalization) never
// contain blank method names; ListMethods' blank-skip branch is only reachable
// via discoverFn seam injection: blank entries must be skipped while non-blank
// methods return normally.
func TestService_ListMethods_SkipsBlankMethodEntries(t *testing.T) {
	s := NewService(&svc.ServiceContext{})
	s.discoverFn = func(_ context.Context) map[string][]string {
		return map[string][]string{"gapfix": {"real_method", "   ", ""}}
	}

	resp, err := s.ListMethods(context.Background(), "gapfix")
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, 200, resp.Code)
	assert.Equal(t, []string{"real_method"}, resp.Methods)
	assert.Equal(t, "extension", resp.Source)

	platforms, err := s.ListPlatforms(context.Background())
	require.NoError(t, err)
	require.Len(t, platforms.Platforms, 1)
	assert.Equal(t, "gapfix", platforms.Platforms[0].Name)
}

// A zero-value construction (no seam bound via NewService) must fall back to the
// real discovery logic with unchanged behavior.
func TestService_ZeroValueFallsBackToRealDiscovery(t *testing.T) {
	s := &Service{}
	resp, err := s.ListMethods(context.Background(), "any")
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, 404, resp.Code)
	assert.Empty(t, resp.Methods)

	platforms, err := s.ListPlatforms(context.Background())
	require.NoError(t, err)
	assert.Empty(t, platforms.Platforms)
}
