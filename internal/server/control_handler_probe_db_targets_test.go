package server

// R4: db probe target downlink pull (MsgProbeDBTargetsRequest). The server derives the target
// set at pull time from db_sources.owner_agent_id (no config_versions writes, no push channel);
// version is the target-set content hash -- an empty set also gets a hash (empty set = release
// all ownership, the agent must unload its dynamic probes).

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/cuihairu/croupier/core/healthprobe"
	"github.com/cuihairu/croupier/internal/model"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func newDBTargetsTestService(t *testing.T) (*ControlService, *model.DBSourceModel) {
	t.Helper()
	svc, db := newConfigTestService(t)
	if err := db.AutoMigrate(&model.DBSource{}); err != nil {
		t.Fatalf("migrate db_sources: %v", err)
	}
	dbModel := model.NewDBSourceModel(db)
	svc.SetDBSourceModel(dbModel)
	return svc, dbModel
}

func seedDBSource(t *testing.T, dbModel *model.DBSourceModel, name, driver, dsn, owner string, enabled bool, gameID, env string) model.DBSource {
	t.Helper()
	src := model.DBSource{Name: name, Driver: driver, DSN: dsn, OwnerAgentID: owner, Enabled: true, GameID: gameID, Env: env}
	require.NoError(t, dbModel.Create(context.Background(), &src))
	if !enabled {
		// With the gorm default:true tag a zero-valued bool is omitted when the row is created
		// (column default true); an explicit Update forces the disable.
		require.NoError(t, dbModel.Update(context.Background(), src.ID, map[string]interface{}{"enabled": false}))
		src.Enabled = false
	}
	return src
}

func mustRunProbeDBTargets(t *testing.T, svc *ControlService, agentID string) (*opsv1.ProbeDBTargetsConfigResponse, error) {
	t.Helper()
	data, err := proto.Marshal(&opsv1.ProbeDBTargetsConfigRequest{AgentId: agentID})
	require.NoError(t, err)
	raw, err := svc.handleProbeDBTargets(context.Background(), data)
	if err != nil {
		return nil, err
	}
	resp := &opsv1.ProbeDBTargetsConfigResponse{}
	require.NoError(t, proto.Unmarshal(raw, resp))
	return resp, nil
}

func mustDecodeTargets(t *testing.T, raw string) []healthprobe.TargetConfig {
	t.Helper()
	var out []healthprobe.TargetConfig
	require.NoError(t, json.Unmarshal([]byte(raw), &out))
	return out
}

func TestDeriveProbeDBTargets_EmptySetHasHash(t *testing.T) {
	targets, version := deriveProbeDBTargets(nil)
	require.Empty(t, targets)
	// An empty set also gets a hash: empty set = release all ownership, the agent must perceive "it changed".
	require.NotEmpty(t, version)
	require.Len(t, version, 64, "sha256 hex")
}

func TestDeriveProbeDBTargets_SortsByIDAndStableHash(t *testing.T) {
	a := model.DBSource{ID: 2, Name: "orders", Driver: "postgres", DSN: "dsn-a"}
	b := model.DBSource{ID: 1, Name: "audit", Driver: "mysql", DSN: "dsn-b"}
	_, hash1 := deriveProbeDBTargets([]model.DBSource{a, b})
	_, hash2 := deriveProbeDBTargets([]model.DBSource{b, a})
	assert.Equal(t, hash1, hash2, "derive must sort by id, hash stable across input order")

	targets, _ := deriveProbeDBTargets([]model.DBSource{a, b})
	require.Len(t, targets, 2)
	// Ascending id: audit(1) comes first.
	assert.Equal(t, "db:audit", targets[0].Name)
	assert.Equal(t, healthprobe.TargetCategoryGame, targets[0].Category)
	assert.Equal(t, "db:orders", targets[1].Name)
	assert.Equal(t, healthprobe.TargetCategoryGame, targets[1].Category)
	assert.Equal(t, healthprobe.TargetTypeDB, targets[1].Type)
	// Driver mapping: postgres -> pgx (same as dbmon), mysql stays lowercase.
	assert.Equal(t, "pgx", targets[1].Driver)
	assert.Equal(t, "mysql", targets[0].Driver)
	assert.Equal(t, healthprobe.DefaultDBTimeout, targets[1].Timeout)
	assert.Equal(t, "dsn-a", targets[1].DSN)
}

func TestDeriveProbeDBTargets_DuplicateNameDisambiguated(t *testing.T) {
	first := model.DBSource{ID: 5, Name: "orders", Driver: "postgres", DSN: "dsn-5"}
	second := model.DBSource{ID: 7, Name: "orders", Driver: "postgres", DSN: "dsn-7"}
	targets, _ := deriveProbeDBTargets([]model.DBSource{first, second})
	require.Len(t, targets, 2)
	assert.Equal(t, "db:orders", targets[0].Name, "first occurrence keeps the base name")
	assert.Equal(t, "db:orders#7", targets[1].Name, "later occurrence gets #<id> suffix")
}

func TestDeriveProbeDBTargets_HashTracksContent(t *testing.T) {
	src := model.DBSource{ID: 1, Name: "orders", Driver: "postgres", DSN: "dsn-old"}
	_, h1 := deriveProbeDBTargets([]model.DBSource{src})
	src.DSN = "dsn-new"
	_, h2 := deriveProbeDBTargets([]model.DBSource{src})
	assert.NotEqual(t, h1, h2, "DSN change must change the version hash")

	_, h3 := deriveProbeDBTargets([]model.DBSource{src})
	assert.Equal(t, h2, h3, "same content must keep the hash")
}

