package ops

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/common/labels"
	"github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/platform/executionlog"
	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

func opsAgentsList(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsAgentsListRequest) (*OpsAgentsListResponse, error) {
	if svcCtx == nil {
		return &OpsAgentsListResponse{
			Agents: []OpsAgentInfo{},
		}, nil
	}
	store := svcCtx.RegistryStore
	if store == nil {
		return &OpsAgentsListResponse{
			Agents: []OpsAgentInfo{},
		}, nil
	}

	scope := svc.GameScopeFromContext(ctx)

	store.Mu().RLock()
	local := make(map[string]*registry.AgentSession, len(store.AgentsUnsafe()))
	for _, sess := range store.AgentsUnsafe() {
		if sess != nil {
			local[sess.AgentID] = sess
		}
	}
	store.Mu().RUnlock()

	agents := make([]OpsAgentInfo, 0, len(local))

	// Cluster mode: the shared ownership table is the full set (the local
	// registry only holds agents connected to this instance; reading local
	// alone makes the list jitter whenever the entry point lands on different
	// instances).
	if svcCtx.Cluster != nil && svcCtx.Cluster.ListAgentOwners != nil {
		if owners, err := svcCtx.Cluster.ListAgentOwners(ctx); err == nil {
			for _, rec := range owners {
				if strings.TrimSpace(scope.GameID) != "" && rec.GameID != scope.GameID {
					continue
				}
				if strings.TrimSpace(scope.Env) != "" && rec.Env != scope.Env {
					continue
				}
				info := OpsAgentInfo{
					AgentID:  rec.AgentID,
					GameID:   rec.GameID,
					Env:      rec.Env,
					LastSeen: utils.FormatTimestamp(rec.LastSeenAt),
				}
				if sess, ok := local[rec.AgentID]; ok {
					info.Connected = true
					info.Addr = sess.Addr
					info.Version = sess.Version
					info.Labels = sess.Labels
					functions := make([]string, 0, len(sess.Functions))
					for fid := range sess.Functions {
						functions = append(functions, fid)
					}
					info.Functions = functions
				} else {
					info.OwnerInstance = rec.InstanceID
				}
				agents = append(agents, info)
			}
			attachSupervisorSummaries(svcCtx, agents)
			return &OpsAgentsListResponse{Agents: agents}, nil
		}
		// Fall back to the local view when the ownership table cannot be read
	}

	// The AgentsUnsafe contract requires holding Mu().RLock — registration,
	// heartbeat, and cleanup mutate this map under the write lock, and lock-free
	// iteration under write concurrency is an immediate fatal (concurrent map
	// iteration and map write). The lock at :80-87 above only covers the local
	// snapshot; this fallback path originally missed the lock.
	store.Mu().RLock()
	for _, sess := range store.AgentsUnsafe() {
		if sess == nil {
			continue
		}
		if strings.TrimSpace(scope.GameID) != "" && sess.GameID != scope.GameID {
			continue
		}
		if strings.TrimSpace(scope.Env) != "" && sess.Env != scope.Env {
			continue
		}

		functions := make([]string, 0, len(sess.Functions))
		for fid := range sess.Functions {
			functions = append(functions, fid)
		}

		agents = append(agents, OpsAgentInfo{
			AgentID:   sess.AgentID,
			Addr:      sess.Addr,
			GameID:    sess.GameID,
			Env:       sess.Env,
			Version:   sess.Version,
			Connected: true,
			LastSeen:  utils.FormatTimestamp(sess.LastSeen),
			Labels:    sess.Labels,
			Functions: functions,
		})
	}
	store.Mu().RUnlock()

	attachSupervisorSummaries(svcCtx, agents)
	return &OpsAgentsListResponse{
		Agents: agents,
	}, nil
}

