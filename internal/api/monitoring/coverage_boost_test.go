package monitoring

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
)

// Proof of dead branches: Healthz/Metrics/Status always return a nil error
// under all three constructions (empty svcCtx, store only, fully configured),
// so the three err != nil branches in handler.go are unreachable.
func TestService_Methods_NeverReturnError_Matrix(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)

	store := registry.NewStore()
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID:   "boost-agent",
		GameID:    "game1",
		Env:       "dev",
		Addr:      "127.0.0.1:19091",
		ExpireAt:  time.Now().Add(time.Minute),
		Functions: map[string]registry.FunctionMeta{"f.one": {Enabled: true}},
	}))

	cases := []struct {
		name   string
		svcCtx *svc.ServiceContext
	}{
		{"all stores nil", &svc.ServiceContext{}},
		{"registry only", &svc.ServiceContext{RegistryStore: store}},
		{"fully configured", &svc.ServiceContext{
			DB:            db,
			RegistryStore: store,
			OpsStateStore: svc.NewOpsStateStore(t.TempDir()),
			Config:        config.Config{Database: config.DatabaseConfig{Driver: "sqlite"}},
		}},
	}
	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := NewService(tc.svcCtx)

			healthResp, err := s.Healthz(ctx, &HealthzRequest{})
			assert.NoError(t, err)
			assert.NotNil(t, healthResp)

			metricsResp, err := s.Metrics(ctx, &MetricsRequest{})
			assert.NoError(t, err)
			assert.NotNil(t, metricsResp)

			statusResp, err := s.Status(ctx, &StatusRequest{})
			assert.NoError(t, err)
			assert.NotNil(t, statusResp)
		})
	}
}

// HTTP-layer proof: with an empty svcCtx (all components unhealthy) the three
// endpoints still take the success response path and return 200, confirming the
// handler's error branches are unreachable (Service always returns nil error).
func TestHandler_Endpoints_AllComponentsDown(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewHandler(NewService(&svc.ServiceContext{}))

	r := gin.New()
	r.GET("/healthz", h.Healthz)
	r.GET("/readyz", h.Ready)
	r.GET("/metrics", h.Metrics)
	r.GET("/status", h.Status)

	// /healthz is a liveness probe: it returns 200 even when all components are
	// unhealthy (soft state). /readyz is a readiness probe: unhealthy components
	// -> 503.
	for _, path := range []string{"/healthz", "/metrics", "/status"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusOK, rec.Code, "path %s", path)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Contains(t, rec.Body.String(), "not_ready")
}

// Collect must report db_up as 0 and must not panic when the underlying
// connection is closed (Exec fails).
func TestPlatformCollector_CollectWithBrokenDB(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	collector := newPlatformCollector(&svc.ServiceContext{
		DB:            db,
		RegistryStore: registry.NewStore(),
		Config:        config.Config{Database: config.DatabaseConfig{Driver: "sqlite"}},
	})

	ch := make(chan prometheus.Metric, 8)
	collector.Collect(ch)
	close(ch)

	dbUpDesc := prometheus.NewDesc("croupier_db_up", "Database connectivity (1=up 0=down)", nil, nil).String()
	foundDown := false
	for m := range ch {
		pb := &dto.Metric{}
		require.NoError(t, m.Write(pb))
		if pb.GetGauge() != nil && m.Desc().String() == dbUpDesc {
			foundDown = pb.GetGauge().GetValue() == 0
		}
	}
	assert.True(t, foundDown, "db_up should be 0 when Exec fails")
}

