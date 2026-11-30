package functioninvoke

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/policy"
	"github.com/cuihairu/croupier/internal/svc"
	"gorm.io/gorm"
)

// PolicyRiskFromContract maps a contract risk word (safe/warning/high/danger)
// into the policy engine's risk vocabulary (low/medium/high/danger). The two
// vocabularies intentionally differ; this is the single seam. Unknown/empty
// values fall back to medium, preserving the historical default.
func PolicyRiskFromContract(risk string) policy.RiskLevel {
	switch strings.ToLower(strings.TrimSpace(risk)) {
	case string(spec.RiskSafe):
		return policy.RiskLow
	case string(spec.RiskWarning):
		return policy.RiskMedium
	case string(spec.RiskHigh):
		return policy.RiskHigh
	case string(spec.RiskDanger):
		return policy.RiskDanger
	default:
		return policy.RiskMedium
	}
}

// resolvePolicyRisk resolves a function's governance risk, in priority order:
//  1. x-risk from the in-memory openapiOperations (converter writes the key
//     x-risk; an earlier bug read x-risk-level, which never matched) — the
//     explicit declaration within this process run, including safe.
//  2. Non-safe risk from the contract row — contract rows are the confluence
//     of OpenAPI upload (x-risk) and registration materialization, so they
//     survive restarts; but the risk column's zero value means safe, which
//     cannot distinguish "declared safe" from "not declared", so a contract
//     row's safe is not trusted and undeclared functions conservatively stay
//     medium (governance can only tighten, never loosen).
//  3. Neither → medium (historical default).
//
// The server-side governance override entry point is PolicyManager's
// per-function DB override (SetOverride); GetPolicy hits the override first,
// and this function only influences the default tier chosen when no override
// exists.
//
// R30-02 (ARCH-025): risk-source failures must not silently downgrade. If
// contract risk read errors were ignored, a high contract would fall back to
// medium and skip approval (bypassing approval/audit). This function
// distinguishes "risk not declared" from "source failure": a missing contract
// row (ErrRecordNotFound) = not declared, and falling back to medium is
// legitimate; any other query error = source failure, propagated upward for
// the governance chain to reject fail-closed (isomorphic to GetPolicy's
// fail-closed handling of query errors). RegistryStore is an in-memory
// lookup, and GetOpenAPI errors come in two kinds: not found
// (registry.ErrOpenAPINotFound, = not declared, legitimate fallback to
// medium) and clone serialization failure (source failure, propagated upward
// fail-closed).
func resolvePolicyRisk(ctx context.Context, svcCtx *svc.ServiceContext, functionID, gameID, env string) (policy.RiskLevel, error) {
	if svcCtx.RegistryStore != nil {
		if op, err := svcCtx.RegistryStore.GetOpenAPI(functionID); err == nil && op != nil {
			if riskVal, ok := op.Extensions["x-risk"].(string); ok && strings.TrimSpace(riskVal) != "" {
				return PolicyRiskFromContract(riskVal), nil
			}
		} else if err != nil && !errors.Is(err, registry.ErrOpenAPINotFound) {
			return policy.RiskMedium, fmt.Errorf("读取函数 OpenAPI 风险失败（fail-closed）: %w", err)
		}
	}
	if svcCtx.DB != nil {
		gameID, env = strings.TrimSpace(gameID), strings.TrimSpace(env)
		if gameID != "" && env != "" {
			contract, err := model.NewFunctionContractModel(svcCtx.DB).
				FindByScopeAndFunctionID(ctx, gameID, env, strings.TrimSpace(functionID))
			if err != nil {
				if !errors.Is(err, gorm.ErrRecordNotFound) {
					return policy.RiskMedium, fmt.Errorf("查询函数契约风险失败（fail-closed）: %w", err)
				}
			} else if contract != nil {
				switch contract.Risk {
				case dbenum.RiskWarning, dbenum.RiskHigh, dbenum.RiskDanger:
					return PolicyRiskFromContract(contract.Risk.String()), nil
				}
			}
		}
	}
	return policy.RiskMedium, nil
}

