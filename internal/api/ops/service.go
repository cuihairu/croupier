package ops

import (
	"context"
	"errors"
	"sync"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"

	"github.com/cuihairu/croupier/internal/ops/runbook"
	"github.com/cuihairu/croupier/internal/svc"
)

type Service struct {
	svcCtx *svc.ServiceContext

	// AUD-024: the runbook terminal-state background recovery loop shares one
	// instance for the service lifetime — a per-request throwaway orchestrator
	// would otherwise start its own worker that never exits; shutdown on service
	// exit goes through svcCtx's RegisterCloser.
	runbookRecoveryOnce sync.Once
	runbookRecovery     *runbook.RecoveryLoop
}

func NewService(svcCtx *svc.ServiceContext) *Service {
	return &Service{svcCtx: svcCtx}
}

// Injectable seam for the query-style ops service calls: production binds the
// package-level functions of the same names (the query path always returns a
// nil error); turning them into function variables lets tests inject into the
// handler's error branches.
var (
	opsAgentsListFn       = opsAgentsList
	opsAgentMetricsFn     = opsAgentMetrics
	opsAgentProcessesFn   = opsAgentProcesses
	opsAgentSupervisorFn  = opsAgentSupervisor
	opsAgentSupEvtsFn     = opsAgentSupervisorEvents
	opsAgentSupLogFn      = opsAgentSupervisorLog
	opsNodesFn            = opsNodes
	opsNodeCommandsFn     = opsNodeCommands
	opsHealthGetFn        = opsHealthGet
	opsMaintenanceGetFn   = opsMaintenanceGet
	opsMetricsFn          = opsMetrics
	opsConfigFn           = opsConfig
	opsServicesFn         = opsServices
	opsFunctionsFn        = opsFunctions
	opsMQFn               = opsMQ
	agentMetricsHistoryFn = agentMetricsHistory
	agentLogSearchFn      = agentLogSearch
)

// Agent operations methods

func (s *Service) OpsAgentsList(ctx context.Context, req *OpsAgentsListRequest) (*OpsAgentsListResponse, error) {
	return opsAgentsListFn(ctx, s.svcCtx, req)
}

func (s *Service) OpsAgentMeta(ctx context.Context, req *OpsAgentMetaRequest) (*OpsAgentMetaResponse, error) {
	return opsAgentMeta(ctx, s.svcCtx, req)
}

func (s *Service) OpsAgentMetrics(ctx context.Context, req *OpsAgentMetricsRequest) (*OpsAgentMetricsResponse, error) {
	return opsAgentMetricsFn(ctx, s.svcCtx, req)
}

func (s *Service) AgentMetricsHistory(ctx context.Context, req *AgentMetricsHistoryRequest) (*AgentMetricsHistoryResponse, error) {
	return agentMetricsHistoryFn(ctx, s.svcCtx, req)
}

func (s *Service) AgentLogSearch(ctx context.Context, req *AgentLogSearchRequest) (*AgentLogSearchResponse, error) {
	return agentLogSearchFn(ctx, s.svcCtx, req)
}

func (s *Service) OpsAgentProcesses(ctx context.Context, req *OpsAgentProcessesRequest) (*OpsAgentProcessesResponse, error) {
	return opsAgentProcessesFn(ctx, s.svcCtx, req)
}

func (s *Service) OpsAgentSupervisor(ctx context.Context, req *OpsAgentSupervisorRequest) (*OpsAgentSupervisorResponse, error) {
	return opsAgentSupervisorFn(ctx, s.svcCtx, req)
}

func (s *Service) OpsAgentSupervisorEvents(ctx context.Context, req *OpsAgentSupervisorEventsRequest) (*OpsAgentSupervisorEventsResponse, error) {
	return opsAgentSupEvtsFn(ctx, s.svcCtx, req)
}

func (s *Service) OpsAgentSupervisorLog(ctx context.Context, req *OpsAgentSupervisorLogRequest) (*opsv1.GetSupervisorLogResponse, error) {
	return opsAgentSupLogFn(ctx, s.svcCtx, req)
}

func (s *Service) OpsAgentSystemInfo(ctx context.Context, req *OpsAgentSystemInfoRequest) (*OpsAgentSystemInfoResponse, error) {
	return opsAgentSystemInfo(ctx, s.svcCtx, req)
}

