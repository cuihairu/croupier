package svc

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"log/slog"

	"github.com/cuihairu/croupier/core/transport"
	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/cache"
	"github.com/cuihairu/croupier/internal/cluster"
	"github.com/cuihairu/croupier/internal/config"
	extensioncatalog "github.com/cuihairu/croupier/internal/core/extension/catalog"
	extensioninstallation "github.com/cuihairu/croupier/internal/core/extension/installation"
	extensionmanifest "github.com/cuihairu/croupier/internal/core/extension/manifest"
	extensionruntime "github.com/cuihairu/croupier/internal/core/extension/runtime"
	extensionsync "github.com/cuihairu/croupier/internal/core/extension/sync"
	"github.com/cuihairu/croupier/internal/db/dbctx"
	"github.com/cuihairu/croupier/internal/db/migrate"
	"github.com/cuihairu/croupier/internal/db/router"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/ops/deploy"
	"github.com/cuihairu/croupier/internal/ops/provision"
	alertrule "github.com/cuihairu/croupier/internal/platform/alertrule"
	"github.com/cuihairu/croupier/internal/platform/approvals"
	"github.com/cuihairu/croupier/internal/platform/configsource"
	devopssessions "github.com/cuihairu/croupier/internal/platform/devopssessions"
	dispatch "github.com/cuihairu/croupier/internal/platform/dispatch"
	"github.com/cuihairu/croupier/internal/platform/executionlog"
	objstore "github.com/cuihairu/croupier/internal/platform/objstore"
	"github.com/cuihairu/croupier/internal/platform/outlet"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/platform/settings"
	"github.com/cuihairu/croupier/internal/platform/tlsutil"
	"github.com/cuihairu/croupier/internal/platform/vault"
	policymgr "github.com/cuihairu/croupier/internal/policy"
	"github.com/cuihairu/croupier/internal/powerops"
	extensiongorm "github.com/cuihairu/croupier/internal/repo/gorm/extension"
	jwtutil "github.com/cuihairu/croupier/internal/security/jwtutil"
	notify "github.com/cuihairu/croupier/internal/service/notify"
	"github.com/cuihairu/croupier/internal/service/permission"
	scheduler "github.com/cuihairu/croupier/internal/tasks/scheduler"
	"github.com/cuihairu/croupier/internal/telemetry"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// AgentSessionResolver resolves the session caller for online agents (ops proxy invocation entry).
type AgentSessionResolver interface {
	ResolveSessionCaller(agentID string) (transport.SessionCaller, bool)
}

