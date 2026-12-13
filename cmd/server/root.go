// Package cmd implements the croupier-server CLI using Cobra
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/cuihairu/croupier/internal/api/incident"
	apiops "github.com/cuihairu/croupier/internal/api/ops"
	"github.com/cuihairu/croupier/internal/cli/common"
	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/db/router"
	"github.com/cuihairu/croupier/internal/handler"
	"github.com/cuihairu/croupier/internal/logic/ops"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/backupexec"
	"github.com/cuihairu/croupier/internal/platform/devopssessions"
	"github.com/cuihairu/croupier/internal/platform/dispatch"
	"github.com/cuihairu/croupier/internal/platform/functioninvoke"
	"github.com/cuihairu/croupier/internal/platform/settings"
	"github.com/cuihairu/croupier/internal/runtime"
	"github.com/cuihairu/croupier/internal/server"
	"github.com/cuihairu/croupier/internal/service"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/cuihairu/croupier/internal/tasks"
	scheduler "github.com/cuihairu/croupier/internal/tasks/scheduler"
	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/spf13/cobra"
)

var (
	Version   = "dev"     // Version information, set via ldflags
	GitCommit = "unknown" // Git commit hash
	BuildTime = ""        // Build time

	cfgFile          string
	mode             string
	port             int
	debug            bool
	host             string
	logLevel         string
	bootstrapDataDir string

	// drillSchedulerHook is only used by the shutdown drill (fault_drill_r28_test.go): inject it
	// after StartScheduler is assembled but before the loop's Start, to block a tick / shorten the
	// Stop wait bound, simulating R30-07 ("tick stuck in a context.Background library call")
	// real shutdown scenario. Always nil in production.
	drillSchedulerHook func(*scheduler.Manager)
)

// rootCmd represents the base command when called without any subcommands
var rootCmd = &cobra.Command{
	Use:   "croupier-server",
	Short: "Croupier 游戏管理服务器",
	Long: `Croupier 是一个三层分布式游戏管理后端系统

- 权限控制层：独立于游戏逻辑的 RBAC/ABAC 系统
- 游戏控制层：函数注册驱动的游戏操作
- 可观察展示层：描述符驱动的 UI 生成

支持单公司多游戏多环境作用域、函数注册、负载均衡、审计链、审批工作流等功能。`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runServer()
	},
}

// Execute adds all child commands to the root command and sets flags appropriately.
// This is called by main.main(). It only needs to happen once to the rootCmd.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

// main is the entry point for the croupier-server CLI
func main() {
	Execute()
}

func init() {
	// Set version information
	rootCmd.Version = Version

	// Global flags
	rootCmd.PersistentFlags().StringVarP(&cfgFile, "config", "f", "etc/server.yaml", "配置文件路径")
	rootCmd.PersistentFlags().StringVarP(&mode, "mode", "m", "dev", "运行模式 (dev|prod|test)")
	rootCmd.PersistentFlags().IntVarP(&port, "port", "p", 0, "覆盖配置文件中的端口 (0=使用配置)")
	rootCmd.PersistentFlags().BoolVarP(&debug, "debug", "d", false, "启用调试模式")
	rootCmd.PersistentFlags().StringVar(&host, "host", "", "覆盖监听主机")
	rootCmd.PersistentFlags().StringVar(&logLevel, "log-level", "", "日志级别 (debug|info|warn|error)")
	defaultBootstrapDir := runtime.DefaultBootstrapDataDir()
	rootCmd.PersistentFlags().StringVar(&bootstrapDataDir, "bootstrap-data-dir", defaultBootstrapDir, "引导数据目录（如 configs），用于加载默认管理员/游戏等 JSON 文件")

	// Version flag
	rootCmd.Flags().BoolP("version", "V", false, "显示版本信息")
	rootCmd.SetVersionTemplate("{{printf \"%s %s\\n\" .Name .Version}}")

	// Add subcommands
	rootCmd.AddCommand(validateCmd)
	rootCmd.AddCommand(healthCmd)
	rootCmd.AddCommand(completionCmd)
	rootCmd.AddCommand(versionCmd)

	rootCmd.AddCommand(&cobra.Command{
		Use:   "server",
		Short: "Run server (alias)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runServer()
		},
	})

	// Initialize service management commands
	initServiceCommand()
}

