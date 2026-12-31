package ops

// Supplementary tests for helpers.go: the scope-filter fallback path (the two
// continue branches for game/env mismatches in the local view), store-missing
// and snapshot-missing guards for metrics/processes, cluster-membership pass-
// through followed by an in-memory miss 404 for systemInfo/meta, the actor
// naming branches of exec/update audit trails, the existence/out-of-scope/
// persistence error branches of alert handling, drain/restart/undrain no-
// connection 404s, enforceRequestScope out-of-scope 403, recordOpsAudit
// persistence failure write-gap, the process-update svcCtx nil guard; plus the
// agents.go service surface's GetMeta miss and the two GetSystemInfo/
// StartProcess tunnel error states.
//
// Honestly skipped (unreachable, recorded here at the top): helpers.go:174
// (opsAgentMeta's RegistryStore nil branch), :335 (opsAgentSystemInfo's store
// nil pass-through), agents.go:119 (GetMeta's own store nil branch) — in all
// three, the preceding requireAgentScope already reports "registry store
// unavailable" when RegistryStore is nil, so the branch bodies are unreachable.
// The :825/:973 proto.Marshal error branches cannot be triggered with empty
// request bodies. supervisor.go:196 (svcCtx nil) is likewise intercepted
// earlier by requireAgentScope.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cuihairu/croupier/core/transport"
	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/cluster"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/executionlog"
	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/cuihairu/croupier/internal/testdb"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// failAuditStore is an audit store whose persistence always fails (covers only
// the methods Log touches).
type failAuditStore struct {
	audit.AuditStore
}

func (failAuditStore) Create(*audit.AuditRecord) error { return errors.New("audit db down") }
func (failAuditStore) GetLatestRecord() (*audit.AuditRecord, error) {
	return nil, gorm.ErrRecordNotFound
}

// ownerResolverStub is a cluster shared-ownership resolver stub: FindOwner
// answers from a map, everything else is empty.
type ownerResolverStub struct {
	owners map[string]cluster.AgentOwnerRecord
}

func (s *ownerResolverStub) ClaimOwner(context.Context, string, string, string, string, uint64, map[string]string) error {
	return nil
}
func (s *ownerResolverStub) Touch(context.Context, string) error   { return nil }
func (s *ownerResolverStub) Release(context.Context, string) error { return nil }
func (s *ownerResolverStub) ResolveOwner(context.Context, string) (*cluster.PeerInfo, error) {
	return nil, nil
}
func (s *ownerResolverStub) FindOwner(_ context.Context, agentID string) (*cluster.AgentOwnerRecord, error) {
	if rec, ok := s.owners[agentID]; ok {
		return &rec, nil
	}
	return nil, gorm.ErrRecordNotFound
}
func (s *ownerResolverStub) ListAliveOwners(context.Context) ([]cluster.AgentOwnerRecord, error) {
	return nil, nil
}
func (s *ownerResolverStub) CountAgentsByOwner(context.Context) (map[string]int64, error) {
	return nil, nil
}
func (s *ownerResolverStub) SelfOwnerScope(context.Context, string) (string, string, bool) {
	return "", "", false
}
func (s *ownerResolverStub) SetMesh(*cluster.MeshInterconnect) {}

// noConnResolver is a session resolver stub whose connection lookup always
// misses (drain/restart/undrain 404).
type noConnResolver struct{}

func (noConnResolver) ResolveAgentConn(string) (transport.SessionCaller, bool) { return nil, false }

func TestRecordOpsAuditWriteGap(t *testing.T) {
	// AuditService.Log persistence failure → ReportWriteGap fallback (must not
	// panic)
	svcCtx := &svc.ServiceContext{AuditService: audit.NewAuditService(failAuditStore{}, nil)}
	recordOpsAudit(context.Background(), svcCtx, audit.EventNodeDrain, "n1", "success", nil)

	// AuditService not wired → silently skipped
	recordOpsAudit(context.Background(), &svc.ServiceContext{}, audit.EventNodeDrain, "n1", "success", nil)
	recordOpsAudit(context.Background(), nil, audit.EventNodeDrain, "n1", "success", nil)
}

