package healthprobe

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// HeartbeatFile is a heartbeat touch file: its mtime is the latest liveness moment (same
// source as the supervisor's last_heartbeat_unix event context). Core-family agents call
// Beat() periodically; supervisors/dashboards judge liveness via LastBeat/Age.
type HeartbeatFile struct {
	path string
}

// NewHeartbeatFile builds a heartbeat file handle (no immediate write; created on first Beat).
func NewHeartbeatFile(path string) *HeartbeatFile { return &HeartbeatFile{path: path} }

// Path returns the heartbeat file path.
func (h *HeartbeatFile) Path() string { return h.path }

// Beat touches: writes the current unix milliseconds (mtime refreshed along the way).
func (h *HeartbeatFile) Beat() error {
	if dir := filepath.Dir(h.path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create heartbeat dir: %w", err)
		}
	}
	if err := os.WriteFile(h.path, []byte(strconv.FormatInt(time.Now().UnixMilli(), 10)), 0o644); err != nil {
		return fmt.Errorf("write heartbeat: %w", err)
	}
	return nil
}

// LastBeat returns the latest touch time (file mtime; false if the file does not exist).
func (h *HeartbeatFile) LastBeat() (time.Time, bool) {
	info, err := os.Stat(h.path)
	if err != nil {
		return time.Time{}, false
	}
	return info.ModTime(), true
}

// Age returns the time elapsed since the last touch (false if the file does not exist).
func (h *HeartbeatFile) Age() (time.Duration, bool) {
	last, ok := h.LastBeat()
	if !ok {
		return 0, false
	}
	return time.Since(last), true
}
