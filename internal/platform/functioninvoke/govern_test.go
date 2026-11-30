package functioninvoke

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/approvals"
	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/policy"
	"github.com/cuihairu/croupier/internal/service/permission"
	"github.com/cuihairu/croupier/internal/svc"
)

// ── ARCH-024: unified execution admission Govern ───────────────────────────────
// Disabled/assignment/subject/policy approval/input contract checks run through
// the same chain for human and automation subjects. Automation subjects reload
// the creator's current authorization on every trigger — revoked access must not
// leave a raw dispatch path open.

func setupGovernDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrate(db))
	return db
}

func TestGovernPolicyBeforeInputContract(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "alice", "operator")
	require.NoError(t, db.Where("permission_id = ?", "function:invoke").Delete(&model.RolePermission{}).Error)
	require.NoError(t, db.Create(&model.FunctionDescriptor{
		FunctionID: "player.cleanup",
		Version:    "1.0.0",
		Input: datatypes.JSONMap{
			"type":     "object",
			"required": []interface{}{"playerId"},
		},
	}).Error)

	req := governReq()
	req.Payload = []byte(`{}`)
	_, err := Govern(humanCtx("alice"), svcCtx, req, Subject{Kind: SubjectHuman})
	require.Error(t, err)
	var codeErr *errorx.CodeError
	require.ErrorAs(t, err, &codeErr)
	assert.Equal(t, 403, codeErr.Code)
	assert.Contains(t, err.Error(), "无权调用该函数")
}

func setupGovernSvc(t *testing.T) (*svc.ServiceContext, *gorm.DB) {
	t.Helper()
	db := setupGovernDB(t)
	// Missing config path → use the hardcoded default profiles
	// (medium: operator/no approval; high: single_admin/approval required),
	// consistent with configs/default-policies.yaml.
	pm, err := policy.NewManager(db, filepath.Join(t.TempDir(), "no-policy-config.yaml"))
	require.NoError(t, err)
	return &svc.ServiceContext{
		DB:                db,
		FunctionModel:     model.NewFunctionModel(db),
		AdminModel:        model.NewAdminModel(db),
		RoleModel:         model.NewRoleModel(db),
		GameModel:         model.NewGameModel(db),
		PermissionService: permission.NewPermissionService(db),
		RegistryStore:     registry.NewStore(),
		PolicyManager:     pm,
		ApprovalsStore:    approvals.NewMemStore(),
	}, db
}

// seedGovernAdmin creates an admin+role binding (role Category is arbitrary) and
// grants the role the function:invoke permission — the Casbin branch of
// EnforceFunctionPolicy requires it (RequireAnyPermission "function:invoke"),
// so even an operator gets 403 without it. It also seeds a test-game row plus an
// admin_game_scopes binding: automation subjects go through RequireGameEnvScope
// (the creator must still have game/env access), so non-admin roles pass too.
func seedGovernAdmin(t *testing.T, db *gorm.DB, username, roleName string) {
	t.Helper()
	perm := &model.Permission{ID: "function:invoke", Name: "调用函数", Resource: "function", Action: "invoke", Category: "govern-test"}
	require.NoError(t, db.Create(perm).Error)
	role := &model.Role{Name: roleName, Category: "govern-test"}
	require.NoError(t, db.Create(role).Error)
	require.NoError(t, db.Create(&model.RolePermission{RoleID: role.ID, PermissionID: perm.ID}).Error)
	admin := &model.Admin{Username: username, Nickname: username, Status: 1}
	require.NoError(t, db.Create(admin).Error)
	require.NoError(t, db.Create(&model.AdminRole{AdminID: admin.ID, RoleID: role.ID}).Error)
	game := &model.Game{GameID: "test-game", Name: "测试游戏"}
	require.NoError(t, db.Create(game).Error)
	require.NoError(t, db.Create(&model.AdminGameScope{AdminID: admin.ID, GameID: game.ID}).Error)
}