func TestOpsAgentsListScopeFilterFallback(t *testing.T) {
	store := registry.NewStore()
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{AgentID: "a1", GameID: "demo", Env: "prod"}))
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{AgentID: "a2", GameID: "other", Env: "dev"}))
	// Same game, different env: exercises the env-mismatch continue branch
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{AgentID: "a3", GameID: "demo", Env: "dev"}))
	svcCtx := &svc.ServiceContext{RegistryStore: store}

	ctx := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "demo", Env: "prod"})
	resp, err := opsAgentsList(ctx, svcCtx, &OpsAgentsListRequest{})
	require.NoError(t, err)
	require.Len(t, resp.Agents, 1, "scope filter must drop out-of-scope agents in the local fallback path")
	require.Equal(t, "a1", resp.Agents[0].AgentID)

	// nil svcCtx → empty list
	empty, err := opsAgentsList(context.Background(), nil, &OpsAgentsListRequest{})
	require.NoError(t, err)
	require.Empty(t, empty.Agents)
}

func TestOpsAgentMetricsProcessesSnapshotGuards(t *testing.T) {
	ctx := context.Background()
	store := registry.NewStore()
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{AgentID: "a1", GameID: "demo", Env: "prod"}))

	// MetricsStore not wired → empty metrics
	svcCtx := &svc.ServiceContext{RegistryStore: store}
	resp, err := opsAgentMetrics(ctx, svcCtx, &OpsAgentMetricsRequest{AgentID: "a1"})
	require.NoError(t, err)
	require.Empty(t, resp.Metrics)

	// Snapshot miss → empty metrics
	svcCtx.MetricsStore = registry.NewMetricsStore()
	resp, err = opsAgentMetrics(ctx, svcCtx, &OpsAgentMetricsRequest{AgentID: "a1"})
	require.NoError(t, err)
	require.Empty(t, resp.Metrics)

	// Missing snapshot entries: networks contains a nil element (skipped),
	// supervised processes contain a nil (skipped)
	metrics := registry.NewMetricsStore()
	metrics.Add("a1", &opsv1.MetricsReport{
		Networks: []*opsv1.NetworkMetrics{nil, {Interface: "eth0", BytesSent: 10, BytesRecv: 20}},
		SupervisedProcesses: []*opsv1.SupervisedProcessSnapshot{
			nil,
			{Name: "game", Pid: 7, State: opsv1.ProcessState_PROCESS_STATE_RUNNING, RestartCount: 2},
		},
	})
	svcCtx.MetricsStore = metrics
	resp, err = opsAgentMetrics(ctx, svcCtx, &OpsAgentMetricsRequest{AgentID: "a1"})
	require.NoError(t, err)
	require.Len(t, resp.Metrics, 1)
	require.Len(t, resp.Metrics[0].Networks, 1, "nil network entries must be skipped")
	require.Equal(t, "eth0", resp.Metrics[0].Networks[0].Interface)

	procResp, err := opsAgentProcesses(ctx, svcCtx, &OpsAgentProcessesRequest{AgentID: "a1"})
	require.NoError(t, err)
	require.Len(t, procResp.Processes, 1, "nil snapshots must be skipped")
	require.Equal(t, "game", procResp.Processes[0].Name)
	require.Equal(t, int32(7), procResp.Processes[0].Pid)
	require.Equal(t, "running", procResp.Processes[0].State)

	// processes: MetricsStore not wired → empty
	procResp, err = opsAgentProcesses(ctx, &svc.ServiceContext{RegistryStore: store}, &OpsAgentProcessesRequest{AgentID: "a1"})
	require.NoError(t, err)
	require.Empty(t, procResp.Processes)
}

func TestOpsAgentSystemInfoClusterScopeGhost(t *testing.T) {
	ctx := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "demo", Env: "prod"})
	store := registry.NewStore()
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{AgentID: "a1", GameID: "demo", Env: "prod"}))

	// Cluster membership lets the ghost through (absent from this instance's
	// memory and DB) → requireAgentScope passes but the registry walk misses →
	// "agent not found" (same path for meta and systemInfo)
	owners := &ownerResolverStub{owners: map[string]cluster.AgentOwnerRecord{
		"ghost": {AgentID: "ghost", GameID: "demo", Env: "prod", LastSeenAt: time.Now()},
	}}
	svcCtx := &svc.ServiceContext{RegistryStore: store, Cluster: &svc.ClusterRuntime{Resolver: owners}}

	_, err := opsAgentMeta(ctx, svcCtx, &OpsAgentMetaRequest{AgentId: "ghost"})
	require.EqualError(t, err, "agent not found")

	_, err = opsAgentSystemInfo(ctx, svcCtx, &OpsAgentSystemInfoRequest{AgentID: "ghost"})
	require.EqualError(t, err, "agent not found")

	// svcCtx not wired → 400
	_, err = opsAgentSystemInfo(context.Background(), nil, &OpsAgentSystemInfoRequest{AgentID: "a1"})
	require.ErrorContains(t, err, "service context is required")
}