func opsAgentMeta(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsAgentMetaRequest) (*OpsAgentMetaResponse, error) {
	if err := NewAgentService(svcCtx).requireAgentScope(ctx, req.AgentId); err != nil {
		return nil, err
	}
	store := svcCtx.RegistryStore
	if store == nil {
		return nil, errors.New("registry store unavailable")
	}

	store.Mu().RLock()
	defer store.Mu().RUnlock()

	for _, sess := range store.AgentsUnsafe() {
		if sess != nil && sess.AgentID == req.AgentId {
			return &OpsAgentMetaResponse{
				Meta: OpsAgentSystemInfo{
					OS:       sess.Labels["os"],
					Arch:     sess.Labels["arch"],
					Hostname: sess.Labels["hostname"],
				},
			}, nil
		}
	}

	return nil, errors.New("agent not found")
}

func opsAgentMetrics(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsAgentMetricsRequest) (*OpsAgentMetricsResponse, error) {
	if err := NewAgentService(svcCtx).requireAgentScope(ctx, req.AgentID); err != nil {
		return nil, err
	}
	if svcCtx == nil || svcCtx.MetricsStore == nil {
		return &OpsAgentMetricsResponse{Metrics: []OpsMetricsData{}}, nil
	}
	entry, _ := svcCtx.MetricsStore.GetLatest(req.AgentID)
	if entry == nil || entry.Report == nil {
		return &OpsAgentMetricsResponse{Metrics: []OpsMetricsData{}}, nil
	}
	report := entry.Report
	data := OpsMetricsData{
		AgentID:   req.AgentID,
		Timestamp: utils.FormatTimestamp(entry.Received),
	}
	if cpu := report.GetCpu(); cpu != nil {
		data.CPU = *convertCpuMetrics(cpu)
	}
	if memory := report.GetMemory(); memory != nil {
		data.Memory = *convertMemoryMetrics(memory)
	}
	if len(report.GetDisks()) > 0 {
		data.Disks = convertDiskMetrics(report.GetDisks())
	}
	for _, network := range report.GetNetworks() {
		if network == nil {
			continue
		}
		data.Networks = append(data.Networks, OpsNetworkMetrics{
			Interface:   network.GetInterface(),
			BytesSent:   network.GetBytesSent(),
			BytesRecv:   network.GetBytesRecv(),
			PacketsSent: network.GetPacketsSent(),
			PacketsRecv: network.GetPacketsRecv(),
		})
	}
	return &OpsAgentMetricsResponse{
		Metrics: []OpsMetricsData{data},
	}, nil
}

func opsAgentProcesses(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsAgentProcessesRequest) (*OpsAgentProcessesResponse, error) {
	if err := NewAgentService(svcCtx).requireAgentScope(ctx, req.AgentID); err != nil {
		return nil, err
	}
	if svcCtx == nil || svcCtx.MetricsStore == nil {
		return &OpsAgentProcessesResponse{Processes: []OpsManagedProcess{}}, nil
	}
	entry, _ := svcCtx.MetricsStore.GetLatest(req.AgentID)
	processes := []OpsManagedProcess{}
	if entry != nil && entry.Report != nil {
		for _, snapshot := range entry.Report.GetSupervisedProcesses() {
			if snapshot == nil {
				continue
			}
			processes = append(processes, OpsManagedProcess{
				Name:         snapshot.GetName(),
				State:        supervisorStateString(snapshot.GetState()),
				Pid:          snapshot.GetPid(),
				RestartCount: snapshot.GetRestartCount(),
			})
		}
	}
	return &OpsAgentProcessesResponse{
		Processes: processes,
	}, nil
}