// humanCtx simulates the auth middleware injecting username.
func humanCtx(username string) context.Context {
	return context.WithValue(context.Background(), "username", username)
}

func governReq() *Request {
	return &Request{
		ID:     "player.cleanup",
		GameID: "test-game",
		Env:    "test-env",
		Mode:   "async",
	}
}

// R30-01: explicit function ACLs must take effect in Govern. Alice (operator)
// has function:invoke globally (seeded by seedGovernAdmin), but the explicit
// permission rule for player.cleanup only allows auditor — Govern previously ran
// only EnforceFunctionPolicy (default medium policy has no role restriction and
// Casbin function:invoke passes) and never called CheckInvokePermission, so the
// operator was allowed. Now it is denied with 403 (zero dispatch).
func TestGovern_ExplicitFunctionAclDenied(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "alice", "operator")
	// Explicit function permission rule: only auditor may invoke player.cleanup (operator denied).
	require.NoError(t, db.Create(&model.FunctionPermission{
		FunctionID: "player.cleanup",
		GameID:     "test-game",
		Env:        "test-env",
		Resource:   "function",
		Actions:    model.JSON([]byte(`["invoke"]`)),
		Roles:      model.JSON([]byte(`["auditor"]`)),
	}).Error)

	// Both human and automation must be denied by the ACL (R30-01: both were
	// previously allowed without approval — the default medium policy has no
	// role restriction).
	for _, sub := range []Subject{
		{Kind: SubjectHuman},
		{Kind: SubjectAutomation, ActorUsername: "alice"},
	} {
		ctx := humanCtx("alice")
		if sub.Kind == SubjectAutomation {
			ctx = context.Background()
		}
		_, err := Govern(ctx, svcCtx, governReq(), sub)
		require.Error(t, err, "subject %s must be denied by explicit function ACL", sub.Kind)
		var codeErr *errorx.CodeError
		require.ErrorAs(t, err, &codeErr)
		assert.Equal(t, 403, codeErr.Code)
		assert.Contains(t, err.Error(), "无权调用该函数")
	}
}

// Positive control: an explicit ACL rule including operator passes — the new
// check must not over-reject. The operator also satisfies the default medium
// policy AllowedRoles (=operator).
func TestGovern_ExplicitFunctionAclAllowed(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "alice", "operator")
	require.NoError(t, db.Create(&model.FunctionPermission{
		FunctionID: "player.cleanup",
		GameID:     "test-game",
		Env:        "test-env",
		Resource:   "function",
		Actions:    model.JSON([]byte(`["invoke"]`)),
		Roles:      model.JSON([]byte(`["operator"]`)),
	}).Error)

	res, err := Govern(humanCtx("alice"), svcCtx, governReq(), Subject{Kind: SubjectHuman})
	require.NoError(t, err)
	require.NotNil(t, res.Admin)
	assert.Equal(t, "alice", res.Admin.Username)
	assert.False(t, res.ApprovalRequired)
}

// Disabled interception: automation is denied through the same chain as human (409 function_disabled).
func TestGovern_DisabledFunctionDenied(t *testing.T) {
	for _, sub := range []Subject{
		{Kind: SubjectHuman},
		{Kind: SubjectAutomation, ActorUsername: "alice"},
	} {
		svcCtx, _ := setupGovernSvc(t)
		require.NoError(t, svcCtx.FunctionModel.Create(context.Background(), &model.Function{
			FunctionID: "player.cleanup", GameID: "test-game", Status: model.StatusDisabled,
		}))

		ctx := humanCtx("alice")
		if sub.Kind == SubjectAutomation {
			ctx = context.Background()
		}
		_, err := Govern(ctx, svcCtx, governReq(), sub)
		require.Error(t, err)
		var codeErr *errorx.CodeError
		require.ErrorAs(t, err, &codeErr)
		assert.Equal(t, 409, codeErr.Code)
		assert.Equal(t, "function_disabled", codeErr.ErrorCode())
	}
}