func runServer() error {
	c, err := loadConfigFile(cfgFile)
	if err != nil {
		return err
	}

	// Override config file settings
	if port > 0 {
		c.Server.Port = port
	}
	if host != "" {
		c.Server.Host = host
	}

	// Adjust configuration based on mode
	switch mode {
	case "prod":
		c.Server.Mode = "prod"
	case "test":
		c.Server.Mode = "test"
	default:
		c.Server.Mode = "dev"
	}

	// Debug mode setup
	if debug {
		fmt.Println("Debug mode enabled")
		c.Server.Mode = "dev"
		if logLevel == "" {
			logLevel = "debug"
		}
	}

	// Log level setup
	if logLevel != "" {
		if c.Logging.Level == "" {
			c.Logging.Level = logLevel
		}
	}

	// Initialize logging
	if c.Logging.Level == "" {
		c.Logging.Level = "info"
	}
	if c.Logging.Format == "" {
		c.Logging.Format = "console"
	}
	common.SetupLoggerWithFile(
		c.Logging.Level,
		c.Logging.Format,
		c.Logging.Output,
		c.Logging.MaxSize,
		c.Logging.MaxBackups,
		c.Logging.MaxAge,
		c.Logging.Compress,
	)

	// Bootstrap data directories
	if bootstrapDataDir != "" {
		c.BootstrapData.BaseDir = bootstrapDataDir
	}

	// Cluster environment variable overrides (HA multi-instance deployments share one server.yaml;
	// per-instance differences are injected via CROUPIER_CLUSTER_INSTANCE_ID / CROUPIER_CLUSTER_ADVERTISE_ADDR;
	// docs/architecture/server-ha-multi-instance.md）
	applyClusterEnvironmentOverrides(&c)
	applyAuthSecretEnvironmentOverrides(&c)

	applyRuntimeDefaults(&c)

	// CR-FIX-03 (P0-3) fail-closed: refuse to start when clustering is enabled but the interconnect cert surface is missing or verification is skipped,
	// stating the reason, unless allowPlaintextInterconnect=true is explicitly set (trusted isolated networks only;
	// the readiness surface records the downgrade). Fail fast before expensive assembly to avoid silently falling back to plaintext.
	if err := c.Cluster.ValidateInterconnectTLS(); err != nil {
		return err
	}

	// AUD-040 fail-closed: refuse to start when control.requireAuth=true but the listener's mTLS setup is incomplete,
	// stating what is missing (same pattern as ValidateInterconnectTLS), to avoid silently downgrading to
	// plaintext / no client certificate verification while claiming authentication is required.
	if err := c.Control.ValidateControlRequireAuth(); err != nil {
		return err
	}

	// Create service context
	svcCtx := svc.NewServiceContext(c)
	wireDashboardRegistrationPipeline(svcCtx)
	// Entry point for layered platform config reads (L1←L2←L3, docs/architecture/config-layering.md)
	settings.InitLayered(context.Background(), &settings.ConfigInput{
		SiteName:             "Croupier",
		DefaultLocale:        "zh-CN",
		FeatureFlags:         c.FeatureFlags,
		ObsAlertmanagerURL:   os.Getenv("CROUPIER_ALERTMANAGER_URL"),
		ObsGrafanaExploreURL: os.Getenv("CROUPIER_GRAFANA_EXPLORE_URL"),
		ObsJaegerURL:         os.Getenv("CROUPIER_JAEGER_URL"),
	}, svcCtx.PlatformSettingModel)
	// Inject the report generator into the scheduler (schedules with Kind=incident_report run server-local,
	// docs/design/incident-reports.md §6——internal/api/incident import svc，
	// so it must be injected at the cmd layer to avoid an import cycle).
	svcCtx.SetReportRunner(incident.NewService(svcCtx))
	// Cron scheduling loop (assembled after Dispatcher is ready; includes seeding report schedules).
	mgr := svcCtx.StartScheduler()
	if mgr != nil {
		// Shutdown drill hook (nil in production): must be injected before the loop's Start so a stuck tick point
		// is in place on the very first scan cycle (ARCH-017 / R30-07 fault drill).
		if drillSchedulerHook != nil {
			drillSchedulerHook(mgr)
		}
		// Execution governance injection (ARCH-024): automatically triggered executions are re-authorized per
		// run with the schedule creator (s.Actor) as the automation principal — after revocation, no raw dispatch.
		// Shares the same Govern chain as functionInvoke, /tasks Start and manual schedules. Function-level
		// governance does not apply to the in-process generator for Kind=incident_report (bypasses function dispatch).
		mgr.SetGovernHook(func(ctx context.Context, s *model.TaskSchedule) (scheduler.GovernDecision, error) {
			governed, err := functioninvoke.Govern(ctx, svcCtx, &functioninvoke.Request{
				ID:      s.FunctionID,
				GameID:  s.GameID,
				Env:     s.Env,
				Mode:    "async",
				Payload: []byte(s.Payload),
			}, functioninvoke.Subject{Kind: functioninvoke.SubjectAutomation, ActorUsername: s.Actor})
			if err != nil {
				return scheduler.GovernDenied, err
			}
			if governed.ApprovalRequired {
				return scheduler.GovernApprovalRequired, nil
			}
			return scheduler.GovernAllow, nil
		})
		// Start the loop only after all hooks are in place (StartScheduler no longer calls Start automatically).
		mgr.Start()
	}
	defer svcCtx.StopScheduler()
	if telemetrySvc, err := svc.NewTelemetryService(c, svcCtx.Secrets, "croupier-server", slog.Default()); err != nil {
		return fmt.Errorf("初始化遥测服务失败: %w", err)
	} else if telemetrySvc != nil {
		svcCtx.Telemetry = telemetrySvc
		defer func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := telemetrySvc.Shutdown(shutdownCtx); err != nil {
				slog.Default().Warn("telemetry shutdown failed", "error", err)
			}
		}()
	}

	// Create AgentSessionStore to manage Agent TCP sessions
	sessionStore := server.NewAgentSessionStore()

	// Initialize the Agent Ops client and inject the session resolver
	ops.InitAgentOpsClient()
	opsClient := ops.GetAgentOpsClient()
	sessionResolver := server.NewSessionResolverAdapter(sessionStore)
	opsClient.SetSessionResolver(sessionResolver)

	// Set session resolver on ServiceContext for ops API
	svcCtx.AgentSessionResolver = sessionResolver

	// Check database connection
	dbHealth := svc.NewDBHealth(svcCtx)
	if err := dbHealth.Ping(); err != nil {
		fmt.Printf("警告: 数据库连接失败: %v\n", err)
		fmt.Println("某些功能可能无法正常工作，请检查数据库配置")
	}

	// Inject the session resolver into Dispatcher
	if svcCtx.Dispatcher != nil {
		svcCtx.Dispatcher.SetSessionResolver(server.NewSessionResolverAdapter(sessionStore))
	}
	// ops proxies (host cron / service list) need to resolve online Agents via the session table.
	svcCtx.AgentSessions = sessionStore
	if svcCtx.Dispatcher != nil {
		// Inject the task event query into Dispatcher (used by StreamTask queries)
		taskRunModel := model.NewTaskRunModel(svcCtx.DB)
		taskEventModel := model.NewTaskEventModel(svcCtx.DB)
		taskQuery := dispatch.NewTaskEventQueryAdapter(taskEventModel, taskRunModel)
		svcCtx.Dispatcher.SetTaskEventQuery(taskQuery)
		// Inject the task run writer into Dispatcher (creates a task_runs row on dispatch,
		// so events returned by the agent match the row correctly)
		svcCtx.Dispatcher.SetTaskRunWriter(dispatch.NewTaskRunWriterAdapter(taskRunModel))
	}

	// Create the root context; all background components (TCP listener, ControlService, cleanup tasks,
	// registry cleanup) derive from it, ensuring cascading cancellation on shutdown signals.
	rootCtx, rootCancel := context.WithCancel(context.Background())
	defer rootCancel()

	// Runbook startup recovery (review finding: terminal state was held only in in-process background retry
	// tasks; a restart before DB recovery lost the result, and runs already returned as successful stayed in
	// running forever with no startup recovery). Only converge rows still running with started_at before the
	// grace window — the terminal result was lost with the old process and cannot be honestly rebuilt, so mark
	// them failed with a reason; the grace window avoids touching another HA instance's active runs. Startup is not blocked on failure (a warning is logged; later runs proceed).
	// Startup recovery runs once: rows not yet past the grace window are skipped, and
	// StartRunbookStaleRecoverySweep converges them on a periodic rescan after the grace period (AUD-025); otherwise they stay running forever.
	if svcCtx.DB != nil {
		recoverCtx, recoverCancel := context.WithTimeout(rootCtx, 30*time.Second)
		if n, err := apiops.RecoverStaleRunbookRuns(recoverCtx, svcCtx, time.Now().UTC().Add(-apiops.RunbookStaleRunGrace)); err != nil {
			slog.Default().Warn("runbook stale-run recovery partially failed", "error", err, "recovered", n)
		} else if n > 0 {
			slog.Default().Info("runbook stale-run recovery converged", "recovered", n)
		}
		recoverCancel()
		// Periodic rescan (AUD-025): reuse the same grace boundary so another instance's active runs are not collected.
		apiops.StartRunbookStaleRecoverySweep(rootCtx, svcCtx, apiops.RunbookStaleSweepInterval)
	}

	// Periodic backup scheduling (OPS-008 Stage E): config backup.schedule.enabled defaults
	// to false = not wired; only an explicit true spawns the background loop (enumerating enabled data sources triggers backups).
	if c.Backup.Schedule.Enabled {
		go backupexec.NewScheduler(svcCtx.BackupModel, svcCtx.DBSourceModel, svcCtx.ObjectStore).
			Loop(rootCtx, c.Backup.Schedule.EffectiveInterval())
	}

	// Data pipeline health monitoring: ClickHouse disconnects / stalled or dropped event flow / dead letters and MQ backlog → alert center
	startPipelineMonitor(rootCtx, svcCtx)

	// Cohort retention production chain (DATA-005): periodic recompute from the
	// ingest warehouse + the manual recompute endpoint.
	startRetentionRunner(rootCtx, svcCtx)

	// Server multi-instance HA: member registration + interconnect port + discovery loop
	// (docs/architecture/server-ha-multi-instance.md; zero-overhead single instance when disabled).
	clusterLifecycle, interconnectSrv := startCluster(rootCtx, &c, svcCtx)
	if clusterLifecycle != nil {
		defer func() {
			stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			clusterLifecycle.Stop(stopCtx)
			if interconnectSrv != nil {
				_ = interconnectSrv.Close()
			}
		}()
	}

	// Start the control server (TCP), returning closable resource handles for graceful shutdown.
	controlResources := startControlServer(rootCtx, &c, svcCtx, sessionStore)
	// Cluster ownership hook injection: Agent register / heartbeat / disconnect write the shared ownership table (multi-instance HA).
	wireClusterHooks(svcCtx, controlResources)

	// HA forwarding injection: when there is no local connection for the agent, forward to the owner instance via the interconnect mesh.
	// Must come after startCluster (Cluster.Mesh only exists then) — placing this in the
	// Dispatcher init block (before startCluster) left svcCtx.Cluster permanently
	// nil, so the forwarder was never installed and every cross-instance call returned "session not found".
	if svcCtx.Dispatcher != nil && svcCtx.Cluster != nil && svcCtx.Cluster.Mesh != nil {
		svcCtx.Dispatcher.SetRemoteForwarder(newMeshForwarder(svcCtx.Cluster.Mesh))
	}

	// Remote candidate directory injection: when the local candidate set is empty, fall back to the shared
	// ownership table + agent_sessions snapshot table (in active-active mode, new registrations / missing
	// snapshots within the 30s backfill window no longer report "no live agent"); selected remote candidates reach the owner via the forwarder above.
	if svcCtx.Dispatcher != nil && svcCtx.Cluster != nil && svcCtx.Cluster.ListAgentOwners != nil && svcCtx.DB != nil {
		svcCtx.Dispatcher.SetRemoteAgentSource(&ownerAgentSource{
			owners: svcCtx.Cluster.ListAgentOwners,
			db:     svcCtx.DB,
			selfID: svcCtx.Cluster.InstanceID,
		})
	}

	// Cross-instance task cancellation fallback: task routing is a per-instance in-memory map, so a
	// cancellation arriving at a non-originating instance resolves the agent from the shared task_runs row (written at dispatch).
	if svcCtx.Dispatcher != nil && svcCtx.DB != nil {
		svcCtx.Dispatcher.SetTaskAgentLookup(&taskRunAgentLookup{m: model.NewTaskRunModel(svcCtx.DB)})
	}

	// Start the Registry cleanup task (periodically removes stale AgentSessions)
	go startRegistryCleanup(rootCtx, svcCtx)

	// Set Gin mode
	switch c.Server.Mode {
	case "prod":
		gin.SetMode(gin.ReleaseMode)
	case "test":
		gin.SetMode(gin.TestMode)
	default:
		gin.SetMode(gin.DebugMode)
	}

	// Create REST server
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(cors.Default())

	// Disable automatic trailing-slash redirect (avoids 301 redirects from /api/v1/profile → /api/v1/profile/)
	r.RedirectTrailingSlash = false
	r.RedirectFixedPath = false

	// Add authentication middleware
	authMiddleware := svc.NewAuthMiddleware(svcCtx)
	r.Use(authMiddleware)

	// GameDBMiddleware is no longer global; it is applied in routes.go only to
	// route groups that need game/env scope (see registerScopedRoutes).

	// Register routes
	handler.RegisterHandlers(r, svcCtx)

	addr := fmt.Sprintf("%s:%d", c.Server.Host, c.Server.Port)
	fmt.Printf("Starting Croupier Server at %s (mode: %s, debug: %v)...\n",
		addr, c.Server.Mode, debug)

	// Configure HTTP server (supports long-lived SSE connections)
	srv := &http.Server{
		Addr:         addr,
		Handler:      wrapHTTPHandler(svcCtx, r),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Minute,
		IdleTimeout:  120 * time.Second,
	}

	// The signal handler must be installed before the readiness line ("Starting Croupier Server at ..."):
	// after that line the orchestrator considers the server safe to SIGTERM, but signals arriving before
	// handler registration never reach this channel (tests catch them in a pre-registered channel; in production
	// they take the default disposition), leaving runServer blocked on <-quit until the whole shutdown budget is
	// exhausted (deep-test shutdown drill: SIGINT between the readiness line and Notify times out at fault_drill_r28_test.go:63).
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	// Start HTTP server in a goroutine
	go func() {
		fmt.Printf("Starting Croupier Server at %s (mode: %s, debug: %v)...\n",
			addr, c.Server.Mode, debug)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "HTTP server error: %v\n", err)
			os.Exit(1)
		}
	}()

	<-quit
	fmt.Println("\nShutting down server...")

	// Graceful shutdown, in order (reordered in ARCH-017): stop accepting new connections → drain in-flight
	// HTTP requests → cancel root context (unblock active agent sessions) → stop background loops →
	// wait with a bound for session goroutines to exit → flush audit trails and close connection pools.
	// Key ordering invariant: rootCancel must precede the agent session wait — sessions only end after
	// cancellation; waiting first (the old Close's wg.Wait semantics) deadlocks every later step;
	// HTTP drain precedes rootCancel so in-flight REST→agent dispatches finish while sessions are still alive.
	// Overall timeout fallback to avoid hanging.
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer shutdownCancel()
	shutdownDone := make(chan struct{})

	go func() {
		defer close(shutdownDone)

		// 1. Stop accepting new TCP Agent connections. Do not wait for active sessions here: waiting only
		//    blocks later steps, and sessions only end after step 3's rootCancel.
		if controlResources != nil && controlResources.tcpListener != nil {
			if err := controlResources.tcpListener.StopAccepting(); err != nil {
				slog.Default().Error("Failed to close TCP listener", "error", err)
			}
		}

		// 2. HTTP REST: stop accepting new requests and drain in-flight ones. Audit trail writes from
		//    in-flight handlers complete synchronously before pools close (step 6) — Close's flush contract.
		if err := srv.Shutdown(shutdownCtx); err != nil {
			fmt.Fprintf(os.Stderr, "HTTP server forced to shutdown: %v\n", err)
		}

		// 3. Cancel the root context, cascading to background tasks (ControlService loops,
		//    registry cleanup, session prune ticker), and unblock all active
		//    agent session reads (MuxConn's ctx watcher sets a read deadline).
		rootCancel()

		// 4. Stop the scheduler (idempotent; the defer fallback is safe) and ControlService background tasks.
		svcCtx.StopScheduler()
		if controlResources != nil && controlResources.controlService != nil {
			controlResources.controlService.Stop()
		}

		// 5. Wait with a bound for agent connection goroutines to exit (socket/goroutine release).
		//    Disconnect cleanup (RemoveSession / registry removal / task reaping) still runs here while
		//    pools are alive; if the budget runs out, log a warning and continue closing pools rather than block forever.
		if controlResources != nil && controlResources.tcpListener != nil {
			if err := controlResources.tcpListener.WaitConnections(shutdownCtx); err != nil {
				slog.Default().Warn("agent connections still draining at shutdown budget",
					"error", err)
			}
		}

		// 6. Flush trails (execution trail queue, retention) and release connection pools (per-game
		//    Router, caches, meta DB). Idempotent.
		svcCtx.Close()
		// 7. Clear the package-level template rebuilder singleton (assembled by RegisterHandlers, its closure
		//    captures this process's svcCtx DB). With pools closed, setting it to nil makes late callers no-op instead
		//    of hitting closed connections — multiple runServer boots in tests share this singleton, and without
		//    shutdown cleanup later holders get a stale closure over a closed pool.
		service.SetContractTemplateRegenerator(nil)
	}()

	select {
	case <-shutdownDone:
		fmt.Println("Server exited")
	case <-shutdownCtx.Done():
		fmt.Fprintln(os.Stderr, "Server shutdown timed out, forcing exit")
	}
	return nil
}

