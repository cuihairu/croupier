package svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"log/slog"

	objstore "github.com/cuihairu/croupier/internal/platform/objstore"
	"github.com/cuihairu/croupier/internal/platform/settings"
	jwtutil "github.com/cuihairu/croupier/internal/security/jwtutil"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// NewAuthMiddleware creates the auth middleware
func NewAuthMiddleware(svcCtx *ServiceContext) gin.HandlerFunc {
	return NewAuthMiddlewareImpl(svcCtx).Handle
}

// DBHealth is the database health check
type DBHealth struct {
	svcCtx *ServiceContext
}

// NewDBHealth creates the database health check instance
func NewDBHealth(svcCtx *ServiceContext) *DBHealth {
	return &DBHealth{
		svcCtx: svcCtx,
	}
}

// Check checks the database connection
func (h *DBHealth) Check(ctx context.Context) error {
	if h.svcCtx == nil || h.svcCtx.AdminModel == nil {
		return fmt.Errorf("数据库模型未初始化")
	}

	// Run a simple query to check the database connection
	queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	// Try to query one admin (result not inspected)
	_, err := h.svcCtx.AdminModel.FindOne(queryCtx, 1)
	if err != nil && err != sql.ErrNoRows {
		slog.ErrorContext(queryCtx, "Database health check failed", "error", err)
		return fmt.Errorf("数据库连接检查失败")
	}

	return nil
}

// Ping is a simple ping check
func (h *DBHealth) Ping() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return h.Check(ctx)
}

// AuthMiddleware implements the auth middleware
type AuthMiddleware struct {
	svcCtx             *ServiceContext
	allowPaths         map[string]struct{}
	allowPref          []string
	publicReadPrefixes []string

	// tokenVersions caches adminID → (tokenVersion, fetched time); within the TTL it stops hitting the database;
	// revocation actions (logout/password change/disable) take effect with at most a TTL delay, in exchange for zero extra queries per request.
	tokenVersions sync.Map

	// otpEnabledCache caches adminID → (OTPEnabled, fetched time) for the MFA
	// enforcement gate query (same shape and TTL as tokenVersions); after binding is confirmed it takes effect
	// with at most one TTL delay.
	otpEnabledCache sync.Map

	// machinePathPattern matches the agent sync endpoints that a restricted machine token (ARCH-021) may access:
	// /api/v1/agents/<id>/extensions and .../extensions/sync.
	// A machine token on any other path gets 403 (restricted identities cannot be used on the admin surface).
	machinePathPattern *regexp.Regexp
}

// tokenVersionCacheTTL is the lifetime of the token version cache. Upper bound on revocation propagation delay.
const tokenVersionCacheTTL = 30 * time.Second

type tokenVersionEntry struct {
	version   int
	fetchedAt time.Time
}

// NewAuthMiddlewareImpl creates the auth middleware instance
func NewAuthMiddlewareImpl(svcCtx *ServiceContext) *AuthMiddleware {
	m := &AuthMiddleware{
		svcCtx: svcCtx,
		allowPaths: map[string]struct{}{
			"/healthz":                   {},
			"/api/v1/auth/login":         {},
			"/api/v1/auth/logout":        {},
			"/api/v1/auth/providers":     {}, // login page renders the SSO/LDAP entry (returns only a bool)
			"/api/v1/monitoring/health":  {},
			"/api/v1/monitoring/healthz": {},
		},
		allowPref: []string{
			"/api/v1/auth/login",
			"/api/v1/auth/oidc/", // SSO redirect + identity provider callback (state validation guards CSRF)
		},
		publicReadPrefixes: []string{
			"/api/v1/registry", // public access: the registry (agents, functions)
			// Client public endpoints (in-game SDK / player side, no admin console token)
			"/api/v1/public/", // config fetch + player support
			"/api/v1/releases/check",
			// Avatar static directory under the file storage driver (see registerUploadStaticRoute).
			// Must be auth-exempt: <img src> requests do not carry the Authorization header, so auth would
			// always 401 and avatars would never load. Only the avatars subtree is allowed; other uploads stay private.
			string(objstore.AvatarPublicPrefix),
			// Game icon static directory (registerIconStaticRoute): same logic as avatars, <img>
			// loads directly without auth; content-addressed naming + CSP response headers guard against SVG XSS.
			string(objstore.IconPublicPrefix),
		},
	}
	// The Prometheus scraper carries no JWT: when the endpoint is enabled, add it to the auth-exempt whitelist.
	if svcCtx != nil && svcCtx.Config.Telemetry.Prometheus.Enabled {
		m.allowPaths[svcCtx.Config.Telemetry.Prometheus.PrometheusPath()] = struct{}{}
	}
	// ARCH-021: restricted machine tokens only get the agent extension sync endpoints (GET and POST sync).
	m.machinePathPattern = regexp.MustCompile(`^/api/v1/agents/[^/]+/extensions(/sync)?$`)
	return m
}