// Assignment gate: with assignments present for the scope, an unassigned function yields 403 function_not_assigned.
func TestGovern_UnassignedFunctionDenied(t *testing.T) {
	svcCtx, _ := setupGovernSvc(t)
	path := filepath.Join(t.TempDir(), "assignments.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"test-game|test-env":["player.ban"]}`), 0o644))
	svcCtx.Config.Registry.AssignmentsPath = path

	_, err := Govern(humanCtx("alice"), svcCtx, governReq(), Subject{Kind: SubjectHuman})
	require.Error(t, err)
	var codeErr *errorx.CodeError
	require.ErrorAs(t, err, &codeErr)
	assert.Equal(t, 403, codeErr.Code)
	assert.Equal(t, "function_not_assigned", codeErr.ErrorCode())
}

// Reject automation subjects without an actor (a schedule row with no creator is an incomplete definition).
func TestGovern_AutomationWithoutActorRejected(t *testing.T) {
	svcCtx, _ := setupGovernSvc(t)
	_, err := Govern(context.Background(), svcCtx, governReq(), Subject{Kind: SubjectAutomation})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "actor")
}

// Automation subjects reload their current authorization every time: ctx only
// carries scheduling context (no username), so Govern derives a governance ctx
// from ActorUsername and loads that subject's current admin/roles.
func TestGovern_AutomationActorLoadsCurrentRoles(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "alice", "operator")

	// ctx.Background() simulates the scheduling loop: no auth middleware, only scheduling metadata.
	res, err := Govern(context.Background(), svcCtx, governReq(), Subject{
		Kind: SubjectAutomation, ActorUsername: "alice",
	})
	require.NoError(t, err)
	require.NotNil(t, res.Admin)
	assert.Equal(t, "alice", res.Admin.Username)
	assert.Equal(t, []string{"operator"}, res.RoleNames)
	assert.False(t, res.ApprovalRequired)
}

// Revoked actors cannot keep dispatching: when the actor is deleted (or never
// existed), each trigger fails to reload and is denied instead of reusing the
// actor string recorded at creation time.
func TestGovern_AutomationRevokedActorDenied(t *testing.T) {
	svcCtx, _ := setupGovernSvc(t)
	// ghost has no admin row: Govern must fail closed and never return a pass
	// with ApprovalRequired=false that would let the caller dispatch raw.
	_, err := Govern(context.Background(), svcCtx, governReq(), Subject{
		Kind: SubjectAutomation, ActorUsername: "ghost",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "管理员")
}

// Policy approval: a high-risk function (contract risk=high → default high
// policy RequireApproval) with an admin subject (HasAdminRole bypasses
// AllowedRoles) creates an approval and does not dispatch.
func TestGovern_PolicyApprovalRequired(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "boss", "admin")
	require.NoError(t, db.Create(&model.FunctionContract{
		GameID: "test-game", Env: "test-env", FunctionID: "player.cleanup",
		Version: "1.0.0", Enabled: true, Risk: dbenum.RiskHigh,
	}).Error)

	res, err := Govern(humanCtx("boss"), svcCtx, governReq(), Subject{Kind: SubjectHuman})
	require.NoError(t, err)
	assert.True(t, res.ApprovalRequired)
	assert.NotEmpty(t, res.ApprovalID)
	assert.Equal(t, "single_admin", res.ApprovalWorkflow)
	// The approval record is persisted (the creator is the subject).
	stored, err := svcCtx.ApprovalsStore.Get(res.ApprovalID)
	require.NoError(t, err)
	require.NotNil(t, stored)
	assert.Equal(t, "boss", stored.Actor)
}

