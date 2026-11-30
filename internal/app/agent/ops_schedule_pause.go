package agent

// Schedule pause state persistence (agent-supervisor-design §10.2 pause and resume; the pause subject is the schedule):
// the operator's intent for a process's cron schedule is "do not fire during the maintenance window", stored with the same source as desired state (on disk under the supervisor
// log directory) and preserved across agent restarts. A missing/corrupt file fail-opens to an empty map (not paused by default;
// rather than block a mistaken firing, refuse to wire up because the state file is bad), with atomic tmp+rename writes.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// schedulePauseStateFile is the on-disk filename for schedule pause state (inside the supervisor log directory).
const schedulePauseStateFile = "schedule_pause_state.json"

// schedulePauseStore maps name -> whether the schedule is paused (true = firing suspended). A missing record means not paused;
// a missing/corrupt file fail-opens to an empty map as a whole.
type schedulePauseStore struct {
	mu    sync.Mutex
	path  string
	pause map[string]bool
}

// newSchedulePauseStore reads the persisted pause state. Directory resolution shares the same source as the supervisor event log
// (SupervisorLogConfig.Dir; empty falls back to logs/supervisor).
func newSchedulePauseStore(cfg SupervisorLogConfig) *schedulePauseStore {
	dir := strings.TrimSpace(cfg.Dir)
	if dir == "" {
		dir = filepath.Join("logs", "supervisor")
	}
	s := &schedulePauseStore{
		path:  filepath.Join(dir, schedulePauseStateFile),
		pause: map[string]bool{},
	}
	if raw, err := os.ReadFile(s.path); err == nil {
		// A corrupt file fail-opens: empty map + warning, without blocking wiring.
		if err := json.Unmarshal(raw, &s.pause); err != nil {
			s.pause = map[string]bool{}
			slog.Warn("managed process schedule pause state file corrupted; ignoring",
				"path", s.path, "error", err)
		}
	}
	return s
}

// Paused reports whether a process's schedule is paused; ok=false means there was no record (treated as not paused).
func (s *schedulePauseStore) Paused(name string) (paused, ok bool) {
	if s == nil {
		return false, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.pause[name]
	return v, ok
}

// SetPaused updates and persists the pause state. A persistence failure only warns and does not return an error — pause state is a persistence
// hint and the operation itself already succeeded; a write failure does not roll back the pause/resume.
func (s *schedulePauseStore) SetPaused(name string, paused bool) {
	if s == nil || strings.TrimSpace(name) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pause[name] = paused
	raw, err := json.Marshal(s.pause)
	if err != nil {
		slog.Warn("managed process schedule pause state marshal failed", "error", err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		slog.Warn("managed process schedule pause state dir create failed", "path", s.path, "error", err)
		return
	}
	// Atomic write: temporary file + rename, so a half-written JSON is not ignored as corrupt on the next start.
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		slog.Warn("managed process schedule pause state write failed", "path", s.path, "error", err)
		return
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		slog.Warn("managed process schedule pause state rename failed", "path", s.path, "error", err)
	}
}

// String is the debug surface.
func (s *schedulePauseStore) String() string {
	if s == nil {
		return "<nil schedule pause state>"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return fmt.Sprintf("schedule_pause(%v)", s.pause)
}

// SetSchedulePause suspends or resumes the declared schedule firing for one
// managed process (§10.2 pause and resume; the pause subject is the schedule). Shares the same double gate as manual start/stop
// (Enabled+AllowRestart) — pausing the schedule is a remote ops intent and does not change process runtime state; a process
// that is not materialized (no running instance) may still be paused (the pause intent only takes effect with cron).
func (s *OpsServer) SetSchedulePause(ctx context.Context, req *opsv1.SchedulePauseRequest) (*opsv1.SchedulePauseResponse, error) {
	if !s.config.Enabled || !s.config.AllowRestart {
		return nil, fmt.Errorf("ops restart is not enabled")
	}
	name := strings.TrimSpace(req.GetProcessName())
	if name == "" {
		return nil, fmt.Errorf("process name is required")
	}
	s.mu.RLock()
	_, hasCfg := s.config.ManagedProcesses[name]
	s.mu.RUnlock()
	if !hasCfg {
		return nil, fmt.Errorf("process '%s' not found", name)
	}

	s.schedPause.SetPaused(name, req.GetSuspend())

	// Events are attributed to the instance timestamp (p may be nil — a pause on a non-materialized instance still leaves a trace).
	s.mu.RLock()
	p, _ := s.processes[name]
	s.mu.RUnlock()
	event := supervisorEventSchedulePaused
	message := "schedule firing suspended"
	if !req.GetSuspend() {
		event = supervisorEventScheduleResumed
		message = "schedule firing resumed"
	}
	ev := newSupervisorEvent(name, event)
	ev.Message = message
	s.emitSupervisorEvent(p, ev)

	return &opsv1.SchedulePauseResponse{
		Success:   true,
		Message:   message,
		Suspended: req.GetSuspend(),
	}, nil
}

// isSchedulePaused reports whether a process's schedule is paused (a nil schedPause is treated as not paused).
func (s *OpsServer) isSchedulePaused(name string) bool {
	if s.schedPause == nil {
		return false
	}
	paused, _ := s.schedPause.Paused(name)
	return paused
}
