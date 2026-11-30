package ops

// Probe online summary endpoint tests (review brief §13.2):
//   - agent-side rows come from the latest MetricsReport's probe_stats snapshot
//   - server local rows come from ServerProbeManager.Statuses (reads current
//     state, injects no new facts)
//   - scope filtering (X-Game-ID/X-Env header semantics: same-scope rows +
//     platform-level rows)
//   - online trend gray state: onlineDataIntegrated stays false (SDK metric
//     entry point not wired)

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/core/healthprobe"
	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

func summaryService(store *registry.MetricsStore, mgr *svc.ServerProbeManager) *Service {
	return &Service{svcCtx: &svc.ServiceContext{MetricsStore: store, ServerProbes: mgr}}
}

// summaryRows indexes rows by (agent,target).
func summaryRows(rows []ProbeSummaryRow) map[string]ProbeSummaryRow {
	out := make(map[string]ProbeSummaryRow, len(rows))
	for _, r := range rows {
		out[r.AgentID+"|"+r.Target] = r
	}
	return out
}

func TestProbeSummary_EmptyWhenNoSurfaces(t *testing.T) {
	s := summaryService(nil, nil)
	resp, err := s.ProbeSummary(context.Background(), &ProbeSummaryRequest{})
	require.NoError(t, err)
	assert.Empty(t, resp.Rows)
	// The online trend column is a first-class "not wired" state, not a zero
	// value masquerading as 0.
	assert.False(t, resp.OnlineDataIntegrated)
}

func TestProbeSummary_AgentRowsFromLatestReport(t *testing.T) {
	store := registry.NewMetricsStore()
	store.Add("agent-a", &opsv1.MetricsReport{ProbeStats: []*opsv1.ProbeStats{
		{Target: "redis", TargetCategory: "third_party", Semantics: "readiness", GameId: "demo", Env: "prod",
			ProbeType: "tcp", Phase: "dial", ProtocolExpected: true,
			Checked: 10, Failed: 2, SuccessRate: 0.8, WindowOpen: true,
			WindowDurationMs: 4200, LastReason: "dial tcp: i/o timeout"},
		{Target: "minecraft", TargetCategory: "game", Semantics: "readiness", GameId: "demo", Env: "prod",
			ProbeType: "protocol", Protocol: "minecraft", Phase: "login",
			Checked: 10, Failed: 3, SuccessRate: 0.7, WindowOpen: true,
			LastReason: "protocol failed at step 2 (login): timeout waiting for match"},
		{Target: "mysql", Semantics: "liveness", GameId: "demo", Env: "prod",
			Checked: 10, Failed: 0, SuccessRate: 1},
		{Target: "reset", Semantics: "liveness", GameId: "demo", Env: "prod"},
		nil, // nil-entry defense: no panic, no row
	}})

	s := summaryService(store, nil)
	resp, err := s.ProbeSummary(context.Background(), &ProbeSummaryRequest{})
	require.NoError(t, err)

	byKey := summaryRows(resp.Rows)
	require.Len(t, resp.Rows, 4, "nil ProbeStats 条目不得产生行")
	require.Contains(t, byKey, "agent-a|redis")
	row := byKey["agent-a|redis"]
	assert.Equal(t, "readiness", row.Semantics)
	assert.Equal(t, "demo", row.GameID)
	assert.Equal(t, "prod", row.Env)
	assert.True(t, row.WindowOpen)
	assert.False(t, row.Available, "窗口开着 = 不可用（两态内核）")
	assert.Equal(t, int64(4200), row.WindowDurationMs)
	assert.Equal(t, int64(10), row.Checked)
	assert.Equal(t, int64(2), row.Failed)
	assert.InDelta(t, 0.8, row.SuccessRate, 1e-9)
	assert.Equal(t, "dial tcp: i/o timeout", row.LastReason)
	assert.NotEmpty(t, row.LastReportAt, "数据新鲜度锚点必须回传")
	// Annotation surface (§5.5.3): type and phase are passed through field by
	// field, so panels need not parse the lastReason text.
	assert.Equal(t, "tcp", row.ProbeType)
	assert.Equal(t, "dial", row.Phase)
	assert.True(t, row.ProtocolExpected, "协议期望声明位逐字段透传")
	assert.Equal(t, "third_party", row.TargetCategory)

	// Protocol target: the protocol field is non-empty only on the adapter
	// path, and phase marks the failed step.
	mc := byKey["agent-a|minecraft"]
	assert.Equal(t, "protocol", mc.ProbeType)
	assert.Equal(t, "minecraft", mc.Protocol)
	assert.Equal(t, "login", mc.Phase)
	assert.Equal(t, "game", mc.TargetCategory)
	assert.False(t, mc.Available)

	// A row with the window closed = available, counts passed through as-is;
	// without annotation-surface info the fields stay empty rather than
	// inventing values.
	ok := byKey["agent-a|mysql"]
	assert.True(t, ok.Available)
	assert.False(t, ok.WindowOpen)
	assert.Zero(t, ok.WindowDurationMs)
	assert.Empty(t, ok.ProbeType)
	assert.Empty(t, ok.Protocol)
	assert.Empty(t, ok.Phase)
	assert.False(t, ok.ProtocolExpected, "未声明的目标不带该位")
}