// Input contract: the descriptor requires playerId; a missing field is rejected with 400 before dispatch.
func TestGovern_InputContractValidation(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "alice", "operator")
	require.NoError(t, db.Create(&model.FunctionDescriptor{
		FunctionID: "player.cleanup",
		Version:    "1.0.0",
		Input: datatypes.JSONMap{
			"type":     "object",
			"required": []interface{}{"playerId"},
			"properties": map[string]interface{}{
				"playerId": map[string]interface{}{"type": "string"},
			},
		},
	}).Error)

	req := governReq()
	req.Payload = []byte(`{}`)
	_, err := Govern(humanCtx("alice"), svcCtx, req, Subject{Kind: SubjectHuman})
	require.Error(t, err)
	var codeErr *errorx.CodeError
	require.ErrorAs(t, err, &codeErr)
	assert.Equal(t, 400, codeErr.Code)
	assert.Contains(t, err.Error(), "playerId")
}

// Review finding: Govern's gate order was wrong — ValidateInvokeInput used to
// run before subject/policy checks, turning a 403 (permission) into 400 (input
// contract) for unauthorized callers with invalid payloads. Approval policy now
// runs before the input contract (matching the existing Invoke order), so
// unauthorized callers still get 403 and contract details are not leaked.
func TestGovern_PolicyPrecedesInputContract(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	// The viewer role lacks function:invoke → EnforceFunctionPolicy returns 403.
	seedGovernAdmin(t, db, "bob", "viewer")
	require.NoError(t, db.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE name = ?)", "viewer").Error)
	require.NoError(t, db.Create(&model.FunctionDescriptor{
		FunctionID: "player.cleanup",
		Version:    "1.0.0",
		Input: datatypes.JSONMap{
			"type":     "object",
			"required": []interface{}{"playerId"},
			"properties": map[string]interface{}{
				"playerId": map[string]interface{}{"type": "string"},
			},
		},
	}).Error)

	req := governReq()
	req.Payload = []byte(`{}`)
	_, err := Govern(humanCtx("bob"), svcCtx, req, Subject{Kind: SubjectHuman})
	require.Error(t, err)
	var codeErr *errorx.CodeError
	require.ErrorAs(t, err, &codeErr)
	// Unauthorized must be 403 (permission), not 400 (input contract) — policy precedes contract.
	assert.Equal(t, 403, codeErr.Code)
}

// Human subject passes every gate: the operator role satisfies the default
// medium policy (allowedRoles=[operator], no approval), and the subject and
// policy are returned for dispatch/audit.
func TestGovern_HumanPassesAllGates(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "alice", "operator")

	res, err := Govern(humanCtx("alice"), svcCtx, governReq(), Subject{Kind: SubjectHuman})
	require.NoError(t, err)
	assert.False(t, res.ApprovalRequired)
	require.NotNil(t, res.Admin)
	assert.Equal(t, "alice", res.Admin.Username)
	require.NotNil(t, res.FunctionPolicy)
	assert.False(t, res.FunctionPolicy.RequireApproval)
}

// ── ARCH-024: definition-time admission GovernInvocability (schedule Create) ────

// Definition-time disabled check: Create rejects scheduling a disabled function
// (409 function_disabled), using the same gate as invocation time.
func TestGovernInvocability_DisabledFunctionDenied(t *testing.T) {
	svcCtx, _ := setupGovernSvc(t)
	require.NoError(t, svcCtx.FunctionModel.Create(context.Background(), &model.Function{
		FunctionID: "player.cleanup", GameID: "test-game", Status: model.StatusDisabled,
	}))

	_, err := GovernInvocability(context.Background(), svcCtx, governReq())
	require.Error(t, err)
	var codeErr *errorx.CodeError
	require.ErrorAs(t, err, &codeErr)
	assert.Equal(t, 409, codeErr.Code)
	assert.Equal(t, "function_disabled", codeErr.ErrorCode())
}

