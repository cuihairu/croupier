package functioninvoke

// Invoke-chain supplementary tests: missing scope 400, route-semantics pre-interception,
// Govern denial passthrough, approval-pending response (with empty route defaulting to
// lb persisted), approval-create failure closure, automation-subject scope re-check
// rejection, metadata collection and timeoutMs injection arm, audit and execution-trace
// wiring, async dispatch failure arm, plus the ApprovalNotifyRecipients success/failure
// arms and CreateFunctionApproval's notification block (recipient list, blank username
// skip, error fallback).
//
// Honest skips: the PermissionIDsFromRoles error arm of govern — a real DB query cannot
// inject a failure without breaking the preceding gates (a closed DB would blow up
// LoadCurrentAdmin first); the resolvePolicyRisk GetOpenAPI clone serialization failure
// arm — the store's internal copy path has no external injection seam.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/core/transport"
	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/approvals"
	"github.com/cuihairu/croupier/internal/platform/executionlog"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/policy"
	"github.com/cuihairu/croupier/internal/service/notify"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// failingApprovalStore rejects only Create (the embedded interface's other methods are untouched).
type failingApprovalStore struct {
	approvals.Store
}

func (f failingApprovalStore) Create(*approvals.Approval) (*approvals.Approval, error) {
	return nil, errors.New("store down")
}

func TestInvokeRequiresGameScope(t *testing.T) {
	_, err := Invoke(context.Background(), nil, &Request{ID: "demo.echo"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "scope 缺失")
}

func TestInvokeRejectsInvalidRouteBeforeGovern(t *testing.T) {
	svcCtx, _ := setupDispatchSvc(t, nil)
	req := syncReq("demo.echo")
	req.Route = "targeted" // missing target_service_id
	_, err := Invoke(dispatchCtx(), svcCtx, req)
	require.Error(t, err)
	require.Contains(t, err.Error(), "target_service_id")
}

func TestInvokeGovernDeniesDisabledFunction(t *testing.T) {
	svcCtx, _ := setupDispatchSvc(t, nil)
	require.NoError(t, svcCtx.FunctionModel.Create(context.Background(), &model.Function{
		FunctionID: "player.cleanup", GameID: "test-game", Status: model.StatusDisabled,
	}))
	_, err := Invoke(dispatchCtx(), svcCtx, governReq())
	require.Error(t, err)
	require.Contains(t, err.Error(), "函数已禁用")
}

// seedHighRiskContract seeds a high-risk function contract (default high policy RequireApproval).
func seedHighRiskContract(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.Create(&model.FunctionContract{
		GameID: "test-game", Env: "test-env", FunctionID: "player.cleanup",
		Version: "1.0.0", Enabled: true, Risk: dbenum.RiskHigh,
	}).Error)
}

func TestInvokeReturnsApprovalResponse(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "boss", "admin")
	seedHighRiskContract(t, db)
	// high policy has RequireAudit=true: approval creation audits synchronously (AuditApprovalCreated)
	svcCtx.AuditService = audit.NewAuditService(audit.NewInMemoryAuditStore(), nil)

	resp, err := Invoke(svc.WithGameScope(humanCtx("boss"),
		svc.GameScope{GameID: "test-game", Env: "test-env"}), svcCtx, governReq())
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.True(t, resp.ApprovalRequired)
	require.NotEmpty(t, resp.ApprovalID)
	require.Empty(t, resp.TaskId)

	// Empty route defaults to lb on persistence (the approval store must be able to read the route)
	stored, err := svcCtx.ApprovalsStore.Get(resp.ApprovalID)
	require.NoError(t, err)
	require.Equal(t, "lb", stored.Route)
	require.Equal(t, "boss", stored.Actor)
}

func TestInvokeGovernApprovalCreateFailure(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "boss", "admin")
	seedHighRiskContract(t, db)
	svcCtx.ApprovalsStore = failingApprovalStore{}

	_, err := Invoke(svc.WithGameScope(humanCtx("boss"),
		svc.GameScope{GameID: "test-game", Env: "test-env"}), svcCtx, governReq())
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to create approval request")
}