type ServiceContext struct {
	Config        config.Config
	Authority     gin.HandlerFunc
	AdminManager  *AdminManager
	OpsStateStore *OpsStateStore
	DB            *gorm.DB
	// Router manages per-game databases when Config.Database.MultiGame is
	// enabled. It is nil in legacy single-database mode.
	Router            *router.Router
	PermissionService *permission.PermissionService
	RegistryStore     *reg.Store
	Dispatcher        *dispatch.Dispatcher
	// AgentSessions resolves online agent sessions (ops proxy invocation: cron/service list).
	AgentSessions AgentSessionResolver
	Cache         cache.CacheStore
	CacheHelper   *cache.CacheHelper

	AnalyticsFiltersLock *sync.RWMutex

	ApprovalsStore approvals.Store
	PolicyManager  *policymgr.Manager
	AuditService   *audit.AuditService

	ObjectStore objstore.Store
	// SMSRegistry holds the SMS provider instance; not wired by default (NewSMSRegistry),
	// so the profile center honestly reports "SMS channel not connected" instead of pretending it is enabled.
	SMSRegistry *approvals.SMSRegistry
	Telemetry   *telemetry.GameTelemetryService

	// Agent Ops support
	MetricsStore         *reg.MetricsStore
	LogStore             *reg.LogStore
	SystemInfoCache      *reg.SystemInfoCache
	AgentSessionResolver dispatch.AgentSessionResolver

	// DevopsSessions is the devops session relay operations surface (AGENT-002): the panel opens/inputs into/closes
	// SSH sessions via the server proxy (REST entry); nil = not wired (the endpoint honestly reports 503
	// devops_relay_not_configured).
	DevopsSessions *devopssessions.Hub

	// ServerProbes is the server local probe surface (R3 server-side kernel wiring): an empty section means
	// not wired (nil), and the manual diagnostics endpoint honestly reports "probe surface not configured".
	ServerProbes *ServerProbeManager

	// Provision is the cloud resource provisioning engine (OPS-001): when provision.enabled=false it is
	// not wired (nil), and the /ops/provision endpoint honestly reports 503 provision_not_configured.
	Provision *provision.Orchestrator

	// Powerops is the remote power management orchestration (OPS power management, docs/design/ops-power-management.md):
	// when powerops.enabled=false it is not wired (nil), and the /ops/power endpoint honestly reports
	// 503 powerops_not_configured.
	Powerops *powerops.Orchestrator

	// Deployments is the ops deployment/release orchestration (OPS-004): package repo registration + batched release orders + health gates + rollback.
	// Wired after DB and ObjectStore are ready; when nil the /ops/deploy endpoint honestly reports 503.
	Deployments        *deploy.Orchestrator
	DeployPackageModel *model.DeployPackageModel
	DeploymentModel    *model.DeploymentModel

	AdminModel             *model.AdminModel
	AdminOTPRecoveryModel  *model.AdminOTPRecoveryCodeModel
	EmailVerificationModel *model.EmailVerificationModel
	AlertModel             *model.AlertModel
	BehaviorModel          *model.BehaviorModel
	RetentionModel         *model.RetentionModel
	PaymentsModel          *model.PaymentsModel

	// RetentionRecomputer is the manual cohort-retention recompute capability
	// (DATA-005), wired by the server process together with the periodic
	// runner. Nil when the analytics warehouse is disabled, in which case the
	// /analytics/retention/recompute endpoint honestly reports 503.
	RetentionRecomputer  RetentionRecomputer
	BackupModel          *model.BackupModel
	AlertRuleModel       *model.AlertRuleModel
	FAQModel             *model.FAQModel
	FeedbackModel        *model.FeedbackModel
	GameModel            *model.GameModel
	PlayerModel          *model.PlayerModel
	ProfileModel         *model.ProfileModel
	FunctionModel        *model.FunctionModel
	TermDictModel        *model.TermDictionaryModel
	RoleModel            *model.RoleModel
	NodeModel            *model.NodeModel
	PermissionModel      *model.PermissionModel
	RateLimitModel       *model.RateLimitModel
	SupportModel         *model.SupportModel
	TicketModel          *model.TicketModel
	BugModel             *model.BugModel
	ToolModel            *model.ToolLinkModel
	CicdIntegrationModel *model.CicdIntegrationModel
	CicdBuildModel       *model.CicdBuildModel
	ReleaseModel         *model.GameReleaseModel
	HotpatchModel        *model.HotpatchModel
	DBSourceModel        *model.DBSourceModel
	PlatformSettingModel *model.PlatformSettingModel
	MessageModel         *model.MessageModel
	// NotifyService dispatches approval/alert events to configured channels (in-app messages/DingTalk/webhook/email).
	// Injected when the handler is wired (depends on the settings.Layered singleton).
	NotifyService *notify.Service
	// ExecutionLogWriter is the async execution-log writer (R1); Run() is started by the server,
	// nil when enabled=false.
	ExecutionLogWriter *executionlog.Writer
	ExecutionLogModel  *model.ExecutionLogModel
	// LogRetention is the execution-log retention cleaner (R3 + #54 manual cleanup entry);
	// nil when ExecutionLog is disabled.
	LogRetention *executionlog.Retention
	// retentionCancel cancels the LogRetention background sweep loop (used by Close teardown);
	// nil when ExecutionLog is disabled.
	retentionCancel context.CancelFunc
	// Scheduler is the cron scheduled-task dispatch loop (started by StartScheduler).
	Scheduler *scheduler.Manager
	// ReportRunner is the server-local report execution surface (the scheduler injects
	// scheduler.LocalRunner for Kind=incident_report); injected via SetReportRunner at cmd/server startup.
	ReportRunner scheduler.LocalRunner
	// OutletManager is the alert outlet chain manager (built by registerOutlets; nil
	// when MetricsStore is missing). Report dispatch fans out through it to in-app/external outlets.
	OutletManager *outlet.Manager
	// StationSink is the in-app notification persistence surface (the messageSink built by registerOutlets).
	StationSink outlet.MessageSink
	// Vault is the secret vault (vault-provider design §4; built by wireVault). The unified
	// credential access surface — nil when enabled=false; call sites migrate point by point (todo 4251).
	Vault vault.Provider
	// Secrets is the resolver that expands vault:// references inside credential values (wired in
	// NewServiceContext, never nil): with the vault enabled, references expand via the provider; when disabled,
	// references fail closed with an error while inline values pass through (zero behavior change for existing deployments).
	Secrets vault.Resolver
	// Cluster is the multi-instance HA runtime (nil when not enabled).
	Cluster *ClusterRuntime
	// ClusterReadiness is the cluster readiness surface (ARCH-004): created when cluster.enabled
	// (even if degraded at startup), used by the /readyz decision and /healthz cluster component observation;
	// nil when the cluster is not enabled.
	ClusterReadiness         *cluster.Readiness
	CertificateModel         *model.CertificateModel
	ConfigVersionModel       *model.ConfigVersionModel
	ConfigSourceBindingModel *model.ConfigSourceBindingModel
	TaskScheduleModel        *model.TaskScheduleModel

	// Page Spec models
	PageSpecModel             *model.PageSpecModel
	PublishedPageSpecModel    *model.PublishedPageSpecModel
	PageVersionModel          *model.PageVersionModel
	OpenAPISourceModel        *model.OpenAPISourceModel
	OpenAPISourceBindingModel *model.OpenAPISourceBindingModel
	MenuModel                 *model.MenuItemModel
	// MenuSeeder is the lazy default menu seeder (T-M10): on first visit to an empty scope, the menu read path imports
	// the default-menus.json skeleton from the bootstrap directory. Missing/empty file → Disabled no-op.
	MenuSeeder *MenuSeeder

	// Agent Session persistence
	AgentSessionModel *reg.AgentSessionModel

	// Version info (injected by the build script via ldflags)
	ServerVersion   string
	ServerGitCommit string
	ServerBuildTime string

	// StartTime records the server start time
	StartTime time.Time

	Extensions *ExtensionServices

	// closeOnce guards Close() (ARCH-017: idempotent flush + pool release teardown).
	closeOnce sync.Once

	// closerFns holds cleanup functions invoked before pool release when the service exits (AUD-024: long-lived
	// workers such as the ops runbook terminal-state recovery loop are released with the service). Registration must
	// complete before Close (during init); closerMu keeps registration and release concurrency-safe.
	closerMu  sync.Mutex
	closerFns []func()
}

