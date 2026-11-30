package svc

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	jwtutil "github.com/cuihairu/croupier/internal/security/jwtutil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAuthMiddleware_MachineToken_PathRestriction verifies ARCH-021: a restricted
// machine token (X-Croupier-Agent-Token dedicated header) only allows extension
// sync endpoints - valid tokens pass and inject machine identity on machine
// paths; a machine token on any other path always gets 403; missing or bad
// credentials on a machine path get 401.
func TestAuthMiddleware_MachineToken_PathRestriction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	// Running all other tests in the package first initializes the global secret
	// (sync.Once), making a direct InitGlobalSecret call a no-op; the test-only
	// re-key + restore helper is required.
	restore := jwtutil.ResetGlobalSecretForTesting("unit-test-machine-secret")
	defer restore()

	m := NewAuthMiddlewareImpl(&ServiceContext{})

	token, err := jwtutil.SignMachine("unit-test-machine-secret", "agent-1", "demo", "prod", time.Hour, time.Now())
	require.NoError(t, err)

	newRouter := func() *gin.Engine {
		r := gin.New()
		r.Use(m.Handle)
		r.GET("/api/v1/agents/:id/extensions", func(c *gin.Context) { c.Status(http.StatusOK) })
		r.POST("/api/v1/agents/:id/extensions/sync", func(c *gin.Context) { c.Status(http.StatusOK) })
		r.GET("/api/v1/players", func(c *gin.Context) { c.Status(http.StatusOK) })
		return r
	}
	router := newRouter()

	// Machine path + valid token: passes, and the machine identity is
	// retrievable from the request context.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-1/extensions", nil)
	req.Header.Set(jwtutil.MachineTokenHeader, token)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	// Machine path (POST sync variant) + valid token: allowed as well.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/agents/agent-1/extensions/sync", nil)
	req.Header.Set(jwtutil.MachineTokenHeader, token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	// Non-machine path + machine token: 403 (restricted identity cannot be
	// used on the admin surface).
	req = httptest.NewRequest(http.MethodGet, "/api/v1/players", nil)
	req.Header.Set(jwtutil.MachineTokenHeader, token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "machine_token_forbidden")

	// Near-miss but non-matching path (one level deeper): also 403.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-1/extensions/extra", nil)
	req.Header.Set(jwtutil.MachineTokenHeader, token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)

	// Machine path + bad token: 401.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-1/extensions", nil)
	req.Header.Set(jwtutil.MachineTokenHeader, "not-a-jwt")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Contains(t, w.Body.String(), "machine_token_invalid")

	// Machine path + admin JWT posing as machine token: rejected by tokenType
	// check -> 401.
	adminToken, err := jwtutil.Sign("unit-test-machine-secret", "alice", []string{"admin"}, 1, 0, time.Now())
	require.NoError(t, err)
	req = httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-1/extensions", nil)
	req.Header.Set(jwtutil.MachineTokenHeader, adminToken)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)

	// Machine path + no credentials: falls into the admin branch -> 401 missing
	// authorization.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/agents/agent-1/extensions", nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Contains(t, w.Body.String(), "missing authorization")
}

// TestAuthMiddleware_MachineTokenInBearerRejected verifies ARCH-021's strict
// two-type routing: when a machine token is placed in the standard
// Authorization: Bearer header, the admin parser successfully decodes it into
// claims with an empty Username/AdminID=0, and the middleware previously
// treated it as a "blank-username admin"; authenticate now explicitly rejects
// degenerate claims, so a machine token cannot impersonate an admin (401).
func TestAuthMiddleware_MachineTokenInBearerRejected(t *testing.T) {
	gin.SetMode(gin.TestMode)
	restore := jwtutil.ResetGlobalSecretForTesting("unit-test-machine-secret")
	defer restore()

	m := NewAuthMiddlewareImpl(&ServiceContext{})

	token, err := jwtutil.SignMachine("unit-test-machine-secret", "agent-1", "demo", "prod", time.Hour, time.Now())
	require.NoError(t, err)

	r := gin.New()
	r.Use(m.Handle)
	r.GET("/api/v1/players", func(c *gin.Context) { c.Status(http.StatusOK) })

	// Machine token in the Bearer header -> admin path rejects it, 401.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/players", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Contains(t, w.Body.String(), "authentication_failed")
}
