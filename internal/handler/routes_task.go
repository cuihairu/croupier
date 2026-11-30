package handler

import (
	"time"

	"github.com/cuihairu/croupier/internal/api/node"
	"github.com/cuihairu/croupier/internal/api/ops"
	"github.com/cuihairu/croupier/internal/api/schedule"
	"github.com/cuihairu/croupier/internal/api/task"
	"github.com/cuihairu/croupier/internal/ops/deploy"
	"github.com/cuihairu/croupier/internal/svc"

	"github.com/gin-gonic/gin"
)

// ============================================================================
// Task route registration
// ============================================================================
func registerTaskRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	taskSvc := task.NewService(ctx)
	taskHandler := task.NewHandler(taskSvc)
	g.GET("", taskHandler.List)
	g.GET("/", taskHandler.List)
	// #23: operator aggregation options (registered as a static segment alongside /:id - gin matches static routes first)
	g.GET("/operator-options", taskHandler.OperatorOptions)
	g.POST("", taskHandler.Start)
	g.POST("/", taskHandler.Start)
	g.POST("/cancel", taskHandler.CancelByBody)
	g.POST("/:id/cancel", taskHandler.Cancel)
	g.GET("/:id", taskHandler.Detail)
	g.GET("/:id/events", taskHandler.Events)
}

func registerScheduleRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	scheduleSvc := schedule.NewService(ctx)
	h := schedule.NewHandler(scheduleSvc)
	g.GET("", h.List)
	g.GET("/", h.List)
	g.POST("", h.Create)
	g.POST("/", h.Create)
	g.GET("/:id/runs", h.RunLogs)
	g.PUT("/:id/status", h.SetStatus)
	g.POST("/:id/trigger", h.TriggerNow)
	g.DELETE("/:id", h.Delete)
}

// ============================================================================
// Node route registration
// ============================================================================
func registerNodeRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	nodeSvc := node.NewService(ctx)
	nodeHandler := node.NewHandler(nodeSvc)
	g.GET("", nodeHandler.List)
	g.GET("/", nodeHandler.List)
	g.GET("/:id/meta", nodeHandler.GetMeta)
	g.PUT("/:id/meta", nodeHandler.UpdateMeta)
	g.POST("/:id/drain", nodeHandler.Drain)
	g.POST("/:id/undrain", nodeHandler.Undrain)
	g.POST("/:id/restart", nodeHandler.Restart)
	g.GET("/commands", nodeHandler.Commands)
	g.GET("/cron-jobs", nodeHandler.ListAllCronJobs)
	g.GET("/:id/cron-jobs", nodeHandler.ListCronJobs)
}