// Handle runs the auth middleware (Gin style)
func (m *AuthMiddleware) Handle(c *gin.Context) {
	if m.shouldBypassGin(c) {
		c.Next()
		return
	}

	// ARCH-021: restricted machine identity (the dedicated X-Croupier-Agent-Token header). Machine tokens and
	// admin Bearer JWTs are split: only the extension sync endpoints are allowed, a path mismatch is 403; parse failure
	// is 401. Admins still go through the Authorization path below (server-side authorization is not
	// waived because of machine access).
	if machineToken := c.GetHeader(jwtutil.MachineTokenHeader); machineToken != "" {
		if m.machinePathPattern == nil || !m.machinePathPattern.MatchString(c.Request.URL.Path) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "machine_token_forbidden", "message": "机器身份 token 仅限扩展同步端点"})
			return
		}
		claims, err := jwtutil.ParseMachine(machineToken, jwtutil.GetGlobalSecret())
		if err != nil {
			slog.ErrorContext(c.Request.Context(), "machine token validation failed", "error", err)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "machine_token_invalid", "message": "机器身份认证失败"})
			return
		}
		c.Request = c.Request.WithContext(jwtutil.WithMachineIdentity(c.Request.Context(), claims))
		c.Set("machineIdentity", claims)
		slog.InfoContext(c.Request.Context(), "Authenticated machine", "agentID", claims.AgentID, "gameID", claims.GameID, "env", claims.Env)
		c.Next()
		return
	}

	// AUD-044: all protected endpoints accept only the Authorization: Bearer header.
	// Historically this also accepted the ?token= query param (the SSE frontend could not
	// set custom headers via EventSource), so tokens leaked into access logs/browser history/Referer. After C-004
	// the frontend SSE moved to fetch streams + the Authorization header (createEventSource in web/src/services/
	// core/http.ts), leaving no in-repo consumer of the query channel, so it was removed
	// entirely: clients needing streaming subscriptions also use fetch streams (or a reverse proxy injecting the header),
	// never putting the JWT in a URL.
	authHeader := c.GetHeader("Authorization")
	if authHeader == "" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing authorization", "message": "未授权"})
		return
	}
	tokenParts := strings.SplitN(authHeader, " ", 2)
	if len(tokenParts) != 2 || tokenParts[0] != "Bearer" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid authorization header format", "message": "授权头格式错误"})
		return
	}
	token := tokenParts[1]

	if token == "" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing authorization", "message": "未授权"})
		return
	}

	// Validate the JWT token
	username, roles, adminID, err := m.authenticate(c.Request.Context(), token)
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "authentication failed", "error", err)
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authentication_failed", "message": "认证失败"})
		return
	}

	ctx := context.WithValue(c.Request.Context(), "username", username)
	ctx = context.WithValue(ctx, "roles", roles)
	ctx = context.WithValue(ctx, "adminID", adminID)
	c.Request = c.Request.WithContext(ctx)
	c.Set("username", username)
	c.Set("roles", roles)
	c.Set("adminID", adminID)
	slog.InfoContext(c.Request.Context(), "Authenticated user", "username", username, "roles", roles)

	if !m.mfaGate(c, adminID) {
		return
	}

	c.Next()
}

