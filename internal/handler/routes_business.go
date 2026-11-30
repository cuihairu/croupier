package handler

import (
	"github.com/cuihairu/croupier/internal/api/announcement"
	"github.com/cuihairu/croupier/internal/api/approval"
	"github.com/cuihairu/croupier/internal/api/assignment"
	"github.com/cuihairu/croupier/internal/api/backup"
	"github.com/cuihairu/croupier/internal/api/certificate"
	"github.com/cuihairu/croupier/internal/api/config"
	"github.com/cuihairu/croupier/internal/api/configexplorer"
	executionlogapi "github.com/cuihairu/croupier/internal/api/executionlog"
	"github.com/cuihairu/croupier/internal/api/faq"
	"github.com/cuihairu/croupier/internal/api/feedback"
	"github.com/cuihairu/croupier/internal/api/hotpatch"
	"github.com/cuihairu/croupier/internal/api/message"
	"github.com/cuihairu/croupier/internal/api/permission"
	"github.com/cuihairu/croupier/internal/api/platform"
	"github.com/cuihairu/croupier/internal/api/profile"
	"github.com/cuihairu/croupier/internal/api/rate_limit"
	"github.com/cuihairu/croupier/internal/api/role"
	"github.com/cuihairu/croupier/internal/api/schema"
	supportapi "github.com/cuihairu/croupier/internal/api/support"
	"github.com/cuihairu/croupier/internal/api/terms"
	"github.com/cuihairu/croupier/internal/api/ticket"
	"github.com/cuihairu/croupier/internal/svc"

	"github.com/gin-gonic/gin"
)

// ============================================================================
// Approval route registration
// ============================================================================
func registerExecutionLogRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	execLogHandler := executionlogapi.NewHandler(executionlogapi.NewService(ctx))
	g.GET("/", execLogHandler.List)
	// #33: operator aggregation options (static segment, coexists with /:id)
	g.GET("/operator-options", execLogHandler.OperatorOptions)
	g.GET("/:id", execLogHandler.Get)
}

func registerApprovalRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	approvalSvc := approval.NewService(ctx)
	approvalHandler := approval.NewHandler(approvalSvc)
	g.GET("/", approvalHandler.List)
	g.GET("/:id", approvalHandler.Get)
	g.POST("/:id/approve", approvalHandler.Approve)
	g.POST("/:id/reject", approvalHandler.Reject)
}

// ============================================================================
// Assignment route registration
// ============================================================================
func registerAssignmentRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	assignmentSvc := assignment.NewService(ctx)
	assignmentHandler := assignment.NewHandler(assignmentSvc)
	g.GET("", assignmentHandler.List)
	g.GET("/", assignmentHandler.List)
	g.GET("/history", assignmentHandler.History)
	g.PUT("", assignmentHandler.Update)
	g.PUT("/", assignmentHandler.Update)
}

// ============================================================================
// Backup route registration
// ============================================================================
func registerBackupRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	backupSvc := backup.NewService(ctx)
	backupHandler := backup.NewHandler(backupSvc)
	g.GET("", backupHandler.List)
	g.GET("/", backupHandler.List)
	g.POST("", backupHandler.Create)
	g.POST("/", backupHandler.Create)
	g.DELETE("/:id", backupHandler.Delete)
	g.GET("/:id/download", backupHandler.Download)
}

// ============================================================================
// Certificate route registration
// ============================================================================
func registerCertificateRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	certificateSvc := certificate.NewService(ctx)
	certificateHandler := certificate.NewHandler(certificateSvc)
	g.GET("", certificateHandler.List)
	g.GET("/", certificateHandler.List)
	g.POST("", certificateHandler.Add)
	g.POST("/", certificateHandler.Add)
	g.GET("/:id", certificateHandler.Get)
	g.POST("/:id/check", certificateHandler.Check)
	g.DELETE("/:id", certificateHandler.Delete)
	g.GET("/stats", certificateHandler.Stats)
	g.POST("/alerts", certificateHandler.AddAlert)
	g.GET("/alerts", certificateHandler.AlertsList)
	g.POST("/check-all", certificateHandler.CheckAll)
	g.GET("/domain-info", certificateHandler.DomainInfo)
	g.GET("/expiring", certificateHandler.Expiring)
}