// Automation-subject scope re-check: after the actor's permissions remain but the game
// binding is removed, each re-authorization rejects bare dispatching (revoking the scope
// takes effect immediately).
func TestInvokeAutomationScopeRecheck(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "alice", "operator")
	// Hard-delete the scope binding: CheckGameScope counts via a bare Table query, so soft-deleted rows would still match
	require.NoError(t, db.Unscoped().Where("1 = 1").Delete(&model.AdminGameScope{}).Error)

	_, err := Govern(context.Background(), svcCtx, governReq(),
		Subject{Kind: SubjectAutomation, ActorUsername: "alice"})
	require.Error(t, err)
}

func TestInvokeMetadataAndTimeoutArms(t *testing.T) {
	caller := &stubCaller{invokePayload: []byte(`{"ok":1}`)}
	svcCtx, db := setupDispatchSvc(t, map[string]transport.SessionCaller{"a1": caller})
	seedGovernAdmin(t, db, "alice", "operator")
	// targeted routing selects an agent by ProviderID: the registered session must carry provider ownership
	require.NoError(t, svcCtx.RegistryStore.UpsertAgent(&reg.AgentSession{
		AgentID: "a1", GameID: "test-game", Env: "test-env", Addr: "127.0.0.1:9100",
		Functions: map[string]reg.FunctionMeta{"demo.echo": {Enabled: true}},
		Providers: []reg.ProviderSession{{
			ProviderID: "svc-a1", GameID: "test-game", Env: "test-env",
			FunctionIDs: []string{"demo.echo"},
		}},
		ExpireAt: time.Now().Add(5 * time.Minute), LastSeen: time.Now(),
	}))

	req := syncReq("demo.echo")
	req.Route = "targeted"
	req.TargetServiceID = "svc-a1"
	req.HashKey = "player-42" // metadata passthrough
	req.TimeoutMs = 5000      // sync budget injected as timeoutMs
	req.Metadata = map[string]string{
		"":      "dropped", // empty key dropped
		"blank": "   ",     // blank value dropped
		"k1":    "v1",
	}

	resp, err := Invoke(dispatchCtx(), svcCtx, req)
	require.NoError(t, err)
	require.NotNil(t, resp)
	md := resp.ExecutionMetadata
	require.Equal(t, "v1", md["k1"])
	require.Equal(t, "5000", md["timeoutMs"])
	require.Equal(t, "svc-a1", md["targetServiceId"])
	require.Equal(t, "player-42", md["hashKey"])
	require.Equal(t, "test-game", md["gameId"])
	require.Equal(t, "alice", md["actor"])
	require.NotContains(t, md, "")
	require.NotContains(t, md, "blank")
}

func TestInvokeAuditAndExecutionLogArms(t *testing.T) {
	caller := &stubCaller{invokePayload: []byte(`{"done":true}`)}
	svcCtx, db := setupDispatchSvc(t, map[string]transport.SessionCaller{"a1": caller})
	seedGovernAdmin(t, db, "alice", "operator")
	registerDispatchAgent(t, svcCtx.RegistryStore, "a1", "demo.echo")
	// Default medium policy has RequireAudit=true: wire up audit and execution-trace writers
	svcCtx.AuditService = audit.NewAuditService(audit.NewInMemoryAuditStore(), nil)
	svcCtx.ExecutionLogWriter = executionlog.NewWriter(db, executionlog.Config{})

	resp, err := Invoke(dispatchCtx(), svcCtx, syncReq("demo.echo"))
	require.NoError(t, err)
	require.NotNil(t, resp.Result)
}

func TestInvokeAsyncDispatchError(t *testing.T) {
	// Empty resolver: no live agent → StartTask fails → error response (empty TaskId)
	svcCtx, db := setupDispatchSvc(t, map[string]transport.SessionCaller{})
	seedGovernAdmin(t, db, "alice", "operator")
	svcCtx.ExecutionLogWriter = executionlog.NewWriter(db, executionlog.Config{})

	req := syncReq("demo.echo")
	req.Mode = "async"
	resp, err := Invoke(dispatchCtx(), svcCtx, req)
	require.Error(t, err)
	require.NotNil(t, resp)
	require.Empty(t, resp.TaskId)
}

