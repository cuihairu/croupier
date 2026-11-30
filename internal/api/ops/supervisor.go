package ops

import (
	"context"
	"errors"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"

	"github.com/cuihairu/croupier/internal/logic/ops"
	"github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
)

// defaultSupervisorLogMaxBytes is the default tail limit for log downloads (512KB).
const defaultSupervisorLogMaxBytes = 512 * 1024

// supervisorStateString maps proto ProcessState to the panel contract's lowercase status
// string. The mapping is closed-set; unknown values explicitly fall to unknown (update
// this when new proto enum values are added).
func supervisorStateString(s opsv1.ProcessState) string {
	switch s {
	case opsv1.ProcessState_PROCESS_STATE_RUNNING:
		return "running"
	case opsv1.ProcessState_PROCESS_STATE_STOPPED:
		return "stopped"
	case opsv1.ProcessState_PROCESS_STATE_FAILED:
		return "failed"
	case opsv1.ProcessState_PROCESS_STATE_STARTING:
		return "starting"
	case opsv1.ProcessState_PROCESS_STATE_STOPPING:
		return "stopping"
	case opsv1.ProcessState_PROCESS_STATE_BACKOFF:
		return "backoff"
	case opsv1.ProcessState_PROCESS_STATE_BROKEN:
		return "broken"
	default:
		return "unknown"
	}
}

// summarizeSupervised computes the aggregate status light: any FAILED/BROKEN → error;
// otherwise any non-RUNNING state or an over-limit flag → warn; empty set or all
// RUNNING with no flags → ok.
func summarizeSupervised(procs []*opsv1.SupervisedProcessSnapshot) OpsSupervisorSummary {
	summary := OpsSupervisorSummary{Status: "ok", Total: len(procs)}
	if len(procs) == 0 {
		return summary
	}
	for _, p := range procs {
		if p == nil {
			continue
		}
		if p.State == opsv1.ProcessState_PROCESS_STATE_FAILED || p.State == opsv1.ProcessState_PROCESS_STATE_BROKEN {
			summary.Status = "error"
			break
		}
		if p.State == opsv1.ProcessState_PROCESS_STATE_RUNNING {
			summary.Running++
		}
	}
	if summary.Status == "ok" {
		for _, p := range procs {
			if p != nil && (p.State != opsv1.ProcessState_PROCESS_STATE_RUNNING || len(p.Flags) > 0) {
				summary.Status = "warn"
				break
			}
		}
	}
	return summary
}

// supervisedProcessFromSnapshot converts a wire snapshot to a panel DTO (flags copied to prevent aliasing).
func supervisedProcessFromSnapshot(snap *opsv1.SupervisedProcessSnapshot) OpsSupervisedProcess {
	out := OpsSupervisedProcess{
		Name:               snap.Name,
		Pid:                snap.Pid,
		State:              supervisorStateString(snap.State),
		UptimeSeconds:      snap.UptimeSeconds,
		RestartCount:       snap.RestartCount,
		RssBytes:           snap.RssBytes,
		CpuPercent:         snap.CpuPercent,
		LastEventUnix:      snap.LastEventUnix,
		NextRestartAtUnix:  snap.NextRestartAtUnix,
		SnapshotProfile:    snap.SnapshotProfile,
		Kind:               snap.Kind,
		AdapterId:          snap.AdapterId,
		NextScheduleAtUnix: snap.NextScheduleAtUnix,
		NextScheduleAction: snap.NextScheduleAction,
		Fingerprint:        snap.Fingerprint,
		ScheduleSuspended:  snap.ScheduleSuspended,
	}
	if len(snap.Flags) > 0 {
		out.Flags = make([]string, len(snap.Flags))
		copy(out.Flags, snap.Flags)
	} else {
		out.Flags = []string{}
	}
	return out
}

// agentSupervisorFromEntry builds the supervisor view from the latest metrics report.
// If the agent has never reported (no entry), return empty processes + ok summary — the
// panel judges data freshness from a missing/stale timestamp; no hard 404 here.
func agentSupervisorFromEntry(agentID string, entry *registry.MetricsEntry) *OpsAgentSupervisorResponse {
	resp := &OpsAgentSupervisorResponse{
		AgentID:   agentID,
		Processes: []OpsSupervisedProcess{},
		Summary:   OpsSupervisorSummary{Status: "ok"},
	}
	if entry == nil || entry.Report == nil {
		return resp
	}
	resp.Timestamp = utils.FormatTimestamp(entry.Received)
	for _, snap := range entry.Report.SupervisedProcesses {
		if snap == nil {
			continue
		}
		resp.Processes = append(resp.Processes, supervisedProcessFromSnapshot(snap))
	}
	resp.Summary = summarizeSupervised(entry.Report.SupervisedProcesses)
	return resp
}