type ExtensionServices struct {
	Catalog      *extensioncatalog.Service
	Manifest     *extensionmanifest.Service
	Installation *extensioninstallation.Service
	Runtime      *extensionruntime.Service
	Sync         *extensionsync.Service
}

func NewServiceContext(c config.Config, opts ...Option) (result *ServiceContext) {
	// Vault first (todo 4251): the DB DSN and subsequent wiring credentials may be vault:// references,
	// so the provider/resolver must be in place before openDatabase; the resolver is also injected
	// into the settings layer (expanded at the L3 credential key read boundary).
	vaultProvider := newVaultProvider(c)
	secrets := vault.NewResolver(vaultProvider)
	settings.SetSecretResolver(secrets)

	// Initialize the database connection. The dataSource log never echoes inline plaintext (vault red line):
	// vault:// references are printed as-is (the path is not secret); for the inline form only the driver is logged.
	if vault.IsVaultRef(c.Database.DataSource) {
		slog.Default().Info("Connecting to database", "driver", c.Database.Driver, "dataSource", c.Database.DataSource)
	} else {
		slog.Default().Info("Connecting to database", "driver", c.Database.Driver)
	}
	db, err := openDatabase(c, secrets)
	if err != nil {
		// panic-ok: during NewServiceContext startup wiring, an unreachable DB is an unrecoverable
		// startup failure (CR-FIX-22 exemption list).
		panic(fmt.Sprintf("Failed to connect to database: %v", err))
	}
	// Startup failures panic before the caller can take ownership. Track resources
	// as they are acquired and use the normal shutdown order on that path.
	ctx := &ServiceContext{DB: db}
	defer func() {
		if result == nil {
			ctx.Close()
		}
	}()
	slog.Default().Info("Database connected successfully")

	// Auto-migrate database models
	slog.Default().Info("Starting database migration")
	multiGame := c.Database.MultiGame
	migrateCtx := context.Background()
	if multiGame {
		if _, err := migrateMeta(migrateCtx, db); err != nil {
			// panic-ok: a startup migration failure stops the database on the old version; unrecoverable (CR-FIX-22).
			panic(fmt.Sprintf("Failed to migrate meta database: %v", err))
		}
	} else {
		if _, err := migrate.EnsureUpToDate(migrateCtx, db, migrate.ScopeSingle, autoMigrate); err != nil {
			// panic-ok: a startup migration failure stops the database on the old version; unrecoverable (CR-FIX-22).
			panic(fmt.Sprintf("Failed to migrate database: %v", err))
		}
	}
	slog.Default().Info("Database migration completed successfully", "multiGame", multiGame)

	// Create the per-game database router (when multiGame is enabled)
	if multiGame {
		ctx.Router = newGameRouter(c, db, secrets)
		slog.Default().Info("Database-per-game router initialized")
	}

	// Create services
	permissionService := permission.NewPermissionService(db)

	// Model instances (kept in one place so the logic layer can reuse them)
	adminModel := model.NewAdminModel(db)
	adminOTPRecoveryModel := model.NewAdminOTPRecoveryCodeModel(db)
	emailVerificationModel := model.NewEmailVerificationModel(db)
	alertModel := model.NewAlertModel(db)
	behaviorModel := model.NewBehaviorModel(db)
	retentionModel := model.NewRetentionModel(db)
	paymentsModel := model.NewPaymentsModel(db)
	backupModel := model.NewBackupModel(db)
	alertRuleModel := model.NewAlertRuleModel(db)
	faqModel := model.NewFAQModel(db)
	feedbackModel := model.NewFeedbackModel(db)
	gameModel := model.NewGameModel(db)
	playerModel := model.NewPlayerModel(db)
	profileModel := model.NewProfileModel(db)
	functionModel := model.NewFunctionModel(db)
	termDictModel := model.NewTermDictionaryModel(db)
	roleModel := model.NewRoleModel(db)
	nodeModel := model.NewNodeModel(db)
	permissionModel := model.NewPermissionModel(db)
	rateLimitModel := model.NewRateLimitModel(db)
	supportModel := model.NewSupportModel(db)
	ticketModel := model.NewTicketModel(db)
	bugModel := model.NewBugModel(db)
	toolModel := model.NewToolLinkModel(db)
	cicdIntegrationModel := model.NewCicdIntegrationModel(db)
	cicdBuildModel := model.NewCicdBuildModel(db)
	releaseModel := model.NewGameReleaseModel(db)
	hotpatchModel := model.NewHotpatchModel(db)
	dbSourceModel := model.NewDBSourceModel(db)
	platformSettingModel := model.NewPlatformSettingModel(db)
	messageModel := model.NewMessageModel(db)
	certificateModel := model.NewCertificateModel(db)
	configVersionModel := model.NewConfigVersionModel(db)
	configSourceBindingModel := model.NewConfigSourceBindingModel(db)
	// The config browser's croupier data source adapter reuses the shared ConfigVersionModel
	configsource.SetCroupierVersionModel(configVersionModel)
	taskScheduleModel := model.NewTaskScheduleModel(db)
	deployPackageModel := model.NewDeployPackageModel(db)
	deploymentModel := model.NewDeploymentModel(db)

	// game_envs is the authoritative scope and routing registry. Older
	// deployments stored environments only in games.envs JSON, so backfill
	// missing rows before any authenticated request can resolve a scope.
	databaseNameFor := router.DefaultGameDBName
	if ctx.Router != nil {
		databaseNameFor = ctx.Router.NameForGame
	}
	if created, err := gameModel.BackfillEnvBindings(context.Background(), databaseNameFor); err != nil {
		// panic-ok: a startup backfill failure means the game/env binding layer is incomplete; starting in a
		// degraded state amplifies into routing to the wrong database (CR-FIX-22 exemption list).
		panic(fmt.Sprintf("failed to backfill game environment bindings: %v", err))
	} else if created > 0 {
		slog.Default().Info("backfilled game environment bindings", "created", created)
	}

	// Page Spec models
	pageSpecModel := model.NewPageSpecModel(db)
	publishedPageSpecModel := model.NewPublishedPageSpecModel(db)
	pageVersionModel := model.NewPageVersionModel(db)
	openAPISourceModel := model.NewOpenAPISourceModel(db)
	openAPISourceBindingModel := model.NewOpenAPISourceBindingModel(db)
	menuModel := model.NewMenuItemModel(db)

	// Agent Session Model for database persistence
	agentSessionModel := reg.NewAgentSessionModel(db)

	// Create the admin manager (JSON-file based)
	configDir := resolveBootstrapAuthDir(c)
	slog.Default().Info("Initializing AdminManager", "configDir", configDir)
	adminManager := NewAdminManager(configDir)
	if err := adminManager.Initialize(); err != nil {
		// If initialization fails, log the error but do not stop the service
		slog.Default().Error("Failed to initialize AdminManager", "error", err)
		// This lets the service start, though login may be limited
		// In production this error should be handled more strictly
	} else {
		// Log the number of loaded admins
		admins := adminManager.ListAdmins()
		slog.Default().Info("AdminManager initialized", "loadedAdmins", len(admins), "configDir", configDir)
		if len(admins) == 0 {
			slog.Default().Warn("No admins loaded from config, admin accounts will not be created")
		}
	}

	// Default menu seeds (T-M10): default-menus.json from the bootstrap directory; missing/empty →
	// disabled; parse failure logs Error and disables (startup is not blocked; menus can still be created manually).
	menuSeeds, err := LoadSeedMenus(configDir)
	if err != nil {
		slog.Default().Error("Default menu seeds disabled: invalid file", "error", err)
	} else if len(menuSeeds) > 0 {
		slog.Default().Info("Default menu seeds enabled", "count", len(menuSeeds), "configDir", configDir)
	}

	opsStateStore := NewOpsStateStore(resolveBootstrapBaseDir(c))

	objectStore, err := initObjectStore(context.Background(), c.Storage, secrets)
	if err != nil {
		// panic-ok: an object store init failure during startup wiring is an unrecoverable
		// configuration error (CR-FIX-22 exemption list).
		panic(fmt.Sprintf("Failed to initialize object store: %v", err))
	}

	approvalsStore, err := approvals.NewSQLStore(db)
	if err != nil {
		// panic-ok: an approvals store init failure during startup wiring leaves the approval surface
		// unavailable; unrecoverable (CR-FIX-22 exemption list).
		panic(fmt.Sprintf("failed to initialize approvals SQL store: %v", err))
	}

	// Initialize the audit service. The error branch was removed (previously if err != nil degraded to nil):
	// NewSQLAuditStore only errors on a nil db, while db here comes from openDatabase,
	// which already panics on failure at the top of the function, so it is never nil.
	auditStore, _ := audit.NewSQLAuditStore(db)
	var auditSvc *audit.AuditService
	if auditStore != nil {
		auditSvc = audit.NewAuditService(auditStore, nil)
		// ARCH-007 D4 write-failure policy: strict by default (fail-closed),
		// best_effort only on explicit config. SetWriteFailurePolicy maps
		// empty/unknown values back to strict, so an absent knob keeps the
		// default.
		if c.Audit.WriteFailurePolicy != "" {
			auditSvc.SetWriteFailurePolicy(c.Audit.WriteFailurePolicy)
		}
		slog.Default().Info("AuditService initialized",
			"writeFailurePolicy", auditSvc.WriteFailurePolicy())
	}

	// Execution-log writer (R1): async batched persistence; failures do not affect the main execution path
	// The retention background loop's ctx must be cancellable: ServiceContext.Close stops both
	// the Writer and Retention (previously bound to context.Background() it never exited; while tests teardown
	// temp dirs, in-flight sweeps still lazily opened sqlite via the router, racing with RemoveAll).
	if c.ExecutionLog.IsEnabled() && db != nil {
		// multiGame: route entries to the matching physical database by game+env (otherwise reads/writes hit the wrong database).
		// Note the typed-nil: the router interface is passed in only when multiGame is enabled.
		var execLogRouter executionlog.DBRouter
		if ctx.Router != nil {
			execLogRouter = ctx.Router
		}
		ctx.ExecutionLogWriter = executionlog.NewWriter(db, executionlog.Config{
			Enabled:         true,
			MaxPayloadBytes: c.ExecutionLog.MaxPayloadBytes,
			Router:          execLogRouter,
		})
		ctx.ExecutionLogWriter.Run(context.Background())
		slog.Default().Info("ExecutionLog writer started")

		retentionCtx, cancelRetention := context.WithCancel(context.Background())
		ctx.retentionCancel = cancelRetention
		// ResolveDays reads the L3 log.retentionDays override before each sweep (#54, hot-applied).
		execDays, taskDays := c.ExecutionLog.EffectiveRetentionDays(), c.TaskLog.EffectiveRetentionDays()
		ctx.LogRetention = executionlog.NewRetention(db, executionlog.RetentionConfig{
			ExecutionLogDays: execDays,
			TaskLogDays:      taskDays,
			ResolveDays: func() (int, int) {
				ls := settings.Current()
				if ls == nil {
					return 0, 0
				}
				d := ls.LogsSettings().RetentionDays
				return d, d
			},
			Router:     execLogRouter,
			GameScopes: listGameEnvScopes(db),
		})
		ctx.LogRetention.Run(retentionCtx)
		slog.Default().Info("Retention sweep loop started",
			"executionLogDays", execDays,
			"taskLogDays", taskDays)
	}

	// Initialize the policy manager
	policyConfigPath := filepath.Join(resolveBootstrapBaseDir(c), "default-policies.yaml")
	policyManager, err := policymgr.NewManager(db, policyConfigPath)
	if err != nil {
		// ARCH-025: a corrupted config file must not silently disable policy governance. Fall back to the built-in
		// default tier (high/danger still require approval); the governance chain stays enforced and the config failure is logged.
		slog.Default().Error("Failed to load policy config; falling back to built-in defaults (governance stays enforced)",
			"error", err, "configPath", policyConfigPath)
		policyManager = policymgr.NewManagerWithDefaults(db)
	} else {
		slog.Default().Info("PolicyManager initialized", "configPath", policyConfigPath)
	}

	// Initialize the cache. The cache password supports vault:// references (todo 4251); on resolve failure
	// degrade to "no password configured" (fail-closed; the reference string is never sent to redis as real credentials).
	cacheCfg := c.Cache
	if pw, rerr := secrets(context.Background(), cacheCfg.Password); rerr != nil {
		slog.Default().Error("Cache password resolve failed; continuing without password", "error", rerr)
		cacheCfg.Password = ""
	} else {
		cacheCfg.Password = pw
	}
	ctx.Cache, err = cache.NewCacheStore(cacheCfg)
	if err != nil {
		slog.Default().Error("Failed to initialize cache, using NullCache", "error", err)
		ctx.Cache = cache.NewNullCache()
	}
	cacheHelper := cache.NewCacheHelper(ctx.Cache)
	extensionRepos := extensiongorm.NewBundle(db)
	extensionManifestSvc := extensionmanifest.NewService()
	extensionCatalogSvc := extensioncatalog.NewService(extensionRepos.Catalog, extensionRepos.Release)
	extensionInstallationSvc := extensioninstallation.NewService(extensionRepos.Installation, extensionRepos.Event, extensionRepos.Binding)
	extensionRuntimeSvc := extensionruntime.NewService(extensionRepos.Installation, extensionRepos.Release, extensionRepos.Binding, extensionRepos.Event)
	extensionSyncSvc := extensionsync.NewService(extensionRepos.Installation, extensionRepos.Binding)

	ctx = &ServiceContext{
		Config:            c,
		AdminManager:      adminManager,
		OpsStateStore:     opsStateStore,
		DB:                db,
		Router:            ctx.Router,
		PermissionService: permissionService,
		Cache:             ctx.Cache,
		CacheHelper:       cacheHelper,

		AdminModel:                adminModel,
		AdminOTPRecoveryModel:     adminOTPRecoveryModel,
		EmailVerificationModel:    emailVerificationModel,
		AlertModel:                alertModel,
		BehaviorModel:             behaviorModel,
		RetentionModel:            retentionModel,
		PaymentsModel:             paymentsModel,
		BackupModel:               backupModel,
		AlertRuleModel:            alertRuleModel,
		FAQModel:                  faqModel,
		FeedbackModel:             feedbackModel,
		GameModel:                 gameModel,
		PlayerModel:               playerModel,
		ProfileModel:              profileModel,
		FunctionModel:             functionModel,
		TermDictModel:             termDictModel,
		RoleModel:                 roleModel,
		NodeModel:                 nodeModel,
		PermissionModel:           permissionModel,
		RateLimitModel:            rateLimitModel,
		SupportModel:              supportModel,
		TicketModel:               ticketModel,
		BugModel:                  bugModel,
		ToolModel:                 toolModel,
		CicdIntegrationModel:      cicdIntegrationModel,
		CicdBuildModel:            cicdBuildModel,
		ReleaseModel:              releaseModel,
		HotpatchModel:             hotpatchModel,
		DBSourceModel:             dbSourceModel,
		PlatformSettingModel:      platformSettingModel,
		MessageModel:              messageModel,
		ExecutionLogWriter:        ctx.ExecutionLogWriter,
		LogRetention:              ctx.LogRetention,
		retentionCancel:           ctx.retentionCancel,
		ExecutionLogModel:         model.NewExecutionLogModel(db),
		NotifyService:             nil, // injected when the handler is wired (depends on Layered)
		CertificateModel:          certificateModel,
		ConfigVersionModel:        configVersionModel,
		ConfigSourceBindingModel:  configSourceBindingModel,
		TaskScheduleModel:         taskScheduleModel,
		DeployPackageModel:        deployPackageModel,
		DeploymentModel:           deploymentModel,
		PageSpecModel:             pageSpecModel,
		PublishedPageSpecModel:    publishedPageSpecModel,
		PageVersionModel:          pageVersionModel,
		OpenAPISourceModel:        openAPISourceModel,
		OpenAPISourceBindingModel: openAPISourceBindingModel,
		MenuModel:                 menuModel,
		MenuSeeder:                NewMenuSeeder(menuModel, platformSettingModel, menuSeeds),
		AgentSessionModel:         agentSessionModel,

		// Version info (read from version.go; updated after ldflags injection)
		ServerVersion:   ServerVersion,
		ServerGitCommit: ServerGitCommit,
		ServerBuildTime: ServerBuildTime,

		// Record the start time
		StartTime:            time.Now(),
		AnalyticsFiltersLock: &sync.RWMutex{},

		ObjectStore:    objectStore,
		SMSRegistry:    approvals.NewSMSRegistry(),
		ApprovalsStore: approvalsStore,
		PolicyManager:  policyManager,
		AuditService:   auditSvc,
		Extensions: &ExtensionServices{
			Catalog:      extensionCatalogSvc,
			Manifest:     extensionManifestSvc,
			Installation: extensionInstallationSvc,
			Runtime:      extensionRuntimeSvc,
			Sync:         extensionSyncSvc,
		},
	}

	for _, opt := range opts {
		if opt != nil {
			opt(ctx)
		}
	}

	if ctx.RegistryStore == nil {
		// Use NewStoreWithDB to enable database dual-write and recovery
		ctx.RegistryStore = reg.NewStoreWithDB(ctx.DB)
	}
	ctx.RegistryStore.SetScopeContextResolver(ctx.scopeContextForBackgroundRegistration)
	if ctx.Dispatcher == nil {
		var taskStore dispatch.TaskRoutingStore
		taskRoutingDir := resolveTaskRoutingDir(ctx.Config)
		if taskRoutingDir != "" {
			store, err := dispatch.NewFileTaskRoutingStore(taskRoutingDir)
			if err != nil {
				slog.Default().Error("failed to init task routing store", "dir", taskRoutingDir, "error", err)
			} else {
				taskStore = store
			}
		}
		ctx.Dispatcher = dispatch.NewDispatcherWithTaskStore(ctx.RegistryStore, taskStore, nil)

		// Set the TaskRunWriter so dispatched tasks persist task_runs records
		taskRunModel := model.NewTaskRunModel(ctx.DB)
		taskRunWriter := dispatch.NewTaskRunWriterAdapter(taskRunModel)
		ctx.Dispatcher.SetTaskRunWriter(taskRunWriter)

		if ttlStr := strings.TrimSpace(ctx.Config.AgentDispatch.TaskRoutingTTL); ttlStr != "" {
			if ttl, err := time.ParseDuration(ttlStr); err != nil {
				slog.Default().Error("invalid dispatch.task_routing_ttl", "value", ttlStr, "error", err)
			} else if ttl > 0 {
				if err := ctx.Dispatcher.CleanupOldTasks(ttl); err != nil {
					slog.Default().Error("failed to cleanup old tasks", "error", err)
				}
			}
		}

		if ctx.Config.AgentDispatch.ToAgentTLS.EffectiveEnabled() {
			ctx.Dispatcher.SetTLSConfig(&tlsutil.ClientTLSConfig{
				CertFile:           strings.TrimSpace(ctx.Config.AgentDispatch.ToAgentTLS.CertFile),
				KeyFile:            strings.TrimSpace(ctx.Config.AgentDispatch.ToAgentTLS.KeyFile),
				CAFile:             strings.TrimSpace(ctx.Config.AgentDispatch.ToAgentTLS.CAFile),
				ServerName:         strings.TrimSpace(ctx.Config.AgentDispatch.ToAgentTLS.ServerName),
				InsecureSkipVerify: ctx.Config.AgentDispatch.ToAgentTLS.InsecureSkipVerify,
			})
		} else {
			ctx.Dispatcher.SetTLSConfig(nil)
		}
	}

	// Bootstrap seeding is uniformly fail-open: every failure path of the three seeds (permissions/roles/admins)
	// degrades to a log line and always returns nil; error branches were removed (the error return is reserved for evolution);
	// the extension catalog and term dictionary may fail (disk reads/deserialization); errors are only logged and do not interrupt startup;
	// a count failure in the games seed is the only error source, and it is likewise only logged.
	_ = seedBootstrapPermissions(ctx)
	if err := seedBootstrapExtensionCatalog(ctx); err != nil {
		slog.Default().Error("failed to seed bootstrap extension catalog", "error", err)
	}
	_ = seedBootstrapRoles(ctx)
	_ = seedBootstrapAdmins(ctx)
	if err := seedBootstrapGames(ctx); err != nil {
		slog.Default().Error("failed to seed bootstrap games", "error", err)
	}
	// Demo approval seeds (dev mode only): three-state data for the approvals page + two-person review demo,
	// resolving scope via game_envs bindings, hence placed after the games seed.
	seedDemoApprovals(ctx)
	if err := seedBootstrapTermDictionary(ctx); err != nil {
		slog.Default().Error("failed to seed term dictionary", "error", err)
	}

	// Initialize agent ops stores
	if ctx.MetricsStore == nil {
		ctx.MetricsStore = reg.NewMetricsStore()
	}
	// Metric alert rule evaluation: evaluate on report (threshold hit → Alert + notification).
	if ctx.AlertRuleModel != nil {
		evaluator := alertrule.New(ctx.AlertRuleModel, ctx.AlertModel, nil)
		ctx.MetricsStore.SetOnReport(evaluator.EvaluateAgent)
	}
	// Alert outlet chain (plugin-mechanism §5.1): the in-app outlet is always registered as head of the chain (always present,
	// zero external egress); herald is registered as the primary external outlet when explicitly enabled with full credentials,
	// otherwise noop is registered (zero config = zero egress). Not wired when MetricsStore is missing (trimmed deployments).
	registerOutlets(ctx)
	// Secret vault (vault-provider §4): already wired at the top of this function (before openDatabase,
	// which depends on DSN reference expansion); here it is attached to the context fields.
	ctx.Vault = vaultProvider
	ctx.Secrets = secrets
	if ctx.SystemInfoCache == nil {
		ctx.SystemInfoCache = reg.NewSystemInfoCache()
	}

	// Cloud resource provisioning engine (OPS-001): provision.enabled=false means not wired (the endpoint honestly reports
	// not configured). RegistryStore/ApprovalsStore are in place above; the bootstrap token
	// is not persisted and not read at startup — it is read from the BootstrapTokenEnv environment variable per request
	// (rotatable; requests are rejected when the env var is missing; see the 503 semantics in api/ops/provision.go).
	if ctx.Config.Provision.Enabled {
		runModel := model.NewProvisionRunModel(ctx.DB)
		orch := &provision.Orchestrator{
			Runner:     provision.NewTfexecRunner(ctx.Config.Provision.EffectiveBinaryPath()),
			Registry:   newProvisionAgentRegistry(ctx.RegistryStore),
			Approval:   newProvisionApprovalGate(ctx.ApprovalsStore),
			Store:      newProvisionDBStore(runModel),
			WorkDir:    ctx.Config.Provision.EffectiveWorkDir(),
			InstallURL: ctx.Config.Provision.AgentInstallURL,
			// #657: on ticket resume, HubAddr/BootstrapToken are not persisted (json:"-"),
			// so they must be re-injected from server config/environment (the token is rotatable);
			// otherwise a cloud-init with empty hubAddr/token is rendered and agent bootstrap is guaranteed to fail.
			InjectResumeParams: func(req *provision.Request) error {
				req.HubAddr = strings.TrimSpace(ctx.Config.Provision.HubAddr)
				if req.HubAddr == "" {
					return fmt.Errorf("provision: hub address not configured")
				}
				req.BootstrapToken = strings.TrimSpace(os.Getenv(ctx.Config.Provision.EffectiveBootstrapTokenEnv()))
				if req.BootstrapToken == "" {
					return fmt.Errorf("provision: bootstrap token not configured")
				}
				return nil
			},
		}
		if t := ctx.Config.Provision.EffectiveRegisterTimeout(); t > 0 {
			orch.RegisterTimeout = t
		}
		ctx.Provision = orch
		slog.Default().Info("provision engine enabled", "binary", ctx.Config.Provision.EffectiveBinaryPath(), "workDir", ctx.Config.Provision.EffectiveWorkDir())
	}

	// Remote power management (OPS power management): powerops.enabled=false means not wired (the endpoint honestly
	// reports not configured). A provider build failure (e.g. missing ipmitool) is only logged and skips that kind;
	// submission fails honestly on the missing provider; ops.power.* risk declarations are injected into the registry
	// (force_off uses high + OTP step-up).
	if ctx.Config.Powerops.Enabled {
		ctx.Powerops = newPoweropsOrchestrator(ctx)
		// Startup recovery (PWR-003): requests left in executing/verifying by a previous process crash
		// converge to an observable terminal state; destructive operations are never blindly replayed (targets of unknown
		// outcome are recorded as failed, decided by the operator). Recovery runs synchronously after wiring, before the service is exposed.
		ctx.Powerops.RecoverInFlight()
		slog.Default().Info("powerops engine enabled", "verifyTimeoutMs", ctx.Config.Powerops.EffectiveVerifyTimeout(), "verifyIntervalMs", ctx.Config.Powerops.EffectiveVerifyInterval())
	}

	// Initialize the JWT secret (read from the config file). The value supports vault:// references (todo 4251).
	// The previous two branches — "panic in non-dev mode / fall back to DevSecret in dev mode" — have converged into a direct panic:
	// ResolveSecret errors ⟺ the secret is empty and jwtutil.isDevelopmentMode is false,
	// and that check is item-by-item equivalent to this package's isDevelopmentConfig over mode/CROUPIER_ENV/CROUPIER_MODE;
	// when err != nil, isDevelopmentConfig is necessarily false — the dev-mode fallback
	// branch is unreachable (in dev mode, ResolveSecret itself already returns DevSecret with a nil error).
	// Reference resolution failures go through the same panic channel (fail-closed: no fallback to DevSecret); after expansion
	// the plaintext is written back to ctx.Config so downstream (routes wiring etc.) never reads the raw reference.
	secret, err := resolveJWTSecret(ctx.Config, secrets)
	if err != nil {
		// JWT secret not configured / reference unresolvable and not in dev mode: a severe configuration error
		// panic-ok: missing security config at startup; refusing to start beats degrading to unsigned tokens
		// (CR-FIX-22 exemption list).
		panic(fmt.Sprintf("JWT secret not configured: %v", err))
	}
	ctx.Config.Auth.JWTSecret = secret
	jwtutil.InitGlobalSecret(secret)

	// Set up the auth middleware
	ctx.Authority = NewAuthMiddleware(ctx)

	return ctx
}