// Definition-time assignment gate: with assignments present for the scope, an
// unassigned function cannot be scheduled (403 function_not_assigned) — the
// scheduling entry point must not bypass the allowlist.
func TestGovernInvocability_UnassignedFunctionDenied(t *testing.T) {
	svcCtx, _ := setupGovernSvc(t)
	path := filepath.Join(t.TempDir(), "assignments.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"test-game|test-env":["player.ban"]}`), 0o644))
	svcCtx.Config.Registry.AssignmentsPath = path

	_, err := GovernInvocability(context.Background(), svcCtx, governReq())
	require.Error(t, err)
	var codeErr *errorx.CodeError
	require.ErrorAs(t, err, &codeErr)
	assert.Equal(t, 403, codeErr.Code)
	assert.Equal(t, "function_not_assigned", codeErr.ErrorCode())
}

// Definition-time input contract: a payload missing required parameters is
// rejected at Create (not discovered as non-executable only at invocation time).
func TestGovernInvocability_InputContractValidation(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	require.NoError(t, db.Create(&model.FunctionDescriptor{
		FunctionID: "player.cleanup",
		Version:    "1.0.0",
		Input: datatypes.JSONMap{
			"type":     "object",
			"required": []interface{}{"playerId"},
			"properties": map[string]interface{}{
				"playerId": map[string]interface{}{"type": "string"},
			},
		},
	}).Error)

	req := governReq()
	req.Payload = []byte(`{}`)
	_, err := GovernInvocability(context.Background(), svcCtx, req)
	require.Error(t, err)
	var codeErr *errorx.CodeError
	require.ErrorAs(t, err, &codeErr)
	assert.Equal(t, 400, codeErr.Code)
	assert.Contains(t, err.Error(), "playerId")
}

// Definition time loads no subject, runs no policy, and creates no approval: a
// context with no username passes (AdminModel is not needed) and the approvals
// store stays empty — approvals happen at execution time, and Create must not
// generate approval noise. High-risk functions (risk=high requiring approval)
// also pass at definition time; approval is enforced per trigger.
func TestGovernInvocability_NoSubjectNoApproval(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	require.NoError(t, db.Create(&model.FunctionContract{
		GameID: "test-game", Env: "test-env", FunctionID: "player.cleanup",
		Version: "1.0.0", Enabled: true, Risk: dbenum.RiskHigh,
	}).Error)

	// context.Background() has no username, which would fail subject loading — the definition-time chain never reaches it.
	res, err := GovernInvocability(context.Background(), svcCtx, governReq())
	require.NoError(t, err)
	assert.False(t, res.ApprovalRequired)
	require.Nil(t, res.Admin)
	_, total, err := svcCtx.ApprovalsStore.List(approvals.Filter{}, approvals.Page{Page: 1, Size: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "定义期不得创建审批记录")
}

// ── ARCH-025: policy lookup/init failures must not silently pass ────────────────
// A policy store failure (GetPolicy SQL error) must fail closed — never return
// nil, nil to bypass approval/audit — and must not create an approval record.

// End-to-end check: drop the function_policies table (simulating a store
// failure) → Govern denies with an error, no dispatch and no approval. Previously
// EnforceFunctionPolicy returned nil, nil on this path and let the call through.
func TestGovern_PolicyLookupErrorDenies(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "alice", "operator")
	require.NoError(t, db.Migrator().DropTable(&model.FunctionPolicy{}))

	_, err := Govern(humanCtx("alice"), svcCtx, governReq(), Subject{Kind: SubjectHuman})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "查询函数策略失败")

	_, total, err := svcCtx.ApprovalsStore.List(approvals.Filter{}, approvals.Page{Page: 1, Size: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "策略故障不得静默创建审批/放行")
}

// Unit level: EnforceFunctionPolicy returns an error rather than nil, nil when GetPolicy fails.
func TestEnforceFunctionPolicy_GetPolicyErrorDenies(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	require.NoError(t, db.Migrator().DropTable(&model.FunctionPolicy{}))

	fp, err := EnforceFunctionPolicy(context.Background(), svcCtx, "player.cleanup", "test-game", "test-env", []string{"operator"})
	require.Error(t, err)
	require.Nil(t, fp, "故障时不得返回空政策让调用方视为无限制放行")
	assert.Contains(t, err.Error(), "查询函数策略失败")
}

// R30-02 end-to-end check: drop the function_contracts table (simulating a
// contract-risk source failure) → Govern denies with an error and creates no
// approval. Previously resolvePolicyRisk ignored the read error and fell back to
// medium, silently canceling approval for high contracts; now it fails closed.
func TestGovern_ContractRiskReadErrorDenies(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "alice", "operator")
	require.NoError(t, db.Migrator().DropTable(&model.FunctionContract{}))

	_, err := Govern(humanCtx("alice"), svcCtx, governReq(), Subject{Kind: SubjectHuman})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "查询函数契约风险失败")

	_, total, err := svcCtx.ApprovalsStore.List(approvals.Filter{}, approvals.Page{Page: 1, Size: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "契约风险来源故障不得静默建审批/放行")
}

