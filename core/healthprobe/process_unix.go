//go:build unix

package healthprobe

import (
	"context"
	"fmt"
	"os"
	"syscall"
)

// ProcessChecker probes whether a local process is alive (liveness: signal 0 probe, no signal injected).
type ProcessChecker struct {
	PID int
}

// NewProcessChecker constructs a process liveness checker.
func NewProcessChecker(pid int) *ProcessChecker { return &ProcessChecker{PID: pid} }

// Check implements Checker.
func (c *ProcessChecker) Check(_ context.Context) error {
	p, err := os.FindProcess(c.PID)
	if err != nil {
		return fmt.Errorf("find process %d: %w", c.PID, err)
	}
	if err := p.Signal(syscall.Signal(0)); err != nil {
		return fmt.Errorf("process %d not alive: %w", c.PID, err)
	}
	return nil
}