// opsAgentSystemInfo reads agent system info across a four-tier data surface:
// SystemInfoCache (last-known-info anchor for offline agents) → tunnel live RPC
// (backfills the cache; §10.5 fingerprint rides up with SystemInfo) → registry
// label degraded view (existing semantics when the tunnel is unreachable; the
// fingerprint is among the registration labels) → DB last-known anchor (after
// session expiry soft-deletes, the registry in-memory view is gone too, but
// the agent_sessions row remains — the fingerprint persists with the
// registration labels across server restarts).
func opsAgentSystemInfo(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsAgentSystemInfoRequest) (*OpsAgentSystemInfoResponse, error) {
	if svcCtx == nil {
		return nil, errorx.NewBadRequest("service context is required")
	}
	if err := NewAgentService(svcCtx).requireAgentScope(ctx, req.AgentID); err != nil {
		return nil, err
	}

	// 1. Cache first: no need to bother the agent; the last known info
	// (fingerprint included) is enough to answer.
	if svcCtx.SystemInfoCache != nil {
		if info, ok := svcCtx.SystemInfoCache.Get(req.AgentID); ok {
			return &OpsAgentSystemInfoResponse{SystemInfo: systemInfoToDTO(info)}, nil
		}
	}

	// 2. Tunnel live RPC.
	info, err := NewAgentService(svcCtx).GetSystemInfo(ctx, req.AgentID)
	if err == nil {
		if svcCtx.SystemInfoCache != nil {
			svcCtx.SystemInfoCache.Set(req.AgentID, info)
		}
		return &OpsAgentSystemInfoResponse{SystemInfo: systemInfoToDTO(info)}, nil
	}
	tunnelErr := err

	// 3. Registry label degraded view (existing behavior when offline / tunnel
	// unreachable). The fingerprint persists in the session with the
	// registration labels (§10.5) and stays visible in the degraded view.
	if store := svcCtx.RegistryStore; store != nil {
		store.Mu().RLock()
		for _, sess := range store.AgentsUnsafe() {
			if sess != nil && sess.AgentID == req.AgentID {
				info := OpsAgentSystemInfo{
					OS:       sess.Labels["os"],
					Arch:     sess.Labels["arch"],
					Hostname: sess.Labels["hostname"],
				}
				if fp := sess.Labels[labels.AgentBinarySHA256]; fp != "" {
					info.AgentBinarySha256 = fp
				}
				if sess.Version != "" {
					info.AgentVersion = sess.Version
				}
				store.Mu().RUnlock()
				return &OpsAgentSystemInfoResponse{SystemInfo: info}, nil
			}
		}
		store.Mu().RUnlock()

		// 4. DB last-known anchor: after session expiry soft-deletes, the agent
		// is gone from the in-memory view but the agent_sessions row remains
		// (Unscoped read; the anchor outlives the session TTL). Query failures
		// or a missing record degrade to the existing not-found semantics
		// instead of amplifying the error.
		if svcCtx.DB != nil {
			if version, fp, ok, dbErr := registry.NewAgentSessionModel(svcCtx.DB).
				LastKnownIdentity(ctx, req.AgentID); dbErr == nil && ok {
				return &OpsAgentSystemInfoResponse{
					SystemInfo: OpsAgentSystemInfo{
						AgentVersion:      version,
						AgentBinarySha256: fp,
					},
				}, nil
			}
		}

		return nil, errors.New("agent not found")
	}

	return nil, tunnelErr
}

// systemInfoToDTO maps a pb SystemInfo into the API DTO (fingerprint fields
// included in the row).
func systemInfoToDTO(info *opsv1.SystemInfo) OpsAgentSystemInfo {
	bootTime := ""
	if info.GetBootTime() != nil {
		bootTime = info.GetBootTime().AsTime().Format(time.RFC3339)
	}
	return OpsAgentSystemInfo{
		Hostname:          info.GetHostname(),
		OS:                info.GetOs(),
		OSVersion:         info.GetOsVersion(),
		KernelVersion:     info.GetKernelVersion(),
		Arch:              info.GetArch(),
		CPUCores:          info.GetCpuCores(),
		TotalMemory:       info.GetTotalMemory(),
		BootTime:          bootTime,
		AgentVersion:      info.GetAgentVersion(),
		AgentBinarySha256: info.GetAgentBinarySha256(),
	}
}

