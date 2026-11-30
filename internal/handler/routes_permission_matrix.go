package handler

import (
	"net/http"

	"github.com/cuihairu/croupier/internal/common/response"
	logicutils "github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
)

// domainPermissionRule is one row of the AUD-042 admin domain -> permission matrix: the
// least-privilege permissions required on the admin side under a path prefix (including the
// /api/v1 base), split into read/write by HTTP verb (any match passes). Empty read means the
// prefix only gates writes (e.g. /messages/broadcast); empty write means only reads are gated.
type domainPermissionRule struct {
	prefix string   // route prefix including /api/v1 base; longest match wins
	read   []string // any GET/HEAD/OPTIONS match passes
	write  []string // any POST/PUT/PATCH/DELETE match passes
}

// managementPermissionMatrix is the admin domain -> permission matrix (AUD-042). Entries cover
// only the admin side; self-service/user-facing endpoints under the same prefixes (e.g.
// /announcements/active, /messages/stream) are excluded and keep existing JWT auth without a
// second matrix gate. Matrix permission codes must exist in the configs/permissions.json catalog
// (aligned with the RBAC page, enforced by TestManagementPermissionMatrix_CatalogAligned).
//
// Domains already gated at the service layer (backup, storage, admin, role, page, etc.) are not
// listed, to avoid conflicting double-gate semantics on the same endpoints.
var managementPermissionMatrix = []domainPermissionRule{
	{prefix: "/api/v1/providers",
		read: []string{"admin:all", "providers:read"}, write: []string{"admin:all", "providers:write"}},
	{prefix: "/api/v1/cicd",
		read: []string{"admin:all", "cicd:read"}, write: []string{"admin:all", "cicd:write"}},
	{prefix: "/api/v1/incident-categories",
		read: []string{"admin:all", "incidents:read"}, write: []string{"admin:all", "incidents:write"}},
	{prefix: "/api/v1/incident-reports",
		read: []string{"admin:all", "incidents:read"}, write: []string{"admin:all", "incidents:write"}},
	{prefix: "/api/v1/incidents",
		read: []string{"admin:all", "incidents:read"}, write: []string{"admin:all", "incidents:write"}},
	{prefix: "/api/v1/configs",
		read: []string{"admin:all", "configs:read"}, write: []string{"admin:all", "configs:write"}},
	{prefix: "/api/v1/config-explorer",
		read: []string{"admin:all", "configs:read"}, write: []string{"admin:all", "configs:write"}},
	{prefix: "/api/v1/tools",
		read: []string{"admin:all", "tools:read"}, write: []string{"admin:all", "tools:write"}},
	{prefix: "/api/v1/admin/announcements",
		read: []string{"admin:all", "announcements:read"}, write: []string{"admin:all", "announcements:write"}},
	{prefix: "/api/v1/certificates",
		read:  []string{"admin:all", "certificates:read", "certificates:manage"},
		write: []string{"admin:all", "certificates:write", "certificates:manage"}},
	{prefix: "/api/v1/rate-limits",
		read: []string{"admin:all", "rate_limits:read"}, write: []string{"admin:all", "rate_limits:write"}},
	{prefix: "/api/v1/schemas",
		read: []string{"admin:all", "schemas:read"}, write: []string{"admin:all", "schemas:write"}},
	// /messages is the admin self-service message surface (own inbox/read status/SSE stream);
	// only broadcast is an admin operation, so only /messages/broadcast writes are gated; reads stay JWT.
	{prefix: "/api/v1/messages/broadcast",
		write: []string{"admin:all", "messages:write"}},
	{prefix: "/api/v1/faqs",
		read: []string{"admin:all", "faqs:read"}, write: []string{"admin:all", "faqs:write"}},
	{prefix: "/api/v1/tickets",
		read: []string{"admin:all", "tickets:read"}, write: []string{"admin:all", "tickets:write"}},
	{prefix: "/api/v1/players",
		read: []string{"admin:all", "players:read"}, write: []string{"admin:all", "players:write"}},
	{prefix: "/api/v1/tasks",
		read: []string{"admin:all", "tasks:read"}, write: []string{"admin:all", "tasks:write"}},
	{prefix: "/api/v1/schedules",
		read: []string{"admin:all", "schedules:read"}, write: []string{"admin:all", "schedules:write"}},
}

// matchPermissionMatrixRule returns the longest-prefix matching admin domain rule, or nil.
// Prefix boundaries apply (/api/v1/providers does not match /api/v1/providersX).
func matchPermissionMatrixRule(routePath string) *domainPermissionRule {
	best := -1
	var matched *domainPermissionRule
	for i := range managementPermissionMatrix {
		rule := &managementPermissionMatrix[i]
		if !prefixMatch(routePath, rule.prefix) {
			continue
		}
		if len(rule.prefix) > best {
			best = len(rule.prefix)
			matched = rule
		}
	}
	return matched
}

func prefixMatch(path, prefix string) bool {
	if path == prefix {
		return true
	}
	if len(path) > len(prefix) && path[len(prefix)] == '/' {
		return path[:len(prefix)] == prefix
	}
	return false
}

func isReadVerb(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

// permissionMatrixGuard is the AUD-042 admin domain permission matrix middleware: it runs
// after Authority (JWT auth), checks least-privilege permissions by HTTP verb for admin routes
// matching a matrix prefix, and passes through non-matches (including self-service/public/already
// service-layer-gated domains). Failure terminates with 403 permission_denied per the response contract.
func permissionMatrixGuard(serverCtx *svc.ServiceContext) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Restricted machine tokens are already 403'd by path in Authority; skip defensively
		// here and do not send machine identities into the matrix (no admin permissions).
		if _, isMachine := c.Get("machineIdentity"); isMachine {
			c.Next()
			return
		}

		route := c.FullPath()
		if route == "" {
			route = c.Request.URL.Path
		}
		rule := matchPermissionMatrixRule(route)
		if rule == nil {
			c.Next()
			return
		}

		required := rule.write
		message := "无权操作该管理域"
		if isReadVerb(c.Request.Method) {
			required = rule.read
			message = "无权查看该管理域"
		}
		if len(required) == 0 {
			// This prefix gates only the other verb side (e.g. /messages/broadcast gates writes only),
			// the current verb is out of gate scope, so pass through.
			c.Next()
			return
		}

		if _, _, err := logicutils.RequireAnyPermission(
			c.Request.Context(), serverCtx, message, required...,
		); err != nil {
			response.Error(c, err)
			c.Abort()
			return
		}
		c.Next()
	}
}