func TestApprovalNotifyRecipientsSkipsBlankUsernames(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "bee", "admin")
	// Blank-username admin reuses the same admin role (seedGovernAdmin rebuilds the
	// function:invoke permission every time, so a repeat call would hit the unique constraint)
	var role model.Role
	require.NoError(t, db.Where("name = ?", "admin").First(&role).Error)
	blank := &model.Admin{Username: "", Nickname: "blank", Status: 1}
	require.NoError(t, db.Create(blank).Error)
	require.NoError(t, db.Create(&model.AdminRole{AdminID: blank.ID, RoleID: role.ID}).Error)

	recipients, err := ApprovalNotifyRecipients(context.Background(), svcCtx)
	require.NoError(t, err)
	require.Equal(t, []string{"bee"}, recipients)
}

func TestCreateFunctionApprovalDistinctIDs(t *testing.T) {
	svcCtx, _ := setupGovernSvc(t)
	req := &Request{ID: "player.cleanup", GameID: "test-game", Env: "test-env"}
	seen := make(map[string]bool)
	for range 32 {
		id, err := CreateFunctionApproval(context.Background(), svcCtx, req, []byte(`{}`), nil, &policy.Policy{})
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(id, "func_player.cleanup_"))
		require.False(t, seen[id])
		seen[id] = true
	}
}

func TestCreateFunctionApprovalNotifiesActor(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "bee", "admin")
	svcCtx.NotifyService = notify.New(nil, nil) // no channels: silently skip external dispatch

	req := &Request{ID: "player.cleanup", GameID: "test-game", Env: "test-env"}
	approvalID, err := CreateFunctionApproval(context.Background(), svcCtx, req,
		[]byte(`{}`), &model.Admin{Username: "bee"}, &policy.Policy{})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(approvalID, "func_player.cleanup_"), approvalID)

	stored, err := svcCtx.ApprovalsStore.Get(approvalID)
	require.NoError(t, err)
	require.Equal(t, "lb", stored.Route, "empty route defaults to lb")
}

// AUD-038: the governance policy key is stamped into the approval record's Metadata
// (nil metadata must not panic either), and at approval-processing time the two_person
// two-person rule is enforced at runtime based on it.
func TestCreateFunctionApprovalStampsApprovalPolicy(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "bee", "admin")
	svcCtx.NotifyService = notify.New(nil, nil)

	cases := []struct {
		name     string
		metadata map[string]string
		workflow string
		wantKey  bool
	}{
		{"nil metadata stamped", nil, "two_person", true},
		{"request metadata preserved", map[string]string{"origin": "console"}, "two_person", true},
		{"empty workflow not stamped", nil, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := &Request{ID: "player.cleanup", GameID: "test-game", Env: "test-env", Metadata: tc.metadata}
			approvalID, err := CreateFunctionApproval(context.Background(), svcCtx, req,
				[]byte(`{}`), &model.Admin{Username: "bee"}, &policy.Policy{ApprovalWorkflow: tc.workflow})
			require.NoError(t, err)

			stored, err := svcCtx.ApprovalsStore.Get(approvalID)
			require.NoError(t, err)
			if tc.wantKey {
				require.Equal(t, tc.workflow, stored.Metadata[approvals.ApprovalPolicyMetaKey])
			} else {
				require.NotContains(t, stored.Metadata, approvals.ApprovalPolicyMetaKey)
			}
			if origin, ok := tc.metadata["origin"]; ok {
				require.Equal(t, origin, stored.Metadata["origin"], "请求自带 metadata 不得被策略烙印覆盖丢失")
			}
		})
	}
}

func TestCreateFunctionApprovalNotifyRecipientFailureFallback(t *testing.T) {
	// A recipient-list failure (DB closed) must not block approval creation: recipients fall back to the applicant
	db := setupGovernDB(t)
	adminModel := model.NewAdminModel(db)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	svcCtx := &svc.ServiceContext{
		AdminModel:     adminModel,
		ApprovalsStore: approvals.NewMemStore(),
		NotifyService:  notify.New(nil, nil),
	}
	req := &Request{ID: "player.cleanup"}
	approvalID, err := CreateFunctionApproval(context.Background(), svcCtx, req,
		[]byte(`{}`), &model.Admin{Username: "solo"}, &policy.Policy{})
	require.NoError(t, err)
	require.NotEmpty(t, approvalID)
}