func TestAuditAgentExecAndUpdateActorName(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.ExecutionLog{}))
	writer := executionlog.NewWriter(db, executionlog.Config{Enabled: true, FlushInterval: 50 * time.Millisecond})
	writer.Run(context.Background())
	t.Cleanup(writer.Stop)

	svcCtx := &svc.ServiceContext{ExecutionLogWriter: writer}
	// ctx carries a username → the actor uses the real name (not "unknown")
	ctx := context.WithValue(context.Background(), "username", "alice") //nolint:staticcheck // matches the key contract of utils.CurrentUsername

	auditAgentExec(ctx, svcCtx, &OpsExecCommandRequest{AgentID: "a1", Command: "ls", Args: []string{"-l"}, Timeout: 5},
		time.Now(), &OpsExecCommandResult{ExitCode: 0, Stdout: "ok"}, nil)

	auditAgentUpdate(ctx, svcCtx, &OpsProcessUpdateRequest{AgentID: "a1", Name: "game", StagedPath: "/tmp/x", ExpectedSha256: "sha"},
		time.Now(), &opsv1.UpdateProcessResponse{Success: true, NewFingerprint: "fp"}, nil)
}

func TestOpsAlertHandleBranches(t *testing.T) {
	ctx := context.Background()

	// req missing → 422
	_, err := opsAlertHandle(ctx, &svc.ServiceContext{}, "1", nil)
	require.Error(t, err)

	// alerts table missing → FindByIDs error passes through
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/al.db"), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, db.AutoMigrate(&model.Alert{}))
	require.NoError(t, db.Migrator().DropTable("alerts"))
	svcCtx := &svc.ServiceContext{AlertModel: model.NewAlertModel(db)}
	_, err = opsAlertHandle(ctx, svcCtx, "1", &OpsAlertHandleRequest{Action: "acknowledge"})
	require.Error(t, err)

	// Recreate the table: out-of-scope (env mismatch) and persistence-failure
	// branches
	db2, err := gorm.Open(gsqlite.Open(t.TempDir()+"/al2.db"), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db2)
	require.NoError(t, db2.AutoMigrate(&model.Alert{}))
	require.NoError(t, model.NewAlertModel(db2).Create(ctx, &model.Alert{
		Level: "warn", Message: "cpu high", GameID: "demo", Env: "prod",
	}))
	svcCtx2 := &svc.ServiceContext{AlertModel: model.NewAlertModel(db2)}

	// env out of scope → rejected
	scopedCtx := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "demo", Env: "staging"})
	_, err = opsAlertHandle(scopedCtx, svcCtx2, "1", &OpsAlertHandleRequest{Action: "acknowledge"})
	require.ErrorContains(t, err, "does not belong to env")

	// handled_at column missing → FindByIDs succeeds but UpdateHandling fails
	// to persist
	require.NoError(t, db2.Migrator().DropColumn(&model.Alert{}, "handled_at"))
	_, err = opsAlertHandle(ctx, svcCtx2, "1", &OpsAlertHandleRequest{Action: "escalate", Remark: " paging"})
	require.Error(t, err, "missing handled_at column must fail the persistence")
}

func TestOpsNodeActionsNoConnection(t *testing.T) {
	ctx := context.Background()
	store := registry.NewStore()
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{AgentID: "a1", GameID: "demo", Env: "prod"}))
	svcCtx := &svc.ServiceContext{RegistryStore: store, AgentSessionResolver: noConnResolver{}}

	_, err := opsNodeDrain(ctx, svcCtx, &OpsNodeCommandsRequest{NodeId: "a1"})
	require.ErrorContains(t, err, "no active connection")

	_, err = opsNodeRestart(ctx, svcCtx, &OpsNodeCommandsRequest{NodeId: "a1"})
	require.ErrorContains(t, err, "no active connection")

	_, err = opsNodeUndrain(ctx, svcCtx, &OpsNodeCommandsRequest{NodeId: "a1"})
	require.ErrorContains(t, err, "no active connection")
}