func (s *Service) OpsAgentExecCommand(ctx context.Context, req *OpsExecCommandRequest) (*OpsExecCommandResponse, error) {
	return opsAgentExecCommand(ctx, s.svcCtx, req)
}

func (s *Service) OpsAgentProcessStart(ctx context.Context, req *OpsProcessStartRequest) (*OpsProcessStartResponse, error) {
	return opsAgentProcessStart(ctx, s.svcCtx, req)
}

func (s *Service) OpsAgentProcessStop(ctx context.Context, req *OpsProcessActionRequest) (*OpsProcessActionResponse, error) {
	return opsAgentProcessStop(ctx, s.svcCtx, req)
}

func (s *Service) OpsAgentProcessRestart(ctx context.Context, req *OpsProcessActionRequest) (*OpsProcessActionResponse, error) {
	return opsAgentProcessRestart(ctx, s.svcCtx, req)
}

func (s *Service) OpsAgentProcessSchedulePause(ctx context.Context, req *OpsProcessSchedulePauseRequest) (*OpsProcessSchedulePauseResponse, error) {
	return opsAgentProcessSchedulePause(ctx, s.svcCtx, req)
}

func (s *Service) OpsAgentProcessUpdate(ctx context.Context, req *OpsProcessUpdateRequest) (*OpsProcessUpdateResponse, error) {
	return opsAgentProcessUpdate(ctx, s.svcCtx, req)
}

// Backup operations methods

func (s *Service) OpsBackupsList(ctx context.Context, req *OpsBackupsListRequest) (*OpsBackupsListResponse, error) {
	return opsBackupsList(ctx, s.svcCtx, req)
}

func (s *Service) OpsBackupCreate(ctx context.Context, req *OpsBackupCreateRequest) (*OpsBackupCreateResponse, error) {
	return opsBackupCreate(ctx, s.svcCtx, req)
}

func (s *Service) OpsBackupDelete(ctx context.Context, req *OpsBackupDeleteRequest) (*OpsBackupDeleteResponse, error) {
	return opsBackupDelete(ctx, s.svcCtx, req)
}

func (s *Service) OpsBackupDownload(ctx context.Context, req *OpsBackupDownloadRequest) (*OpsBackupDownloadResponse, error) {
	return opsBackupDownload(ctx, s.svcCtx, req)
}

// Alert operations methods

func (s *Service) OpsAlerts(ctx context.Context, req *OpsAlertsRequest) (*OpsAlertsResponse, error) {
	return opsAlerts(ctx, s.svcCtx, req)
}

func (s *Service) OpsAlertSilence(ctx context.Context, req *OpsAlertSilenceRequest) (*OpsAlertSilenceResponse, error) {
	return opsAlertSilence(ctx, s.svcCtx, req)
}

func (s *Service) OpsSilenceDelete(ctx context.Context, req *OpsAlertSilenceRequest) (*OpsSilenceDeleteResponse, error) {
	return opsSilenceDelete(ctx, s.svcCtx, req)
}

// OpsAlertHandle advances the risk-event workflow (acknowledge/ignore/escalate + note).
func (s *Service) OpsAlertHandle(ctx context.Context, alertID string, req *OpsAlertHandleRequest) (*OpsAlertHandleResponse, error) {
	return opsAlertHandle(ctx, s.svcCtx, alertID, req)
}

func (s *Service) OpsSilences(ctx context.Context, req *OpsSilencesRequest) (*OpsSilencesResponse, error) {
	return opsSilences(ctx, s.svcCtx, req)
}

// Node operations methods

func (s *Service) OpsNodes(ctx context.Context, req *OpsNodesRequest) (*OpsNodesResponse, error) {
	return opsNodesFn(ctx, s.svcCtx, req)
}

// LBStatsQuery proxies a restricted PromQL query to the configured Prometheus (LB monitoring).
func (s *Service) LBStatsQuery(ctx context.Context, query string) (interface{}, error) {
	if s.svcCtx == nil || s.svcCtx.Cluster == nil || s.svcCtx.Cluster.LBStats == nil {
		return nil, errors.New("lb stats not configured")
	}
	return s.svcCtx.Cluster.LBStats.Query(ctx, query)
}

func (s *Service) OpsNodeCommands(ctx context.Context, req *OpsNodeCommandsRequest) (*OpsNodeCommandsResponse, error) {
	return opsNodeCommandsFn(ctx, s.svcCtx, req)
}