func opsAgentSupervisor(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsAgentSupervisorRequest) (*OpsAgentSupervisorResponse, error) {
	if err := NewAgentService(svcCtx).requireAgentScope(ctx, req.AgentID); err != nil {
		return nil, err
	}
	if svcCtx == nil || svcCtx.MetricsStore == nil {
		return nil, errors.New("metrics store unavailable")
	}
	entry, _ := svcCtx.MetricsStore.GetLatest(req.AgentID)
	return agentSupervisorFromEntry(req.AgentID, entry), nil
}

// supervisorEventFromProto converts a wire event to a panel DTO (timestamps use the
// unified formatter; a zero timestamp yields an empty string).
func supervisorEventFromProto(ev *opsv1.SupervisorEvent) OpsSupervisorEvent {
	out := OpsSupervisorEvent{
		Seq:          ev.Seq,
		Process:      ev.Process,
		Event:        ev.Event,
		OldPid:       ev.OldPid,
		NewPid:       ev.NewPid,
		ExitCode:     ev.ExitCode,
		Signal:       ev.Signal,
		RestartCount: ev.RestartCount,
		Message:      ev.Message,
		LastError:    ev.LastError,
		OomSuspect:   ev.OomSuspect,
		LastRssBytes: ev.LastRssBytes,
		SnapshotDir:  ev.SnapshotDir,
	}
	if len(ev.SnapshotFiles) > 0 {
		out.SnapshotFiles = make([]string, len(ev.SnapshotFiles))
		copy(out.SnapshotFiles, ev.SnapshotFiles)
	}
	if ev.TsUnix > 0 {
		out.TsUnix = ev.TsUnix
		out.Ts = utils.FormatTimestamp(time.Unix(ev.TsUnix, 0))
	}
	if ev.LastHeartbeatUnix > 0 {
		out.LastHeartbeat = utils.FormatTimestamp(time.Unix(ev.LastHeartbeatUnix, 0))
	}
	return out
}

func opsAgentSupervisorEvents(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsAgentSupervisorEventsRequest) (*OpsAgentSupervisorEventsResponse, error) {
	if err := NewAgentService(svcCtx).requireAgentScope(ctx, req.AgentID); err != nil {
		return nil, err
	}
	if svcCtx == nil || svcCtx.MetricsStore == nil {
		return nil, errors.New("metrics store unavailable")
	}
	evs := svcCtx.MetricsStore.GetSupervisorEvents(req.AgentID, req.SinceSeq, req.Limit)
	resp := &OpsAgentSupervisorEventsResponse{
		AgentID:   req.AgentID,
		Events:    []OpsSupervisorEvent{},
		LatestSeq: svcCtx.MetricsStore.SupervisorLatestSeq(req.AgentID),
	}
	for _, ev := range evs {
		if ev != nil {
			resp.Events = append(resp.Events, supervisorEventFromProto(ev))
		}
	}
	return resp, nil
}

// opsAgentSupervisorLog proxies fetching the agent's local event log file (tail-truncated).
// The response goes out as a file download rather than a JSON envelope (an explicit
// exception in the CLAUDE.md API contract). A missing agent session returns a 404 semantic error.
func opsAgentSupervisorLog(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsAgentSupervisorLogRequest) (*opsv1.GetSupervisorLogResponse, error) {
	if err := NewAgentService(svcCtx).requireAgentScope(ctx, req.AgentID); err != nil {
		return nil, err
	}
	if svcCtx == nil {
		return nil, errors.New("service context unavailable")
	}
	client := ops.GetAgentOpsClient()
	wrapper, err := client.GetClient(ctx, req.AgentID)
	if err != nil {
		return nil, errors.New("ops client unavailable: " + err.Error())
	}
	maxBytes := req.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultSupervisorLogMaxBytes
	}
	return wrapper.GetSupervisorLog(ctx, &opsv1.GetSupervisorLogRequest{MaxBytes: int32(maxBytes)})
}

// attachSupervisorSummaries adds the supervisor aggregate light to each agent in the
// list (zero extra requests: data comes from the latest MetricsStore report's
// SupervisedProcesses). The field stays nil when the store is empty or the agent has
// not reported, and the frontend shows "-".
func attachSupervisorSummaries(svcCtx *svc.ServiceContext, agents []OpsAgentInfo) {
	if svcCtx == nil || svcCtx.MetricsStore == nil || len(agents) == 0 {
		return
	}
	for i := range agents {
		entry, ok := svcCtx.MetricsStore.GetLatest(agents[i].AgentID)
		if !ok || entry == nil || entry.Report == nil {
			continue
		}
		summary := summarizeSupervised(entry.Report.SupervisedProcesses)
		agents[i].Supervisor = &summary
	}
}
