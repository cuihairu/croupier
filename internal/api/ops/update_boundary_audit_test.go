package ops

// Materializes the managed-program update boundary (agent-supervisor-design
// §10.4 update state + fingerprint: audit). Every attempt (success / rollback
// completed / client unavailable) writes execution_logs (source=
// process_update) — the fingerprint hard requirement designates this table as
// the persistent query entry point, searched by "target + time + fingerprint";
// old/new fingerprints and the rollback trace must land in the audit payload.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/internal/platform/registry"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func updateResp(success bool, rolledBack bool, oldFP, newFP, msg string) *opsv1.UpdateProcessResponse {
	return &opsv1.UpdateProcessResponse{
		Success:        success,
		Message:        msg,
		OldFingerprint: oldFP,
		NewFingerprint: newFP,
		RolledBack:     rolledBack,
	}
}

func TestOpsAgentProcessUpdateAudited(t *testing.T) {
	svcCtx, db := newExecAuditSvcCtx(t)
	store := registry.NewStore()
	for _, agentID := range []string{"agent-1", "agent-err"} {
		require.NoError(t, store.UpsertAgent(&registry.AgentSession{AgentID: agentID, GameID: "demo", Env: "prod"}))
	}
	svcCtx.RegistryStore = store
	ctx := context.Background()
	const (
		oldFP = "1111111111111111111111111111111111111111111111111111111111111111"
		newFP = "22222222222222222222222222222222222222222222222222222222222222222"
	)
	req := func() *OpsProcessUpdateRequest {
		return &OpsProcessUpdateRequest{AgentID: "agent-1", Name: "demo-app", StagedPath: "/tmp/staged", ExpectedSha256: newFP}
	}

	// Success path: the fingerprint lands in the audit log along with the response.
	setExecCaller(t, "agent-1", &fakeCaller{respFor: map[uint32]proto.Message{
		protocol.MsgUpdateProcessRequest: updateResp(true, false, oldFP, newFP, "ok"),
	}})
	_, err := opsAgentProcessUpdate(ctx, svcCtx, req())
	require.NoError(t, err)

	// Rollback path: a completed wire call (RolledBack=true) is recorded too —
	// rollback is a business outcome.
	setExecCaller(t, "agent-1", &fakeCaller{respFor: map[uint32]proto.Message{
		protocol.MsgUpdateProcessRequest: updateResp(false, true, oldFP, newFP, "rolled back"),
	}})
	_, err = opsAgentProcessUpdate(ctx, svcCtx, req())
	require.NoError(t, err)

	// Client-unavailable path: the failed call leaves StatusFail, no silent gap.
	setExecCaller(t, "agent-err", &fakeCaller{errOn: map[uint32]error{
		protocol.MsgUpdateProcessRequest: assert.AnError,
	}})
	_, err = opsAgentProcessUpdate(ctx, svcCtx, &OpsProcessUpdateRequest{AgentID: "agent-err", Name: "demo-app", StagedPath: "/tmp/staged", ExpectedSha256: newFP})
	require.Error(t, err)

	// After Writer.Stop flushes, verify each persisted row one by one.
	svcCtx.ExecutionLogWriter.Stop()
	var logs []struct {
		Source         string
		FunctionID     string
		Route          string
		Status         string
		RequestPayload string
		ResponseBody   string
	}
	require.NoError(t, db.Table("execution_logs").Order("id").Find(&logs).Error)
	require.Len(t, logs, 3)

	byStatus := map[string]int{}
	for _, l := range logs {
		byStatus[l.Status]++
		assert.Equal(t, "process_update", l.Source, "更新审计有独立来源标识")
		assert.Equal(t, "demo-app", l.FunctionID, "进程名进审计主键位")
		assert.Contains(t, l.Route, "/ops/agents/", "路由留痕含 agent 与进程名")
		assert.Contains(t, l.Route, "/update")
		assert.Contains(t, l.RequestPayload, `"agentId"`, "请求载荷含 agentId")
		assert.Contains(t, l.RequestPayload, `"process"`, "请求载荷含进程名")
		assert.Contains(t, l.RequestPayload, `"stagedPath"`, "请求载荷含暂存路径")
		assert.Contains(t, l.RequestPayload, newFP, "期望指纹进请求载荷")
	}
	assert.Equal(t, 2, byStatus["ok"], "成功与回滚均为 wire 完成的调用")
	assert.Equal(t, 1, byStatus["error"], "wire 调用失败留 StatusFail")

	// Success row's response payload carries old→new fingerprints; the
	// rollback row carries rolledBack=true.
	var successRow, rollbackRow, failRow map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(logs[0].ResponseBody), &successRow))
	assert.Equal(t, true, successRow["success"])
	assert.Equal(t, oldFP, successRow["oldFingerprint"])
	assert.Equal(t, newFP, successRow["newFingerprint"])
	assert.Equal(t, false, successRow["rolledBack"])
	require.NoError(t, json.Unmarshal([]byte(logs[1].ResponseBody), &rollbackRow))
	assert.Equal(t, true, rollbackRow["rolledBack"], "回滚结果必须留痕")
	assert.Equal(t, newFP, rollbackRow["newFingerprint"])
	require.NoError(t, json.Unmarshal([]byte(logs[2].ResponseBody), &failRow))
	assert.Contains(t, failRow, "error", "失败行留错误详情")
}
