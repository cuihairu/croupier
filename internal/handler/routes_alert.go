package handler

import (
	"github.com/cuihairu/croupier/internal/api/alert"
	"github.com/cuihairu/croupier/internal/api/analytics"
	"github.com/cuihairu/croupier/internal/api/incident"
	"github.com/cuihairu/croupier/internal/svc"

	"github.com/gin-gonic/gin"
)

// ============================================================================
// Alert route registration
// ============================================================================
func registerAlertRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	alertSvc := alert.NewService(ctx)
	alertHandler := alert.NewHandler(alertSvc)
	g.GET("", alertHandler.List)
	g.GET("/", alertHandler.List)
	g.POST("/:id/silence", alertHandler.Silence)
	g.GET("/silences", alertHandler.SilencesList)
	g.DELETE("/silences/:id", alertHandler.SilenceDelete)
	// Threshold alert rules (evaluated as soon as metrics are reported)
	g.GET("/rules", alertHandler.RulesList)
	g.POST("/rules", alertHandler.RulesCreate)
	g.PUT("/rules/:id", alertHandler.RulesUpdate)
	g.DELETE("/rules/:id", alertHandler.RulesDelete)
}

// ============================================================================
// Incident route registration (incident report batch 1: category management + incident registration)
// ============================================================================
func registerIncidentCategoryRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	incidentSvc := incident.NewService(ctx)
	incidentHandler := incident.NewHandler(incidentSvc)
	g.GET("", incidentHandler.ListCategories)
	g.GET("/", incidentHandler.ListCategories)
	g.POST("", incidentHandler.CreateCategory)
	g.POST("/", incidentHandler.CreateCategory)
	g.PUT("/:id", incidentHandler.UpdateCategory)
	g.GET("/:id/usage", incidentHandler.CategoryUsage)
	g.DELETE("/:id", incidentHandler.DeleteCategory)
}

func registerIncidentRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	incidentSvc := incident.NewService(ctx)
	incidentHandler := incident.NewHandler(incidentSvc)
	g.GET("", incidentHandler.ListIncidents)
	g.GET("/", incidentHandler.ListIncidents)
	g.POST("", incidentHandler.CreateIncident)
	g.POST("/", incidentHandler.CreateIncident)
	g.GET("/:id", incidentHandler.GetIncident)
	g.PUT("/:id", incidentHandler.UpdateIncident)
	g.POST("/:id/status", incidentHandler.TransitionIncident)
}

// registerIncidentReportRoutes mounts report aggregation APIs (summary/trend/leaderboard/responsibility report/
// stored report history/manual repush).
func registerIncidentReportRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	incidentSvc := incident.NewService(ctx)
	incidentHandler := incident.NewHandler(incidentSvc)
	g.GET("/summary", incidentHandler.GetSummary)
	g.GET("/trend", incidentHandler.GetTrend)
	g.GET("/leaderboard", incidentHandler.GetLeaderboard)
	g.GET("/responsibility", incidentHandler.GetResponsibility)
	g.GET("/stored", incidentHandler.ListStoredReports)
	g.POST("/:id/repush", incidentHandler.RepushReport)
}

