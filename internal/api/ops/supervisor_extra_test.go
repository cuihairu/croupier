package ops

// Additional coverage for supervisor.go: the STARTING/STOPPING arms of
// supervisorStateString, the nil-snapshot skips in summarizeSupervised and
// agentSupervisorFromEntry, the metrics store not-wired guards for the two
// supervisor view functions, and the default tail cap and round-trip surface
// of supervisor log fetching.
//
// Honest gap: the svcCtx==nil guard in opsAgentSupervisorLog is unreachable —
// requireAgentScope checks svcCtx first and reports "registry store
// unavailable", so no input can pass the former while keeping svcCtx nil.

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestSupervisorStateStringStartingStopping(t *testing.T) {
	require.Equal(t, "starting", supervisorStateString(opsv1.ProcessState_PROCESS_STATE_STARTING))
	require.Equal(t, "stopping", supervisorStateString(opsv1.ProcessState_PROCESS_STATE_STOPPING))
	require.Equal(t, "unknown", supervisorStateString(opsv1.ProcessState(999)))
}

func TestSummarizeSupervisedSkipsNilSnapshot(t *testing.T) {
	// nil elements are skipped without panic; remaining all RUNNING with no flags → ok
	s := summarizeSupervised([]*opsv1.SupervisedProcessSnapshot{
		nil,
		{Name: "game", State: opsv1.ProcessState_PROCESS_STATE_RUNNING},
	})
	require.Equal(t, "ok", s.Status)
	require.Equal(t, 1, s.Running)
}

func TestAgentSupervisorFromEntrySkipsNilSnapshot(t *testing.T) {
	resp := agentSupervisorFromEntry("a1", &registry.MetricsEntry{
		Report: &opsv1.MetricsReport{
			SupervisedProcesses: []*opsv1.SupervisedProcessSnapshot{
				nil,
				{Name: "game", State: opsv1.ProcessState_PROCESS_STATE_RUNNING},
			},
		},
	})
	require.Len(t, resp.Processes, 1)
	require.Equal(t, "game", resp.Processes[0].Name)
}

func TestOpsAgentSupervisorMetricsStoreGuards(t *testing.T) {
	store := registry.NewStore()
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{AgentID: "a1", GameID: "demo", Env: "prod"}))
	svcCtx := &svc.ServiceContext{RegistryStore: store}
	ctx := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "demo", Env: "prod"})

	_, err := opsAgentSupervisor(ctx, svcCtx, &OpsAgentSupervisorRequest{AgentID: "a1"})
	require.ErrorContains(t, err, "metrics store unavailable")

	_, err = opsAgentSupervisorEvents(ctx, svcCtx, &OpsAgentSupervisorEventsRequest{AgentID: "a1"})
	require.ErrorContains(t, err, "metrics store unavailable")
}

func TestOpsAgentSupervisorLogBranches(t *testing.T) {
	// GetClient failure (resolver not wired) → "ops client unavailable"
	store := registry.NewStore()
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{AgentID: "a1", GameID: "demo", Env: "prod"}))
	ctx := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "demo", Env: "prod"})
	opsGetClient().SetSessionResolver(nil)
	_, err := opsAgentSupervisorLog(ctx, &svc.ServiceContext{RegistryStore: store}, &OpsAgentSupervisorLogRequest{AgentID: "a1"})
	require.ErrorContains(t, err, "ops client unavailable")

	// Round-trip surface: MaxBytes<=0 → default tail; canned content returned verbatim
	caller := &fakeCaller{respFor: map[uint32]proto.Message{
		protocol.MsgGetSupervisorLogRequest: &opsv1.GetSupervisorLogResponse{Content: []byte("line1\n"), Truncated: true},
	}}
	setupOpsResolver(t, caller)
	got, err := opsAgentSupervisorLog(ctx, &svc.ServiceContext{RegistryStore: store}, &OpsAgentSupervisorLogRequest{AgentID: "a1", MaxBytes: 0})
	require.NoError(t, err)
	require.Equal(t, "line1\n", string(got.Content))
	require.True(t, got.Truncated)
	var sent opsv1.GetSupervisorLogRequest
	require.NoError(t, proto.Unmarshal(caller.lastBody[uint32(protocol.MsgGetSupervisorLogRequest)], &sent))
	require.EqualValues(t, defaultSupervisorLogMaxBytes, sent.MaxBytes)
}
