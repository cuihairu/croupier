package task

import (
	"context"
	"errors"
	"testing"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// E2 disabled intercept: /tasks Start and functionInvoke share EnsureFunctionEnabled,
// so a disabled function cannot sneak through the async task entry
// (409 function_disabled).
func TestServiceStartV9_DisabledFunctionBlocked(t *testing.T) {
	svcCtx := setupSvcCtx(t)
	require.NoError(t, svcCtx.FunctionModel.Create(context.Background(), &model.Function{
		FunctionID: "player.ban",
		GameID:     "test-game",
		Status:     model.StatusDisabled,
	}))
	rt := &fakeRuntimeV9{findFn: &model.FunctionContract{}}
	taskSvc := &Service{svcCtx: svcCtx, runtime: rt}
	// admin principal: the /tasks Start authorization gates
	// (LoadCurrentAdmin/scope/CheckInvokePermission) run before the disabled
	// intercept, so an authenticated caller is required to reach the disabled
	// gate (ARCH-024 gate ordering).
	ctx := svc.WithGameScope(seedAdminWithRole(t, svcCtx.DB, "op", "admin"), svc.GameScope{GameID: "test-game", Env: "test-env"})

	_, err := taskSvc.Start(ctx, &StartRequest{FunctionID: "player.ban"})
	require.Error(t, err)
	var codeErr *errorx.CodeError
	require.ErrorAs(t, err, &codeErr)
	assert.Equal(t, 409, codeErr.Code)
	assert.Equal(t, "function_disabled", codeErr.ErrorCode())
	assert.Nil(t, rt.lastReq, "禁用函数不得派发任务")
}

// With no materialized functions row the guard passes straight through (same
// truth table as the disabled write path) and does not block a normal start.
func TestServiceStartV9_UnmaterializedFunctionGatePasses(t *testing.T) {
	svcCtx := setupSvcCtx(t)
	// No row in the functions table: the guard does not block, and the chain only
	// fails later at LoadCurrentAdmin (ctx carries no username), proving the guard
	// passed through rather than being caught by the disabled intercept.
	taskSvc := &Service{svcCtx: svcCtx, runtime: &fakeRuntimeV9{findFn: &model.FunctionContract{}}}
	ctx := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "test-game", Env: "test-env"})

	_, err := taskSvc.Start(ctx, &StartRequest{FunctionID: "player.ban"})
	require.Error(t, err)
	var codeErr *errorx.CodeError
	assert.False(t, errors.As(err, &codeErr) && codeErr.ErrorCode() == "function_disabled")
	assert.Contains(t, err.Error(), "未找到登录用户")
}