func TestRawJSONFromAnyArms(t *testing.T) {
	require.Nil(t, RawJSONFromAny(nil))

	// []byte branch: valid JSON passes through as-is, plain text is JSON-encoded
	require.JSONEq(t, `{"a":1}`, string(RawJSONFromAny([]byte(`{"a":1}`))))
	require.Equal(t, `"plain text"`, string(RawJSONFromAny([]byte("plain text"))))

	// Non-serializable value → nil fallback
	require.Nil(t, RawJSONFromAny(make(chan int)))
}

func TestPolicyRiskFromContractVocabulary(t *testing.T) {
	for _, pair := range []struct {
		in   string
		want policy.RiskLevel
	}{
		{"safe", policy.RiskLow},
		{"warning", policy.RiskMedium},
		{"high", policy.RiskHigh},
		{"danger", policy.RiskDanger},
		{"", policy.RiskMedium},     // undeclared falls back to medium
		{" HIGH ", policy.RiskHigh}, // case and whitespace normalized
		{"other", policy.RiskMedium},
	} {
		if got := PolicyRiskFromContract(pair.in); got != pair.want {
			t.Fatalf("PolicyRiskFromContract(%q) = %v, want %v", pair.in, got, pair.want)
		}
	}
}

func TestResolvePolicyRiskFromOpenAPIExtension(t *testing.T) {
	svcCtx, _ := setupGovernSvc(t)
	ctx := context.Background()

	// x-risk in openapiOperations is an explicit declaration within this startup (including safe)
	require.NoError(t, svcCtx.RegistryStore.UpsertOpenAPI("demo.echo",
		&openapi3.Operation{Extensions: map[string]interface{}{"x-risk": "safe"}}))
	level, err := ResolvePolicyRisk(ctx, svcCtx, "demo.echo", "test-game", "test-env")
	require.NoError(t, err)
	require.Equal(t, policy.RiskLow, level)

	// OpenAPI records without x-risk are not trusted (safe is indistinguishable from undeclared) → contract/medium
	require.NoError(t, svcCtx.RegistryStore.UpsertOpenAPI("demo.plain", &openapi3.Operation{}))
	level, err = ResolvePolicyRisk(ctx, svcCtx, "demo.plain", "test-game", "test-env")
	require.NoError(t, err)
	require.Equal(t, policy.RiskMedium, level)
}

// seedContractTimeout seeds a contract with a declared sync budget.
func seedContractTimeout(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.Create(&model.FunctionContract{
		GameID: "test-game", Env: "test-env", FunctionID: "demo.echo",
		Version: "1.0.0", Enabled: true, TimeoutMs: 3000,
	}).Error)
}

func TestEffectiveTimeoutMsDeclaredContract(t *testing.T) {
	svcCtx, db := setupDispatchSvc(t, nil)
	seedContractTimeout(t, db)
	req := &Request{ID: "demo.echo", GameID: "test-game", Env: "test-env"}

	declared := DeclaredTimeoutMs(dispatchCtx(), svcCtx, req)
	require.Equal(t, 3000, declared)

	// Explicit and declared values coexist: normalized with min (the declared value is
	// the contract, explicit must not exceed it)
	require.Equal(t, 3000, EffectiveTimeoutMs(dispatchCtx(), svcCtx,
		&Request{ID: "demo.echo", GameID: "test-game", Env: "test-env", TimeoutMs: 5000}))
	require.Equal(t, 1000, EffectiveTimeoutMs(dispatchCtx(), svcCtx,
		&Request{ID: "demo.echo", GameID: "test-game", Env: "test-env", TimeoutMs: 1000}))
	// Declared only / negative explicit value clamped to zero then falls back to declared
	require.Equal(t, 3000, EffectiveTimeoutMs(dispatchCtx(), svcCtx,
		&Request{ID: "demo.echo", GameID: "test-game", Env: "test-env"}))
	require.Equal(t, 3000, EffectiveTimeoutMs(dispatchCtx(), svcCtx,
		&Request{ID: "demo.echo", GameID: "test-game", Env: "test-env", TimeoutMs: -5}))
}

func TestInvokePayloadAndBroadcastResponseNil(t *testing.T) {
	require.Equal(t, "null", string(InvokePayload(nil)))

	resp := BuildBroadcastResponse(nil)
	require.NotNil(t, resp)
	require.NotNil(t, resp.Broadcast)
	require.Equal(t, 0, resp.Broadcast.Total)
}