// ============================================================================
// Analytics route registration (merges all analytics_* modules)
// ============================================================================
func registerAnalyticsRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	analyticsSvc := analytics.NewService(ctx)
	analyticsHandler := analytics.NewHandler(analyticsSvc, ctx.Config.SSE)

	// Overview module
	g.GET("/overview", analyticsHandler.Overview)
	// Unified core-metric contract (DATA-006): one envelope per metric with
	// window/dimensions/denominator/source/freshness/state/unavailable reason.
	g.GET("/core-metrics", analyticsHandler.CoreMetrics)
	// Invocation analytics (audit_records aggregation)
	g.GET("/invocations", analyticsHandler.InvocationsList)
	g.GET("/invocations/trend", analyticsHandler.InvocationsTrend)
	g.GET("/invocations/summary", analyticsHandler.InvocationsSummary)
	// Warehouse (ClickHouse aggregate tables; 503 when DSN unset)
	g.GET("/warehouse/dau", analyticsHandler.WarehouseDAU)
	g.GET("/warehouse/online", analyticsHandler.WarehouseOnline)
	g.GET("/warehouse/revenue", analyticsHandler.WarehouseRevenue)
	g.GET("/warehouse/sessions", analyticsHandler.WarehouseSessions)
	g.GET("/warehouse/economy", analyticsHandler.Economy)
	g.GET("/realtime", analyticsHandler.Realtime)
	g.GET("/realtime/series", analyticsHandler.RealtimeSeries)
	g.POST("/ingest", analyticsHandler.Ingest)
	g.GET("/filters", analyticsHandler.FiltersGet)
	g.PUT("/filters", analyticsHandler.FiltersUpdate)

	// Behavior module - uses the /behavior subpath
	behaviorGroup := g.Group("/behavior")
	{
		behaviorGroup.GET("/", analyticsHandler.Behavior)
		behaviorGroup.GET("/events", analyticsHandler.BehaviorEvents)
		behaviorGroup.GET("/paths", analyticsHandler.BehaviorPaths)
		behaviorGroup.POST("/funnel", analyticsHandler.BehaviorFunnel)
		behaviorGroup.GET("/funnel", analyticsHandler.BehaviorFunnel)
		behaviorGroup.GET("/adoption", analyticsHandler.BehaviorAdoption)
		behaviorGroup.GET("/adoption/breakdown", analyticsHandler.BehaviorAdoptionBreakdown)
	}

	// Payments module - uses the /payments subpath
	paymentsGroup := g.Group("/payments")
	{
		paymentsGroup.GET("/", analyticsHandler.Payments)
		paymentsGroup.GET("/summary", analyticsHandler.PaymentsSummary)
		paymentsGroup.GET("/product-trend", analyticsHandler.PaymentsProductTrend)
		paymentsGroup.GET("/transactions", analyticsHandler.PaymentsTransactions)
		paymentsGroup.GET("/first-purchase-cohorts", analyticsHandler.FirstPurchaseCohorts)
		paymentsGroup.GET("/ltv-cohorts", analyticsHandler.LTVCohorts)
		paymentsGroup.POST("/ingest", analyticsHandler.PaymentsIngest)
	}

	// Retention module - uses the /retention and /levels subpaths
	g.GET("/retention", analyticsHandler.Retention)
	// DATA-005 manual recompute: runs the same cohort recompute pass as the
	// periodic server-side runner (503 when the warehouse is not configured).
	g.POST("/retention/recompute", analyticsHandler.RetentionRecompute)
	g.GET("/levels", analyticsHandler.Levels)
	g.GET("/levels/episodes", analyticsHandler.LevelsEpisodes)
	g.GET("/levels/maps", analyticsHandler.LevelsMaps)

	// Facade aggregation layer (MOB-ANA-001): the mobile dashboard fetches all domain summaries in one call +
	// a unified query route; per-domain handlers/routes stay as-is (additive).
	g.GET("/facade/summary", analyticsHandler.FacadeSummary)
	g.POST("/facade/query", analyticsHandler.FacadeQuery)
}

// registerAlertInboundRoute mounts the inbound alert webhook endpoint (third-party alert systems cannot
// carry JWT; auth = per-source shared-secret X-Croupier-Signature HMAC-SHA256 signature
// + X-Croupier-Timestamp +/-5 minute replay protection, validated in the handler -- plugin-mechanism
// design section 5.3/M3. Unconfigured sources always get 404/403; this is not an open endpoint).
func registerAlertInboundRoute(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	alertSvc := alert.NewService(ctx)
	alertHandler := alert.NewHandler(alertSvc)
	g.POST("/alerts/inbound/:source", alertHandler.Inbound)
}

// registerExternalIncidentRoutes mounts public REST endpoints (incident-reports section 9):
//   - Public endpoints (no JWT): POST /ext/incidents, GET /ext/incidents,
//     POST /ext/bugs -- auth = external_tokens Bearer token, validated in the handler
//     (third-party systems cannot carry JWT), rate-limited per token name;
//   - Token management endpoints (ops group, JWT + admin role): /ext/tokens CRUD,
//     the plaintext token is returned only once at creation.
//
// Mounted under the /ext namespace to avoid conflicting with the dashboard JWT route /incidents.
func registerExternalIncidentRoutes(v1, opsSoft *gin.RouterGroup, ctx *svc.ServiceContext) {
	extSvc := incident.NewExternalService(ctx)
	extHandler := incident.NewExternalHandler(extSvc, ctx.ExecutionLogWriter)
	v1.POST("/ext/incidents", extHandler.RegisterIncident)
	v1.GET("/ext/incidents", extHandler.ListIncidents)
	v1.POST("/ext/bugs", extHandler.CreateBug)
	tokens := opsSoft.Group("/ext/tokens")
	tokens.Use(incident.RequireAdminRole())
	tokens.POST("", extHandler.CreateToken)
	tokens.GET("", extHandler.ListTokens)
	tokens.PUT("/:id", extHandler.UpdateToken)
	tokens.DELETE("/:id", extHandler.DeleteToken)
}
