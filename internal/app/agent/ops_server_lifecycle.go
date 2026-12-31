package agent

import (
	"context"
	"log/slog"
	"os"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Start starts all configured managed processes.
func (s *OpsServer) Start() error {
	if !s.config.Enabled {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.supLog != nil {
		s.supLog.writerMu.Lock()
		s.supLog.closed = false
		s.supLog.writerMu.Unlock()
	}
	for name, cfg := range s.config.ManagedProcesses {
		if !cfg.AutoRestart {
			continue
		}
		// Desired-state gate (§10.2 distinguishes deliberate stops): no record keeps the
		// existing semantics (AutoRestart boot-starts); operator-stopped processes stay stopped across agent restarts.
		if !s.desired.bootShouldStart(name) {
			continue
		}

		p := newManagedProcess(name, cfg)

		if err := s.startProcess(p); err != nil {
			// A failed boot spawn leaves the process unregistered (invisible to
			// every state read), so log it loudly instead of skipping silently.
			slog.Warn("managed process boot start failed; skipped", "process", name, "error", err)
			continue
		}

		// The monitor goroutine is already started by startProcess: instance field writes
		// must go through p.mu (s.mu does not guard the monitor and superviseExit read paths).
		p.mu.Lock()
		p.restarts = 1
		p.lastStart = timestamppb.Now()
		p.state = opsv1.ProcessState_PROCESS_STATE_RUNNING
		p.mu.Unlock()
		s.processes[name] = p
	}

	// S3 medium-tier read-only hint: when a process has a light tier enabled and the host's
	// core_pattern is not in pipe mode, emit one suggested command (once avoids spam; agent never writes host config).
	s.emitSnapshotHintOnce()

	// §10.6 schedule state: only start the minute-slot scan loop when a schedule is declared (zero config, zero drift).
	s.startScheduleLoopLocked()

	return nil
}

// GetSupervisorLog returns a tail of the rotating supervisor event log for
// the download proxy (server pulls via the ops tunnel; size-capped).
func (s *OpsServer) GetSupervisorLog(ctx context.Context, req *opsv1.GetSupervisorLogRequest) (*opsv1.GetSupervisorLogResponse, error) {
	content, fileName, truncated, err := s.supLog.ReadTail(int64(req.GetMaxBytes()))
	if err != nil {
		if os.IsNotExist(err) {
			// No events yet, so the file does not exist: return empty content instead of an error so the panel can download an empty log.
			return &opsv1.GetSupervisorLogResponse{Content: []byte{}, FileName: fileName}, nil
		}
		return nil, err
	}
	return &opsv1.GetSupervisorLogResponse{
		Content:   content,
		FileName:  fileName,
		Truncated: truncated,
	}, nil
}

// Stop stops all managed processes.
func (s *OpsServer) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Stop the schedule loop first: process teardown after Stop must not be interrupted by scheduled actions.
	if s.schedStop != nil {
		close(s.schedStop)
		s.schedStop = nil
	}

	for _, p := range s.processes {
		p.mu.Lock()
		s.stopProcess(p)
		p.state = opsv1.ProcessState_PROCESS_STATE_STOPPED
		// RUnlock was previously misused: a write lock released with a read unlock; with
		// processes non-empty the Go runtime fatals "sync: RUnlock of unlocked RWMutex", crashing the whole agent.
		p.mu.Unlock()
	}
	s.supLog.close()
}

// Close stops the Ops server.
func (s *OpsServer) Close() error {
	s.Stop()
	return nil
}

// ========== System Services (JSON methods to avoid circular dependency) ==========