// mfaBypassPaths lists the prefixes the MFA enforcement gate lets through: the bind/unbind flows themselves,
// profile and password change (account recovery channel), and player-side public endpoints are not gated. logout is on
// the auth-exempt whitelist and never reaches here anyway.
var mfaBypassPrefixes = []string{
	"/api/v1/auth/mfa",
	"/api/v1/profile",
}

// mfaGate enforces TOTP via the account security policy: when security.mfaRequired is on, local accounts
// without TOTP bound (detected by a non-empty PasswordHash, consistent with MFA admin semantics) can only
// access the whitelist; all other APIs get 403 mfa_required — isomorphic to the login response's
// mfaSetupRequired, which the frontend uses to lock routes and force the binding flow.
// Returning false means a response was written and the request terminated.
func (m *AuthMiddleware) mfaGate(c *gin.Context, adminID uint) bool {
	if m.svcCtx == nil || m.svcCtx.AdminModel == nil || adminID == 0 {
		return true
	}
	if !settings.Current().SecurityPolicy().MFARequired {
		return true
	}
	path := c.Request.URL.Path
	for _, prefix := range mfaBypassPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	if m.cachedOTPEnabled(c.Request.Context(), adminID) {
		return true
	}
	c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
		"error":   "mfa_required",
		"message": "账号安全策略要求先绑定二次验证",
	})
	return false
}

// cachedOTPEnabled queries (with a 30s in-process cache) whether an account has TOTP enabled.
// On model query failure it branches on productionFailClosed (AUD-045): with a production signal present it
// is treated as "not enabled" and left to mfaGate to block — a storage failure must not become a bypass for enforced 2FA;
// tests/trimmed deployments (no production signal) keep the old availability-first pass-through.
func (m *AuthMiddleware) cachedOTPEnabled(ctx context.Context, adminID uint) bool {
	if v, ok := m.otpEnabledCache.Load(adminID); ok {
		entry := v.(tokenVersionEntry)
		if time.Since(entry.fetchedAt) < tokenVersionCacheTTL {
			return entry.version == 1
		}
	}
	admin, err := m.svcCtx.AdminModel.FindOne(ctx, adminID)
	if err != nil {
		if m.productionFailClosed() {
			slog.ErrorContext(ctx, "otp enabled check failed: failing closed", "adminID", adminID, "error", err)
			return false
		}
		slog.WarnContext(ctx, "otp enabled check skipped", "adminID", adminID, "error", err)
		return true
	}
	enabled := admin.OTPEnabled
	store := 0
	if enabled {
		store = 1
	}
	m.otpEnabledCache.Store(adminID, tokenVersionEntry{version: store, fetchedAt: time.Now()})
	return enabled
}

func (m *AuthMiddleware) shouldBypassGin(c *gin.Context) bool {
	return m.shouldBypass(c.Request)
}

func (m *AuthMiddleware) authenticate(ctx context.Context, token string) (string, []string, uint, error) {
	secret := jwtutil.GetGlobalSecret()
	if strings.TrimSpace(secret) == "" {
		return "", nil, 0, errors.New("jwt secret not initialized")
	}

	claims, err := jwtutil.Parse(token, secret)
	if err != nil {
		return "", nil, 0, fmt.Errorf("invalid token: %w", err)
	}

	// ARCH-021 strict two-type split: restricted machine tokens and admin JWTs share the same HMAC
	// secret, but admin Claims have no tokenType field and golang-jwt/v4 deserialization
	// ignores unknown fields — when a machine token is placed in Authorization: Bearer, Parse
	// succeeds with admin claims (empty Username, AdminID=0), and checkTokenVersion
	// skips validation and passes when AdminID==0, so the machine token would authenticate as an "empty-username
	// admin identity". Real admin JWTs always carry a non-empty Username and non-zero
	// AdminID (issueLogin signs from the admins row), so degenerate claims are rejected here.
	if claims.AdminID == 0 || claims.Username == "" {
		return "", nil, 0, errors.New("token missing admin identity")
	}

	// Token version comparison: after a password change/disable/logout, admins.token_version has been incremented,
	// and claims with a stale version are rejected. Version queries go through the 30s in-process cache (see the struct comment).
	if err := m.checkTokenVersion(ctx, claims); err != nil {
		return "", nil, 0, err
	}

	return claims.Username, claims.Roles, claims.AdminID, nil
}

