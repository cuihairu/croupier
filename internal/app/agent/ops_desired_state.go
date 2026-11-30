package agent

// Managed-process management state persistence (agent-supervisor-design §10.3, first block of the management state surface):
// the operator's manual start/stop is the **desired state** and must be recorded separately from runtime state — previously there was only
// the process exit event ring and in-memory state, so a manually stopped process was wrongly started at agent restart by the boot autostart
// logic (AutoRestart=true means launch). Persisted in the same directory as the supervisor event log;
// after an agent restart, boot autostart consults desired state first.

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// desiredStateFile is the on-disk filename for desired state (inside the supervisor log directory).
const desiredStateFile = "desired_state.json"

// desiredStateStore maps name -> whether it should run (true = desired running). A missing record is treated as
// desired running (aligned with existing boot autostart semantics, zero behavior drift); a missing/corrupt file as a whole
// fail-opens to an empty map (rather than block a wrong start, refuse to start processes because the state file is bad).
type desiredStateStore struct {
	mu      sync.Mutex
	path    string
	desired map[string]bool
}

// newDesiredStateStore reads the persisted desired state. Directory resolution shares the same source as the supervisor event log
// (SupervisorLogConfig.Dir; empty falls back to logs/supervisor).
func newDesiredStateStore(cfg SupervisorLogConfig) *desiredStateStore {
	dir := strings.TrimSpace(cfg.Dir)
	if dir == "" {
		dir = filepath.Join("logs", "supervisor")
	}
	s := &desiredStateStore{
		path:    filepath.Join(dir, desiredStateFile),
		desired: map[string]bool{},
	}
	if raw, err := os.ReadFile(s.path); err == nil {
		// A corrupt file fail-opens: empty map + warning, without blocking wiring.
		if err := json.Unmarshal(raw, &s.desired); err != nil {
			s.desired = map[string]bool{}
			slog.Warn("managed process desired state file corrupted; ignoring",
				"path", s.path, "error", err)
		}
	}
	return s
}

// Running reports a process's desired runtime state; ok=false means there was no record (treated as desired running).
func (s *desiredStateStore) Running(name string) (running, ok bool) {
	if s == nil {
		return false, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.desired[name]
	return v, ok
}

// SetRunning updates and persists desired state. A persistence failure only warns and does not return an error — desired state is a persistence
// hint and the operation itself already succeeded; a write failure does not roll back start/stop.
func (s *desiredStateStore) SetRunning(name string, running bool) {
	if s == nil || strings.TrimSpace(name) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.desired[name] = running
	raw, err := json.Marshal(s.desired)
	if err != nil {
		slog.Warn("managed process desired state marshal failed", "error", err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		slog.Warn("managed process desired state dir create failed", "path", s.path, "error", err)
		return
	}
	// Atomic write: temporary file + rename, so a half-written JSON is not ignored as corrupt on the next start.
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		slog.Warn("managed process desired state write failed", "path", s.path, "error", err)
		return
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		slog.Warn("managed process desired state rename failed", "path", s.path, "error", err)
	}
}

// bootShouldStart decides boot autostart: no desired-state record -> follow existing semantics (AutoRestart
// means launch); a record with desired stopped -> do not wrongly start (the operator's intentional stop survives restarts,
// supervisor-design §10.2 "distinguish process crash from intentional stop").
func (s *desiredStateStore) bootShouldStart(name string) bool {
	if running, ok := s.Running(name); ok {
		return running
	}
	return true
}

// String is the debug surface.
func (s *desiredStateStore) String() string {
	if s == nil {
		return "<nil desired state>"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return fmt.Sprintf("desired_state(%v)", s.desired)
}
