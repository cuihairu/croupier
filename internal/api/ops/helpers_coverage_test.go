package ops

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/svc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Coverage for the defensive branches and normal paths (empty ServiceContext)
// of the low-coverage functions in helpers.go.

func TestOpsAgentsList_NilSvc(t *testing.T) {
	// nil svcCtx → empty list
	resp, err := opsAgentsList(context.Background(), nil, &OpsAgentsListRequest{})
	require.NoError(t, err)
	assert.Empty(t, resp.Agents)

	// empty svcCtx (RegistryStore nil) → empty list
	resp2, err := opsAgentsList(context.Background(), &svc.ServiceContext{}, &OpsAgentsListRequest{})
	require.NoError(t, err)
	assert.Empty(t, resp2.Agents)
}

func TestOpsNodeCommands_Validation(t *testing.T) {
	svcCtx := &svc.ServiceContext{}

	// empty nodeId → BadRequest
	_, err := opsNodeDrain(context.Background(), svcCtx, &OpsNodeCommandsRequest{NodeId: ""})
	assert.Error(t, err)

	_, err = opsNodeRestart(context.Background(), svcCtx, &OpsNodeCommandsRequest{NodeId: ""})
	assert.Error(t, err)

	_, err = opsNodeUndrain(context.Background(), svcCtx, &OpsNodeCommandsRequest{NodeId: ""})
	assert.Error(t, err)

	// non-empty nodeId but nil AgentSessionResolver → internal error
	_, err = opsNodeDrain(context.Background(), svcCtx, &OpsNodeCommandsRequest{NodeId: "node-1"})
	assert.Error(t, err)
}

func TestOpsHealthRun_Validation(t *testing.T) {
	// nil req → BadRequest
	_, err := opsHealthRun(context.Background(), &svc.ServiceContext{}, nil)
	assert.Error(t, err)

	// empty ID → BadRequest
	_, err = opsHealthRun(context.Background(), &svc.ServiceContext{}, &OpsHealthRunRequest{ID: ""})
	assert.Error(t, err)

	// nil OpsStateStore → internal error
	_, err = opsHealthRun(context.Background(), &svc.ServiceContext{}, &OpsHealthRunRequest{ID: "hc-1"})
	assert.Error(t, err)
}

func TestOpsBackupDelete_Validation(t *testing.T) {
	// nil BackupModel → no-op success
	resp, err := opsBackupDelete(context.Background(), &svc.ServiceContext{}, &OpsBackupDeleteRequest{ID: "bk-1"})
	require.NoError(t, err)
	assert.True(t, resp.Deleted)
}

func TestOpsBackupDownload_Validation(t *testing.T) {
	resp, err := opsBackupDownload(context.Background(), &svc.ServiceContext{}, &OpsBackupDownloadRequest{ID: "bk-1"})
	require.NoError(t, err)
	assert.Contains(t, resp.Url, "bk-1")
}

func TestOpsConfig_NilSettings(t *testing.T) {
	// empty svcCtx + uninitialized settings → takes the env fallback branch
	resp, err := opsConfig(context.Background(), &svc.ServiceContext{}, &OpsConfigRequest{})
	require.NoError(t, err)
	assert.NotNil(t, resp)
}
