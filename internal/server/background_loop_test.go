package server

// Coverage target: the ticker.C scheduling branches of pruneOldMetrics/cleanupLoop (previously only
// the ctx.Done exit branch was covered). Approach: backgroundLoopInterval is a package-level variable,
// tests inject a short 5ms interval; cleanupLoop uses the mock loader's DeleteExpired atomic counter
// to observe firing; pruneOldMetrics uses a MetricsStore backed by sqlite to observe a two-hour-old
// AgentMetricsHistory row deleted by the Prune(time.Hour) DB branch.
// The 2s polling window is far larger than the 5ms interval, so there is no timing-sensitive assertion.

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	registry "github.com/cuihairu/croupier/internal/platform/registry"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func withShortLoopInterval(t *testing.T) {
	t.Helper()
	orig := backgroundLoopInterval
	backgroundLoopInterval = 5 * time.Millisecond
	t.Cleanup(func() { backgroundLoopInterval = orig })
}

func waitLoopCond(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("loop tick condition not met within 2s")
}

// cleanupLoop: after the ticker fires, runSessionCleanup calls DeleteExpired.
func TestControlService_CleanupLoop_TickFires(t *testing.T) {
	withShortLoopInterval(t)
	loader := &mockAgentSessionLoader{}
	svc := newTestControlServiceWithLoader(loader)

	done := make(chan struct{})
	go func() {
		svc.cleanupLoop()
		close(done)
	}()

	waitLoopCond(t, func() bool { return atomic.LoadInt32(&loader.deleteCalled) >= 1 })

	svc.cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cleanupLoop did not exit after cancel")
	}
}

// pruneOldMetrics: after the ticker fires, pruneMetricsOnce -> MetricsStore.Prune(1h)
// deletes the two-hour-old history row in sqlite.
func TestControlService_PruneOldMetrics_TickFires(t *testing.T) {
	withShortLoopInterval(t)
	svc := newTestControlService()

	db, err := gorm.Open(gsqlite.Open("file:"+t.Name()+"?mode=memory&cache=private"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&registry.AgentMetricsHistory{}))
	require.NoError(t, db.Create(&registry.AgentMetricsHistory{
		AgentID:   "agent-loop",
		Timestamp: time.Now().Add(-2 * time.Hour),
	}).Error)
	svc.MetricsStore().SetDB(db)

	done := make(chan struct{})
	go func() {
		svc.pruneOldMetrics()
		close(done)
	}()

	waitLoopCond(t, func() bool {
		var count int64
		if err := db.Model(&registry.AgentMetricsHistory{}).
			Where("agent_id = ?", "agent-loop").Count(&count).Error; err != nil {
			return false
		}
		return count == 0
	})

	svc.cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pruneOldMetrics did not exit after cancel")
	}
}

// contractRemovalSweepLoop: after the ticker fires, runContractRemovalSweep ->
// registry.SweepExpiredContractRemovals forwards to the contract service's sweep entry.
// sweepContractService is a stub of the registry.Store contract materialization interface, observing
// firing via an atomic counter (concurrent access from the loop goroutine, same approach as mockAgentSessionLoader).
type sweepContractService struct {
	called int32
}

func (s *sweepContractService) RebuildContractFromFunctionMeta(ctx context.Context, gameID, env, source string, meta spec.FunctionContractInput) error {
	return nil
}
func (s *sweepContractService) RemoveFunctionContract(ctx context.Context, gameID, env, functionID string) (string, error) {
	return "", nil
}
func (s *sweepContractService) MarkContractRemovalPending(ctx context.Context, gameID, env, functionID string) error {
	return nil
}
func (s *sweepContractService) FinalizeExpiredContractRemovals(ctx context.Context, grace time.Duration) (int, error) {
	atomic.AddInt32(&s.called, 1)
	return 0, nil
}
func (s *sweepContractService) RebuildResourceCapability(ctx context.Context, gameID, env, resourceKey string) error {
	return nil
}
func (s *sweepContractService) RebuildProposalsForResource(ctx context.Context, gameID, env, resourceKey string) error {
	return nil
}
func (s *sweepContractService) RebuildProposalForFunction(ctx context.Context, gameID, env, functionID string) error {
	return nil
}
func (s *sweepContractService) RegenerateContractTemplates(ctx context.Context, gameID, env string) error {
	return nil
}

func TestControlService_ContractRemovalSweepLoop_TickFires(t *testing.T) {
	withShortLoopInterval(t)
	svc := newTestControlService()
	fake := &sweepContractService{}
	svc.registry.SetContractService(fake)

	done := make(chan struct{})
	go func() {
		svc.contractRemovalSweepLoop()
		close(done)
	}()

	waitLoopCond(t, func() bool { return atomic.LoadInt32(&fake.called) >= 1 })

	svc.cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("contractRemovalSweepLoop did not exit after cancel")
	}
}
