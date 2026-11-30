package ops

import (
	"context"
	"testing"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// invalidUTF8 makes proto.Marshal validation fail (proto3 string fields require valid UTF-8).
const invalidUTF8 = "\xff\xfe"

// Covers the proto.Marshal failure branches of the four OpsClientWrapper process/command methods.
func TestOpsClientWrapperMarshalFailuresV2(t *testing.T) {
	w := &OpsClientWrapper{caller: &mockSessionCaller{}}
	ctx := context.Background()

	if _, err := w.RestartProcess(ctx, &opsv1.RestartProcessRequest{ProcessName: invalidUTF8}); err == nil {
		t.Error("RestartProcess: expected marshal error")
	}
	if _, err := w.StopProcess(ctx, &opsv1.StopProcessRequest{ProcessName: invalidUTF8}); err == nil {
		t.Error("StopProcess: expected marshal error")
	}
	if _, err := w.StartProcess(ctx, &opsv1.StartProcessRequest{ProcessName: invalidUTF8}); err == nil {
		t.Error("StartProcess: expected marshal error")
	}
	if _, err := w.ExecuteCommand(ctx, &opsv1.ExecuteCommandRequest{Command: invalidUTF8}); err == nil {
		t.Error("ExecuteCommand: expected marshal error")
	}
}

// Covers the OpsAgentMetrics since filter branch: the history of the given agent still
// needs filtering by since after GetAgentMetrics returns; entries earlier than since are skipped.
func TestOpsAgentMetricsSinceFilterV2(t *testing.T) {
	svcCtx := createTestServiceContext()
	metrics := svcCtx.MetricsStore
	metrics.Add("agent-a", &opsv1.MetricsReport{
		AgentId: "agent-a",
		Cpu:     &opsv1.CpuMetrics{Cores: 4},
		Memory:  &opsv1.MemoryMetrics{TotalBytes: 100},
	})
	// Wait for the Received timestamp to settle (Add uses time.Now()).
	time.Sleep(10 * time.Millisecond)

	future := time.Now().Add(time.Hour).Format(time.RFC3339)
	logic := NewOpsAgentMetricsLogic(context.Background(), svcCtx)

	resp, err := logic.OpsAgentMetrics(&OpsAgentMetricsRequest{AgentID: "agent-a", Since: future})
	if err != nil {
		t.Fatalf("OpsAgentMetrics: %v", err)
	}
	if len(resp.Data) != 0 {
		t.Fatalf("expected entries before since to be filtered, got %d", len(resp.Data))
	}

	// Without since, the same entry should be returned normally.
	resp, err = logic.OpsAgentMetrics(&OpsAgentMetricsRequest{AgentID: "agent-a"})
	if err != nil {
		t.Fatalf("OpsAgentMetrics without since: %v", err)
	}
	if len(resp.Data) != 1 {
		t.Fatalf("expected 1 entry without since filter, got %d", len(resp.Data))
	}
}

// Covers the OpsAgentsList defensive branch for nil sessions: nil sessions in the map are skipped.
func TestOpsAgentsListNilSessionV2(t *testing.T) {
	svcCtx := createTestServiceContext()
	store := svcCtx.RegistryStore
	store.Mu().Lock()
	store.AgentsUnsafe()["ghost-nil"] = nil
	store.Mu().Unlock()

	resp, err := NewOpsAgentsListLogic(context.Background(), svcCtx).OpsAgentsList(&OpsAgentsListRequest{})
	if err != nil {
		t.Fatalf("OpsAgentsList: %v", err)
	}
	for _, agent := range resp.Data {
		if agent.AgentID == "ghost-nil" {
			t.Fatal("nil session must be skipped")
		}
	}
}