func TestEnforceFunctionPolicyAllowedRolesArms(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "alice", "operator")
	ctx := humanCtx("alice")

	// DB override: AllowedRoles does not match alice's role → still rejected by the
	// role whitelist after casbin passes (explicit error with the role list)
	require.NoError(t, svcCtx.PolicyManager.SetOverride(ctx, "fn.roles", &policy.Policy{
		RequireAudit: true, AllowedRoles: []string{"auditor"},
	}))
	_, err := EnforceFunctionPolicy(ctx, svcCtx, "fn.roles", "test-game", "test-env",
		[]string{"operator"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "需要角色")

	// Override with an empty whitelist → no role restriction, allowed straight through
	require.NoError(t, svcCtx.PolicyManager.SetOverride(ctx, "fn.open", &policy.Policy{
		RequireAudit: true,
	}))
	p, err := EnforceFunctionPolicy(ctx, svcCtx, "fn.open", "test-game", "test-env",
		[]string{"operator"})
	require.NoError(t, err)
	require.NotNil(t, p)

	// Missing AdminModel → simple role matching fallback: match allows, no match rejects
	// (ServiceContext contains lock fields and must not be copied wholesale; rebuild as needed)
	fallback := &svc.ServiceContext{
		DB:            svcCtx.DB,
		RegistryStore: svcCtx.RegistryStore,
		PolicyManager: svcCtx.PolicyManager,
	}
	require.NoError(t, svcCtx.PolicyManager.SetOverride(ctx, "fn.only-op", &policy.Policy{
		RequireAudit: true, AllowedRoles: []string{"operator"},
	}))
	p, err = EnforceFunctionPolicy(ctx, fallback, "fn.only-op", "test-game", "test-env",
		[]string{"operator"})
	require.NoError(t, err)
	require.NotNil(t, p)

	_, err = EnforceFunctionPolicy(ctx, fallback, "fn.only-op", "test-game", "test-env",
		[]string{"ghost"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "无权调用该函数")
}

// Subject loading failure on the casbin path (ctx has no username) → the permission
// check fails early and is closed out.
func TestEnforceFunctionPolicySubjectLoadFailure(t *testing.T) {
	svcCtx, db := setupGovernSvc(t)
	seedGovernAdmin(t, db, "alice", "operator")
	require.NoError(t, svcCtx.PolicyManager.SetOverride(context.Background(), "fn.op",
		&policy.Policy{RequireAudit: true, AllowedRoles: []string{"operator"}}))

	_, err := EnforceFunctionPolicy(context.Background(), svcCtx, "fn.op",
		"test-game", "test-env", []string{"operator"})
	require.Error(t, err)
}

func TestValidateInvokeInputNilGuards(t *testing.T) {
	req := &Request{ID: "demo.echo"}
	require.NoError(t, ValidateInvokeInput(context.Background(), nil, req, []byte(`{}`)))

	svcCtx, _ := setupDispatchSvc(t, nil)
	svcCtx.FunctionModel = nil
	require.NoError(t, ValidateInvokeInput(context.Background(), svcCtx, req, []byte(`{}`)))

	// FunctionModel present but functionID empty → no contract to look up, allowed
	fullSvc, _ := setupDispatchSvc(t, nil)
	require.NoError(t, ValidateInvokeInput(context.Background(), fullSvc, &Request{}, []byte(`{}`)))
}

func TestInvokeBroadcastPartialFailure(t *testing.T) {
	okCaller := &stubCaller{invokePayload: []byte(`{"from":"a1"}`)}
	badCaller := &stubCaller{err: context.DeadlineExceeded}
	svcCtx, db := setupDispatchSvc(t, map[string]transport.SessionCaller{
		"a1": okCaller,
		"a2": badCaller,
	})
	seedGovernAdmin(t, db, "alice", "operator")
	registerDispatchAgent(t, svcCtx.RegistryStore, "a1", "demo.echo")
	registerDispatchAgent(t, svcCtx.RegistryStore, "a2", "demo.echo")

	req := syncReq("demo.echo")
	req.Route = "broadcast"
	resp, err := Invoke(dispatchCtx(), svcCtx, req)
	require.NoError(t, err)
	require.NotNil(t, resp.Broadcast)
	require.Equal(t, 1, resp.Broadcast.Success)
	require.Equal(t, 1, resp.Broadcast.Failure)
	require.NotEmpty(t, resp.Broadcast.Results[1].Error)
}