func TestProbeSummary_ServerRowsReadCurrentState(t *testing.T) {
	mgr, err := svc.NewServerProbeManager([]healthprobe.TargetConfig{
		{Name: "dead-tcp", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: "127.0.0.1:1",
			FailThreshold: 1, Interval: time.Minute},
	}, nil, 0, nil)
	require.NoError(t, err)

	s := summaryService(nil, mgr)
	resp, err := s.ProbeSummary(context.Background(), &ProbeSummaryRequest{})
	require.NoError(t, err)
	require.Len(t, resp.Rows, 1)

	row := resp.Rows[0]
	assert.Equal(t, svc.ServerProbeAgentID, row.AgentID)
	assert.Equal(t, "dead-tcp", row.Target)
	assert.NotEmpty(t, row.Semantics, "server 行也带视角声明")
	// The read side does not probe: never probed = no window = available
	// (missing facts must not be reported as failure).
	assert.True(t, row.Available)
	assert.False(t, row.WindowOpen)
	assert.NotEmpty(t, row.LastReportAt)
}

// TestProbeSummary_ServerRowsCarryProtocolAnnotation: the server perspective
// also carries probeType/protocol/phase (§5.5.3 annotation surface): the
// failed step of a protocol target lands in the status snapshot via
// routeResult, letting panels distinguish unreachable / handshake failed /
// verified.
func TestProbeSummary_ServerRowsCarryProtocolAnnotation(t *testing.T) {
	mgr, err := svc.NewServerProbeManager([]healthprobe.TargetConfig{
		{Name: "mc", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeProtocol, Address: "127.0.0.1:1",
			Steps:         []healthprobe.StepSpec{{Name: "handshake", Send: []byte("HELO")}},
			FailThreshold: 1, Interval: time.Minute},
		{Name: "keepalive", Category: healthprobe.TargetCategoryThirdParty, Type: healthprobe.TargetTypeTCP, Address: "127.0.0.1:1",
			FailThreshold: 1, Interval: time.Minute, ProtocolExpected: true},
	}, nil, 0, nil)
	require.NoError(t, err)

	// Manual diagnostics drive one real probe: the failed step lands in the
	// snapshot via routeResult.
	res, ok := mgr.ProbeOnceByName("mc")
	require.True(t, ok)
	require.False(t, res.OK)

	s := summaryService(nil, mgr)
	resp, err := s.ProbeSummary(context.Background(), &ProbeSummaryRequest{})
	require.NoError(t, err)
	byKey := summaryRows(resp.Rows)

	mc := byKey[svc.ServerProbeAgentID+"|mc"]
	assert.Equal(t, "protocol", mc.ProbeType)
	assert.Equal(t, "dial", mc.Phase, "协议目标 dial 阶段失败 = 未进协议交互")
	assert.False(t, mc.Available)

	// Non-protocol targets have no phase concept: the field stays empty
	// rather than borrowing a value from protocol targets.
	tcp := byKey[svc.ServerProbeAgentID+"|keepalive"]
	assert.Equal(t, "tcp", tcp.ProbeType)
	assert.Empty(t, tcp.Protocol)
	assert.Empty(t, tcp.Phase)
	assert.True(t, tcp.ProtocolExpected, "tcp 目标也可声明协议期望（reachable-unverified）")
}

