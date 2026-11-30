package server

import (
	"context"
	"fmt"
	"time"

	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/tasks"
)

// pruneMetricsOnce performs one round of metrics/cache pruning (for loop calls and direct tests).
func (s *ControlService) pruneMetricsOnce() {
	s.metricsStore.Prune(time.Hour)
	s.systemInfoCache.Prune(time.Hour)
}

// backgroundLoopInterval is the periodic interval for the three background loops: metrics pruning,
// session cleanup, and removal-grace sweep. It is a package-level variable only so tests can inject
// a short interval to cover the ticker branch; the 5-minute default matches historical behavior.
var backgroundLoopInterval = 5 * time.Minute

// watchdogIntervalMin/Max are the clamp bounds for the D3 watchdog reaper tick interval; Min is
// a package-level variable only so tests can inject a short interval (production default starts at 1s).
var (
	watchdogIntervalMin = time.Second
	watchdogIntervalMax = 30 * time.Second
)

// watchdogIntervalFor derives the watchdog reaper tick interval from the no-event budget: budget/2,
// clamped to [watchdogIntervalMin, watchdogIntervalMax]. Short budgets (tests) yield short intervals.
func watchdogIntervalFor(budget time.Duration) time.Duration {
	if budget <= 0 {
		return watchdogIntervalMax
	}
	half := budget / 2
	if half < watchdogIntervalMin {
		half = watchdogIntervalMin
	}
	if half > watchdogIntervalMax {
		half = watchdogIntervalMax
	}
	return half
}

func (s *ControlService) pruneOldMetrics() {
	ticker := time.NewTicker(backgroundLoopInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.pruneMetricsOnce()
		}
	}
}

// runSessionCleanup performs one round of expired-session cleanup (for loop calls and direct tests).
func (s *ControlService) runSessionCleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	deleted, err := s.agentSessionLoader.DeleteExpired(ctx)
	if err != nil {
		s.logger.Error("failed to delete expired sessions", "error", err)
	} else if deleted > 0 {
		s.logger.Info("deleted expired sessions from database", "count", deleted)
	}
}

func (s *ControlService) cleanupLoop() {
	ticker := time.NewTicker(backgroundLoopInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.runSessionCleanup()
		}
	}
}

// runContractRemovalSweep performs one sweep of expired contract removals (for loop calls and direct tests).
// When no contract service is wired (in-memory registration surface), SweepExpiredContractRemovals is a no-op.
func (s *ControlService) runContractRemovalSweep() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	finalized, err := s.registry.SweepExpiredContractRemovals(ctx)
	if err != nil {
		s.logger.Error("failed to sweep expired contract removals", "error", err, "finalized", finalized)
	} else if finalized > 0 {
		s.logger.Info("finalized expired contract removals", "count", finalized)
	}
}

func (s *ControlService) contractRemovalSweepLoop() {
	ticker := time.NewTicker(backgroundLoopInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.runContractRemovalSweep()
		}
	}
}

// runTaskWatchdog performs one round of no-event task reaping (for loop calls and direct tests).
// ARCH-018 D3 watchdog: an active row whose updated_at is older than the budget -> timed_out (terminal
// state, meaning "no further evidence" rather than "game-side failure").
func (s *ControlService) runTaskWatchdog() {
	s.mu.RLock()
	reaper := s.taskReaper
	budget := s.watchdogBudget
	s.mu.RUnlock()
	if reaper == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	reaped, err := reaper.ReapStale(ctx, budget, tasks.StatusTimedOut,
		"no event past watchdog budget; execution state unknown")
	if err != nil {
		s.logger.Error("failed to reap stale tasks", "error", err)
	} else if reaped > 0 {
		s.logger.Info("reaped stale tasks to timed_out", "count", reaped)
	}
}

func (s *ControlService) taskWatchdogLoop() {
	s.mu.RLock()
	interval := s.watchdogInterval
	s.mu.RUnlock()
	if interval <= 0 {
		interval = watchdogIntervalMax
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.runTaskWatchdog()
		}
	}
}

// LoadAgentSessions loads active agent sessions from the database into memory.
// With multiple instances, filter by the shared ownership table's active set — stale snapshot rows of
// disconnected agents are no longer resurrected as zombies (no ownership row = no instance holds the connection).
func (s *ControlService) LoadAgentSessions() error {
	if s.agentSessionLoader == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var keep func(*reg.AgentSession) bool
	s.mu.RLock()
	directory := s.activeAgentDirectory
	s.mu.RUnlock()
	if directory != nil {
		ids, err := directory.ActiveAgentIDs(ctx)
		if err != nil {
			// Query failure falls back to restoring all snapshots: the startup path does not amplify an ownership table failure.
			s.logger.Warn("active agent directory unavailable, restoring all snapshots", "error", err)
		} else {
			alive := make(map[string]bool, len(ids))
			for _, id := range ids {
				alive[id] = true
			}
			keep = func(sess *reg.AgentSession) bool { return alive[sess.AgentID] }
		}
	}
	if err := s.registry.LoadFromDBFiltered(ctx, s.agentSessionLoader, keep); err != nil {
		return fmt.Errorf("failed to load agent sessions: %w", err)
	}
	return nil
}

// ---- validation helpers ----
