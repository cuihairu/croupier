package handler

import (
	"github.com/cuihairu/croupier/internal/api/auth"
	"github.com/cuihairu/croupier/internal/api/component"
	"github.com/cuihairu/croupier/internal/api/monitoring"
	settingsapi "github.com/cuihairu/croupier/internal/api/sitesettings"
	configpkg "github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/middleware/reqinfo"
	"github.com/cuihairu/croupier/internal/model"
	settings "github.com/cuihairu/croupier/internal/platform/settings"
	"github.com/cuihairu/croupier/internal/security/jwtutil"
	"github.com/cuihairu/croupier/internal/service"
	notify "github.com/cuihairu/croupier/internal/service/notify"
	permissionservice "github.com/cuihairu/croupier/internal/service/permission"
	"github.com/cuihairu/croupier/internal/svc"

	"fmt"
	"log/slog"

	"github.com/gin-gonic/gin"
)

func RegisterHandlers(r *gin.Engine, serverCtx *svc.ServiceContext) {
	// Inject client identity (IP/UA) into the request context for non-handler layers such as audit
	// (audit.AuditService.Log automatically adds WithIPAddress).
	r.Use(reqinfo.Middleware())
	registerUploadStaticRoute(r, serverCtx)
	v1 := r.Group("/api/v1")

	// The site settings handler must be created before the auth routes: registerAuthRoutes must inject
	// the "login-method hot refresh" callback (previously it was declared after its use, so the callback was never wired)
	siteSettingsHandler := settingsapi.NewHandler(settings.Current(), serverCtx.PlatformSettingModel)
	siteSettingsHandlerRef = siteSettingsHandler

	// Public routes (no authentication)
	registerAuthRoutes(v1.Group("/auth"), serverCtx)
	registerMetaRoutes(v1, serverCtx)
	registerMonitoringPublicRoutes(r, v1.Group("/monitoring"), serverCtx)
	// Prometheus exposition (mounted when telemetry.prometheus.enabled is on;
	// no auth - scrapers carry no JWT, the path is added to the AuthMiddleware allowlist dynamically)
	if serverCtx.Config.Telemetry.Prometheus.Enabled {
		r.GET(serverCtx.Config.Telemetry.Prometheus.PrometheusPath(),
			gin.WrapH(monitoring.NewPrometheusHandler(serverCtx)))
	}
	registerRegistryRoutes(v1.Group("/registry"), serverCtx) // public access
	registerOpenAPIReadRoutes(v1, serverCtx)
	registerPublicReleaseRoutes(v1, serverCtx) // client update check (public)
	registerCicdWebhookRoute(v1, serverCtx)    // external CI build status callback (public endpoint, integration token required, fail-closed)
	registerAlertInboundRoute(v1, serverCtx)   // third-party alert ingestion (public endpoint, HMAC signature check in handler)
	registerPublicConfigRoutes(v1, serverCtx)  // client config fetch (public, read-only)
	if serverCtx.Config.FeatureFlags.Enabled(configpkg.FlagSupport) {
		playerSupport := v1.Group("/", newSoftFeatureGuard(settings.Current()).guard(configpkg.FlagSupport))
		registerPlayerSupportRoutes(playerSupport, serverCtx) // player-side support (in-game SDK)
	}
	// Routes requiring authentication (use the Authority middleware)
	protected := v1.Group("/")
	protected.Use(serverCtx.Authority)
	// AUD-042: admin domains -> permission matrix (least-privilege). After JWT auth,
	// check permissions by route prefix + verb; paths not in the matrix (self-service/public/
	// service-layer-gated domains) are allowed through; a match yields 403 permission_denied.
	protected.Use(permissionMatrixGuard(serverCtx))

	// Site settings: public snapshot + admin writes (L3 override layer, handler created earlier)
	// Notification service: depends on Layered (channel config) and the message model (in-site messages).
	serverCtx.NotifyService = notify.New(settings.Current(), serverCtx.MessageModel)
	settingsapi.RegisterPublic(v1.Group("/public"), siteSettingsHandler)
	// Component templates (V4 three-layer composition): CRUD
	componentHandler := component.NewHandler(model.NewComponentTemplateModel(serverCtx.DB), model.NewFunctionContractModel(serverCtx.DB))
	componentHandler.Register(protected.Group("/component-templates"))
	// T2/D1: automatically rebuild component templates when contracts are saved/changed (manual regenerate becomes a fallback).
	// Package-level injection: ContractService is built on demand inside each API service, no per-site setter available.
	if regen := buildContractTemplateRegenerator(serverCtx, componentHandler); regen != nil {
		service.SetContractTemplateRegenerator(regen)
	}
	// RegisterAdmin paths already carry the /site prefix (PUT/DELETE /site/:key, GET /site/features, etc.),
	// so they must be mounted on the root group; mounting under "/site" would make /api/v1/site/site/... all 404.
	siteSettingsHandler.RegisterAdmin(protected.Group("/"))
	// File-side external service list (herald/alertInbound/serverStatus read-only display,
	// server-status-provider batch S3; unrelated to L3 layered settings, pure L2 snapshot).
	settingsapi.NewExternalServicesHandler(serverCtx.Config).Register(protected.Group("/"))
	// Login methods (external identity source L3 runtime config - Harbor mode: effective immediately on save)
	authSite := protected.Group("/site")
	authSite.GET("/auth", siteSettingsHandler.GetAuth)
	authSite.POST("/auth/test", siteSettingsHandler.TestAuthConnection)

	// Scope-dependent routes: endpoints requiring X-Game-ID/X-Env.
	// GameDBMiddleware is attached only to this group; it resolves the scope and injects it into the context.
	scoped := protected.Group("/")
	scoped.Use(svc.GameDBMiddleware(serverCtx))

	// Two-layer semantics for feature flags (docs/architecture/config-layering.md §4):
	//   L2 (featureFlags yaml) = deployment-level physical trimming; domains explicitly set to false do not
	//     register API routes (404), effective after restart;
	//   L3 (platform_settings features.*) = operations-level soft switches; routes register as usual,
	//     middleware intercepts at runtime (403 feature_disabled), effective immediately on save,
	//     and can only disable domains already enabled by L2 (combined L2 AND L3).
	flags := serverCtx.Config.FeatureFlags
	softFlags := newSoftFeatureGuard(settings.Current())

	// Scope-independent routes: endpoints not requiring game/env scope.
	{
		registerAdminRoutes(protected.Group("/admin"), serverCtx)
		registerGameRoutes(protected.Group("/games"), serverCtx)
		registerNodeRoutes(protected.Group("/nodes"), serverCtx)
		registerStorageRoutes(protected.Group("/storage"), serverCtx)
		registerAgentRoutes(protected.Group("/agent"), serverCtx)
		if flags.Enabled(configpkg.FlagOps) {
			opsSoft := protected.Group("/", softFlags.guard(configpkg.FlagOps))
			registerDBMonRoutes(opsSoft.Group("/dbmon"), serverCtx)
			registerAlertRoutes(opsSoft.Group("/alerts"), serverCtx)
			registerIncidentCategoryRoutes(opsSoft.Group("/incident-categories"), serverCtx)
			registerIncidentRoutes(opsSoft.Group("/incidents"), serverCtx)
			registerIncidentReportRoutes(opsSoft.Group("/incident-reports"), serverCtx)
			// External incident/bug REST (public endpoint, Bearer token check in handler) +
			// external token management (JWT + admin role); the incident domain is physically
			// trimmed along with the ops L2 switch, so the external API and dashboard routes come and go together.
			registerExternalIncidentRoutes(v1, opsSoft, serverCtx)
			registerBackupRoutes(opsSoft.Group("/backups"), serverCtx)
			registerCertificateRoutes(opsSoft.Group("/certificates"), serverCtx)
		}
		if flags.Enabled(configpkg.FlagExtensions) {
			extSoft := protected.Group("/", softFlags.guard(configpkg.FlagExtensions))
			registerExtensionRoutes(extSoft.Group("/extensions"), serverCtx)
			registerAgentExtensionRoutes(extSoft.Group("/agents"), serverCtx)
			registerPlatformRoutes(extSoft.Group("/platforms"), serverCtx)
		}
		if flags.Enabled(configpkg.FlagSupport) {
			supportSoft := protected.Group("/", softFlags.guard(configpkg.FlagSupport))
			registerFAQRoutes(supportSoft.Group("/faqs"), serverCtx)
		}
		registerMessageRoutes(protected.Group("/messages"), serverCtx)
		registerAnnouncementRoutes(protected.Group("/admin"), protected.Group("/"), serverCtx)
		registerMonitoringProtectedRoutes(protected.Group("/monitoring"), serverCtx)
		registerPermissionRoutes(protected.Group("/permissions"), serverCtx)
		registerProfileRoutes(protected.Group("/profile"), serverCtx)
		registerProviderRoutes(protected.Group("/providers"), serverCtx)
		registerRateLimitRoutes(protected.Group("/rate-limits"), serverCtx)
		registerRoleRoutes(protected.Group("/roles"), serverCtx)
		registerSchemaRoutes(protected.Group("/schemas"), serverCtx)
		registerTermsRoutes(protected.Group("/terms"), serverCtx)
		if flags.Enabled(configpkg.FlagDev) {
			devSoft := protected.Group("/", softFlags.guard(configpkg.FlagDev))
			registerBugRoutes(devSoft.Group("/bugs"), serverCtx)
			registerToolRoutes(devSoft.Group("/tools"), serverCtx)
			registerReleaseRoutes(devSoft.Group("/releases"), serverCtx)
			registerHotpatchRoutes(devSoft.Group("/hotpatches"), serverCtx)
			registerCicdRoutes(devSoft.Group("/cicd"), serverCtx)
		}
		registerRegistryShortcutRoutes(protected, serverCtx)
		registerAuditRoutes(protected, serverCtx)
	}

	// Scope-dependent routes
	{
		registerConsoleRoutes(scoped.Group("/console"), serverCtx)
		// Proposals are materialized per game/environment. They must use the
		// same resolved scope as registration, pages, and console execution.
		registerProposalRoutes(scoped.Group("/proposals"), serverCtx)
		registerFunctionRoutes(scoped.Group("/functions"), serverCtx)
		registerFunctionCallRoutes(scoped.Group("/function-calls"), serverCtx)
		registerFunctionMetadataRoutes(scoped.Group("/metadata"), serverCtx)
		if flags.Enabled(configpkg.FlagOps) {
			registerOpsRoutes(scoped.Group("/ops", softFlags.guard(configpkg.FlagOps)), serverCtx)
		}
		registerPageRoutes(scoped.Group("/pages"), serverCtx)
		registerMenuRoutes(scoped.Group("/menus"), serverCtx)
		if flags.Enabled(configpkg.FlagAnalytics) {
			registerAnalyticsRoutes(scoped.Group("/analytics", softFlags.guard(configpkg.FlagAnalytics)), serverCtx)
		}
		registerApprovalRoutes(scoped.Group("/approvals"), serverCtx)
		registerExecutionLogRoutes(scoped.Group("/execution-logs"), serverCtx)
		registerAssignmentRoutes(scoped.Group("/assignments"), serverCtx)
		registerConfigRoutes(scoped.Group("/configs"), serverCtx)
		// Online config explorer: read-only browsing across config centers (git/redis/nacos/db/croupier) +
		// emergency editing of writable sources (docs/research/config-workflows-analysis.md)
		registerConfigExplorerRoutes(scoped.Group("/config-explorer"), serverCtx)
		registerResourceRoutes(scoped.Group("/resources"), serverCtx)
		registerResourceCatalogRoutes(scoped.Group("/resource-catalog"), serverCtx)
		registerProviderSdkStatsRoutes(scoped.Group("/providers"), serverCtx)
		registerVersioningRoutes(scoped.Group("/versioning"), serverCtx)
		if flags.Enabled(configpkg.FlagSupport) {
			registerFeedbackRoutes(scoped.Group("/feedback"), serverCtx)
			// #21: tickets are game-scoped data (game_id/env row isolation); moved into the scoped group,
			// where GameDBMiddleware authorizes and injects based on the header scope (pages no longer carry their own game/env filter);
			// the L3 soft-switch guard is kept with the move.
			ticketSoft := scoped.Group("/", softFlags.guard(configpkg.FlagSupport))
			registerTicketRoutes(ticketSoft.Group("/tickets"), serverCtx)
		}
		registerPlayerRoutes(scoped.Group("/players"), serverCtx)
		registerTaskRoutes(scoped.Group("/tasks"), serverCtx)
		registerScheduleRoutes(scoped.Group("/schedules"), serverCtx)
		registerOpenAPISourceRoutes(scoped.Group("/openapi"), serverCtx)
	}
}