// ============================================================================
// Ops route registration
// ============================================================================
func registerOpsRoutes(g *gin.RouterGroup, ctx *svc.ServiceContext) {
	opsSvc := ops.NewService(ctx)
	opsHandler := ops.NewHandler(opsSvc)

	// OPS-004 deployment orchestration (assembled when DB and ObjectStore are ready; endpoints return 503 when nil).
	if ctx.DB != nil && ctx.ObjectStore != nil {
		agent := ops.NewDeployAgent(ctx)
		ctx.Deployments = deploy.New(ctx.DeploymentModel, agent)
		ctx.Deployments.HealthRetry = 5 * time.Second
		ctx.Deployments.HealthRetries = 3
	}

	// Agent Ops
	g.GET("/agents", opsHandler.AgentsList)
	g.GET("/agents/metrics", opsHandler.AgentMetrics)
	g.GET("/agents/:agentId/system-info", opsHandler.AgentSystemInfo)
	g.GET("/agents/:agentId/supervisor", opsHandler.AgentSupervisor)
	g.GET("/agents/:agentId/supervisor/events", opsHandler.AgentSupervisorEvents)
	g.GET("/agents/synthetics/results", opsHandler.SyntheticsResults)
	g.GET("/agents/:agentId/supervisor/logs", opsHandler.AgentSupervisorLog)
	g.GET("/agents/:agentId/processes", opsHandler.AgentProcesses)
	g.POST("/agents/:agentId/processes/:name/restart", opsHandler.AgentProcessRestart)
	g.POST("/agents/:agentId/processes/:name/stop", opsHandler.AgentProcessStop)
	g.POST("/agents/:agentId/processes/:name/start", opsHandler.AgentProcessStart)
	g.POST("/agents/:agentId/processes/:name/update", opsHandler.AgentProcessUpdate)
	g.POST("/agents/:agentId/processes/:name/schedule/pause", opsHandler.AgentProcessSchedulePause)
	g.POST("/agents/:agentId/processes/:name/schedule/resume", opsHandler.AgentProcessScheduleResume)
	g.POST("/agents/:agentId/exec", opsHandler.AgentExecCommand)

	// Core Ops
	g.PUT("/agent-meta", opsHandler.AgentMeta)
	g.GET("/cluster", opsHandler.ClusterInfo)
	g.GET("/alerts", opsHandler.Alerts)
	g.POST("/alerts/silence", opsHandler.AlertSilence)
	// Risk event workflow transitions (confirm/ignore/escalate + note; handled_by taken from the auth context)
	g.POST("/alerts/:id/handle", opsHandler.OpsAlertHandle)
	g.DELETE("/silences/:id", opsHandler.SilenceDelete)
	g.GET("/silences", opsHandler.Silences)

	// Business operation credentials (GAME-010): scope injected by GameDBMiddleware; operationId
	// read from the path (POST bodyless, does not go through ShouldBindJSON).
	durableOps := ops.NewDurableOpsHandler(ctx)
	g.GET("/business-operations/:operationId", durableOps.DurableCredentialGet)
	g.POST("/business-operations/:operationId/cancel", durableOps.DurableCredentialCancel)

	// Backup
	g.POST("/backups", opsHandler.BackupCreate)
	g.GET("/backups", opsHandler.BackupsList)
	g.DELETE("/backups/:id", opsHandler.BackupDelete)
	g.GET("/backups/:id/download", opsHandler.BackupDownload)

	// Config and status
	g.GET("/config", opsHandler.Config)
	g.GET("/functions", opsHandler.Functions)
	g.GET("/health", opsHandler.HealthGet)
	g.POST("/health/run", opsHandler.HealthRun)
	g.PUT("/health", opsHandler.HealthUpdate)
	g.GET("/maintenance", opsHandler.MaintenanceGet)
	g.PUT("/maintenance", opsHandler.MaintenanceUpdate)

	// System maintenance (OPEN-ISSUES #52): running version/start time/uptime + update check
	// (check only, no upgrade; reserve the /ops/system/* group for the #53-57 ops family)
	g.GET("/system/runtime", opsHandler.SystemRuntime)
	g.POST("/system/check-update", opsHandler.SystemCheckUpdate)

	// Performance parameters (OPEN-ISSUES #53): effective values + runtime snapshot; per-key L3 overrides
	g.GET("/performance", opsHandler.PerformanceGet)
	g.PUT("/performance", opsHandler.PerformancePut)

	// Log maintenance (OPEN-ISSUES #54): audit retention-period L3 override + manual time-based cleanup +
	// read-only view of server log files
	g.GET("/logs", opsHandler.LogsGet)
	g.PUT("/logs", opsHandler.LogsPut)
	g.POST("/logs/cleanup", opsHandler.LogsCleanupPost)
	// OPS-005 application log search (by machine/file/level/time window, consumed by the node detail panel)
	g.GET("/logs/search", opsHandler.AgentLogSearch)
	// OPS-006 config delivery and batch operations
	g.POST("/batch", opsHandler.BatchOpCreateHandler)
	g.GET("/batch", opsHandler.BatchOpListHandler)
	g.GET("/batch/:id", opsHandler.BatchOpGetHandler)
	g.POST("/batch/:id/execute", opsHandler.BatchOpExecuteHandler)
	// OPS-009 ops runbook automation (parameterized step sequences referencing OPS-004/006 capabilities)
	g.POST("/runbooks", opsHandler.RunbookCreateHandler)
	g.GET("/runbooks", opsHandler.RunbookListHandler)
	g.GET("/runbooks/:id", opsHandler.RunbookGetHandler)
	g.DELETE("/runbooks/:id", opsHandler.RunbookDeleteHandler)
	g.POST("/runbooks/:id/run", opsHandler.RunbookRunHandler)
	g.GET("/runbook-runs", opsHandler.RunbookRunListHandler)
	g.GET("/runbook-runs/:runId", opsHandler.RunbookRunGetHandler)
	// Third-party service health probes (OPEN-ISSUES #57): four webhook channels/update source/SMTP
	g.POST("/probes/:channel", opsHandler.ThirdPartyProbe)
	g.GET("/metrics", opsHandler.Metrics)
	g.GET("/mq", opsHandler.MQ)
	g.GET("/notifications", opsHandler.NotificationsGet)
	g.PUT("/notifications", opsHandler.NotificationsUpdate)
	g.GET("/services", opsHandler.Services)

	// Node Ops
	g.GET("/nodes", opsHandler.Nodes)
	g.POST("/cluster/lb-stats", opsHandler.LBStatsQuery)
	g.GET("/nodes/commands", opsHandler.NodeCommands)
	g.GET("/nodes/:nodeId", opsHandler.NodeDetail)
	g.GET("/nodes/:nodeId/meta", opsHandler.NodeMeta)
	g.POST("/nodes/:nodeId/drain", opsHandler.NodeDrain)
	g.POST("/nodes/:nodeId/undrain", opsHandler.NodeUndrain)
	g.POST("/nodes/:nodeId/restart", opsHandler.NodeRestart)

	// Agent Metrics History
	g.GET("/agent/metrics/history", opsHandler.AgentMetricsHistory)

	// Capture gate rule panel distribution (capture-agent profile §6/§8.5: config_versions
	// capture.gates, namespace=ops; agent pulls via wire for hot application; rollback = re-issue
	// historical version content, version log immutable)
	g.GET("/capture/gates", opsHandler.CaptureGatesGet)
	g.GET("/capture/gates/versions", opsHandler.CaptureGatesVersionsGet)
	g.PUT("/capture/gates", opsHandler.CaptureGatesPut)
	g.POST("/capture/gates/rollback", opsHandler.CaptureGatesRollback)
	// Dry-run publish precheck: lint + config.ValidateGates (same validation truth as agent apply)
	g.POST("/capture/gates/validate", opsHandler.CaptureGatesValidate)

	// Probe sampling policy panel distribution (review profile §13.3 C: config_versions probe.policy,
	// namespace=ops; agent pulls via wire + configsync for hot application; rollback = re-issue
	// historical version content, version log immutable)
	g.GET("/probe/policy", opsHandler.ProbePolicyGet)
	g.GET("/probe/policy/versions", opsHandler.ProbePolicyVersionsGet)
	g.PUT("/probe/policy", opsHandler.ProbePolicyPut)
	g.POST("/probe/policy/rollback", opsHandler.ProbePolicyRollback)
	g.POST("/probe/policy/validate", opsHandler.ProbePolicyValidate)

	// Devops session allowlist panel distribution (agent-core profile §7.6: config_versions
	// devops.allowlist, namespace=ops; agent pulls via wire + configsync to hot-swap the
	// allowlist, file config as fallback; rollback = re-issue historical version content, version log immutable)
	g.GET("/devops/allowlist", opsHandler.DevopsAllowlistGet)
	g.GET("/devops/allowlist/versions", opsHandler.DevopsAllowlistVersionsGet)
	g.PUT("/devops/allowlist", opsHandler.DevopsAllowlistPut)
	g.POST("/devops/allowlist/rollback", opsHandler.DevopsAllowlistRollback)
	g.POST("/devops/allowlist/validate", opsHandler.DevopsAllowlistValidate)

	// Devops session relay (AGENT-002): the panel opens/inputs/resizes/closes SSH sessions
	// through the server proxy, output streams back via SSE. When the relay is not wired up the
	// endpoint honestly reports 503 devops_relay_not_configured (allowlist/audit truth lives on the agent side).
	g.POST("/devops/sessions", opsHandler.DevopsSessionOpen)
	g.GET("/devops/sessions", opsHandler.DevopsSessionsList)
	g.GET("/devops/sessions/:sessionId/stream", opsHandler.DevopsSessionStream)
	g.POST("/devops/sessions/:sessionId/input", opsHandler.DevopsSessionInput)
	g.POST("/devops/sessions/:sessionId/resize", opsHandler.DevopsSessionResize)
	g.DELETE("/devops/sessions/:sessionId", opsHandler.DevopsSessionClose)

	// Server manual diagnostic probe (review profile §4.2/§4.3): immediately probe once against
	// a target configured on the server probe surface (shares the same probe instance and state machine as periodic probing)
	g.POST("/probe/diagnose", opsHandler.ProbeDiagnoseHandler)

	// Cloud resource provisioning engine (OPS-001): when provision.enabled=false each endpoint honestly reports
	// 503 provision_not_configured (does not pretend to be enabled). Submit/resume are non-blocking (background
	// apply), destroy is synchronous (terraform destroy primitive, no wait-for-registration stage).
	g.POST("/provision", opsHandler.ProvisionSubmit)
	g.GET("/provision", opsHandler.ProvisionList)
	g.GET("/provision/:runId", opsHandler.ProvisionGet)
	g.POST("/provision/:runId/resume", opsHandler.ProvisionResume)
	g.POST("/provision/:runId/destroy", opsHandler.ProvisionDestroyResume)
	g.PUT("/provision/:runId/protection", opsHandler.ProvisionProtection)
	g.DELETE("/provision/:runId", opsHandler.ProvisionDestroy)

	// Remote power management (OPS power management): when powerops.enabled=false each endpoint honestly reports
	// 503 powerops_not_configured. Submit/resume are non-blocking (background execution + status confirmation);
	// machine inventory lives on nodes.meta.power (written via PUT power-config, no new table).
	g.POST("/power", opsHandler.PowerSubmit)
	g.GET("/power", opsHandler.PowerList)
	g.GET("/power/:requestId", opsHandler.PowerGet)
	g.POST("/power/:requestId/resume", opsHandler.PowerResume)
	g.POST("/power/:requestId/reject", opsHandler.PowerReject)
	g.PUT("/nodes/:nodeId/power-config", opsHandler.PowerConfigPut)

	// OPS-007 cost control: pre-creation estimate + node cost tags/idle reclamation (configurable) + budget alerts.
	// The cost catalog uses built-in reference prices (production prices need real billing/price APIs; estimation
	// accuracy is logged for post-deploy reconciliation); budget is configured per scope, alerts go through notification channels.
	g.POST("/cost/estimate", opsHandler.CostEstimateHandler)
	g.GET("/cost/summary", opsHandler.CostSummaryHandler)
	g.GET("/cost/idle", opsHandler.CostIdleHandler)
	g.GET("/cost/budget", opsHandler.CostBudgetGetHandler)
	g.PUT("/cost/budget", opsHandler.CostBudgetPutHandler)

	// OPS-004 ops deployment release: package repo + batched release orders + health gate + rollback.
	// When orchestration is not assembled (DB/object store missing) each endpoint honestly reports 503 deploy_not_configured.
	g.POST("/deploy/packages", opsHandler.DeployPackageUpload)
	g.GET("/deploy/packages", opsHandler.DeployPackageList)
	g.POST("/deployments", opsHandler.DeploymentCreate)
	g.GET("/deployments", opsHandler.DeploymentList)
	g.GET("/deployments/:id", opsHandler.DeploymentGet)
	g.POST("/deployments/:id/start", opsHandler.DeploymentStart)
	g.POST("/deployments/:id/rollback", opsHandler.DeploymentRollback)

	// Probe online summary (review profile §13.2): status matrix + evidence, no composite score.
	// Scope uses X-Game-ID/X-Env headers (same as the alert list). The online trend column stays
	// in a "not integrated" first-class state until the SDK metric entry point is wired up.
	g.GET("/probe/summary", opsHandler.ProbeSummaryHandler)
}