// ============================================================================
// Config route registration
// ============================================================================
func registerConfigRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	configSvc := config.NewService(ctx)
	configHandler := config.NewHandler(configSvc)
	g.GET("", configHandler.List)
	g.GET("/", configHandler.List)
	// Excel online config: upload .xlsx / compile Univer snapshot -> ConfigVersion(ns=gameplay)
	g.POST("/excel/import", configHandler.ImportExcel)
	g.POST("/excel/compile", configHandler.CompileExcelSnapshot)
	g.POST("", configHandler.Upsert)
	g.POST("/", configHandler.Upsert)
	g.GET("/version", configHandler.GetVersion)
	g.GET("/versions", configHandler.ListVersions)
	g.GET("/:id", configHandler.Get)
	g.PUT("/:id", configHandler.Save)
	g.POST("/:id/validate", configHandler.Validate)
	g.GET("/:id/versions", configHandler.ListVersionsByID)
	g.GET("/:id/versions/:version", configHandler.GetVersionByID)
	// SSE config change subscription (notifications carry only the version; data is pulled)
	g.GET("/watch", config.NewWatchHandler(config.NewWatchService(ctx)).Watch)
}

// ============================================================================
// Config Explorer route registration
// ============================================================================
func registerConfigExplorerRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	explorerSvc := configexplorer.NewService(ctx)
	explorerHandler := configexplorer.NewHandler(explorerSvc)
	g.GET("/sources", explorerHandler.ListBindings)
	g.POST("/sources", explorerHandler.UpsertBinding)
	g.DELETE("/sources/:id", explorerHandler.DeleteBinding)
	g.GET("/tree", explorerHandler.List)
	g.GET("/file", explorerHandler.Read)
	g.PUT("/file", explorerHandler.Write)
}

// ============================================================================
// FAQ route registration
// ============================================================================
func registerFAQRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	faqSvc := faq.NewService(ctx)
	faqHandler := faq.NewHandler(faqSvc)
	g.GET("", faqHandler.List)
	g.GET("/", faqHandler.List)
	g.POST("", faqHandler.Create)
	g.POST("/", faqHandler.Create)
	g.PUT("/:id", faqHandler.Update)
	g.DELETE("/:id", faqHandler.Delete)
	// Player feedback votes (helpful/not helpful) drive the FAQ content governance queue
	g.POST("/:id/vote", faqHandler.Vote)
	g.GET("/categories", faqHandler.Categories)
}

// ============================================================================
// Feedback route registration
// ============================================================================
func registerFeedbackRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	feedbackSvc := feedback.NewService(ctx)
	feedbackHandler := feedback.NewHandler(feedbackSvc)
	g.GET("", feedbackHandler.List)
	g.GET("/", feedbackHandler.List)
	g.POST("", feedbackHandler.Create)
	g.POST("/", feedbackHandler.Create)
	g.PUT("/:id", feedbackHandler.Update)
	g.DELETE("/:id", feedbackHandler.Delete)
	g.GET("/stats", feedbackHandler.Stats)
	// One-click feedback to ticket (carries player context; idempotent: repeat conversion returns the original ticket)
	g.POST("/:id/convert", feedbackHandler.ConvertToTicket)
}

// ============================================================================
// Announcement route registration
// ============================================================================
func registerAnnouncementRoutes(adminGroup, userGroup *gin.RouterGroup, ctx *svc.ServiceContext) {
	announcementSvc := announcement.NewService(ctx)
	announcementHandler := announcement.NewHandler(announcementSvc)
	// Admin side
	ag := adminGroup.Group("/announcements")
	{
		ag.GET("", announcementHandler.List)
		ag.GET("/", announcementHandler.List)
		ag.POST("", announcementHandler.Create)
		ag.POST("/", announcementHandler.Create)
		ag.PUT("/:id", announcementHandler.Update)
		ag.DELETE("/:id", announcementHandler.Delete)
	}
	// User side
	ug := userGroup.Group("/announcements")
	{
		ug.GET("/active", announcementHandler.Active)
		ug.POST("/:id/dismiss", announcementHandler.Dismiss)
	}
}

