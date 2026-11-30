package task

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Assignment gate (OPEN-ISSUES #36 / BUG-032): /tasks Start and functionInvoke
// share EnsureFunctionAssigned; when the scope has assignment records, unassigned
// functions must not bypass the whitelist through the async task entry point
// (403 function_not_assigned) — same position and same rationale as the E2
// disable interception (service_disabled_test.go).
func writeTaskAssignments(t *testing.T, svcCtx *svc.ServiceContext, data string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "assignments.json")
	require.NoError(t, os.WriteFile(path, []byte(data), 0o644))
	svcCtx.Config.Registry.AssignmentsPath = path
}

func TestServiceStartV9_UnassignedFunctionDenied(t *testing.T) {
	svcCtx := setupSvcCtx(t)
	writeTaskAssignments(t, svcCtx, `{"test-game|test-env":["player.ban"]}`)
	rt := &fakeRuntimeV9{findFn: &model.FunctionContract{}}
	taskSvc := &Service{svcCtx: svcCtx, runtime: rt}
	// admin principal: the authorization gate runs before the assignment gate,
	// so an authenticated caller is required (ARCH-024 gate ordering).
	ctx := svc.WithGameScope(seedAdminWithRole(t, svcCtx.DB, "op", "admin"), svc.GameScope{GameID: "test-game", Env: "test-env"})

	_, err := taskSvc.Start(ctx, &StartRequest{FunctionID: "player.kick"})
	require.Error(t, err)
	var codeErr *errorx.CodeError
	require.ErrorAs(t, err, &codeErr)
	assert.Equal(t, 403, codeErr.Code)
	assert.Equal(t, "function_not_assigned", codeErr.ErrorCode())
	assert.Nil(t, rt.lastReq, "未分配函数不得派发任务")
}

// A function on the list passes the gate (the flow proceeds to the logged-in
// user check — the ctx carries no username, so the "logged-in user not found"
// error proves the gate let the request through rather than rejecting it).
func TestServiceStartV9_AssignedFunctionGatePasses(t *testing.T) {
	svcCtx := setupSvcCtx(t)
	writeTaskAssignments(t, svcCtx, `{"test-game|test-env":["player.ban"]}`)
	taskSvc := &Service{svcCtx: svcCtx, runtime: &fakeRuntimeV9{findFn: &model.FunctionContract{}}}
	ctx := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "test-game", Env: "test-env"})

	_, err := taskSvc.Start(ctx, &StartRequest{FunctionID: "player.ban"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "未找到登录用户")
}