// siteSettingsHandlerRef lets registerAuthRoutes inject the login-method hot-refresh callback
// into site settings (assembly order: settings created before auth).
var siteSettingsHandlerRef *settingsapi.Handler

func registerAuthRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	// Same fail-closed semantics as the ServiceContext startup path (service_context.go resolveJWTSecret panics
	// directly) (AUD-008): ResolveSecret reports an error iff secret is empty and not in dev mode.
	// Never fall back to the public DevSecret here - that would silently downgrade production to
	// unsigned, forgeable tokens. On a normal startup, ctx.Config.Auth.JWTSecret has already been
	// written back during ServiceContext assembly; this branch is reachable only when routes are constructed
	// standalone (e.g. tests) or config is bypassed; panic is the correct outcome, not a log-only downgrade.
	jwtSecret, err := jwtutil.ResolveSecret(ctx.Config)
	if err != nil {
		// panic-ok: construction invariant - startup fails when JWT secret is missing, never silently
		// downgrading to forgeable unsigned tokens (see the comment above; reachable only via test/config bypass paths).
		panic(fmt.Sprintf("JWT secret not configured: %v", err))
	}
	authSvc := auth.NewService(ctx.AdminModel, permissionservice.NewPermissionService(ctx.DB), jwtSecret, ctx.OpsStateStore).
		WithGameModel(ctx.GameModel).
		WithAuditService(ctx.AuditService).
		WithRoleModel(model.NewRoleModel(ctx.DB)).
		WithOTPRecoveryModel(ctx.AdminOTPRecoveryModel).
		WithVerificationModel(ctx.EmailVerificationModel).
		WithRecoveryDB(ctx.DB).
		WithLoginLockout(ctx.Config.Auth.LoginLockout)
	// Initial assembly reads from layered settings (yaml initial values + database L3 overrides):
	// reading only ctx.Config would silently drop UI-saved login methods after a restart
	providers, err := auth.BuildIdentityProviders(settings.Current().AuthProviderConfig())
	if err != nil {
		slog.Default().Error("identity providers config invalid", "error", err)
	} else {
		providers.Attach(authSvc)
	}
	// Login-method hot refresh: rebuild identity providers immediately after site settings save auth.*
	// (L3 overrides yaml; invalid config is rejected and rolled back by PutKey, see sitesettings handler)
	if siteSettingsHandlerRef != nil {
		siteSettingsHandlerRef.SetAuthChangeCallback(authSvc.RefreshIdentityProviders)
	}
	authHandler := auth.NewHandler(authSvc)
	g.POST("/login", authHandler.Login)
	g.POST("/refresh", authHandler.Refresh)
	g.POST("/logout", ctx.Authority, authHandler.Logout)
	g.GET("/providers", authHandler.Providers)
	g.POST("/register", authHandler.Register)
	// Register email verification (second batch of #51c, all anonymous): token-as-credential verification callback +
	// username + email resend (service layer silently prevents enumeration).
	g.GET("/verify-email", authHandler.VerifyEmail)
	g.POST("/resend-verification", authHandler.ResendVerification)
	g.GET("/oidc/login", authHandler.OIDCLogin)
	g.GET("/oidc/callback", authHandler.OIDCCallback)
	g.GET("/github/login", authHandler.GitHubLogin)
	g.GET("/github/callback", authHandler.GitHubCallback)
	// WeChat QR login + custom OAuth2 (third batch of #51, all anonymous, semantics same as oidc/github).
	g.GET("/wechat/login", authHandler.WeChatLogin)
	g.GET("/wechat/callback", authHandler.WeChatCallback)
	g.GET("/generic/login", authHandler.GenericOAuthLogin)
	g.GET("/generic/callback", authHandler.GenericOAuthCallback)
	g.GET("/mfa/status", ctx.Authority, authHandler.MFAStatus)
	g.POST("/mfa/setup", ctx.Authority, authHandler.MFASetup)
	g.POST("/mfa/confirm", ctx.Authority, authHandler.MFAConfirm)
	g.POST("/mfa/disable", ctx.Authority, authHandler.MFADisable)
	g.POST("/check", ctx.Authority, authHandler.Check)
	g.POST("/check/batch", ctx.Authority, authHandler.BatchCheck)
}
