package handler

import (
	"context"

	"github.com/cuihairu/croupier/internal/api/console"
	"github.com/cuihairu/croupier/internal/api/menu"
	"github.com/cuihairu/croupier/internal/api/page"
	"github.com/cuihairu/croupier/internal/api/resource"
	"github.com/cuihairu/croupier/internal/api/resourcecatalog"
	logicutils "github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/service"
	versioningservice "github.com/cuihairu/croupier/internal/service/versioning"
	"github.com/cuihairu/croupier/internal/svc"

	"github.com/gin-gonic/gin"
)

// ============================================================================
// Resource route registration
// ============================================================================
func registerResourceRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	resourceSvc := resource.NewService(ctx)
	resourceHandler := resource.NewHandler(resourceSvc)
	g.GET("", resourceHandler.List)
	g.GET("/", resourceHandler.List)
	g.GET("/:resourceKey", resourceHandler.Detail)
	g.GET("/:resourceKey/operations", resourceHandler.Operations)
}

// ============================================================================
// Resource Catalog route registration
// ============================================================================
func registerResourceCatalogRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	service := resourcecatalog.NewService(ctx.DB, ctx.AuditService)
	handler := resourcecatalog.NewHandler(service)
	g.GET("", handler.List)
	// Static segment /categories takes precedence over /:resourceKey (gin route tree prefers static).
	g.GET("/categories", handler.Categories)
	g.GET("/:resourceKey", handler.Detail)
	g.PUT("/:resourceKey/semantics", handler.UpdateSemantics)
	g.GET("/:resourceKey/semantics/versions", handler.ListSemanticVersions)
	g.GET("/:resourceKey/conflicts", handler.ListConflicts)
	g.POST("/:resourceKey/conflicts/:field/resolve", handler.ResolveConflict)
}

// ============================================================================
// Page route registration
// ============================================================================
func registerPageRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	page.RegisterDraftRoutes(g, ctx)
}

func registerMenuRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	menu.RegisterMenuRoutes(g, ctx)
}

func registerProposalRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	proposalSvc := service.NewProposalService(ctx.DB)
	// Publish tiering (T10 extension): in auto env, accept writes a draft and then continues to publish.
	// Policy and publish callbacks are assembled and injected here (ProposalService does not import api/page,
	// keeping dependencies one-way); the callback reuses the same page service as versioning:
	// AutoPublishComposite -- an existing draft goes through "rebuild draft from proposal + publish".
	pageSvc := page.NewService(ctx)
	proposalSvc.SetProposalDraftPublisher(pageSvc.PublishProposalDraftForService())
	proposalSvc.SetPublishValidator(pageSvc)
	proposalSvc.SetPermissionGuard(func(c context.Context, actor string) (string, error) {
		if _, _, err := logicutils.RequireAnyPermission(
			c, ctx, "无权发布页面", "admin:all", "pages:publish",
		); err != nil {
			return "", err
		}
		return actor, nil
	})
	proposalSvc.SetPublishReviewHooks(
		func(env string) string { return ctx.Config.Pages.ResolvePublishReview(env) },
		pageSvc.AutoPublishComposite,
	)
	proposalHandler := service.NewProposalHandler(proposalSvc)
	g.GET("", proposalHandler.ListProposals)
	g.GET("/", proposalHandler.ListProposals)
	g.GET("/inbox", proposalHandler.Inbox)
	g.GET("/:proposalKey", proposalHandler.GetProposal)
	g.POST("/:proposalKey/accept", proposalHandler.AcceptProposal)
	g.POST("/:proposalKey/accept-and-publish", proposalHandler.AcceptAndPublishProposal)
	g.POST("/:proposalKey/reject", proposalHandler.RejectProposal)
}

func registerVersioningRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	versioningSvc := versioningservice.NewService(ctx.DB)
	versioningSvc.SetPermissionGuard(func(requestCtx context.Context, actor string) error {
		_, _, err := logicutils.RequireAnyPermission(requestCtx, ctx, "无权发布页面", "admin:all", "pages:publish")
		return err
	})
	// Publish tiering (T10): with pages.publishReview=auto, composite saves publish immediately.
	// Policy and publish callbacks are assembled and injected here (versioning does not import api/page,
	// keeping dependencies one-way); republish/rollback-publish both require pages:publish.
	pageSvc := page.NewService(ctx)
	versioningSvc.SetCanonicalPublishers(
		pageSvc.PublishVersioningDraftForService(),
		pageSvc.ValidateVersioningRollbackTargetForService(),
	)
	versioningSvc.SetPublishReviewHooks(
		func(env string) string { return ctx.Config.Pages.ResolvePublishReview(env) },
		pageSvc.AutoPublishComposite,
	)
	versioningHandler := versioningservice.NewHandler(versioningSvc)
	g.GET("/pages/:pageKey/chain", versioningHandler.GetChangeChain)
	g.GET("/pages/:pageKey/diff", versioningHandler.Diff)
	g.POST("/pages/:pageKey/merge", versioningHandler.Merge)
	g.POST("/pages/:pageKey/rollback-draft", versioningHandler.RollbackDraft)
	g.POST("/pages/:pageKey/rollback-publish", versioningHandler.RollbackPublish)
	g.POST("/pages/:pageKey/regenerate", versioningHandler.RegenerateProposal)
	g.POST("/pages/:pageKey/republish", versioningHandler.Republish)
	// Composite page: manually aggregate 2+ resources into a composite proposal (ProposalInbox accepts and publishes)
	g.POST("/pages/composite", versioningHandler.CreateCompositePage)
	// Composite page live preview: the same generation chain produces PageSpec without persisting it (consumed by editor preview).
	g.POST("/pages/composite/preview", versioningHandler.PreviewCompositePage)
	// Draft preview execution: the same chain rebuilds the draft spec then applies the same execution
	// gates as published pages (permissions/approval/contract snapshot); the editor "real preview"
	// runs here, bypassing published snapshots and persistence, reusing the console service core (snapshot from draft).
	g.POST("/pages/composite/preview/execute", console.NewHandler(console.NewService(ctx)).ExecuteDraftCompositeBinding)
	g.DELETE("/pages/:pageKey", versioningHandler.DeletePage)
}

// ============================================================================
// Console route registration
// ============================================================================
func registerConsoleRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	consoleSvc := console.NewService(ctx)
	consoleHandler := console.NewHandler(consoleSvc)
	g.GET("/menu", consoleHandler.Menu)
	g.GET("/pages", consoleHandler.Pages)
	g.GET("/pages/:pageKey", consoleHandler.Page)
	g.POST("/pages/:pageKey/bindings/:bindingId/execute", consoleHandler.ExecuteBinding)
}
