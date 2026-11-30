package functioninvoke

import (
	"context"
	"fmt"
	"strings"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/logic/assignment"
	"github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/policy"
	"github.com/cuihairu/croupier/internal/svc"
)

// SubjectKind distinguishes the subject form for execution admission (ARCH-024).
type SubjectKind string

const (
	// SubjectHuman is for interactive entry points (HTTP /tasks Start / manual
	// scheduling / page execution): the subject is resolved from ctx middleware
	// (username is injected by the authentication middleware).
	SubjectHuman SubjectKind = "human"
	// SubjectAutomation is for automated entry points (cron-triggered schedules):
	// the subject is determined by the creator (Actor) carried in the schedule
	// definition, and re-authorized as that creator on every trigger — after
	// revocation, dispatching does not continue.
	SubjectAutomation SubjectKind = "automation"
)

// Subject is the explicit subject for execution admission (R01: the actor string
// in a schedule does not equal re-authorization on every trigger; the automation
// subject must be explicitly defined and reloaded each time).
type Subject struct {
	Kind          SubjectKind
	ActorUsername string // SubjectAutomation: schedule creator username (empty = reject)
}

// GovernResult is the admission decision result from Govern: on approval it
// carries the subject, roles, and effective policy needed for subsequent
// dispatch/audit; when ApprovalRequired=true the caller should enter the approval
// flow instead of dispatching.
type GovernResult struct {
	Admin            *model.Admin
	Roles            []model.Role
	RoleNames        []string
	FunctionPolicy   *policy.Policy
	ApprovalRequired bool
	ApprovalID       string
	ApprovalWorkflow string
}

// governPhase divides the phases of the admission chain (ARCH-024: all entry
// points reuse the same set of gates, differing only in the depth of
// authorization/approval at the tail).
type governPhase int

const (
	// phaseFull is the full chain: subject + policy approval + approval creation
	// (execution entry points such as Invoke / Start / manual scheduling /
	// automated triggers).
	phaseFull governPhase = iota
	// phaseInvocability only validates that "the function is invocable":
	// disabled/assignment/input contract, without loading the subject, running
	// policy, or creating approvals (the schedule Create definition-time entry).
	// Authorization and policy approval are handled by re-authorization on every
	// trigger; definition time performs no execution authorization.
	phaseInvocability
)

// Govern is the execution admission chain shared by tasks/schedules/pages/HTTP
// (ARCH-024): disable interception → assignment gate → subject loading → function
// permission/policy approval → input contract → approval decision.
// It matches the inline gate order of functioninvoke.Invoke (behavior preserved),
// but does not dispatch, audit, or write execution traces — those are the caller's
// responsibility (Invoke / task.Start / schedule Manager).
//
// Gate order (aligned item by item with the existing Invoke order):
//  1. EnsureFunctionEnabled     — functions disabled from the dashboard do not run (E2);
//  2. EnsureFunctionAssigned    — scope assignment whitelist (BUG-032);
//  3. LoadCurrentAdmin          — subject loading (admin+roles);
//  4. PermissionIDsFromRoles    — permission loading error surface preserved;
//  5. CheckInvokePermission     — explicit function ACL (R30-01: per-function rule
//     FunctionActionAllowed + function:invoke fallback, same semantics as /tasks Start,
//     rejected before approval creation);
//  6. EnforceFunctionPolicy     — policy approval (approvedContinuation /
//     pageSnapshotGoverned skip the second approval, same as Invoke);
//  7. ValidateInvokeInput       — input contract (missing required params → 400);
//  8. CreateFunctionApproval    — creates an approval and does not dispatch when RequireApproval.
//
// The env scope (RequireGameEnvScope) is intentionally not part of the full chain:
// HTTP entry points are pre-authorized by the auth middleware's CurrentScope, and
// /tasks Start is covered by the service's own RequireGameEnvScope; both are handled
// independently per entry point, and Govern does not lock again to avoid double reads
// and test-surface drift. Only SubjectAutomation adds a creator scope re-check
// (re-authorization on every trigger; after revocation, no more bare dispatching).
//
// Subject semantics:
//   - SubjectHuman: admin/roles are resolved from ctx (auth middleware) and passed through as-is;
//   - SubjectAutomation: derives a governance ctx from ActorUsername (same as
//     stale-heal's context.WithValue(ctx, "username", actor)), reloading that
//     subject's current roles and permissions on every call — revocations/role
//     changes take effect immediately rather than keeping the creation-time actor string.
func Govern(ctx context.Context, svcCtx *svc.ServiceContext, req *Request, sub Subject) (*GovernResult, error) {
	return govern(ctx, svcCtx, req, sub, phaseFull)
}

// GovernInvocability is the definition-time validation for schedule Create
// (disabled/assignment/input contract only): it validates "the function is
// currently invocable", does not load the subject, run policy approval, or create
// approval records. Authorization and policy approval are handled by re-authorization
// on every trigger — definition time performs no execution authorization and will not
// pollute the approval queue (approvals are an execution-time action).
func GovernInvocability(ctx context.Context, svcCtx *svc.ServiceContext, req *Request) (*GovernResult, error) {
	return govern(ctx, svcCtx, req, Subject{}, phaseInvocability)
}