// ── ARCH-027: explicit denial semantics for input contract read failures ───────
// A contract lookup failure must be distinguished from "old function genuinely
// has no schema": lookup failures fail closed (never a reason to skip
// validation); only a genuine absence of a descriptor permits skipping.

// End-to-end: drop the function_descriptors table (store failure) → Govern denies and creates no approval.
func TestGovern_InputSchemaReadErrorDenies(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "alice", "operator")
	require.NoError(t, db.Migrator().DropTable(&model.FunctionDescriptor{}))

	_, err := Govern(humanCtx("alice"), svcCtx, governReq(), Subject{Kind: SubjectHuman})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "输入契约")

	_, total, err := svcCtx.ApprovalsStore.List(approvals.Filter{}, approvals.Page{Page: 1, Size: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "契约读取故障不得静默放行/建审批")
}

// Unit level: ValidateInvokeInput returns an error rather than nil when ListDescriptors fails.
func TestValidateInvokeInput_SchemaReadErrorDenies(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	require.NoError(t, db.Migrator().DropTable(&model.FunctionDescriptor{}))

	err := ValidateInvokeInput(context.Background(), svcCtx, governReq(), []byte(`{}`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "读取函数输入契约失败")
}

// Version drift: with multiple descriptor versions, validation uses the latest
// (ListDescriptors orders by version DESC, descs[0] is newest). v1 has no
// required fields while v2 requires playerId — only validation against v2 errors,
// proving there is no fallback to an older contract.
func TestValidateInvokeInput_UsesLatestDescriptorVersion(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	require.NoError(t, db.Create(&model.FunctionDescriptor{
		FunctionID: "player.cleanup", Version: "1.0.0",
		Input: datatypes.JSONMap{"type": "object", "properties": map[string]interface{}{}},
	}).Error)
	require.NoError(t, db.Create(&model.FunctionDescriptor{
		FunctionID: "player.cleanup", Version: "2.0.0",
		Input: datatypes.JSONMap{
			"type":     "object",
			"required": []interface{}{"playerId"},
			"properties": map[string]interface{}{
				"playerId": map[string]interface{}{"type": "string"},
			},
		},
	}).Error)

	// Validate against the latest contract (v2): missing playerId must error; using v1 by mistake would not.
	err := ValidateInvokeInput(context.Background(), svcCtx, governReq(), []byte(`{}`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "playerId")
}

// ── ARCH-025: OpenAPI risk source failures must not silently downgrade ──────────
// resolvePolicyRisk classifies errors from RegistryStore.GetOpenAPI: a miss
// (ErrOpenAPINotFound, i.e. undeclared risk) legitimately falls back to medium;
// a clone serialization failure (source failure) propagates and fails closed —
// a declared high must not be treated as undeclared and downgraded to medium.

func TestResolvePolicyRisk_OpenAPINotFoundFallsBack(t *testing.T) {
	svcCtx, _ := setupGovernSvc(t)
	// Unregistered function ID → GetOpenAPI returns ErrOpenAPINotFound.
	risk, err := ResolvePolicyRisk(context.Background(), svcCtx, "never.registered", "g", "prod")
	require.NoError(t, err, "未命中是合法未声明，不得当故障")
	assert.Equal(t, policy.RiskMedium, risk)
}