// productionFailClosed reports whether auth-critical queries must fail closed on storage errors.
// Only an "explicit production signal" (server.mode or CROUPIER_MODE/CROUPIER_ENV)
// tightens this; tests/trimmed deployments without a production signal keep the explicit compatibility (AUD-045). With svcCtx missing
// or Config not injected the environment cannot be determined, so compatibility applies — at that point AdminModel is usually
// not wired either, and both validations are skipped wholesale anyway.
func (m *AuthMiddleware) productionFailClosed() bool {
	if m.svcCtx == nil {
		return false
	}
	return !isDevelopmentConfig(m.svcCtx.Config)
}

// checkTokenVersion verifies that claims.TokenVersion matches the current version in the database.
// When AdminModel is unavailable (unit tests/trimmed deployments) the check is skipped for backward compatibility.
func (m *AuthMiddleware) checkTokenVersion(ctx context.Context, claims *jwtutil.Claims) error {
	if m.svcCtx == nil || m.svcCtx.AdminModel == nil || claims.AdminID == 0 {
		return nil
	}
	current, err := m.currentTokenVersion(ctx, claims.AdminID)
	if err != nil {
		// AUD-010: when the account does not exist (hard/soft deleted; First with no row yields ErrRecordNotFound),
		// old JWTs must be rejected — previously this was misread as a storage failure and passed through, a security gap
		// where "old tokens were still accepted after the account was deleted". The returned error shares semantics with "token revoked" (authentication failure).
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("account not found")
		}
		// Genuine storage failure: production fails closed (AUD-045). Passing when the token version cannot be verified
		// nullifies revocation (logout/password change/disable) entirely, and an attacker could trade a "broken database"
		// for a permanent pass; tests/trimmed deployments (no production signal) keep the old availability-first
		// compatibility to avoid sitewide 401s in unit tests and trimmed setups.
		if m.productionFailClosed() {
			slog.ErrorContext(ctx, "token version check failed: failing closed", "adminID", claims.AdminID, "error", err)
			return errors.New("token version unavailable")
		}
		slog.WarnContext(ctx, "token version check skipped", "adminID", claims.AdminID, "error", err)
		return nil
	}
	if claims.TokenVersion != current {
		return errors.New("token revoked")
	}
	return nil
}

func (m *AuthMiddleware) currentTokenVersion(ctx context.Context, adminID uint) (int, error) {
	if v, ok := m.tokenVersions.Load(adminID); ok {
		entry := v.(tokenVersionEntry)
		if time.Since(entry.fetchedAt) < tokenVersionCacheTTL {
			return entry.version, nil
		}
	}
	version, err := m.svcCtx.AdminModel.GetTokenVersion(ctx, adminID)
	if err != nil {
		return 0, err
	}
	m.tokenVersions.Store(adminID, tokenVersionEntry{version: version, fetchedAt: time.Now()})
	return version, nil
}

func (m *AuthMiddleware) shouldBypass(r *http.Request) bool {
	path := r.URL.Path
	if _, ok := m.allowPaths[path]; ok {
		return true
	}
	for _, prefix := range m.allowPref {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	if r.Method == http.MethodGet {
		// Prefix match
		for _, prefix := range m.publicReadPrefixes {
			if strings.HasPrefix(path, prefix) {
				return true
			}
		}
	}
	return false
}
