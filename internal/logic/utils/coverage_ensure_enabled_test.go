package utils

// This file completes in-package statement coverage for the EnsureFunctionEnabled function
// in function_helpers.go (the E2 execution gate). The function has been exercised indirectly
// by tests in internal/api/function, but coverage is attributed per package, so every branch
// must be proven inside the utils package itself: nil guards, pass-through when no materialized
// row exists (NotFound normalization), pass-through of non-NotFound errors, disabled interception
// (stable error code function_disabled), and pass-through when enabled.

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
)

// setupEnsureEnabledClosedContext closes the connection pool right after creating the database:
// FindByFunctionID then returns the underlying connection error instead of ErrRecordNotFound,
// covering the "non-NotFound errors pass through untouched" branch — the gate must not swallow
// an infrastructure failure into an allow.
func setupEnsureEnabledClosedContext(t *testing.T) *svc.ServiceContext {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrate(db))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
	return &svc.ServiceContext{DB: db, FunctionModel: model.NewFunctionModel(db)}
}

// TestEnsureFunctionEnabled_NilGuards covers the two nil-guard branches: a nil svcCtx
// (zero-value dependency injection) and an uninitialized FunctionModel must not panic and are
// treated as allow — the write path the gate depends on (setFunctionEnabled) cannot reach
// these shapes either.
func TestEnsureFunctionEnabled_NilGuards(t *testing.T) {
	assert.NoError(t, EnsureFunctionEnabled(context.Background(), nil, "fn.1"))
	assert.NoError(t, EnsureFunctionEnabled(context.Background(), &svc.ServiceContext{}, "fn.1"))
}

// TestEnsureFunctionEnabled_NotMaterialized covers the NotFound normalization branch: when the
// functions table has no row (contract never materialized) the gate does not block — the disable
// write path cannot write a nonexistent row either, so the interception semantics and the disable
// entry point keep the same truth table.
func TestEnsureFunctionEnabled_NotMaterialized(t *testing.T) {
	svcCtx := setupInvokePermContextV9(t)
	assert.NoError(t, EnsureFunctionEnabled(context.Background(), svcCtx, "fn.never-registered"))
}

// TestEnsureFunctionEnabled_Disabled covers the disabled-interception branch: status=disabled
// must return a 409 carrying the stable error code function_disabled. The error code and the page
// generator's identically named diagnostic share one semantic vocabulary, so the frontend can use
// it to guide the operator toward re-enabling the function in the function catalog.
func TestEnsureFunctionEnabled_Disabled(t *testing.T) {
	svcCtx := setupInvokePermContextV9(t)
	require.NoError(t, svcCtx.DB.Create(&model.Function{
		FunctionID: "fn.off",
		Name:       "off",
		Status:     model.StatusDisabled,
	}).Error)

	err := EnsureFunctionEnabled(context.Background(), svcCtx, "fn.off")
	require.Error(t, err)
	codeErr, ok := err.(*errorx.CodeError)
	require.True(t, ok, "禁用拦截必须返回 CodeError 供错误码分支")
	assert.Equal(t, 409, codeErr.Code)
	assert.Equal(t, "function_disabled", codeErr.StableCode)
}

// TestEnsureFunctionEnabled_Enabled covers the pass-through branch: status=enabled is not blocked.
func TestEnsureFunctionEnabled_Enabled(t *testing.T) {
	svcCtx := setupInvokePermContextV9(t)
	require.NoError(t, svcCtx.DB.Create(&model.Function{
		FunctionID: "fn.on",
		Name:       "on",
		Status:     model.StatusEnabled,
	}).Error)
	assert.NoError(t, EnsureFunctionEnabled(context.Background(), svcCtx, "fn.on"))
}

// TestEnsureFunctionEnabled_QueryError covers the pass-through branch for non-NotFound errors.
func TestEnsureFunctionEnabled_QueryError(t *testing.T) {
	svcCtx := setupEnsureEnabledClosedContext(t)
	err := EnsureFunctionEnabled(context.Background(), svcCtx, "fn.any")
	assert.Error(t, err)
}