// controlRuntime holds the resources started by startControlServer so the
// graceful-shutdown path can close them in order.
type controlRuntime struct {
	tcpListener    *server.TCPListener
	controlService *server.ControlService
}

// startControlServer starts the control server (TCP). All background components derive from ctx;
// canceling it stops accepting new connections; the returned handles are closed during graceful shutdown.
func startControlServer(ctx context.Context, c *config.Config, svcCtx *svc.ServiceContext, sessionStore *server.AgentSessionStore) *controlRuntime {
	// Resolve listen address
	addr := c.Control.Addr
	if addr == "" {
		addr = ":19090" // Default ControlService port
	}
	if addr[0] == ':' {
		addr = "0.0.0.0" + addr
	}

	// Create ControlService
	controlService := server.NewControlService(svcCtx.RegistryStore, svcCtx.AgentSessionModel)
	// devops session relay operations surface (AGENT-002): routing state for panel proxy sessions + agent uplink
	// event fan-out. Wired into ControlService (event dispatch) and TCPListener (disconnect cleanup);
	// svcCtx is used by REST panel endpoints.
	devopsHub := devopssessions.NewHub(slog.Default())
	svcCtx.DevopsSessions = devopsHub
	controlService.SetDevopsSessions(devopsHub)
	// F12: toggle for schema compatibility warnings at registration (descriptors.schemaDiffWarn, on by default)
	controlService.SetSchemaDiffWarnEnabled(svcCtx.Config.Descriptors.SchemaDiffWarnEnabled())
	// Minimum SDK version gate (registry.sdkVersionMinimums, per-language absolute
	// floor; providers below the configured value do not register exclusively declared functions, only a warning is emitted)
	controlService.SetSDKVersionMinimums(c.Registry.SDKVersionMinimums)
	// Heartbeat self-healing: when a local session is lost (expiry cleanup / replacement race) but TCP is alive,
	// rebuild the session from the scopes this instance holds in the shared ownership table — zombie connections are no longer silent.
	if svcCtx.Cluster != nil && svcCtx.Cluster.Resolver != nil {
		controlService.SetHeartbeatOwnerLookup(svcCtx.Cluster.Resolver)
		// Startup recovery filter: only restore snapshot rows active in the ownership table (held by some instance);
		// stale rows from disconnected agents are no longer resurrected as zombies (not injected in single-instance mode; full restore).
		controlService.SetActiveAgentDirectory(activeAgentIDDirectory{resolver: svcCtx.Cluster.Resolver})
	}
	// Cluster identity (returned to the agent in the registration response for three-way reconciliation; empty in single-instance mode)
	if svcCtx.Cluster != nil {
		controlService.SetClusterInstanceID(svcCtx.Cluster.InstanceID)
	}
	taskStore := tasks.NewStore(
		model.NewTaskRunModel(svcCtx.DB),
		model.NewTaskEventModel(svcCtx.DB),
	)
	// multiGame DB-per-game: task_runs lives only in game databases (model.GameModels); the meta DB has no
	// such table — disconnect reaping and watchdog reaping scan each game DB already opened by the router and sum
	// RowsAffected (CROP-REAP-001); single-DB mode (router nil) keeps the original path, and
	// the ScopeSingle baseline already has task_runs.
	if svcCtx.Router != nil {
		taskStore.SetScopeResolver(routerTaskScopes{router: svcCtx.Router})
	}
	controlService.SetTaskStore(taskStore)
	// ARCH-018 D3 watchdog: tasks exceeding the budget with no events converge to timed_out (terminal, no further
	// evidence). Must be injected before StartBackgroundTasks or the background loop will not start.
	controlService.SetTaskReaper(taskStore, c.TaskLog.EffectiveReaperTimeout())
	controlService.SetMetricsDB(svcCtx.DB)
	svcCtx.LogStore = controlService.LogStore()
	// Alerts on capture rule hits: persist to the alerts table + dispatch via egress (Manager may be nil)
	controlService.SetAlertModel(svcCtx.AlertModel)
	controlService.SetProbeEventModel(model.NewProbeEventModel(svcCtx.DB))
	// Probe window → Alert lifecycle (review §12 R3): probe.window opening/closing transitions to firing/resolved.
	controlService.SetProbeLifecycleModel(svcCtx.AlertModel)
	// Server-local probes (R3 server-side kernel wiring, §4.2/§4.3): probe the server's own
	// dependencies and third-party platform APIs reachable only from the server; window/detail events share
	// the same lifecycle as agent uplink events (perspective = server). Invalid config fails startup (same policy as agent).
	serverProbes, err := svc.NewServerProbeManager(
		c.Probe.Targets,
		controlService.HandleServerProbeEvent,
		c.Probe.MaxDetailsPerWindow,
		slog.Default(),
	)
	if err != nil {
		slog.Default().Error("server probe config invalid", "error", err)
		os.Exit(1)
	}
	if serverProbes != nil {
		svcCtx.ServerProbes = serverProbes
		go serverProbes.Start(ctx)
	}
	// GAME-010: D4 auto-convergence of business operation credentials (unknown → queryHint query ×10, retryable_failed
	// same-snapshot redispatch ×8 with backoff); no DB = no startup (the convergence loop would have no credentials to scan).
	if svcCtx.DB != nil {
		operationConverge := functioninvoke.NewOperationConverger(svcCtx, slog.Default())
		go operationConverge.Start(ctx)
	}
	controlService.SetOutletManager(svcCtx.OutletManager)
	// Downstream pull of capture gate rules: config_versions capture.gates (in DB-per-game mode, inject
	// Router to resolve the game DB; nil in single-DB mode uses the default connection)
	controlService.SetConfigVersionModel(svcCtx.ConfigVersionModel)
	if svcCtx.Router != nil {
		controlService.SetGameDBResolver(svcCtx.Router)
	}
	// Downstream pull of DB probe targets (R4): derived from db_sources.owner_agent_id ownership
	// (db_sources lives in the meta DB, not in per-game databases)
	controlService.SetDBSourceModel(svcCtx.DBSourceModel)
	controlService.StartBackgroundTasks()

	// Sync ControlService's MetricsStore into ServiceContext
	// so the ops API can also access a MetricsStore with a DB connection
	svcCtx.MetricsStore = controlService.MetricsStore()

	// Create TCPListener (manages Agent sessions)
	// Enable TLS when certificates are configured; otherwise use insecure mode
	hasTLS := c.Control.Cert != "" && c.Control.Key != ""
	allowedGameEnvs := make([]server.GameEnvScope, 0, len(c.Control.AllowedGameEnvs))
	for _, e := range c.Control.AllowedGameEnvs {
		allowedGameEnvs = append(allowedGameEnvs, server.GameEnvScope{GameID: e.GameID, Env: e.Env})
	}
	listenerConfig := &server.TCPListenerConfig{
		Address:         addr,
		Insecure:        !hasTLS,
		CertFile:        c.Control.Cert,
		KeyFile:         c.Control.Key,
		CAFile:          c.Control.CA,
		RecvTimeout:     time.Second,
		SendTimeout:     10 * time.Second,
		RequireAuth:     c.Control.RequireAuth,
		AllowedGameEnvs: allowedGameEnvs,
	}
	tcpListener, err := server.NewTCPListener(listenerConfig, sessionStore, svcCtx.RegistryStore, slog.Default())
	if err != nil {
		fmt.Printf("Failed to create TCP listener: %v\n", err)
		return &controlRuntime{controlService: controlService}
	}

	// Set control handler
	tcpListener.SetHandler(controlService)
	// AGENT-002: dispatch agent uplink session events + clean up proxy sessions on disconnect.
	controlService.SetDevopsSessions(devopsHub)
	tcpListener.SetDevopsSessions(devopsHub)

	// ARCH-014 D3: when an agent session is removed, converge its non-terminal tasks to unknown (execution status
	// is unestablished, so no automatic retry). Disconnect cleanup must not block — log reaping failures only.
	tcpListener.SetAgentDisconnectReaper(func(ctx context.Context, agentID string) error {
		_, err := taskStore.ReapAgentNonTerminal(ctx, agentID, tasks.StatusUnknown, "agent session lost; execution state unknown")
		return err
	})

	// Start the session cleanup task (periodically removes stale sessions).
	// Derives from ctx and exits when ctx is canceled.
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pruned := sessionStore.PruneStale(5 * time.Minute)
				if pruned > 0 {
					fmt.Printf("[control] Pruned %d stale sessions\n", pruned)
				}
			}
		}
	}()

	fmt.Printf("Starting TCP ControlService on %s (SDK/Agent registration with session management)...\n", addr)
	go func() {
		if err := tcpListener.Serve(ctx); err != nil && err != context.Canceled {
			fmt.Printf("TCP Control server stopped: %v\n", err)
		}
	}()

	return &controlRuntime{
		tcpListener:    tcpListener,
		controlService: controlService,
	}
}

