// Package supervisable defines the supervised-object contract (agent-core §3, finalized with
// supervisor): signal discipline (SIGTERM/SIGINT -> exit cleanly within gracefulTimeout),
// exit code semantics (0 = deliberate stop, supervisor sets STOPPED without restart;
// non-zero = abnormal exit, enters S2 backoff/circuit-break), and heartbeat beats
// (local file mtime for the supervisor's last_heartbeat_unix sampling).
// Any core agent using Main as its entry point is a factory-qualified supervised object.
package supervisable

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cuihairu/croupier/core/healthprobe"
)

// RunFunc is the business main loop: on ctx cancel it should flush and return as soon as possible.
type RunFunc func(ctx context.Context) error

// exit is an injectable process exit (swapped in tests).
var exit = os.Exit

// Main is the unified entry: installs signals, runs periodic heartbeat beats, executes run,
// and returns an exit code per the contract. The first SIGTERM/SIGINT cancels ctx; if run
// does not return within gracefulTimeout or another signal arrives, it forces exit (exit 1).
// Returns the exit code (0 = clean shutdown).
func Main(name string, run RunFunc, opts ...Option) int {
	cfg := config{gracefulTimeout: 10 * time.Second, heartbeatInterval: 10 * time.Second}
	for _, o := range opts {
		o(&cfg)
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGTERM, os.Interrupt)
	defer signal.Stop(sigCh)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go watchSignals(name, sigCh, cancel, done, cfg.gracefulTimeout)
	if cfg.heartbeatPath != "" {
		go beatLoop(ctx, cfg.heartbeatPath, cfg.heartbeatInterval)
	}

	err := run(ctx)
	cancel()
	close(done) // tell the signal goroutine: run returned, no forced exit needed
	if err != nil {
		slog.Error("agent exited with error", "agent", name, "error", err)
		return 1
	}
	slog.Info("agent stopped cleanly", "agent", name)
	return 0
}

// watchSignals triggers cancel on the first signal; waits for run to return (done),
// forcing exit on timeout or a second signal (abnormal exit code, supervisor applies S2 backoff).
func watchSignals(name string, sigCh chan os.Signal, cancel context.CancelFunc, done chan struct{}, graceful time.Duration) {
	<-sigCh
	slog.Info("shutdown signal received", "agent", name)
	cancel()
	select {
	case <-sigCh:
		slog.Error("forced exit on repeated signal", "agent", name)
		exit(1)
	case <-time.After(graceful):
		slog.Error("graceful timeout, forcing exit", "agent", name, "timeout", graceful)
		exit(1)
	case <-done:
	}
}

// beatLoop periodically beats the heartbeat (Heartbeat semantics, core/healthprobe's beat file),
// stopping on ctx cancel.
func beatLoop(ctx context.Context, path string, interval time.Duration) {
	hb := healthprobe.NewHeartbeatFile(path)
	if err := hb.Beat(); err != nil {
		slog.Warn("heartbeat beat failed", "path", path, "error", err)
	}
	if interval <= 0 {
		interval = 10 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := hb.Beat(); err != nil {
				slog.Warn("heartbeat beat failed", "path", path, "error", err)
			}
		}
	}
}
