package handler

import (
	"net/http"

	"github.com/cuihairu/croupier/internal/platform/settings"
	"github.com/gin-gonic/gin"
)

// softFeatureGuard is the L3 runtime soft switch for the five feature domains
// (docs/architecture/config-layering.md §4 features.*).
//
// Unlike L2 physical trimming (no route registration), routes are registered as usual and the
// middleware queries Layered.FeatureEnabled (combined L2 && L3) on every request; disabled
// domains return 403 {"error":"feature_disabled"}. The frontend menu hides them via
// GET /api/v1 features, both reading the same combined value.
type softFeatureGuard struct {
	layered *settings.Layered
}

func newSoftFeatureGuard(layered *settings.Layered) *softFeatureGuard {
	return &softFeatureGuard{layered: layered}
}

// guard returns gin middleware that blocks the given domain.
func (g *softFeatureGuard) guard(flag string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !g.enabled(flag) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error":   "feature_disabled",
				"message": "该功能域已被管理员停用",
				"details": gin.H{"feature": flag},
			})
			return
		}
		c.Next()
	}
}

func (g *softFeatureGuard) enabled(flag string) bool {
	if g == nil || g.layered == nil {
		return true // fail-open: uninitialized settings must not lock out all domains
	}
	return g.layered.FeatureEnabled(flag)
}
