package agent

import (
	"context"
	"fmt"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// GetSystemInfo returns system information.
func (s *OpsServer) GetSystemInfo(ctx context.Context, _ *emptypb.Empty) (*opsv1.SystemInfo, error) {
	return GetSystemInfo(s.agentID, s.version, s.config), nil
}

// ListProcesses returns the list of managed processes.
func (s *OpsServer) ListProcesses(ctx context.Context, _ *emptypb.Empty) (*opsv1.ListProcessesResponse, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	resp := &opsv1.ListProcessesResponse{
		Processes: make([]*opsv1.ManagedProcess, 0, len(s.processes)),
	}

	for _, p := range s.processes {
		p.mu.RLock()
		mp := &opsv1.ManagedProcess{
			Name:         p.name,
			Command:      p.config.Command,
			WorkingDir:   p.config.WorkingDir,
			State:        p.state,
			Pid:          p.pid,
			RestartCount: p.restarts,
			LastStart:    p.lastStart,
			Flags:        p.lastFlags,
		}
		if p.state == opsv1.ProcessState_PROCESS_STATE_RUNNING && p.lastStart != nil {
			if up := int64(time.Since(p.lastStart.AsTime()).Seconds()); up > 0 {
				mp.UptimeSeconds = up
			}
		}
		if p.state == opsv1.ProcessState_PROCESS_STATE_BACKOFF && p.nextRestartAt != nil {
			mp.NextRestartAtUnix = p.nextRestartAt.Unix()
		}
		p.mu.RUnlock()
		resp.Processes = append(resp.Processes, mp)
	}

	return resp, nil
}

// ReportMetrics handles metrics reporting (just acknowledges).
func (s *OpsServer) ReportMetrics(ctx context.Context, req *opsv1.MetricsReport) (*emptypb.Empty, error) {
	// Metrics are handled by the MetricsCollector in upstream.go
	// This is just an acknowledgment for the protocol
	return &emptypb.Empty{}, nil
}

// RestartProcess restarts a managed process.
func (s *OpsServer) RestartProcess(ctx context.Context, req *opsv1.RestartProcessRequest) (*opsv1.RestartProcessResponse, error) {
	if !s.config.Enabled || !s.config.AllowRestart {
		return nil, fmt.Errorf("ops restart is not enabled")
	}

	s.mu.Lock()
	p, ok := s.processes[req.ProcessName]
	s.mu.Unlock()

	if !ok {
		return nil, fmt.Errorf("process '%s' not found", req.ProcessName)
	}

	if err := s.doRestartProcess(p, supervisorEventManualStart, "manual restart"); err != nil {
		return nil, err
	}

	return &opsv1.RestartProcessResponse{
		Success: true,
		Message: fmt.Sprintf("Process '%s' restarted", req.ProcessName),
	}, nil
}

// doRestartProcess is the shared restart funnel (manual ops and scheduled
// actions §10.6): stop → start → state updates → desired-state → event.
func (s *OpsServer) doRestartProcess(p *managedProcess, event, message string) error {
	p.mu.Lock()
	// Stop the process (capture the old pid before stop: startProcess immediately writes the new pid)
	oldPID := p.pid
	s.stopProcess(p)

	// Start it again
	if err := s.startProcess(p); err != nil {
		p.mu.Unlock()
		return fmt.Errorf("failed to restart process: %w", err)
	}

	// A successful restart resets the desired state to running (if previously manually stopped, a restart is an explicit intent to run).
	p.restarts++
	p.lastStart = timestamppb.Now()
	p.state = opsv1.ProcessState_PROCESS_STATE_RUNNING
	p.nextRestartAt = nil
	// Successful manual intervention resets the circuit-breaker count (the repair path from BROKEN -> RUNNING).
	p.consecutiveFails = 0
	p.supervisor.RecordStart()
	newPID := p.pid
	restarts := p.restarts
	p.mu.Unlock()
	s.desired.SetRunning(p.name, true)

	ev := newSupervisorEvent(p.name, event)
	ev.OldPid = oldPID
	ev.NewPid = newPID
	ev.RestartCount = restarts
	ev.Message = message
	s.emitSupervisorEvent(p, ev)

	return nil
}

// StopProcess stops a managed process.
func (s *OpsServer) StopProcess(ctx context.Context, req *opsv1.StopProcessRequest) (*opsv1.StopProcessResponse, error) {
	if !s.config.Enabled || !s.config.AllowRestart {
		return nil, fmt.Errorf("ops restart is not enabled")
	}

	s.mu.Lock()
	p, ok := s.processes[req.ProcessName]
	s.mu.Unlock()

	if !ok {
		return nil, fmt.Errorf("process '%s' not found", req.ProcessName)
	}

	s.doStopProcess(p, supervisorEventManualStop, "manual stop")

	return &opsv1.StopProcessResponse{
		Success: true,
		Message: fmt.Sprintf("Process '%s' stopped", req.ProcessName),
	}, nil
}

// doStopProcess is the shared stop funnel (manual ops and scheduled actions
// §10.6): same signal as a manual stop (stopCh close), so the recovery loop recognizes an explicit stop and does not restart it by mistake.
func (s *OpsServer) doStopProcess(p *managedProcess, event, message string) {
	oldPID := s.coreStopProcess(p)
	// Stopping is a desired-state change: it is not accidentally started by boot auto-start across agent restarts.
	s.desired.SetRunning(p.name, false)

	ev := newSupervisorEvent(p.name, event)
	ev.OldPid = oldPID
	ev.Message = message
	s.emitSupervisorEvent(p, ev)
}

// coreStopProcess is the silent stop core (state transition only: no event written, no desired-state change) --
// shared by the stop funnel and package updates (§10.4 updates use a separate event type, leaving no intermediate manual_stop noise).
// oldPID is captured under the lock and returned: reading p.pid outside the lock races with the monitor's write path.
func (s *OpsServer) coreStopProcess(p *managedProcess) int32 {
	p.mu.Lock()
	defer p.mu.Unlock()
	s.stopProcess(p)
	oldPID := p.pid
	p.pid = 0
	p.state = opsv1.ProcessState_PROCESS_STATE_STOPPED
	p.nextRestartAt = nil
	p.supervisor.CancelBackoff()
	return oldPID
}

// StartProcess starts a managed process.
func (s *OpsServer) StartProcess(ctx context.Context, req *opsv1.StartProcessRequest) (*opsv1.StartProcessResponse, error) {
	if !s.config.Enabled || !s.config.AllowRestart {
		return nil, fmt.Errorf("ops restart is not enabled")
	}

	s.mu.Lock()
	p, ok := s.processes[req.ProcessName]
	s.mu.Unlock()

	if !ok {
		// Check if we have a config for this process
		s.mu.RLock()
		cfg, hasCfg := s.config.ManagedProcesses[req.ProcessName]
		s.mu.RUnlock()

		if !hasCfg {
			return nil, fmt.Errorf("process '%s' not configured", req.ProcessName)
		}

		// Create new managed process
		p = newManagedProcess(req.ProcessName, cfg)

		s.mu.Lock()
		s.processes[req.ProcessName] = p
		s.mu.Unlock()
	}

	newPID, err := s.doStartProcess(p, supervisorEventManualStart, "manual start")
	if err != nil {
		return nil, err
	}

	return &opsv1.StartProcessResponse{
		Success: true,
		Message: fmt.Sprintf("Process '%s' started", req.ProcessName),
		// newPID was captured under the lock; re-reading p.pid here would race with the monitor's auto-restart write path
		// (DATA RACE reproduced in the coverage batch).
		Pid: newPID,
	}, nil
}

// doStartProcess is the shared start funnel (manual ops and scheduled actions
// §10.6). Returns the new pid captured under the lock (-1 means unknown; the caller handles it).
func (s *OpsServer) doStartProcess(p *managedProcess, event, message string) (int32, error) {
	newPID, restarts, err := s.coreStartProcess(p)
	if err != nil {
		return newPID, err
	}
	// Starting is a desired-state change: the desired running state is persisted (clearing any earlier stop intent).
	s.desired.SetRunning(p.name, true)

	ev := newSupervisorEvent(p.name, event)
	ev.NewPid = newPID
	ev.RestartCount = restarts
	ev.Message = message
	s.emitSupervisorEvent(p, ev)
	// A manual first start from the panel may also be the first time a snapshot profile is actually enabled -- the hint fallback covers this path.
	s.emitSnapshotHintOnce()

	return newPID, nil
}

// coreStartProcess is the silent start core (start + state transition: no event written, no desired-
// state change) -- shared by the start funnel and package updates (§10.4). Returns the new pid and restart count captured under the lock.
func (s *OpsServer) coreStartProcess(p *managedProcess) (int32, int32, error) {
	p.mu.Lock()

	if p.state == opsv1.ProcessState_PROCESS_STATE_RUNNING {
		p.mu.Unlock()
		return -1, 0, fmt.Errorf("process '%s' is already running", p.name)
	}

	if err := s.startProcess(p); err != nil {
		p.mu.Unlock()
		return -1, 0, fmt.Errorf("failed to start process: %w", err)
	}

	p.restarts++
	p.lastStart = timestamppb.Now()
	p.state = opsv1.ProcessState_PROCESS_STATE_RUNNING
	p.nextRestartAt = nil
	// start is the reset path for BROKEN: success clears the consecutive-failure count.
	p.consecutiveFails = 0
	p.supervisor.RecordStart()
	newPID := p.pid
	restarts := p.restarts
	p.mu.Unlock()

	return newPID, restarts, nil
}