// Full exposition scrape: after registering an agent, platform metrics emit
// real statistics.
func TestNewPrometheusHandler_GatherWithAgents(t *testing.T) {
	store := registry.NewStore()
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID:   "expo-agent",
		GameID:    "game1",
		Env:       "dev",
		Addr:      "127.0.0.1:19091",
		ExpireAt:  time.Now().Add(time.Minute),
		Functions: map[string]registry.FunctionMeta{"a.b": {Enabled: true}},
	}))

	handler := NewPrometheusHandler(&svc.ServiceContext{RegistryStore: store})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()
	assert.Contains(t, body, "croupier_agents_total 1")
	assert.Contains(t, body, "croupier_agents_healthy 1")
	assert.Contains(t, body, "croupier_functions_registered 1")
	assert.Contains(t, body, "croupier_db_up")
}

// Concurrent Collect calls (registry and DB state reads must not interfere).
func TestPlatformCollector_CollectConcurrent(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	collector := newPlatformCollector(&svc.ServiceContext{
		DB:            db,
		RegistryStore: registry.NewStore(),
		Config:        config.Config{Database: config.DatabaseConfig{Driver: "sqlite"}},
	})

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ch := make(chan prometheus.Metric, 8)
			collector.Collect(ch)
			close(ch)
			count := 0
			for range ch {
				count++
			}
			assert.GreaterOrEqual(t, count, 1, "collector must emit db_up at minimum")
		}()
	}
	wg.Wait()
}

// failingMonitoringService injects failures through the serviceAPI seam: all
// endpoints must respond with 500 internal_error and carry the injected
// error message.
type failingMonitoringService struct {
	err error
}

func (f failingMonitoringService) Healthz(_ context.Context, _ *HealthzRequest) (*HealthzResponse, error) {
	return nil, f.err
}

func (f failingMonitoringService) Ready(_ context.Context, _ *ReadyRequest) (*ReadyResponse, error) {
	return nil, f.err
}

func (f failingMonitoringService) Metrics(_ context.Context, _ *MetricsRequest) (*MetricsResponse, error) {
	return nil, f.err
}

func (f failingMonitoringService) Status(_ context.Context, _ *StatusRequest) (*StatusResponse, error) {
	return nil, f.err
}

func TestHandler_ServiceErrorBranches(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &Handler{service: failingMonitoringService{err: assert.AnError}}

	r := gin.New()
	r.GET("/healthz", h.Healthz)
	r.GET("/readyz", h.Ready)
	r.GET("/metrics", h.Metrics)
	r.GET("/status", h.Status)

	for _, path := range []string{"/healthz", "/readyz", "/metrics", "/status"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusInternalServerError, rec.Code, "path %s", path)
		body := rec.Body.String()
		assert.Contains(t, body, "internal_error", "path %s", path)
		// AUD-047 opaque: the raw error goes only to logs.
		assert.NotContains(t, body, assert.AnError.Error(), "path %s", path)
	}
}

// checkDatabaseHealth's latencyMs is always int64 (time.Duration.Milliseconds);
// Collect's float64 branch is reachable only via seam injection: the latency
// must be exposed with its original value.
func TestPlatformCollector_CollectFloat64Latency(t *testing.T) {
	prev := collectDBStatusFn
	collectDBStatusFn = func(_ context.Context, _ *svc.ServiceContext) map[string]interface{} {
		return map[string]interface{}{"ok": true, "latencyMs": 12.5, "driver": "sqlite"}
	}
	t.Cleanup(func() { collectDBStatusFn = prev })

	collector := newPlatformCollector(&svc.ServiceContext{})
	ch := make(chan prometheus.Metric, 8)
	collector.Collect(ch)
	close(ch)

	latencyDesc := prometheus.NewDesc("croupier_db_latency_ms", "Database ping latency in milliseconds", nil, nil).String()
	found := false
	for m := range ch {
		pb := &dto.Metric{}
		require.NoError(t, m.Write(pb))
		if pb.GetGauge() != nil && m.Desc().String() == latencyDesc {
			found = true
			assert.InDelta(t, 12.5, pb.GetGauge().GetValue(), 1e-9)
		}
	}
	assert.True(t, found, "croupier_db_latency_ms must be emitted for float64 latencyMs")
}
