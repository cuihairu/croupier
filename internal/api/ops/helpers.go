package ops

import (
	"context"
	"fmt"
	"strings"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/svc"
)

// recordOpsAudit persists an ops audit event (node drain/restart, maintenance
// changes, ...) to the audit_records table via the AuditService. This
// replaces the legacy in-memory OpsStateStore audit trail, which was lost on
// every restart.
func recordOpsAudit(ctx context.Context, svcCtx *svc.ServiceContext, eventType audit.AuditEventType, target, outcome string, details map[string]interface{}) {
	if svcCtx == nil || svcCtx.AuditService == nil {
		return
	}
	actor := "system"
	if username, err := utils.CurrentUsername(ctx); err == nil && strings.TrimSpace(username) != "" {
		actor = strings.TrimSpace(username)
	}
	_, err := svcCtx.AuditService.Log(ctx, eventType,
		audit.WithActorID(actor, "user", actor),
		audit.WithResourceID("node", strings.TrimSpace(target)),
		audit.WithDetails(details),
		audit.WithOutcome(outcome, ""),
	)
	if err != nil {
		svcCtx.AuditService.ReportWriteGap(ctx, eventType, err)
	}
}

// enforceRequestScope compares the gameId/env carried by the request body
// against the authenticated scope. It returns 403 when a non-empty request
// scope conflicts with the authenticated scope (scope-restricted users must
// not submit to out-of-scope games/environments); an empty authenticated
// scope (platform-level) imposes no restriction.
func enforceRequestScope(ctx context.Context, gameID, env string) error {
	scope := svc.GameScopeFromContext(ctx)
	if scope.GameID != "" && gameID != "" && gameID != scope.GameID {
		return errorx.NewForbiddenWithCode("scope_mismatch",
			fmt.Sprintf("game %q not in authenticated scope %q", gameID, scope.GameID), nil)
	}
	if scope.Env != "" && env != "" && env != scope.Env {
		return errorx.NewForbiddenWithCode("scope_mismatch",
			fmt.Sprintf("env %q not in authenticated scope %q", env, scope.Env), nil)
	}
	return nil
}

// safeObjectPathPart validates that an object key / local path fragment
// carries no path separators or traversal sequences. role/name/version take
// part in assembling deploy object keys and agent staging paths, so '/',
// '\\', ".." and empty values must be rejected to prevent arbitrary path
// writes / object key escapes.
func safeObjectPathPart(value string) (string, error) {
	v := strings.TrimSpace(value)
	if v == "" {
		return "", fmt.Errorf("must not be empty")
	}
	if strings.ContainsAny(v, "/\\") || v == "." || v == ".." || strings.Contains(v, "..") {
		return "", fmt.Errorf("must not contain path separators or traversal: %q", value)
	}
	return v, nil
}