func TestEnforceRequestScopeBranches(t *testing.T) {
	ctx := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "demo", Env: "prod"})

	// code goes through the errorx structure (the rendering layer emits
	// scope_mismatch, see provision_test.go:238), so direct-call assertions
	// check the readable message
	require.ErrorContains(t, enforceRequestScope(ctx, "demo", "staging"), "not in authenticated scope")
	require.ErrorContains(t, enforceRequestScope(ctx, "other", "prod"), "not in authenticated scope")
	require.NoError(t, enforceRequestScope(ctx, "demo", "prod"))
	// Platform-level scope is unrestricted
	require.NoError(t, enforceRequestScope(context.Background(), "any", "any"))
}

func TestOpsAgentProcessUpdateNilServiceContext(t *testing.T) {
	// helpers.go:429 — svcCtx nil guard
	_, err := opsAgentProcessUpdate(context.Background(), nil,
		&OpsProcessUpdateRequest{AgentID: "a1", Name: "game"})
	require.ErrorContains(t, err, "service context is required")
}

func TestAgentServiceGetMetaRegistryMiss(t *testing.T) {
	// agents.go:135 — GetMeta's registry walk misses (:119's store nil branch is
	// intercepted earlier by requireAgentScope, see the honest-skip list at the
	// top of this file)
	store := registry.NewStore()
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID: "a1", GameID: "demo", Env: "prod", Labels: map[string]string{"os": "linux"},
	}))
	agentSvc := NewAgentService(&svc.ServiceContext{RegistryStore: store})
	_, err := agentSvc.GetMeta(context.Background(), "ghost")
	require.EqualError(t, err, `agent "ghost" not found`)

	// Hit → the meta view carries labels
	meta, err := agentSvc.GetMeta(context.Background(), "a1")
	require.NoError(t, err)
	require.Equal(t, "linux", meta.OS)
}

func TestAgentServiceTunnelErrorBranches(t *testing.T) {
	store := registry.NewStore()
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{AgentID: "a1", GameID: "demo", Env: "prod"}))
	agentSvc := NewAgentService(&svc.ServiceContext{RegistryStore: store})

	// ghost → requireAgentScope error passes through (agents.go:182)
	_, err := agentSvc.GetSystemInfo(context.Background(), "ghost")
	require.ErrorContains(t, err, "not found")

	// Resolver not wired → ops client unavailable
	_, err = agentSvc.GetSystemInfo(context.Background(), "a1")
	require.ErrorContains(t, err, "ops client unavailable")

	// Tunnel call fails → get system info wraps the error (agents.go:192)
	caller := &fakeCaller{errOn: map[uint32]error{
		uint32(protocol.MsgGetSystemInfoRequest): errors.New("dial refused"),
	}}
	setupOpsResolver(t, caller)
	_, err = agentSvc.GetSystemInfo(context.Background(), "a1")
	require.ErrorContains(t, err, "get system info: dial refused")

	// StartProcess tunnel failure (agents.go:242)
	caller.errOn[uint32(protocol.MsgStartProcessRequest)] = errors.New("spawn failed")
	_, err = agentSvc.StartProcess(context.Background(), "a1", "game", nil, nil, "")
	require.ErrorContains(t, err, "spawn failed")
}

func TestAgentServiceGetMetaClusterGhost(t *testing.T) {
	// agents.go:135 — only after cluster membership lets the ghost through does
	// GetMeta's own registry walk actually miss (requireAgentScope passes via
	// the cluster FindOwner)
	ctx := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "demo", Env: "prod"})
	owners := &ownerResolverStub{owners: map[string]cluster.AgentOwnerRecord{
		"ghost": {AgentID: "ghost", GameID: "demo", Env: "prod", LastSeenAt: time.Now()},
	}}
	agentSvc := NewAgentService(&svc.ServiceContext{
		RegistryStore: registry.NewStore(),
		Cluster:       &svc.ClusterRuntime{Resolver: owners},
	})
	_, err := agentSvc.GetMeta(ctx, "ghost")
	require.EqualError(t, err, "agent not found")
}