// Close stops the background goroutines started by NewServiceContext and releases the connection pools:
// the log writer flushes its queue and exits, the retention cleaner is cancelled and waits for the in-flight sweep to finish,
// then the per-game Router connections, cache and meta database pools are closed in order (ARCH-017 bounded teardown).
// In-process multi-instance setups (tests, spare wiring) must Close before removing temp dirs — while the background
// sweep can still lazily open per-game sqlite via the router, RemoveAll hits file races.
//
// Caller contract: graceful shutdown must call Close only after draining in-flight HTTP requests — the
// audit and execution-log write paths are synchronous/queued; once the pool closes they can never be written; the order is
// "drain → stop background → Close"; Close itself no longer waits for any in-flight requests.
// Idempotent; safe to call repeatedly.
func (ctx *ServiceContext) Close() {
	if ctx == nil {
		return
	}
	ctx.closeOnce.Do(func() {
		// 0. Service-level background workers are released first (AUD-024: runbook recovery loops and the like must
		//    stop before the pool is released, so their DB write paths never hit a closed pool).
		ctx.closerMu.Lock()
		fns := ctx.closerFns
		ctx.closerFns = nil
		ctx.closerMu.Unlock()
		for _, fn := range fns {
			fn()
		}
		// 1. Execution-log async writer: flush remaining queued entries (DB writes must precede pool close).
		if ctx.ExecutionLogWriter != nil {
			ctx.ExecutionLogWriter.Stop()
		}
		// 2. Log retention cleanup: cancel, then wait for the in-flight sweep to finish (same pool dependency as above).
		if ctx.retentionCancel != nil {
			ctx.retentionCancel()
		}
		if ctx.LogRetention != nil {
			ctx.LogRetention.Wait()
		}
		// 3. Release connection pools: per-game Router first, cache next, meta database last —
		//    the persistence paths of steps 1/2 have live pools available until this point.
		if ctx.Router != nil {
			if err := ctx.Router.Close(); err != nil {
				slog.Default().Error("close game database router failed", "error", err)
			}
		}
		if ctx.Cache != nil {
			if err := ctx.Cache.Close(); err != nil {
				slog.Default().Error("close cache failed", "error", err)
			}
		}
		if ctx.DB != nil {
			if sqlDB, err := ctx.DB.DB(); err == nil && sqlDB != nil {
				if err := sqlDB.Close(); err != nil {
					slog.Default().Error("close meta database pool failed", "error", err)
				}
			}
		}
	})
}