// opsAgentExecCommand executes a command on an Agent (high-risk action). §10.7
// remote Shell boundary audit comes first: every attempt (success / business
// failure / client unavailable) writes execution_logs, with the raw command and
// result summary in the audit payload; a missing audit surface (no Writer) does
// not block the execution main path.
func opsAgentExecCommand(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsExecCommandRequest) (*OpsExecCommandResponse, error) {
	agentSvc := NewAgentService(svcCtx)
	startedAt := time.Now()
	result, err := agentSvc.ExecCommand(ctx, req.AgentID, req.Command, req.Args, int(req.Timeout))
	if err != nil {
		auditAgentExec(ctx, svcCtx, req, startedAt, nil, err)
		return nil, err
	}

	auditAgentExec(ctx, svcCtx, req, startedAt, result, nil)
	return &OpsExecCommandResponse{
		Result: OpsExecCommandResult{
			ExitCode: result.ExitCode,
			Stdout:   result.Stdout,
			Stderr:   result.Stderr,
		},
	}, nil
}

// auditAgentExec writes the exec audit trail (fail-open: deliver-only, never
// blocks; skipped when the Writer is missing).
func auditAgentExec(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsExecCommandRequest, startedAt time.Time, result *OpsExecCommandResult, execErr error) {
	if svcCtx == nil || svcCtx.ExecutionLogWriter == nil {
		return
	}
	actor := "unknown"
	if name, err := utils.CurrentUsername(ctx); err == nil {
		actor = name
	}
	scope := svc.GameScopeFromContext(ctx)

	status := executionlog.StatusOK
	var respBody interface{}
	if execErr != nil {
		status = executionlog.StatusFail
		respBody = map[string]string{"error": execErr.Error()}
	} else if result != nil {
		respBody = map[string]interface{}{
			"exitCode": result.ExitCode,
			"stdout":   result.Stdout,
			"stderr":   result.Stderr,
		}
	}

	svcCtx.ExecutionLogWriter.Log(executionlog.Entry{
		GameID:     scope.GameID,
		Env:        scope.Env,
		Source:     executionlog.SourceAgentExec,
		FunctionID: req.Command,
		Actor:      actor,
		Route:      "/ops/agents/" + req.AgentID + "/exec",
		Status:     status,
		DurationMs: time.Since(startedAt).Milliseconds(),
		Request: map[string]interface{}{
			"agentId": req.AgentID,
			"command": req.Command,
			"args":    req.Args,
			"timeout": req.Timeout,
		},
		Response: respBody,
	})
}

// opsAgentProcessUpdate swaps a managed process onto a new binary on an Agent
// (§10.4 update status). §10.4 fingerprint hard requirement: every attempt
// (success / failure / rollback) writes execution_logs (source=process_update)
// with the old/new fingerprints and rollback trail in the audit payload — the
// persistent query main entry searches this table by "target + time +
// fingerprint".
func opsAgentProcessUpdate(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsProcessUpdateRequest) (*OpsProcessUpdateResponse, error) {
	if svcCtx == nil {
		return nil, errorx.NewBadRequest("service context is required")
	}
	agentSvc := NewAgentService(svcCtx)
	startedAt := time.Now()
	result, err := agentSvc.UpdateProcess(ctx, req.AgentID, strings.TrimSpace(req.Name), strings.TrimSpace(req.StagedPath), strings.TrimSpace(req.ExpectedSha256))
	if err != nil {
		auditAgentUpdate(ctx, svcCtx, req, startedAt, nil, err)
		return nil, err
	}

	auditAgentUpdate(ctx, svcCtx, req, startedAt, result, nil)
	return &OpsProcessUpdateResponse{
		Success:        result.GetSuccess(),
		Message:        result.GetMessage(),
		OldFingerprint: result.GetOldFingerprint(),
		NewFingerprint: result.GetNewFingerprint(),
		RolledBack:     result.GetRolledBack(),
	}, nil
}