// ============================================================================
// Message route registration
// ============================================================================
func registerMessageRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	messageSvc := message.NewService(ctx)
	messageHandler := message.NewHandler(messageSvc, ctx.Config.SSE)
	// Admin broadcast (handler checks the admin role; the /admin/:id wildcard conflicts
	// with the static segment for the same method, so it is mounted as a static path here)
	g.POST("/broadcast", messageHandler.Broadcast)
	g.GET("", messageHandler.List)
	g.GET("/", messageHandler.List)
	g.POST("", messageHandler.Send)
	g.POST("/", messageHandler.Send)
	g.GET("/:id", messageHandler.Get)
	g.POST("/:id/read", messageHandler.Read)
	g.GET("/unread-count", messageHandler.UnreadCount)
	g.GET("/stream", messageHandler.Stream)
}

func registerPermissionRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	permissionSvc := permission.NewService(ctx)
	permissionHandler := permission.NewHandler(permissionSvc)
	g.GET("", permissionHandler.List)
	g.GET("/", permissionHandler.List)
	g.GET("/:id", permissionHandler.Detail)
}

// ============================================================================
// Platform route registration
// ============================================================================
func registerPlatformRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	platformSvc := platform.NewService(ctx)
	platformHandler := platform.NewHandler(platformSvc)
	g.POST("/call", platformHandler.Call)
	g.GET("", platformHandler.List)
	g.GET("/", platformHandler.List)
	g.GET("/:platform/methods", platformHandler.Methods)
}

// ============================================================================
// Profile route registration
// ============================================================================
func registerProfileRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	profileSvc := profile.NewService(ctx.AdminModel, ctx.GameModel, ctx.RoleModel, ctx.OpsStateStore).
		WithDB(ctx.DB).
		// Avatar object key -> currently accessible URL; without object storage, falls back to a /uploads/ relative path.
		WithObjectStore(ctx.ObjectStore).
		// Invalidate the admin cache after profile updates (caches the whole row, including Avatar).
		WithCacheInvalidator(ctx.InvalidateAdminCache).
		// SMS channel availability (reports unavailable when not configured; frontend disables the switch accordingly)
		WithSMSRegistry(ctx.SMSRegistry)
	profileHandler := profile.NewHandler(profileSvc)
	g.GET("", profileHandler.GetProfile)     // /api/v1/profile
	g.GET("/", profileHandler.GetProfile)    // /api/v1/profile/
	g.PUT("", profileHandler.UpdateProfile)  // /api/v1/profile
	g.PUT("/", profileHandler.UpdateProfile) // /api/v1/profile/
	g.PUT("/password", profileHandler.ChangePassword)
	g.GET("/permissions", profileHandler.GetPermissions)
	g.GET("/notification-channels", profileHandler.GetNotificationChannels)
	g.GET("/games", profileHandler.GetGames)
	g.PATCH("/scope", profileHandler.UpdateScope)
}

func registerRoleRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	roleSvc := role.NewService(ctx)
	roleHandler := role.NewHandler(roleSvc)
	g.GET("", roleHandler.RolesList)
	g.GET("/", roleHandler.RolesList)
	g.POST("", roleHandler.RoleCreate)
	g.POST("/", roleHandler.RoleCreate)
	g.GET("/:id", roleHandler.RoleDetail)
	g.PUT("/:id", roleHandler.RoleUpdate)
	g.DELETE("/:id", roleHandler.RoleDelete)
	g.PUT("/:id/permissions", roleHandler.RoleUpdate)
}