// startRegistryCleanup starts a background task that periodically removes expired AgentSessions.
// Derives from ctx and exits when ctx is canceled.
func startRegistryCleanup(ctx context.Context, svcCtx *svc.ServiceContext) {
	store := svcCtx.RegistryStore
	if store == nil {
		fmt.Println("RegistryStore is nil, skipping cleanup routine")
		return
	}

	// Start the cleanup task, running once per minute by default. store.StartCleanupRoutine honors ctx cancellation.
	store.StartCleanupRoutine(ctx, 1*time.Minute)
}

func applyRuntimeDefaults(c *config.Config) {
	if c == nil {
		return
	}

	// Allow long-lived connections (SSE, streaming) by keeping HTTP timeout generous.
	if c.Server.Timeout == 0 {
		// default timeout 3s; bump to 10 minutes for streaming endpoints.
		c.Server.Timeout = 600000
	}

	// ✅ Auto-adjust timeout based on SSE configuration to prevent premature disconnection
	validateAndAdjustTimeout(c)
	applyStorageEnvironmentOverrides(c)
	applyClusterEnvironmentOverrides(c)

	if strings.EqualFold(strings.TrimSpace(c.Storage.Driver), "file") {
		if strings.TrimSpace(c.Storage.BaseDir) == "" {
			c.Storage.BaseDir = filepath.Join("data", "uploads")
		}
	}
}

