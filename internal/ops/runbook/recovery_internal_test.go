package runbook

// Review finding 896 (white-box): each failed terminal persistence spawned a separate goroutine retrying forever,
// accumulating tasks that periodically hit the DB. Now a single bounded shared recovery loop handles all runs with one
// serial writer, capped exponential backoff, and per-run dedup. This test drives recoveryLoop and asserts DB write
// concurrency is always 1 (one serial worker) with everything converged.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/require"
)

// countingStore tracks concurrent UpdateRunStatus calls (maxConcurrent) to prove
// the recovery loop writes serially with one worker, not a goroutine storm per run.
type countingStore struct {
	mu            sync.Mutex
	maxConcurrent int32
	curConcurrent int32
	calls         int32
	fail          bool
	done          map[uint]bool
	// Records the status of each write to verify the "same runID takes latest terminal state" semantics.
	lastStatuses map[uint]string
}

func (s *countingStore) UpdateRunStatus(_ context.Context, id uint, status string, _ int, _, _ string) error {
	s.mu.Lock()
	s.curConcurrent++
	if s.curConcurrent > s.maxConcurrent {
		s.maxConcurrent = s.curConcurrent
	}
	s.calls++
	s.mu.Unlock()

	// Simulates a slow write to widen the concurrency window for detection.
	time.Sleep(20 * time.Millisecond)

	s.mu.Lock()
	s.curConcurrent--
	if s.fail {
		s.mu.Unlock()
		return errors.New("db down")
	}
	if s.done == nil {
		s.done = map[uint]bool{}
	}
	s.done[id] = true
	if s.lastStatuses == nil {
		s.lastStatuses = map[uint]string{}
	}
	s.lastStatuses[id] = status
	s.mu.Unlock()
	return nil
}

func (s *countingStore) concurrent() int32 { s.mu.Lock(); defer s.mu.Unlock(); return s.maxConcurrent }
func (s *countingStore) totalCalls() int32 { s.mu.Lock(); defer s.mu.Unlock(); return s.calls }
func (s *countingStore) finished(id uint) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done != nil && s.done[id]
}

// Remaining Store methods: the recovery loop only uses UpdateRunStatus; the rest are stubs to satisfy the interface.
func (s *countingStore) Create(context.Context, *model.Runbook) error { return nil }
func (s *countingStore) Find(context.Context, string, string, string) (*model.Runbook, error) {
	return nil, errors.New("not implemented")
}
func (s *countingStore) List(context.Context, string, string, int) ([]model.Runbook, error) {
	return nil, nil
}
func (s *countingStore) Delete(context.Context, string, string, string) error { return nil }
func (s *countingStore) CreateRun(context.Context, *model.RunbookRun) error   { return nil }
func (s *countingStore) FindRun(context.Context, string, string, string) (*model.RunbookRun, error) {
	return nil, errors.New("not implemented")
}
func (s *countingStore) ListRuns(context.Context, string, string, string, int) ([]model.RunbookRun, error) {
	return nil, nil
}
func (s *countingStore) ListRunning(context.Context, time.Time) ([]*model.RunbookRun, error) {
	return nil, nil
}

func TestRecoveryLoop_SingleBoundedWorkerSerializesWrites(t *testing.T) {
	store := &countingStore{}
	loop := NewRecoveryLoop(store)

	// Enqueue 20 run terminal states at once.
	for i := 1; i <= 20; i++ {
		loop.enqueue(&pendingTerminal{runID: uint(i), status: "succeeded"})
	}

	// Wait for full convergence.
	require.Eventually(t, func() bool {
		for i := 1; i <= 20; i++ {
			if !store.finished(uint(i)) {
				return false
			}
		}
		return true
	}, 3*time.Second, 20*time.Millisecond, "全部 20 个运行必须被后台收敛")

	// Key assertion: DB write concurrency is always 1 (one serial worker), not a goroutine storm.
	require.Equal(t, int32(1), store.concurrent(), "恢复循环必须单 worker 串行写库")
}

func TestRecoveryLoop_RetriesAndBacksOff(t *testing.T) {
	store := &countingStore{fail: true}
	loop := NewRecoveryLoop(store)
	loop.enqueue(&pendingTerminal{runID: 1, status: "succeeded"})

	// Under sustained errors the loop must not busy-spin and exhaust resources: backoff is capped (30s),
	// so no flood of calls in a short period.
	time.Sleep(1200 * time.Millisecond)
	calls := store.totalCalls()
	// Backoff starts at 1s: at most ~2 writes in 1.2s (first immediately + one after a 1s backoff).
	require.LessOrEqual(t, calls, int32(3), "持续错误下必须以指数退避重试，不得忙循环")

	// Converges after recovery.
	store.mu.Lock()
	store.fail = false
	store.mu.Unlock()
	require.Eventually(t, func() bool { return store.finished(1) }, 35*time.Second, 100*time.Millisecond,
		"DB 恢复后后台必须收敛")
}

func TestRecoveryLoop_DedupesSameRun(t *testing.T) {
	store := &countingStore{}
	loop := NewRecoveryLoop(store)
	loop.enqueue(&pendingTerminal{runID: 1, status: "succeeded"})
	loop.enqueue(&pendingTerminal{runID: 1, status: "failed"}) // dedupe same run, take latest
	require.Eventually(t, func() bool { return store.finished(1) }, 3*time.Second, 20*time.Millisecond,
		"同 run 去重后仍收敛")
	// Two enqueues for the same run: only one successful write in the end (single entry after dedup).
	require.LessOrEqual(t, store.totalCalls(), int32(2), "同 run 重复入队不得重复写库")
}

// Review finding (white-box race regression): between snapshotting items and deleting by runID after
// a successful write, a new terminal state for the same runID could be enqueued and deleted along with
// it, never getting written. The fix deletes only when pending still points to the same *pendingTerminal
// from this snapshot; the new terminal state remains for the next round, so the latest state wins.
// This test re-enqueues via the real enqueue path right after the first successful write (arriving before
// or after deletion; both timings must converge to the latest state).
func TestRecoveryLoop_ReenqueueDuringSnapshotWritesLatest(t *testing.T) {
	store := &countingStore{}
	loop := NewRecoveryLoop(store)
	loop.enqueue(&pendingTerminal{runID: 1, status: "succeeded"})

	// Wait for the loop to start and finish the first write (first terminal state succeeded). The loop may be
	// before or after "delete pending"; both timings must let the re-enqueued state eventually write.
	require.Eventually(t, func() bool { return store.finished(1) }, 3*time.Second, 20*time.Millisecond,
		"首个终态必须先收敛")

	// Immediately re-enqueue a new terminal state for the same runID (real API path, sends a wakeup signal).
	loop.enqueue(&pendingTerminal{runID: 1, status: "failed"})

	// The loop must converge to the latest state (failed), never leaving the new entry unwritten due to a wrong delete.
	require.Eventually(t, func() bool {
		store.mu.Lock()
		defer store.mu.Unlock()
		return store.lastStatuses[1] == "failed"
	}, 5*time.Second, 20*time.Millisecond, "快照窗口内重新入队的新终态必须收敛为最新状态")
}