func TestProbeSummary_ScopeFiltering(t *testing.T) {
	store := registry.NewMetricsStore()
	store.Add("agent-a", &opsv1.MetricsReport{ProbeStats: []*opsv1.ProbeStats{
		{Target: "t-demo-prod", GameId: "demo", Env: "prod"},
		{Target: "t-demo-dev", GameId: "demo", Env: "dev"},
		{Target: "t-other-prod", GameId: "other", Env: "prod"},
		{Target: "t-platform"}, // platform-level row: visible under any scope
	}})

	s := summaryService(store, nil)

	// Without scope: everything visible.
	all, err := s.ProbeSummary(context.Background(), &ProbeSummaryRequest{})
	require.NoError(t, err)
	assert.Len(t, all.Rows, 4)

	// With scope demo/prod: same-scope rows + platform-level rows (same
	// semantics as alert list 4862).
	scoped, err := s.ProbeSummary(svc.WithGameScope(context.Background(),
		svc.GameScope{GameID: "demo", Env: "prod"}), &ProbeSummaryRequest{})
	require.NoError(t, err)
	byKey := summaryRows(scoped.Rows)
	require.Len(t, scoped.Rows, 2)
	assert.Contains(t, byKey, "agent-a|t-demo-prod")
	assert.Contains(t, byKey, "agent-a|t-platform")
}

func TestProbeSummary_ServerRowsArePlatformScopeOnly(t *testing.T) {
	mgr, err := svc.NewServerProbeManager([]healthprobe.TargetConfig{
		{Name: "dead-tcp", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: "127.0.0.1:1",
			FailThreshold: 1, Interval: time.Minute},
	}, nil, 0, nil)
	require.NoError(t, err)

	s := summaryService(nil, mgr)
	// server probes its own dependencies, naturally platform-level: under a
	// scope it stays visible as a platform-level row.
	resp, err := s.ProbeSummary(svc.WithGameScope(context.Background(),
		svc.GameScope{GameID: "demo", Env: "prod"}), &ProbeSummaryRequest{})
	require.NoError(t, err)
	require.Len(t, resp.Rows, 1)
	assert.Equal(t, svc.ServerProbeAgentID, resp.Rows[0].AgentID)
	assert.Empty(t, resp.Rows[0].GameID)
	assert.Empty(t, resp.Rows[0].Env)
}