// applyStorageEnvironmentOverrides makes file storage relocatable in CI and
// ephemeral deployments. Database overrides are resolved in svc; storage must
// be applied here before ServiceContext initializes the object store.
func applyStorageEnvironmentOverrides(c *config.Config) {
	if c == nil {
		return
	}
	if driver := strings.TrimSpace(os.Getenv("STORAGE_DRIVER")); driver != "" {
		c.Storage.Driver = driver
	}
	if baseDir := strings.TrimSpace(os.Getenv("STORAGE_BASE_DIR")); baseDir != "" {
		c.Storage.BaseDir = baseDir
	}
}

// applyClusterEnvironmentOverrides lets HA multi-instance deployments share one
// server.yaml while per-instance identity comes from the environment
// (docker-compose.deploy.yml injects different values for server vs server2).
// Precedence: environment beats YAML; YAML keeps working for bare-metal setups.
func applyClusterEnvironmentOverrides(c *config.Config) {
	if c == nil {
		return
	}
	if v := strings.TrimSpace(os.Getenv("CROUPIER_CLUSTER_ENABLED")); v != "" {
		c.Cluster.Enabled = strings.EqualFold(v, "true") || v == "1" || strings.EqualFold(v, "yes")
	}
	if v := strings.TrimSpace(os.Getenv("CROUPIER_CLUSTER_INSTANCE_ID")); v != "" {
		c.Cluster.InstanceID = v
	}
	if v := strings.TrimSpace(os.Getenv("CROUPIER_CLUSTER_STORE")); v != "" {
		c.Cluster.Store = v
	}
	if v := strings.TrimSpace(os.Getenv("CROUPIER_CLUSTER_REDIS_ADDR")); v != "" {
		c.Cluster.RedisAddr = v
	}
	if v := strings.TrimSpace(os.Getenv("CROUPIER_CLUSTER_ADVERTISE_ADDR")); v != "" {
		c.Cluster.AdvertiseAddr = v
	}
	if v := strings.TrimSpace(os.Getenv("CROUPIER_LB_PROMETHEUS_URL")); v != "" {
		c.Cluster.LbPrometheusUrl = v
	}
}