// auditAgentUpdate writes the update audit trail (fail-open: skipped when the
// Writer is missing, never blocks the main path).
func auditAgentUpdate(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsProcessUpdateRequest, startedAt time.Time, result *opsv1.UpdateProcessResponse, updateErr error) {
	if svcCtx == nil || svcCtx.ExecutionLogWriter == nil {
		return
	}
	actor := "unknown"
	if name, err := utils.CurrentUsername(ctx); err == nil {
		actor = name
	}
	scope := svc.GameScopeFromContext(ctx)

	status := executionlog.StatusOK
	var respBody interface{}
	if updateErr != nil {
		status = executionlog.StatusFail
		respBody = map[string]string{"error": updateErr.Error()}
	} else if result != nil {
		respBody = map[string]interface{}{
			"success":        result.GetSuccess(),
			"oldFingerprint": result.GetOldFingerprint(),
			"newFingerprint": result.GetNewFingerprint(),
			"rolledBack":     result.GetRolledBack(),
			"message":        result.GetMessage(),
		}
	}

	svcCtx.ExecutionLogWriter.Log(executionlog.Entry{
		GameID:     scope.GameID,
		Env:        scope.Env,
		Source:     executionlog.SourceProcessUpdate,
		FunctionID: req.Name,
		Actor:      actor,
		Route:      "/ops/agents/" + req.AgentID + "/processes/" + req.Name + "/update",
		Status:     status,
		DurationMs: time.Since(startedAt).Milliseconds(),
		Request: map[string]interface{}{
			"agentId":        req.AgentID,
			"process":        req.Name,
			"stagedPath":     req.StagedPath,
			"expectedSha256": strings.ToLower(strings.TrimSpace(req.ExpectedSha256)),
		},
		Response: respBody,
	})
}

func opsAgentProcessStart(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsProcessStartRequest) (*OpsProcessStartResponse, error) {
	if svcCtx == nil {
		return nil, errorx.NewBadRequest("service context is required")
	}
	agentSvc := NewAgentService(svcCtx)
	pid, err := agentSvc.StartProcess(ctx, req.AgentID, req.Name, nil, nil, "")
	if err != nil {
		return nil, err
	}
	return &OpsProcessStartResponse{
		Pid: int32(pid),
	}, nil
}

func opsAgentProcessStop(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsProcessActionRequest) (*OpsProcessActionResponse, error) {
	if svcCtx == nil {
		return nil, errorx.NewBadRequest("service context is required")
	}
	agentSvc := NewAgentService(svcCtx)
	processName := strings.TrimSpace(req.Name)
	if err := agentSvc.StopProcess(ctx, req.AgentID, processName); err != nil {
		return nil, err
	}
	return &OpsProcessActionResponse{}, nil
}

func opsAgentProcessRestart(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsProcessActionRequest) (*OpsProcessActionResponse, error) {
	if svcCtx == nil {
		return nil, errorx.NewBadRequest("service context is required")
	}
	agentSvc := NewAgentService(svcCtx)
	processName := strings.TrimSpace(req.Name)
	if err := agentSvc.RestartProcess(ctx, req.AgentID, processName); err != nil {
		return nil, err
	}
	return &OpsProcessActionResponse{}, nil
}

func opsAgentProcessSchedulePause(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsProcessSchedulePauseRequest) (*OpsProcessSchedulePauseResponse, error) {
	if svcCtx == nil {
		return nil, errorx.NewBadRequest("service context is required")
	}
	agentSvc := NewAgentService(svcCtx)
	processName := strings.TrimSpace(req.Name)
	resp, err := agentSvc.SetSchedulePause(ctx, req.AgentID, processName, req.Suspend)
	if err != nil {
		return nil, err
	}
	return &OpsProcessSchedulePauseResponse{
		Success:   resp.GetSuccess(),
		Message:   resp.GetMessage(),
		Suspended: resp.GetSuspended(),
	}, nil
}

// Backup operations implementations
