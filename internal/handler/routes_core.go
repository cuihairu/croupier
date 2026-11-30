package handler

import (
	"github.com/cuihairu/croupier/internal/api/admin"
	"github.com/cuihairu/croupier/internal/api/meta"
	"github.com/cuihairu/croupier/internal/api/monitoring"
	"github.com/cuihairu/croupier/internal/svc"

	"github.com/gin-gonic/gin"
)

func registerMetaRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	metaSvc := meta.NewService(ctx)
	metaHandler := meta.NewHandler(metaSvc)
	// The server starts with RedirectTrailingSlash=false, so registering only "/" makes
	// GET /api/v1 (without trailing slash) from the frontend return 404. Register both paths, same as admin routes.
	g.GET("", metaHandler.Root)
	g.GET("/", metaHandler.Root)
}

func registerMonitoringPublicRoutes(r *gin.Engine, g *gin.RouterGroup, ctx *svc.ServiceContext) {
	monitoringSvc := monitoring.NewService(ctx)
	monitoringHandler := monitoring.NewHandler(monitoringSvc)
	r.GET("/healthz", monitoringHandler.Healthz)
	g.GET("/healthz", monitoringHandler.Healthz)
	// Readiness probe (ARCH-004): independent of the liveness probe; when clustering is required,
	// coordination DB/interconnect/lease unavailability returns 503 (both paths same as /healthz).
	r.GET("/readyz", monitoringHandler.Ready)
	g.GET("/readyz", monitoringHandler.Ready)
}

func registerMonitoringProtectedRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	monitoringSvc := monitoring.NewService(ctx)
	monitoringHandler := monitoring.NewHandler(monitoringSvc)
	g.GET("/metrics", monitoringHandler.Metrics)
	g.GET("/status", monitoringHandler.Status)
}

func registerAdminRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	adminSvc := admin.NewService(ctx)
	adminHandler := admin.NewHandler(adminSvc)
	g.GET("", adminHandler.List)
	g.GET("/", adminHandler.List)
	g.POST("", adminHandler.Create)
	g.POST("/", adminHandler.Create)
	g.GET("/:id", adminHandler.Get)
	g.PUT("/:id", adminHandler.Update)
	g.DELETE("/:id", adminHandler.Delete)
	g.POST("/:id/password-reset", adminHandler.PasswordReset)
	g.GET("/:id/games", adminHandler.GetGames)
	g.PUT("/:id/games", adminHandler.UpdateGames)
}
