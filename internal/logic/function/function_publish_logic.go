package function

import (
	"context"

	"github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
)

type FunctionPublishLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// Publish a function
func NewFunctionPublishLogic(ctx context.Context, svcCtx *svc.ServiceContext) *FunctionPublishLogic {
	return &FunctionPublishLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *FunctionPublishLogic) FunctionPublish(req *FunctionPublishRequest) (*FunctionPublishResponse, error) {
	functionID, err := utils.ValidateFunctionID(req.ID)
	if err != nil {
		return nil, err
	}

	fn, err := l.svcCtx.FunctionModel.FindByFunctionID(l.ctx, functionID)
	if err != nil {
		return nil, err
	}

	if err := l.svcCtx.FunctionModel.Update(l.ctx, fn.ID, map[string]interface{}{
		"status": model.StatusEnabled,
	}); err != nil {
		return nil, err
	}

	// If a pending record exists, remove it after successful publish
	_ = l.svcCtx.FunctionModel.DeletePending(l.ctx, functionID)

	return &FunctionPublishResponse{
		Published: true,
	}, nil
}
