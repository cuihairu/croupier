package assignment

import (
	"context"
	"strings"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/svc"
)

// EnsureFunctionAssigned implements the assignment gate (OPEN-ISSUES #36 / BUG-032):
//   - scope (gameID|env) has no assignment record → open by default (backward compatible:
//     deployments without configured assignments behave exactly as before the gate shipped;
//     the existing invoke cases are an implicit regression suite)
//   - a record exists → allowlist: the function must be in the list, otherwise 403
//     function_not_assigned ("function has not been granted execution permission"); an
//     empty list is the empty allowlist (deny all), and saving an emptied list makes
//     Update delete the record and return to the open-by-default state
//
// Symmetric with EnsureFunctionEnabled (functionInvoke / task Start dual entry points):
// rejection happens before telemetry/audit — a rejected call is not an execution and does
// not pollute the execution trail. File read failures are passed through as errors (same
// truth table as List: a corrupted assignments.json makes the page equally unusable), never
// a silent fail-open. Boundary: the gate covers the dashboard HTTP call path; SDK/agent
// TCP direct connections do not pass through this gate (transport-level auth is independent).
// Scope matching is case-insensitive (consistent with filterAssignments); function IDs are
// matched exactly (registry identifiers are case-sensitive).
//
// ARCH-019: the gate sank from internal/api/assignment into the domain package
// internal/logic/assignment; the execution chain (functioninvoke) no longer imports
// internal/api and depends only on the domain package. Truth reading reuses this package's
// LoadAllAssignments.
func EnsureFunctionAssigned(ctx context.Context, svcCtx *svc.ServiceContext, functionID, gameID, env string) error {
	if svcCtx == nil {
		return nil
	}
	assignments, err := LoadAllAssignments(svcCtx)
	if err != nil {
		return err
	}
	functions, ok := lookupScopeList(assignments, gameID, env)
	if !ok {
		return nil // no assignment record: open by default
	}
	fnID := strings.TrimSpace(functionID)
	for _, fn := range functions {
		if strings.TrimSpace(fn) == fnID {
			return nil
		}
	}
	return errorx.NewForbiddenWithCode(
		"function_not_assigned",
		"函数未开放执行权限：当前游戏/环境未分配该函数（可在「函数分配」页添加）",
		map[string]any{"functionId": fnID, "gameId": gameID, "env": env},
	)
}

// lookupScopeList matches both segments of the scope key with EqualFold and returns the list and true on a hit.
func lookupScopeList(assignments map[string][]string, gameID, env string) ([]string, bool) {
	for key, functions := range assignments {
		g, e := splitAssignmentKey(key)
		if strings.EqualFold(g, strings.TrimSpace(gameID)) && strings.EqualFold(e, strings.TrimSpace(env)) {
			return functions, true
		}
	}
	return nil, false
}