// RegisterCloser registers a cleanup function invoked when the service exits (Close) (AUD-024).
// It lets background workers within the service lifetime (e.g. the runbook terminal-state recovery loop) be released
// with the service shutdown instead of leaving goroutines that never exit. Registration must precede Close (during init).
func (ctx *ServiceContext) RegisterCloser(fn func()) {
	if ctx == nil || fn == nil {
		return
	}
	ctx.closerMu.Lock()
	defer ctx.closerMu.Unlock()
	ctx.closerFns = append(ctx.closerFns, fn)
}

// GameScopeContext resolves the game-scoped context for (gameId, env) (including the per-game DB
// override). The ops provision destroy guard queries task_runs by run scope (in-flight task gate) and
// obtains the game database connection through this.
func (ctx *ServiceContext) GameScopeContext(gameID, env string) context.Context {
	return ctx.scopeContextForBackgroundRegistration(gameID, env)
}

func (ctx *ServiceContext) scopeContextForBackgroundRegistration(gameID, env string) context.Context {
	base := WithGameScope(context.Background(), GameScope{
		GameID: strings.TrimSpace(gameID),
		Env:    strings.TrimSpace(env),
	})
	if ctx == nil || ctx.Router == nil || strings.TrimSpace(gameID) == "" {
		return base
	}
	gameDB, err := ctx.Router.GameDB(base, strings.TrimSpace(gameID), strings.TrimSpace(env))
	if err != nil {
		slog.Default().Error("failed to resolve game database for function registration",
			"gameId", strings.TrimSpace(gameID), "env", strings.TrimSpace(env), "error", err)
		return base
	}
	return dbctx.WithDB(base, gameDB)
}