func (s *Service) OpsNodeDrain(ctx context.Context, req *OpsNodeCommandsRequest) (*OpsNodeDrainResponse, error) {
	return opsNodeDrain(ctx, s.svcCtx, req)
}

func (s *Service) OpsNodeMeta(ctx context.Context, req *OpsNodeMetaRequest) (*OpsNodeMetaResponse, error) {
	return opsNodeMeta(ctx, s.svcCtx, req)
}

func (s *Service) OpsNodeDetail(ctx context.Context, req *OpsNodeDetailRequest) (*OpsNodeDetailResponse, error) {
	return opsNodeDetail(ctx, s.svcCtx, req)
}

func (s *Service) OpsNodeRestart(ctx context.Context, req *OpsNodeCommandsRequest) (*OpsNodeRestartResponse, error) {
	return opsNodeRestart(ctx, s.svcCtx, req)
}

func (s *Service) OpsNodeUndrain(ctx context.Context, req *OpsNodeCommandsRequest) (*OpsNodeUndrainResponse, error) {
	return opsNodeUndrain(ctx, s.svcCtx, req)
}

// Health and maintenance methods

func (s *Service) OpsHealthGet(ctx context.Context, req *OpsHealthGetRequest) (*OpsHealthGetResponse, error) {
	return opsHealthGetFn(ctx, s.svcCtx, req)
}

func (s *Service) OpsHealthRun(ctx context.Context, req *OpsHealthRunRequest) (*OpsHealthRunResponse, error) {
	return opsHealthRun(ctx, s.svcCtx, req)
}

func (s *Service) OpsHealthUpdate(ctx context.Context, req *OpsHealthUpdateRequest) (*OpsHealthUpdateResponse, error) {
	return opsHealthUpdate(ctx, s.svcCtx, req)
}

func (s *Service) OpsMaintenanceGet(ctx context.Context, req *OpsMaintenanceGetRequest) (*OpsMaintenanceGetResponse, error) {
	return opsMaintenanceGetFn(ctx, s.svcCtx, req)
}

func (s *Service) OpsMaintenanceUpdate(ctx context.Context, req *OpsMaintenanceUpdateRequest) (*OpsMaintenanceUpdateResponse, error) {
	return opsMaintenanceUpdate(ctx, s.svcCtx, req)
}

// System maintenance (OPEN-ISSUES #52): runtime snapshot + check for updates (check only, no upgrade).

func (s *Service) SystemRuntime(ctx context.Context) *SystemRuntimeResponse {
	return systemRuntime(s.svcCtx)
}

func (s *Service) SystemCheckUpdate(ctx context.Context) *SystemCheckUpdateResponse {
	return systemCheckUpdate(ctx, s.svcCtx)
}

// Metrics and monitoring methods

func (s *Service) OpsMetrics(ctx context.Context, req *OpsMetricsRequest) (*OpsMetricsResponse, error) {
	return opsMetricsFn(ctx, s.svcCtx, req)
}

// Config and notifications methods

func (s *Service) OpsConfig(ctx context.Context, req *OpsConfigRequest) (*OpsConfigResponse, error) {
	return opsConfigFn(ctx, s.svcCtx, req)
}

func (s *Service) OpsNotificationsGet(ctx context.Context, req *OpsNotificationsGetRequest) (*OpsNotificationsGetResponse, error) {
	return opsNotificationsGet(ctx, s.svcCtx, req)
}

func (s *Service) OpsNotificationsUpdate(ctx context.Context, req *OpsNotificationsUpdateRequest) (*OpsNotificationsUpdateResponse, error) {
	return opsNotificationsUpdate(ctx, s.svcCtx, req)
}

// Services and functions methods

func (s *Service) OpsServices(ctx context.Context, req *OpsServicesRequest) (*OpsServicesResponse, error) {
	return opsServicesFn(ctx, s.svcCtx, req)
}

func (s *Service) OpsFunctions(ctx context.Context, req *OpsFunctionsRequest) (*OpsFunctionsResponse, error) {
	return opsFunctionsFn(ctx, s.svcCtx, req)
}

// MQ methods

func (s *Service) OpsMQ(ctx context.Context, req *OpsMQRequest) (*OpsMQResponse, error) {
	return opsMQFn(ctx, s.svcCtx, req)
}