// applyAuthSecretEnvironmentOverrides injects external identity provider (LDAP/OIDC) credentials via
// environment variables instead of persisting them in YAML (deployment template samples are disabled by default; production credentials use
// CROUPIER_AUTH_LDAP_BIND_PASSWORD / CROUPIER_AUTH_OIDC_CLIENT_SECRET）。
func applyAuthSecretEnvironmentOverrides(c *config.Config) {
	if c == nil {
		return
	}
	if v := strings.TrimSpace(os.Getenv("CROUPIER_AUTH_LDAP_BIND_PASSWORD")); v != "" {
		c.Auth.Providers.LDAP.BindPassword = v
	}
	if v := strings.TrimSpace(os.Getenv("CROUPIER_AUTH_OIDC_CLIENT_SECRET")); v != "" {
		c.Auth.Providers.OIDC.ClientSecret = v
	}
}

func wrapHTTPHandler(svcCtx *svc.ServiceContext, handler http.Handler) http.Handler {
	if svcCtx == nil || svcCtx.Telemetry == nil {
		return handler
	}
	return svcCtx.Telemetry.HTTPMiddleware(handler)
}

// validateAndAdjustTimeout ensures Timeout > SSE intervals
func validateAndAdjustTimeout(c *config.Config) {
	// Default SSE config values (seconds)
	updateInterval := 2     // 2 seconds by default
	keepAliveInterval := 30 // 30 seconds by default

	// Read config values
	if c.SSE.UpdateInterval > 0 {
		updateInterval = c.SSE.UpdateInterval
	}
	if c.SSE.KeepAliveInterval > 0 {
		keepAliveInterval = c.SSE.KeepAliveInterval
	}

	// Compute the minimum safe timeout: at least 3× the keep-alive interval
	// this allows at least 2 keep-alives plus a tolerance margin
	minSafeTimeout := keepAliveInterval * 3
	currentTimeoutSec := c.Server.Timeout / 1000 // Milliseconds to seconds

	// If the current timeout is below the safe value, adjust it automatically and warn
	if currentTimeoutSec < int64(minSafeTimeout) {
		fmt.Printf("⚠️  警告: Timeout (%d秒) 小于 SSE KeepAliveInterval (%d秒) 的 3 倍\n",
			currentTimeoutSec, keepAliveInterval)
		fmt.Printf("   自动调整 Timeout 为 %d 秒以防止 SSE 连接过早断开\n", minSafeTimeout)

		c.Server.Timeout = int64(minSafeTimeout) * 1000 // Seconds to milliseconds
	} else {
		// Validation passed; show config info
		fmt.Printf("✅ SSE 配置验证通过:\n")
		fmt.Printf("   - HTTP WriteTimeout: 10 分钟\n")
		fmt.Printf("   - SSE UpdateInterval: %d 秒\n", updateInterval)
		fmt.Printf("   - SSE KeepAliveInterval: %d 秒\n", keepAliveInterval)
		fmt.Printf("   - 安全系数: %.1fx (超时 / KeepAlive)\n", float64(currentTimeoutSec)/float64(keepAliveInterval))
	}
}

