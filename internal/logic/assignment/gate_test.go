package assignment

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Assignment gate (OPEN-ISSUES #36 / BUG-032): assignments data was previously only consumed by
// page CRUD and never read by the execution chain — "unassigned functions could still be invoked".
// Gate semantics:
//   - a scope (gameID|env) with no assignment record -> open by default (backward compatible)
//   - a record present -> whitelist: the function must be on the list, otherwise 403 function_not_assigned
//
// ARCH-019: the gate was sunk down from internal/api/assignment; the test cases moved with it
// unchanged in semantics.
func writeAssignments(t *testing.T, svcCtx *svc.ServiceContext, data string) {
	t.Helper()
	path := assignmentsPath(svcCtx)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(data), 0o644))
}

func newGateSvcCtx(t *testing.T, dir string) *svc.ServiceContext {
	t.Helper()
	cfg := config.Config{}
	cfg.Registry.AssignmentsPath = filepath.Join(dir, "assignments.json")
	return &svc.ServiceContext{Config: cfg}
}

func TestEnsureFunctionAssigned_NoRecordOpenByDefault(t *testing.T) {
	svcCtx := newGateSvcCtx(t, t.TempDir()) // no file written = no assignment records at all
	err := EnsureFunctionAssigned(context.Background(), svcCtx, "demo.echo", "demo", "prod")
	assert.NoError(t, err, "scope 无分配记录应默认开放")
}

func TestEnsureFunctionAssigned_ListedFunctionPasses(t *testing.T) {
	svcCtx := newGateSvcCtx(t, t.TempDir())
	writeAssignments(t, svcCtx, `{"demo|prod":["demo.echo","demo.kick"]}`)
	assert.NoError(t, EnsureFunctionAssigned(context.Background(), svcCtx, "demo.echo", "demo", "prod"))
	assert.NoError(t, EnsureFunctionAssigned(context.Background(), svcCtx, "demo.kick", "demo", "prod"))
}

func TestEnsureFunctionAssigned_UnlistedFunctionDenied(t *testing.T) {
	svcCtx := newGateSvcCtx(t, t.TempDir())
	writeAssignments(t, svcCtx, `{"demo|prod":["demo.echo"]}`)
	err := EnsureFunctionAssigned(context.Background(), svcCtx, "demo.other", "demo", "prod")
	require.Error(t, err, "白名单 scope 内未分配函数必须拒绝，不能静默放行")
	var codeErr *errorx.CodeError
	require.ErrorAs(t, err, &codeErr)
	assert.Equal(t, 403, codeErr.Code)
	assert.Equal(t, "function_not_assigned", codeErr.ErrorCode())
}

func TestEnsureFunctionAssigned_EmptyListDeniesAll(t *testing.T) {
	// empty list = empty whitelist set (the Update contract already says clearing and saving deletes the
	// record back to default-open; this guards the other half of the truth table: "an existing empty
	// key must not be silently let through")
	svcCtx := newGateSvcCtx(t, t.TempDir())
	writeAssignments(t, svcCtx, `{"demo|prod":[]}`)
	err := EnsureFunctionAssigned(context.Background(), svcCtx, "demo.echo", "demo", "prod")
	require.Error(t, err)
	var codeErr *errorx.CodeError
	require.ErrorAs(t, err, &codeErr)
	assert.Equal(t, "function_not_assigned", codeErr.ErrorCode())
}

func TestEnsureFunctionAssigned_ScopeKeyCaseInsensitive(t *testing.T) {
	svcCtx := newGateSvcCtx(t, t.TempDir())
	writeAssignments(t, svcCtx, `{"Demo|PROD":["demo.echo"]}`)
	assert.NoError(t, EnsureFunctionAssigned(context.Background(), svcCtx, "demo.echo", "demo", "prod"))
	// other scopes are unaffected by this record (default open)
	assert.NoError(t, EnsureFunctionAssigned(context.Background(), svcCtx, "demo.echo", "demo", "dev"))
}