func govern(ctx context.Context, svcCtx *svc.ServiceContext, req *Request, sub Subject, phase governPhase) (*GovernResult, error) {
	// 1. Governance ctx: automation subjects are injected as the creator (precedent: page/stale_heal.go:106).
	gctx := ctx
	if phase == phaseFull && sub.Kind == SubjectAutomation {
		actor := strings.TrimSpace(sub.ActorUsername)
		if actor == "" {
			return nil, errorx.NewBadRequest("automation subject requires an actor")
		}
		gctx = context.WithValue(ctx, "username", actor)
	}

	functionID := strings.TrimSpace(req.ID)
	gameID := strings.TrimSpace(req.GameID)
	env := strings.TrimSpace(req.Env)

	// 2. Disable interception (E2): a rejected call is not an execution and produces no failed execution record.
	if err := utils.EnsureFunctionEnabled(gctx, svcCtx, functionID); err != nil {
		return nil, err
	}
	// 3. Assignment gate (BUG-032).
	if err := assignment.EnsureFunctionAssigned(gctx, svcCtx, functionID, gameID, env); err != nil {
		return nil, err
	}

	if phase == phaseInvocability {
		payload := InvokePayload(req)
		if err := ValidateInvokeInput(gctx, svcCtx, req, payload); err != nil {
			return nil, err
		}
		return &GovernResult{}, nil
	}

	// 4. Subject loading.
	admin, roles, err := utils.LoadCurrentAdmin(gctx, svcCtx)
	if err != nil {
		return nil, err
	}
	permIDs, err := utils.PermissionIDsFromRoles(gctx, svcCtx, roles)
	if err != nil {
		return nil, err
	}
	roleNames := utils.RoleNamesFromModels(roles)

	// 5. Explicit function ACL (R30-01): Govern previously only ran policy approval
	// (EnforceFunctionPolicy's RequireAnyPermission(function:invoke) + AllowedRoles)
	// and never called CheckInvokePermission — explicit function-level permission
	// rules (FunctionModel.ListPermissions → FunctionActionAllowed, e.g. "only auditor
	// may invoke player.cleanup") never took effect on normal/manual/automated entry
	// points, drifting from /tasks Start's explicit ACL check. It is now unified here:
	// all entry points use the same chain, and an ACL rejection means zero dispatch,
	// before approval creation (no approval noise).
	if err := utils.CheckInvokePermission(gctx, svcCtx, roleNames, permIDs, functionID, gameID, env); err != nil {
		return nil, err
	}

	// Automation subjects get an extra scope re-check (intentionally outside the
	// full chain, see the gate order at the top): on every trigger, re-check the
	// creator's current permissions for game/env access; after revocation, no further
	// dispatch. Human subjects are covered by the entry middleware/service.
	if sub.Kind == SubjectAutomation {
		if err := utils.RequireGameEnvScope(gctx, svcCtx, admin.ID, roleNames, gameID, env); err != nil {
			return nil, err
		}
	}

	// 6. Function permission/policy approval (skips the second approval for
	// approved continuations and page-snapshot governance, same as Invoke).
	var functionPolicy *policy.Policy
	if svcCtx.PolicyManager != nil && !IsApprovedContinuation(req.Metadata) && !IsPageSnapshotGoverned(req.Metadata) {
		functionPolicy, err = EnforceFunctionPolicy(gctx, svcCtx, functionID, gameID, env, roleNames)
		if err != nil {
			return nil, err
		}
	}

	// 7. Input contract (validated after disabled/assignment and before dispatch; missing required params → 400).
	payload := InvokePayload(req)
	if err := ValidateInvokeInput(gctx, svcCtx, req, payload); err != nil {
		return nil, err
	}

	// 8. Approval decision: when RequireApproval is set, create the approval request and return pending (no dispatch).
	if functionPolicy != nil && functionPolicy.RequireApproval && svcCtx.ApprovalsStore != nil {
		approvalID, err := CreateFunctionApproval(gctx, svcCtx, req, payload, admin, functionPolicy)
		if err != nil {
			return nil, fmt.Errorf("failed to create approval request: %w", err)
		}
		if svcCtx.AuditService != nil && functionPolicy.RequireAudit {
			AuditApprovalCreated(gctx, svcCtx, functionID, admin, roleNames, approvalID, functionPolicy)
		}
		return &GovernResult{
			Admin:            admin,
			Roles:            roles,
			RoleNames:        roleNames,
			FunctionPolicy:   functionPolicy,
			ApprovalRequired: true,
			ApprovalID:       approvalID,
			ApprovalWorkflow: functionPolicy.ApprovalWorkflow,
		}, nil
	}

	return &GovernResult{
		Admin:          admin,
		Roles:          roles,
		RoleNames:      roleNames,
		FunctionPolicy: functionPolicy,
	}, nil
}