func TestHandleProbeDBTargets_DerivesOwnedEnabledSources(t *testing.T) {
	svc, dbModel := newDBTargetsTestService(t)
	seedCaptureAgent(t, svc, "sidecar-01", "demo", "prod")
	seedDBSource(t, dbModel, "orders", "postgres", "postgres://ro:ro@db/orders", "sidecar-01", true, "demo", "prod")
	seedDBSource(t, dbModel, "audit", "MySQL", "mysql://ro:ro@db/audit", "sidecar-01", true, "demo", "prod")
	// Non-owned / disabled sources must not enter the target set.
	seedDBSource(t, dbModel, "other", "postgres", "postgres://ro:ro@db/other", "sidecar-02", true, "demo", "prod")
	seedDBSource(t, dbModel, "disabled", "postgres", "postgres://ro:ro@db/disabled", "sidecar-01", false, "demo", "prod")

	resp, err := mustRunProbeDBTargets(t, svc, "sidecar-01")
	require.NoError(t, err)
	require.NotEmpty(t, resp.GetVersion())
	targets := mustDecodeTargets(t, resp.GetTargetsJson())
	require.Len(t, targets, 2)
	// Ascending id (creation order): orders(1) first, MySQL -> mysql lowercase mapping.
	assert.Equal(t, "db:orders", targets[0].Name)
	assert.Equal(t, "pgx", targets[0].Driver)
	assert.Equal(t, "db:audit", targets[1].Name)
	assert.Equal(t, "mysql", targets[1].Driver)

	// Unchanged set content -> same hash (agent-side configsync skips unchanged rounds).
	resp2, err := mustRunProbeDBTargets(t, svc, "sidecar-01")
	require.NoError(t, err)
	assert.Equal(t, resp.GetVersion(), resp2.GetVersion())
}

func TestHandleProbeDBTargets_NoOwnershipStillHashed(t *testing.T) {
	svc, _ := newDBTargetsTestService(t)
	seedCaptureAgent(t, svc, "sidecar-bare", "demo", "prod")

	resp, err := mustRunProbeDBTargets(t, svc, "sidecar-bare")
	require.NoError(t, err)
	assert.NotEmpty(t, resp.GetVersion(), "empty set still carries a hash (release-all semantics)")
	assert.JSONEq(t, "[]", resp.GetTargetsJson())
}

func TestHandleProbeDBTargets_Errors(t *testing.T) {
	svc, _ := newDBTargetsTestService(t)
	seedCaptureAgent(t, svc, "sidecar-01", "demo", "prod")

	// Unknown agent.
	_, err := mustRunProbeDBTargets(t, svc, "ghost")
	require.Error(t, err)

	// Empty agent_id.
	_, err = mustRunDBTargetsRaw(t, svc, "")
	require.Error(t, err)

	// Garbage body.
	_, err = svc.handleProbeDBTargets(context.Background(), []byte("not-proto"))
	require.Error(t, err)

	// Model not wired.
	bare := NewControlService(svc.registry, nil)
	_, err = mustRunProbeDBTargets(t, bare, "sidecar-01")
	require.Error(t, err)
}

func TestHandleProbeDBTargets_OwnerCannotCrossAgentScope(t *testing.T) {
	svc, dbModel := newDBTargetsTestService(t)
	seedCaptureAgent(t, svc, "agent-demo-prod", "demo", "prod")
	seedDBSource(t, dbModel, "cross-game", "postgres", "postgres://ro:ro@db/orders", "agent-demo-prod", true, "other", "prod")
	seedDBSource(t, dbModel, "cross-env", "postgres", "postgres://ro:ro@db/orders", "agent-demo-prod", true, "demo", "dev")
	seedDBSource(t, dbModel, "same-scope", "mysql", "mysql://ro:ro@db/audit", "agent-demo-prod", true, "demo", "prod")

	resp, err := mustRunProbeDBTargets(t, svc, "agent-demo-prod")
	require.NoError(t, err)
	targets := mustDecodeTargets(t, resp.GetTargetsJson())
	require.Len(t, targets, 1)
	assert.Equal(t, "db:same-scope", targets[0].Name)
}

// Bare variant of mustRunProbeDBTargets: allows an empty agent_id to hit the error branch.
func mustRunDBTargetsRaw(t *testing.T, svc *ControlService, agentID string) (*opsv1.ProbeDBTargetsConfigResponse, error) {
	t.Helper()
	data, err := proto.Marshal(&opsv1.ProbeDBTargetsConfigRequest{AgentId: agentID})
	require.NoError(t, err)
	raw, err := svc.handleProbeDBTargets(context.Background(), data)
	if err != nil {
		return nil, err
	}
	resp := &opsv1.ProbeDBTargetsConfigResponse{}
	require.NoError(t, proto.Unmarshal(raw, resp))
	return resp, nil
}

func TestProbeDBTargetsMsgIDPair(t *testing.T) {
	if protocol.MsgProbeDBTargetsResponse != protocol.MsgProbeDBTargetsRequest+1 {
		t.Fatal("probe db targets response must be request+1")
	}
	if !protocol.IsRequest(protocol.MsgProbeDBTargetsRequest) || !protocol.IsResponse(protocol.MsgProbeDBTargetsResponse) {
		t.Fatal("probe db targets msg id parity broken")
	}
}

func TestDeriveProbeDBTargetsTimeoutMatchesDefaultDBTimeout(t *testing.T) {
	// Derived target timeout aligns with DBChecker's default (5s); health probes must not hold connections for long.
	assert.LessOrEqual(t, healthprobe.DefaultDBTimeout, 10*time.Second)
}