// ResolvePolicyRisk exposes resolvePolicyRisk to the approve path
// (internal/api/approval step-up gate, OPEN-ISSUES #75): the high-risk
// approval gate must share one risk determination with the invoke path;
// private copies of the resolution logic in other packages are forbidden.
// Source failures propagate upward and callers treat them as fail-closed
// (the step-up gate treats them as high risk requiring second-factor
// verification).
func ResolvePolicyRisk(ctx context.Context, svcCtx *svc.ServiceContext, functionID, gameID, env string) (policy.RiskLevel, error) {
	return resolvePolicyRisk(ctx, svcCtx, functionID, gameID, env)
}

// EnforceFunctionPolicy checks if the user's roles are allowed to invoke the function
// based on the effective policy for that function.
// Returns the effective policy for auditing purposes.
func EnforceFunctionPolicy(ctx context.Context, svcCtx *svc.ServiceContext, functionID, gameID, env string, userRoles []string) (*policy.Policy, error) {
	riskLevel, err := resolvePolicyRisk(ctx, svcCtx, functionID, gameID, env)
	if err != nil {
		// R30-02 (ARCH-025): risk-source failures must not silently downgrade to
		// bypass approval — isomorphic to GetPolicy's fail-closed handling of
		// query errors; propagate upward for the governance chain to reject.
		return nil, err
	}

	// Get effective policy (for approval/audit settings)
	functionPolicy, err := svcCtx.PolicyManager.GetPolicy(ctx, functionID, riskLevel)
	if err != nil {
		// Fail-closed (ARCH-025): policy store/query failures must not silently
		// allow high-risk calls, which would bypass approval and audit.
		// Propagate upward for the governance chain to reject (never return
		// nil, nil).
		return nil, fmt.Errorf("查询函数策略失败（fail-closed）: %w", err)
	}

	// If no role restriction, allow
	if len(functionPolicy.AllowedRoles) == 0 {
		return functionPolicy, nil
	}

	// Admin role bypasses all policy checks
	if utils.HasAdminRole(userRoles) {
		return functionPolicy, nil
	}

	// Use Casbin for unified permission check if AdminModel available
	if svcCtx.AdminModel != nil {
		// Check function:invoke permission via Casbin
		_, _, err := utils.RequireAnyPermission(ctx, svcCtx, "无权调用该函数", "function:invoke")
		if err != nil {
			return nil, err
		}
		// Casbin allows, but also verify against AllowedRoles for function-specific restriction
		// This ensures function-level policies are respected
		admin, _, loadErr := utils.LoadCurrentAdmin(ctx, svcCtx)
		if loadErr == nil {
			adminRoles, roleErr := svcCtx.GetAdminRolesCached(ctx, admin.ID)
			if roleErr == nil {
				roleNames := utils.RoleNamesFromModels(adminRoles)
				if !MatchAnyRole(roleNames, functionPolicy.AllowedRoles) {
					return nil, utils.NewPermissionDenied(
						"无权调用该函数（需要角色: "+strings.Join(functionPolicy.AllowedRoles, ", ")+"）",
						map[string]any{
							"functionId":   functionID,
							"allowedRoles": functionPolicy.AllowedRoles,
						},
					)
				}
			}
		}
		return functionPolicy, nil
	}

	// Fallback: simple role matching (for tests or when AdminModel not available)
	if MatchAnyRole(userRoles, functionPolicy.AllowedRoles) {
		return functionPolicy, nil
	}

	return nil, utils.NewPermissionDenied("无权调用该函数", map[string]any{
		"functionId":   functionID,
		"allowedRoles": functionPolicy.AllowedRoles,
	})
}

// MatchAnyRole checks if userRoles contains any of the allowedRoles (case-insensitive)
func MatchAnyRole(userRoles []string, allowedRoles []string) bool {
	for _, allowed := range allowedRoles {
		for _, role := range userRoles {
			if strings.EqualFold(strings.TrimSpace(role), strings.TrimSpace(allowed)) {
				return true
			}
		}
	}
	return false
}
