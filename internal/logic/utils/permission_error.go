package utils

import (
	"strings"

	"github.com/cuihairu/croupier/internal/common/errorx"
)

// NewPermissionDenied builds a stable 403 permission_denied error with
// machine-readable details (required permissions / resource scope) so the
// renderer can surface the concrete reason instead of only the HTTP status.
func NewPermissionDenied(message string, details map[string]any) *errorx.CodeError {
	return errorx.NewForbiddenWithCode("permission_denied", message, details)
}

// requiredPermissions builds the shared required-permission detail payload.
// Super-admin wildcards (admin:all / *) are an implicit fallback of the existing
// authorization model, not concrete permissions an operator can request; listing them in required would mislead the renderer into saying "admin:all is needed", so they are filtered out;
// the rest follow the colon permission-code convention and are kept so the frontend surfaces "missing permission: <specific>".
func requiredPermissions(required ...string) map[string]any {
	values := make([]string, 0, len(required))
	seen := make(map[string]struct{}, len(required))
	for _, value := range required {
		trimmed := strings.TrimSpace(value)
		key := strings.ToLower(trimmed)
		if key == "" || key == "admin:all" || key == "*" {
			continue
		}
		if !strings.Contains(key, ":") {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		values = append(values, trimmed)
	}
	if len(values) == 0 {
		return nil
	}
	return map[string]any{"required": values}
}
