package service

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// unboundMaterialInput simulates a T4 upload pipeline artifact: OpenAPI rich
// classification (resource/capability/risk/permission/approval) + doc-derived
// schema.
func unboundMaterialInput(id string) spec.FunctionContractInput {
	return spec.FunctionContractInput{
		ID: id, Resource: "player", Capability: "item_query", Execution: "sync",
		Summary:           "查询玩家",
		InputSchema:       `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`,
		OutputSchema:      `{"type":"object","properties":{"player":{"type":"object"}}}`,
		Risk:              "warning",
		Permission:        "player:read",
		ApprovalRequired:  true,
		ApprovalPolicyKey: "two_person",
	}
}

// sdkRegistrationInput simulates runtime registration: function name + real schema
// only, with no classification annotations.
func sdkRegistrationInput(id string) spec.FunctionContractInput {
	return spec.FunctionContractInput{
		ID:           id,
		Version:      "1.0.0",
		InputSchema:  `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`,
		OutputSchema: `{"type":"object","properties":{"player":{"type":"object"}}}`,
	}
}

// T6/D3 acceptance: unbound -> register the same-named function -> automatically
// bound, and the uploaded material's rich classification
// (resource/capability/risk/permission/approval) is not lost to the sparse runtime
// registration overwriting it; the openapi_source.binding_auto audit event is
// persisted.
func TestAutoBindUnboundContractOnRuntimeRegistration(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	auditStore := audit.NewInMemoryAuditStore()
	svc := NewContractService(db).WithAuditService(audit.NewAuditService(auditStore, nil))

	created, err := svc.CreateUnboundContract(ctx, "g-t6", "e-t6", "openapi", unboundMaterialInput("player.get"))
	require.NoError(t, err)
	require.True(t, created, "首传应新建 unbound 契约")

	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g-t6", "e-t6", "sdk", sdkRegistrationInput("player.get")))

	contractModel := model.NewFunctionContractModel(db)
	stored, err := contractModel.FindByScopeAndFunctionID(ctx, "g-t6", "e-t6", "player.get")
	require.NoError(t, err)
	assert.Equal(t, string(spec.ExecutionStateBound), stored.ExecutionState, "运行时注册同名函数自动置 bound")
	// Classification backfill: fields not declared by the SDK keep their OpenAPI
	// material values.
	assert.Equal(t, "player", stored.ResourceKey)
	assert.Equal(t, "item_query", stored.Capability.String())
	assert.Equal(t, "warning", stored.Risk.String())
	assert.Equal(t, "player:read", stored.Permission)
	assert.True(t, stored.Approval["required"] == true, "审批要求不因运行时未声明而丢失")
	assert.Equal(t, "two_person", stored.Approval["policyKey"])

	records, total, err := auditStore.List(audit.AuditFilter{EventType: []audit.AuditEventType{audit.EventOpenAPISourceBindingAuto}}, audit.AuditPage{PageSize: 10})
	require.NoError(t, err)
	require.Equal(t, 1, total, "自动绑定必须产出 binding_auto 审计事件")
	assert.Equal(t, "player.get", records[0].Resource.ID)
	assert.Equal(t, "openapi", records[0].Details["materialSource"], "审计标注物料来源")

	// Idempotency: re-registering again does not write binding_auto a second time
	// (already bound, not a flip).
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g-t6", "e-t6", "sdk", sdkRegistrationInput("player.get")))
	_, total, err = auditStore.List(audit.AuditFilter{EventType: []audit.AuditEventType{audit.EventOpenAPISourceBindingAuto}}, audit.AuditPage{PageSize: 10})
	require.NoError(t, err)
	assert.Equal(t, 1, total, "非 unbound→bound 翻转的重注册不重复审计")
}

// T6 acceptance: a functionId mismatch does not mis-bind -- registering another
// function leaves the existing unbound row untouched, and a new registration that
// matches no uploaded material writes bound as usual.
func TestAutoBindDoesNotMatchDifferentFunctionID(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	auditStore := audit.NewInMemoryAuditStore()
	svc := NewContractService(db).WithAuditService(audit.NewAuditService(auditStore, nil))

	created, err := svc.CreateUnboundContract(ctx, "g-t6", "e-t6", "openapi", unboundMaterialInput("player.get"))
	require.NoError(t, err)
	require.True(t, created)

	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g-t6", "e-t6", "sdk", sdkRegistrationInput("order.list")))

	contractModel := model.NewFunctionContractModel(db)
	unbound, err := contractModel.FindByScopeAndFunctionID(ctx, "g-t6", "e-t6", "player.get")
	require.NoError(t, err)
	assert.Equal(t, string(spec.ExecutionStateUnbound), unbound.ExecutionState, "注册其他函数不得误绑 unbound 行")

	bound, err := contractModel.FindByScopeAndFunctionID(ctx, "g-t6", "e-t6", "order.list")
	require.NoError(t, err)
	assert.Equal(t, string(spec.ExecutionStateBound), bound.ExecutionState, "未匹配物料的注册照常写 bound")

	_, total, err := auditStore.List(audit.AuditFilter{EventType: []audit.AuditEventType{audit.EventOpenAPISourceBindingAuto}}, audit.AuditPage{PageSize: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "无匹配翻转时不写 binding_auto")
}

// T6 acceptance: runtime-declared fields take precedence over the uploaded
// material (backfill only fills gaps and never overwrites in reverse).
func TestAutoBindKeepsRuntimeDeclaredFields(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewContractService(db)

	created, err := svc.CreateUnboundContract(ctx, "g-t6", "e-t6", "openapi", unboundMaterialInput("player.get"))
	require.NoError(t, err)
	require.True(t, created)

	runtimeInput := sdkRegistrationInput("player.get")
	runtimeInput.Resource = "account"
	runtimeInput.Risk = "danger"
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g-t6", "e-t6", "sdk", runtimeInput))

	stored, err := model.NewFunctionContractModel(db).FindByScopeAndFunctionID(ctx, "g-t6", "e-t6", "player.get")
	require.NoError(t, err)
	assert.Equal(t, "account", stored.ResourceKey, "运行时显式声明优先")
	assert.Equal(t, "danger", stored.Risk.String())
	assert.Equal(t, "item_query", stored.Capability.String(), "未声明的仍由物料回补")
}
