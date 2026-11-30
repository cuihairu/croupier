//go:build windows

package healthprobe

import (
	"context"
	"fmt"
	"os"
)

// ProcessChecker probes whether a local process is alive (Liveness).
// Windows has no signal-0 probing, so this degrades to a FindProcess existence check (within the
// PID-reuse window it may falsely report alive; exact liveness needs x/sys/windows OpenProcess, to be imported on demand).
type ProcessChecker struct {
	PID int
}

// NewProcessChecker builds a process liveness checker.
func NewProcessChecker(pid int) *ProcessChecker { return &ProcessChecker{PID: pid} }

// Check implements Checker.
func (c *ProcessChecker) Check(_ context.Context) error {
	if _, err := os.FindProcess(c.PID); err != nil {
		return fmt.Errorf("find process %d: %w", c.PID, err)
	}
	return nil
}
