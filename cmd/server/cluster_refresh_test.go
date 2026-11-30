package main

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/cluster"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// refreshOwnerFake drives only ListAliveOwners (the single owner-table entry
// point of refreshRemoteSnapshots); all other methods are no-ops.
type refreshOwnerFake struct {
	recs []cluster.AgentOwnerRecord
	// When listErr is non-nil, ListAliveOwners fails (owner table unreachable branch).
	listErr error
}

func (f *refreshOwnerFake) ClaimOwner(context.Context, string, string, string, string, uint64, map[string]string) error {
	return nil
}
func (f *refreshOwnerFake) Touch(context.Context, string) error   { return nil }
func (f *refreshOwnerFake) Release(context.Context, string) error { return nil }
func (f *refreshOwnerFake) ResolveOwner(context.Context, string) (*cluster.PeerInfo, error) {
	return nil, nil
}
func (f *refreshOwnerFake) FindOwner(context.Context, string) (*cluster.AgentOwnerRecord, error) {
	return nil, nil
}
func (f *refreshOwnerFake) ListAliveOwners(context.Context) ([]cluster.AgentOwnerRecord, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.recs, nil
}
func (f *refreshOwnerFake) CountAgentsByOwner(context.Context) (map[string]int64, error) {
	return nil, nil
}
func (f *refreshOwnerFake) SelfOwnerScope(context.Context, string) (string, string, bool) {
	return "", "", false
}
func (f *refreshOwnerFake) SetMesh(*cluster.MeshInterconnect) {}

// newRefreshFixture: in-memory registry store (local snapshots) + a separate
// sqlite DB (the shared agent_sessions snapshot table, the DB-side truth).
func newRefreshFixture(t *testing.T) (*svc.ServiceContext, *reg.Store) {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open("file::memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	store := reg.NewStore()
	return &svc.ServiceContext{DB: db, RegistryStore: store}, store
}

func refreshDBSession(agentID string, providerIDs ...string) *reg.AgentSession {
	now := time.Now()
	providers := make([]reg.ProviderSession, 0, len(providerIDs))
	for _, id := range providerIDs {
		providers = append(providers, reg.ProviderSession{
			ProviderID:  id,
			GameID:      "demo",
			Env:         "prod",
			Addr:        "10.0.0.2:40252",
			FunctionIDs: []string{"demo.fn"},
		})
	}
	return &reg.AgentSession{
		AgentID:   agentID,
		GameID:    "demo",
		Env:       "prod",
		Functions: map[string]reg.FunctionMeta{"demo.fn": {Enabled: true}},
		Providers: providers,
		ExpireAt:  now.Add(5 * time.Minute),
		LastSeen:  now,
	}
}

func localProviderIDs(t *testing.T, store *reg.Store, agentID string) []string {
	t.Helper()
	store.Mu().RLock()
	defer store.Mu().RUnlock()
	sess, ok := store.AgentsUnsafe()[agentID]
	if !ok || sess == nil {
		return nil
	}
	ids := make([]string, 0, len(sess.Providers))
	for _, p := range sess.Providers {
		ids = append(ids, p.ProviderID)
	}
	return ids
}

// Regression for a production defect: when the agent's function count is
// unchanged but Providers grow (a second provider registers), the old
// len(Functions) comparison did not trigger a refresh, leaving the peer
// instance's local snapshot Providers permanently stale (root cause of
// /functions/instances missing 19 entries on the peer).
func TestRefreshRemoteSnapshots_ProviderGrowthTriggersRefresh(t *testing.T) {
	svcCtx, store := newRefreshFixture(t)
	require.NoError(t, reg.MigrateAgentSessions(svcCtx.DB))
	// DB truth: 1 function + 2 providers; local snapshot: same 1 function +
	// 1 provider, ExpireAt far in the future (rules out the near-expiry
	// condition, pinning the providers comparison itself).
	require.NoError(t, reg.NewAgentSessionModel(svcCtx.DB).Upsert(context.Background(), refreshDBSession("agent-x", "p1", "p2")))
	local := refreshDBSession("agent-x", "p1")
	local.ExpireAt = time.Now().Add(2 * time.Hour)
	require.NoError(t, store.UpsertAgent(local))

	refreshRemoteSnapshots(context.Background(), svcCtx, &refreshOwnerFake{
		recs: []cluster.AgentOwnerRecord{{AgentID: "agent-x", InstanceID: "server2", GameID: "demo", Env: "prod"}},
	}, "server1")

	assert.ElementsMatch(t, []string{"p1", "p2"}, localProviderIDs(t, store, "agent-x"),
		"Provider 增加必须触发快照回灌（函数表不变时亦然）")
}

// Negative control: when neither the function count nor the Provider count
// lags (details differ only), no refresh runs, preventing the 30s cycle from
// overwriting local state with stale details from the DB throttle window.
func TestRefreshRemoteSnapshots_ProviderCountEqual_NoRefresh(t *testing.T) {
	svcCtx, store := newRefreshFixture(t)
	require.NoError(t, reg.MigrateAgentSessions(svcCtx.DB))
	require.NoError(t, reg.NewAgentSessionModel(svcCtx.DB).Upsert(context.Background(), refreshDBSession("agent-x", "p-db")))
	local := refreshDBSession("agent-x", "p-local")
	local.ExpireAt = time.Now().Add(2 * time.Hour)
	require.NoError(t, store.UpsertAgent(local))

	refreshRemoteSnapshots(context.Background(), svcCtx, &refreshOwnerFake{
		recs: []cluster.AgentOwnerRecord{{AgentID: "agent-x", InstanceID: "server2", GameID: "demo", Env: "prod"}},
	}, "server1")

	assert.Equal(t, []string{"p-local"}, localProviderIDs(t, store, "agent-x"),
		"数量不落后时不得覆盖本地快照")
}

// Agents owned by this instance (owner=self) stay out of the refresh set; the
// local live session is not overwritten by the DB row.
func TestRefreshRemoteSnapshots_SelfOwnedAgentUntouched(t *testing.T) {
	svcCtx, store := newRefreshFixture(t)
	require.NoError(t, reg.MigrateAgentSessions(svcCtx.DB))
	require.NoError(t, reg.NewAgentSessionModel(svcCtx.DB).Upsert(context.Background(), refreshDBSession("agent-x", "p1", "p2")))
	local := refreshDBSession("agent-x", "p1")
	require.NoError(t, store.UpsertAgent(local))

	refreshRemoteSnapshots(context.Background(), svcCtx, &refreshOwnerFake{
		recs: []cluster.AgentOwnerRecord{{AgentID: "agent-x", InstanceID: "server1", GameID: "demo", Env: "prod"}},
	}, "server1")

	assert.Equal(t, []string{"p1"}, localProviderIDs(t, store, "agent-x"))
}
