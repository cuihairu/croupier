package ops

import (
	"context"

	"github.com/cuihairu/croupier/internal/svc"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

type OpsAgentProcessRestartLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// Restart agent process
func NewOpsAgentProcessRestartLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OpsAgentProcessRestartLogic {
	return &OpsAgentProcessRestartLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OpsAgentProcessRestartLogic) OpsAgentProcessRestart(req *OpsProcessActionRequest) (*OpsProcessActionResponse, error) {
	client, err := GetAgentOpsClient().GetClient(l.ctx, req.AgentID)
	if err != nil {
		return &OpsProcessActionResponse{
			Code:    404,
			Message: err.Error(),
		}, nil
	}

	restartReq := &opsv1.RestartProcessRequest{
		ProcessName: req.Name,
		Force:       req.Force,
	}

	resp, err := client.RestartProcess(l.ctx, restartReq)
	if err != nil {
		return &OpsProcessActionResponse{
			Code:    500,
			Message: "Failed to restart process: " + err.Error(),
		}, nil
	}

	if !resp.Success {
		return &OpsProcessActionResponse{
			Code:    500,
			Message: resp.Message,
		}, nil
	}

	return &OpsProcessActionResponse{
		Code:    0,
		Message: "OK",
		Data:    resp.NewPid,
	}, nil
}