// ============================================================================
// RateLimit route registration
// ============================================================================
func registerRateLimitRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	rateLimitSvc := rate_limit.NewService(ctx)
	rateLimitHandler := rate_limit.NewHandler(rateLimitSvc)
	g.GET("", rateLimitHandler.List)
	g.GET("/", rateLimitHandler.List)
	g.GET("/:id", rateLimitHandler.Get)
	g.PUT("", rateLimitHandler.Upsert)
	g.PUT("/", rateLimitHandler.Upsert)
	g.DELETE("/:id", rateLimitHandler.Delete)
	g.POST("/preview", rateLimitHandler.Preview)
}

// ============================================================================
// Schema route registration
// ============================================================================
func registerSchemaRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	schemaSvc := schema.NewService(ctx)
	schemaHandler := schema.NewHandler(schemaSvc)
	g.GET("", schemaHandler.List)
	g.GET("/", schemaHandler.List)
	g.POST("", schemaHandler.Create)
	g.POST("/", schemaHandler.Create)
	g.GET("/:id", schemaHandler.Get)
	g.PUT("/:id", schemaHandler.Update)
	g.DELETE("/:id", schemaHandler.Delete)
	g.POST("/:id/validate", schemaHandler.Validate)
	g.POST("/raw-validate", schemaHandler.RawValidate)
	g.GET("/:id/ui-config", schemaHandler.GetUIConfig)
	g.PUT("/:id/ui-config", schemaHandler.UpdateUIConfig)
}

// ============================================================================
// Terms route registration
// ============================================================================
func registerTermsRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	termsSvc := terms.NewService(ctx)
	termsHandler := terms.NewHandler(termsSvc)
	g.GET("", termsHandler.List)
	g.GET("/", termsHandler.List)
	g.PUT("", termsHandler.Upsert)
	g.PUT("/", termsHandler.Upsert)
	g.DELETE("", termsHandler.Delete)
	g.DELETE("/", termsHandler.Delete)
}

// ============================================================================
// Ticket route registration
// ============================================================================
func registerTicketRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	ticketSvc := ticket.NewService(ctx)
	ticketHandler := ticket.NewHandler(ticketSvc)
	g.GET("", ticketHandler.List)
	g.GET("/", ticketHandler.List)
	// #21: category/assignee filter options are aggregated server-side (client-side derivation is forbidden on the page)
	g.GET("/filter-options", ticketHandler.FilterOptions)
	g.POST("", ticketHandler.Create)
	g.POST("/", ticketHandler.Create)
	g.GET("/:id", ticketHandler.Get)
	g.PUT("/:id", ticketHandler.Update)
	g.DELETE("/:id", ticketHandler.Delete)
	g.POST("/:id/transition", ticketHandler.Transition)
	// Satisfaction rating (CSAT, only resolved/closed tickets; reopening clears the score)
	g.POST("/:id/rate", ticketHandler.Rate)
	// Escalate to a bug (bug-tracking P2: carries player context, source=ticket for traceback)
	g.POST("/:id/convert-bug", ticketHandler.ConvertToBug)
	// bug<->ticket many-to-many links (#25): ticket side lists/adds/removes bug links
	g.GET("/:id/bugs", ticketHandler.ListBugs)
	g.POST("/:id/bugs", ticketHandler.LinkBug)
	g.DELETE("/:id/bugs/:bugId", ticketHandler.UnlinkBug)
	g.GET("/:id/comments", ticketHandler.GetComments)
	g.POST("/:id/comments", ticketHandler.CreateComment)
}

func registerPlayerSupportRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	supportapi.RegisterPlayerRoutes(g, ctx)
}

func registerPublicConfigRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	pub := config.NewPublicHandler(config.NewPublicService(ctx))
	g.GET("/public/configs", pub.List)
}

func registerHotpatchRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	hpSvc := hotpatch.NewService(ctx)
	hpHandler := hotpatch.NewHandler(hpSvc)
	g.GET("", hpHandler.List)
	g.GET("/", hpHandler.List)
	g.POST("", hpHandler.Create)
	g.POST("/", hpHandler.Create)
	g.POST("/:id/package", hpHandler.UploadPackage)
	g.POST("/:id/transition", hpHandler.Transition)
	g.POST("/:id/results", hpHandler.ReportResult)
}
