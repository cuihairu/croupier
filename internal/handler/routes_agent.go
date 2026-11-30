package handler

import (
	"github.com/cuihairu/croupier/internal/api/agent"
	"github.com/cuihairu/croupier/internal/api/provider"
	"github.com/cuihairu/croupier/internal/svc"

	"github.com/gin-gonic/gin"
)

// ============================================================================
// Agent route registration
// ============================================================================
func registerAgentRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	agentSvc := agent.NewService(ctx)
	agentHandler := agent.NewHandler(agentSvc)
	g.GET("/analytics-filters", agentHandler.GetAnalyticsFilters)
	g.POST("/meta", agentHandler.UpdateMeta)
}

// ============================================================================
// Provider route registration
// ============================================================================
// registerProviderSdkStatsRoutes mounts sdk-stats separately on the scoped group:
// SDK distribution data is shown per game (#38), so GameDBMiddleware must parse and authorize
// X-Game-ID/X-Env before injecting into context; other /providers routes remain scope-agnostic
// in the protected group. Service/Handler are stateless wrappers over svcCtx; a separate instance
// avoids conflict with the registerProviderRoutes instance.
func registerProviderSdkStatsRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	providerHandler := provider.NewHandler(provider.NewService(ctx))
	g.GET("/sdk-stats", providerHandler.SdkStats)
	// #2: metadata filter dropdown options aggregate across global scope (#11 EAV table),
	// also requiring scope authorization injection by GameDBMiddleware.
	g.GET("/meta-options", providerHandler.MetaOptions)
}

func registerProviderRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	providerSvc := provider.NewService(ctx)
	providerHandler := provider.NewHandler(providerSvc)
	g.GET("", providerHandler.List)
	g.GET("/", providerHandler.List)
	g.GET("/capabilities", providerHandler.Capabilities)
	g.GET("/descriptors", providerHandler.Descriptors)
	// #38: sdk-stats must be filtered by global game scope and moved to the scoped group
	// (registerProviderSdkStatsRoutes); it is no longer registered here.
	g.GET("/:id", providerHandler.Get)
	g.GET("/:id/resources", providerHandler.Resources)
	g.DELETE("/:id", providerHandler.Delete)
	g.POST("/:id/reload", providerHandler.Reload)
}
