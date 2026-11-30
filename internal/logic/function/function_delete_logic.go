package function

import (
	"context"
	"errors"

	"github.com/cuihairu/croupier/internal/svc"
)

type FunctionDeleteLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// Delete function
func NewFunctionDeleteLogic(ctx context.Context, svcCtx *svc.ServiceContext) *FunctionDeleteLogic {
	return &FunctionDeleteLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *FunctionDeleteLogic) FunctionDelete(req *FunctionActionRequest) error {
	// 1. Validate request
	if req.ID == "" {
		return errors.New("function id is required")
	}

	// 2. Call model layer to delete function
	err := l.svcCtx.FunctionModel.DeleteFunction(l.ctx, req.ID)
	if err != nil {
		return err
	}

	// 3. Return success (no error)
	return nil
}