// TestProbeSummary_CategoryFiltering category filtering (target category
// design §4.4): the server aggregates by scope+category; unclassified legacy
// rows (old agents have no category bit) count toward no category filter and
// are visible only under "all"; unknown category values are rejected.
func TestProbeSummary_CategoryFiltering(t *testing.T) {
	store := registry.NewMetricsStore()
	store.Add("agent-a", &opsv1.MetricsReport{ProbeStats: []*opsv1.ProbeStats{
		{Target: "login-gw", TargetCategory: "game", GameId: "demo", Env: "prod", Checked: 3, SuccessRate: 1},
		{Target: "payment", TargetCategory: "third_party", GameId: "demo", Env: "prod", Checked: 3, SuccessRate: 1},
		{Target: "legacy", GameId: "demo", Env: "prod", Checked: 3, SuccessRate: 1}, // legacy unclassified
	}})
	mgr, err := svc.NewServerProbeManager([]healthprobe.TargetConfig{
		{Name: "srv-game", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: "127.0.0.1:1", Interval: time.Minute},
		{Name: "srv-partner", Category: healthprobe.TargetCategoryThirdParty, Type: healthprobe.TargetTypeTCP, Address: "127.0.0.1:1", Interval: time.Minute},
	}, nil, 0, nil)
	require.NoError(t, err)

	s := summaryService(store, mgr)

	// all: three agent rows + two server rows.
	all, err := s.ProbeSummary(context.Background(), &ProbeSummaryRequest{})
	require.NoError(t, err)
	require.Len(t, all.Rows, 5)

	// game: keep only game rows — unclassified rows must not default into the
	// game category.
	game, err := s.ProbeSummary(context.Background(), &ProbeSummaryRequest{TargetCategory: "game"})
	require.NoError(t, err)
	byKey := summaryRows(game.Rows)
	require.Len(t, game.Rows, 2)
	assert.Contains(t, byKey, "agent-a|login-gw")
	assert.Contains(t, byKey, svc.ServerProbeAgentID+"|srv-game")
	assert.NotContains(t, byKey, "agent-a|legacy", "未分类行不计入 game 筛选")
	assert.NotContains(t, byKey, "agent-a|payment")

	// third_party: keep only third_party rows.
	partner, err := s.ProbeSummary(context.Background(), &ProbeSummaryRequest{TargetCategory: "third_party"})
	require.NoError(t, err)
	byKey = summaryRows(partner.Rows)
	require.Len(t, partner.Rows, 2)
	assert.Contains(t, byKey, "agent-a|payment")
	assert.Contains(t, byKey, svc.ServerProbeAgentID+"|srv-partner")
	assert.NotContains(t, byKey, "agent-a|legacy")

	// Unknown category value: the server rejects it (not silently treated as
	// "all").
	_, err = s.ProbeSummary(context.Background(), &ProbeSummaryRequest{TargetCategory: "bogus"})
	require.Error(t, err)
}

// TestScopeMatches_Matrix scope filtering matrix (4862 semantics).
func TestScopeMatches_Matrix(t *testing.T) {
	cases := []struct {
		name        string
		scope       svc.GameScope
		gameID, env string
		want        bool
	}{
		{"no scope sees all", svc.GameScope{}, "demo", "prod", true},
		{"exact match", svc.GameScope{GameID: "demo", Env: "prod"}, "demo", "prod", true},
		{"game mismatch", svc.GameScope{GameID: "demo", Env: "prod"}, "other", "prod", false},
		{"env mismatch", svc.GameScope{GameID: "demo", Env: "prod"}, "demo", "dev", false},
		{"platform row always visible", svc.GameScope{GameID: "demo", Env: "prod"}, "", "", true},
		{"game-only scope matches env-any", svc.GameScope{GameID: "demo"}, "demo", "dev", true},
		{"game-only scope rejects other game", svc.GameScope{GameID: "demo"}, "other", "prod", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, scopeMatches(tc.scope, tc.gameID, tc.env))
		})
	}
}

// TestProbeSummaryHandler_CategoryQueryParam handler surface: query binding +
// 400 for unknown category values (the query-surface counterpart of the §4.4
// unknown-value publish rejection for target categories).
func TestProbeSummaryHandler_CategoryQueryParam(t *testing.T) {
	store := registry.NewMetricsStore()
	store.Add("agent-a", &opsv1.MetricsReport{ProbeStats: []*opsv1.ProbeStats{
		{Target: "login-gw", TargetCategory: "game", GameId: "demo", Env: "prod", Checked: 1, SuccessRate: 1},
		{Target: "payment", TargetCategory: "third_party", GameId: "demo", Env: "prod", Checked: 1, SuccessRate: 1},
	}})
	h := NewHandler(summaryService(store, nil))

	// Valid filter: only game rows.
	ctx, rec := newOpsTestContext(http.MethodGet, "/api/v1/ops/probe/summary?targetCategory=game", "")
	h.ProbeSummaryHandler(ctx)
	require.Equal(t, http.StatusOK, rec.Code)
	var resp struct {
		Rows []ProbeSummaryRow `json:"rows"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Len(t, resp.Rows, 1)
	assert.Equal(t, "login-gw", resp.Rows[0].Target)

	// Unknown value: 400 instead of silently returning everything.
	ctx, rec = newOpsTestContext(http.MethodGet, "/api/v1/ops/probe/summary?targetCategory=bogus", "")
	h.ProbeSummaryHandler(ctx)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}
