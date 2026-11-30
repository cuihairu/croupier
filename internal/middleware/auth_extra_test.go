package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	jwtutil "github.com/cuihairu/croupier/internal/security/jwtutil"
)

// TestAuth_EmptyGlobalSecret covers the branch in Auth() where the global secret is uninitialized
// (auth.go:24): should return 500 and abort, not reaching the later handler.
func TestAuth_EmptyGlobalSecret(t *testing.T) {
	gin.SetMode(gin.TestMode)
	restore := jwtutil.ResetGlobalSecretForTesting("")
	defer restore()

	reached := false
	router := gin.New()
	router.Use(Auth())
	router.GET("/secure", func(c *gin.Context) {
		reached = true
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	req := httptest.NewRequest(http.MethodGet, "/secure", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.False(t, reached, "handler must not run when secret is uninitialized")
	assert.Contains(t, w.Body.String(), "JWT secret not initialized")
}

// TestOptionalAuth_EmptyGlobalSecret covers the branch in OptionalAuth() where
// an empty secret passes through directly (auth.go:68): the request should still reach the handler,
// with no user info in the context.
func TestOptionalAuth_EmptyGlobalSecret(t *testing.T) {
	gin.SetMode(gin.TestMode)
	restore := jwtutil.ResetGlobalSecretForTesting("")
	defer restore()

	router := gin.New()
	router.Use(OptionalAuth())
	router.GET("/public", func(c *gin.Context) {
		_, exists := c.Get("username")
		assert.False(t, exists, "no username should be set without secret")
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	req := httptest.NewRequest(http.MethodGet, "/public", nil)
	req.Header.Set("Authorization", "Bearer whatever-token")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)

	// After restore, OptionalAuth no longer takes the empty-secret branch (defensive check, not a coverage target).
	_ = jwtutil.GetGlobalSecret()
}