// routerTaskScopes adapts the per-game database router to the task store's
// reap fan-out (multiGame: task_runs live in per-game databases, not in the
// meta database the store's models are bound to).
type routerTaskScopes struct {
	router *router.Router
}

func (a routerTaskScopes) OpenScopes() []tasks.TaskScope {
	scopes := a.router.OpenScopes()
	out := make([]tasks.TaskScope, 0, len(scopes))
	for _, sc := range scopes {
		out = append(out, tasks.TaskScope{GameID: sc.GameID, Env: sc.Env})
	}
	return out
}

// RegisteredScopes lists every registered game scope from the meta
// database's game_envs binding (authoritative routing truth, ARCH-006) —
// including dormant scopes whose physical database is not open. The task
// watchdog (AUD-015) uses it to converge stale tasks in games never accessed
// by a user this process; a query failure surfaces as an error so the sweep
// is not silently skipped (best-effort reap never drops failures).
func (a routerTaskScopes) RegisteredScopes() ([]tasks.TaskScope, error) {
	var rows []model.GameEnvBinding
	if err := a.router.MetaDB().Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]tasks.TaskScope, 0, len(rows))
	for _, r := range rows {
		out = append(out, tasks.TaskScope{GameID: r.GameID, Env: r.Env})
	}
	return out, nil
}

func (a routerTaskScopes) ScopeContext(ctx context.Context, gameID, env string) (context.Context, error) {
	scopedCtx, _, err := a.router.Resolve(ctx, gameID, env)
	return scopedCtx, err
}
