package handler

import (
	"context"
	"fmt"

	"github.com/cuihairu/croupier/internal/api/bug"
	cicdapi "github.com/cuihairu/croupier/internal/api/cicd"
	"github.com/cuihairu/croupier/internal/api/component"
	dbmon "github.com/cuihairu/croupier/internal/api/dbmon"
	releaseapi "github.com/cuihairu/croupier/internal/api/release"
	"github.com/cuihairu/croupier/internal/api/tool"
	"github.com/cuihairu/croupier/internal/model"
	settings "github.com/cuihairu/croupier/internal/platform/settings"
	secguard "github.com/cuihairu/croupier/internal/security/secguard"
	"github.com/cuihairu/croupier/internal/service"
	"github.com/cuihairu/croupier/internal/svc"

	"github.com/gin-gonic/gin"
)

func registerReleaseRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	releaseSvc := releaseapi.NewService(ctx)
	releaseHandler := releaseapi.NewHandler(releaseSvc)
	g.GET("", releaseHandler.List)
	g.GET("/", releaseHandler.List)
	g.POST("", releaseHandler.Create)
	g.POST("/", releaseHandler.Create)
	g.POST("/:id/transition", releaseHandler.Transition)
	g.POST("/:id/artifact", releaseHandler.UploadArtifact)
}

// Client update check is a public endpoint (in-game SDK call, no admin console token).
func registerPublicReleaseRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	releaseSvc := releaseapi.NewService(ctx)
	releaseHandler := releaseapi.NewHandler(releaseSvc)
	g.POST("/releases/check", releaseHandler.CheckUpdate)
}

// buildContractTemplateRegenerator builds the "contract change -> automatically rebuild component
// templates" injection closure: after pulling the full scope contract set, it reuses the component
// module's regenerate logic (same implementation as POST /component-templates/regenerate).
func buildContractTemplateRegenerator(serverCtx *svc.ServiceContext, componentHandler *component.Handler) service.ContractTemplateRegenerator {
	if serverCtx == nil || serverCtx.DB == nil || componentHandler == nil {
		return nil
	}
	contractModel := model.NewFunctionContractModel(serverCtx.DB)
	return func(ctx context.Context, gameID, env string) error {
		contracts, err := contractModel.ListByScope(ctx, gameID, env)
		if err != nil {
			return fmt.Errorf("load contracts for template regen: %w", err)
		}
		return componentHandler.RegenerateFromContracts(ctx, contracts)
	}
}

func registerDBMonRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	dbmonSvc := dbmon.NewService(ctx)
	dbmonHandler := dbmon.NewHandler(dbmonSvc)
	g.GET("/sources", dbmonHandler.ListSources)
	g.POST("/sources", dbmonHandler.CreateSource)
	g.PUT("/sources/:id", dbmonHandler.UpdateSource)
	g.DELETE("/sources/:id", dbmonHandler.DeleteSource)
	g.POST("/probe", dbmonHandler.ProbeAll)
}

func registerToolRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	toolSvc := tool.NewService(ctx)
	toolHandler := tool.NewHandler(toolSvc)
	g.GET("", toolHandler.List)
	g.GET("/", toolHandler.List)
	g.POST("", toolHandler.Create)
	g.POST("/", toolHandler.Create)
	g.PUT("/:id", toolHandler.Update)
	g.DELETE("/:id", toolHandler.Delete)
}

// ============================================================================
// CI/CD integration (pluggable providers: jenkins/gitlab-ci/github-actions/generic #58)
// ============================================================================
func registerCicdRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	cicdSvc := cicdapi.NewService(ctx)
	// Outbound calls go through the secguard client (SSRF/port/domain filtering, same as the existing webhook probe)
	cicdSvc = cicdSvc.WithHTTPClient(secguard.HTTPClient(secguard.Resolve(settings.Current()), nil))
	cicdHandler := cicdapi.NewHandler(cicdSvc)
	g.GET("/integrations", cicdHandler.List)
	g.POST("/integrations", cicdHandler.Create)
	g.PUT("/integrations/:id", cicdHandler.Update)
	g.DELETE("/integrations/:id", cicdHandler.Delete)
	g.POST("/integrations/:id/test", cicdHandler.Test)
	g.POST("/integrations/:id/trigger", cicdHandler.Trigger)
	g.GET("/builds", cicdHandler.Builds)
	g.POST("/builds/:id/refresh", cicdHandler.RefreshBuild)
}

// registerCicdWebhookRoute mounts the public build status callback endpoint (external CI servers
// cannot carry a JWT; auth = exact match of X-CICD-Token against integration.Token; integrations
// without a configured Token are open endpoints - honest boundary).
func registerCicdWebhookRoute(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	cicdSvc := cicdapi.NewService(ctx)
	cicdHandler := cicdapi.NewHandler(cicdSvc)
	g.POST("/cicd/webhooks/:id", cicdHandler.Webhook)
}

// ============================================================================
// Bug tracker route registration
// ============================================================================
func registerBugRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	bugSvc := bug.NewService(ctx)
	bugHandler := bug.NewHandler(bugSvc)
	g.GET("", bugHandler.List)
	g.GET("/", bugHandler.List)
	g.POST("", bugHandler.Create)
	g.POST("/", bugHandler.Create)
	// Crash aggregation: stack traces with the same fingerprint are counted together; the first report opens a triage bug
	g.POST("/crash", bugHandler.ReportCrash)
	g.GET("/:id", bugHandler.Get)
	g.PUT("/:id", bugHandler.Update)
	g.DELETE("/:id", bugHandler.Delete)
	// bug <-> ticket many-to-many relation (#25): list/add/unlink support tickets on the bug side
	g.GET("/:id/tickets", bugHandler.ListTickets)
	g.POST("/:id/tickets", bugHandler.LinkTicket)
	g.DELETE("/:id/tickets/:ticketId", bugHandler.UnlinkTicket)
}
