// Scheduler handles periodic backup scheduling (OPS-008 Stage E). It enumerates
// registered enabled data sources (as registered through the capture view) and
// triggers one real backup per source. Not wired by default: gated by config
// backup.schedule.enabled (defaults to false, must be explicitly true), with the
// background loop only spawned at service startup.
package backupexec

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/objstore"
)

// defaultScheduledRunTimeout is the run budget for a single scheduled backup
// (matching the ops manual backup budget).
const defaultScheduledRunTimeout = 30 * time.Minute

// defaultSchedulerInterval is the defensive fallback interval for Loop (in
// production config backup.schedule.interval's EffectiveInterval resolves to
// 6h and is passed in, so it is never 0).
const defaultSchedulerInterval = 6 * time.Hour

// Scheduler periodically enumerates data sources and triggers backups.
type Scheduler struct {
	backups *model.BackupModel
	sources *model.DBSourceModel
	store   objstore.Store

	mu       sync.Mutex
	inflight map[string]bool // "game/env" -> whether one backup of this source is in flight
}

// NewScheduler constructs the scheduler. store may be nil (every tick reports
// an error when there is no object store; the caller treats it as not wired).
func NewScheduler(backups *model.BackupModel, sources *model.DBSourceModel, store objstore.Store) *Scheduler {
	return &Scheduler{
		backups:  backups,
		sources:  sources,
		store:    store,
		inflight: map[string]bool{},
	}
}

// RunOnce enumerates registered enabled data sources and triggers one backup
// per source (executed asynchronously, does not block the tick). Sources already
// in flight are skipped; returns the first synchronous error (skips/async
// failures don't count). Reports an error when no object store is configured.
func (s *Scheduler) RunOnce(ctx context.Context) error {
	if s == nil || s.sources == nil || s.backups == nil {
		return fmt.Errorf("backup scheduler not initialized")
	}
	if s.store == nil {
		return fmt.Errorf("object store not configured for scheduled backups")
	}
	srcs, err := s.sources.List(ctx)
	if err != nil {
		return fmt.Errorf("list db sources: %w", err)
	}
	var firstErr error
	for _, src := range srcs {
		if !src.Enabled {
			continue
		}
		driver := strings.ToLower(strings.TrimSpace(src.Driver))
		if driver != "mysql" && driver != "postgres" && driver != "sqlite" {
			continue // scheduling only recognizes drivers the data plane can execute
		}
		scope := src.GameID + "/" + src.Env
		if !s.begin(scope) {
			continue // one backup of this source is already in flight, skip
		}
		exec := New(driver, src.DSN, s.backups, s.store, "backups/"+scope)
		backup := &model.Backup{
			BackupID:   uuid.New().String(),
			Name:       "scheduled-" + time.Now().UTC().Format("20060102-150405"),
			Type:       "full",
			Status:     "pending",
			GameID:     src.GameID,
			Env:        src.Env,
			SourceID:   src.ID,
			SourceName: src.Name,
		}
		if err := s.backups.Create(ctx, backup); err != nil {
			s.end(scope)
			if firstErr == nil {
				firstErr = fmt.Errorf("create scheduled backup for %s: %w", scope, err)
			}
			continue
		}
		backupID, bname, btype := backup.BackupID, backup.Name, backup.Type
		go func() {
			defer s.end(scope)
			bg, cancel := context.WithTimeout(context.Background(), defaultScheduledRunTimeout)
			defer cancel()
			if err := exec.RunBackup(bg, backupID, bname, btype); err != nil {
				slog.Error("scheduled backup run failed", "scope", scope, "backupID", backupID, "error", err)
			}
		}()
	}
	return firstErr
}

// Loop triggers RunOnce periodically until ctx is canceled.
func (s *Scheduler) Loop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = defaultSchedulerInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.RunOnce(ctx); err != nil {
				slog.Error("scheduled backup pass failed", "error", err)
			}
		}
	}
}

// begin tries to mark scope as in flight; returns false if already in flight.
func (s *Scheduler) begin(scope string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inflight[scope] {
		return false
	}
	s.inflight[scope] = true
	return true
}

func (s *Scheduler) end(scope string) {
	s.mu.Lock()
	delete(s.inflight, scope)
	s.mu.Unlock()
}
