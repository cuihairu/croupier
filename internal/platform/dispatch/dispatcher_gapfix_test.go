package dispatch

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/core/transport"
	"github.com/cuihairu/croupier/internal/model"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- Circuit breaker state machine: in-lock recheck guards ----

// runTransitionUnderContendedLock reproduces the window where state changes concurrently
// between reading it and acquiring the lock: it holds the lock, starts N goroutines that call
// transition (each first atomically reads the pinned state, then blocks on state.mu), waits for them
// to settle, atomically overwrites the state, and then unlocks. After unlocking, the goroutines
// acquire the lock one by one and recheck reads the flipped state ≠ pin → early return (covering
// the recheck-fail branch). The flip value is deliberately different from the value the guarded body
// would write, so asserting the final state == flip proves the guarded body never ran.
func runTransitionUnderContendedLock(t *testing.T, pin, flip CircuitBreakerState, prepare func(s *AgentHealthState), transition func(s *AgentHealthState)) CircuitBreakerState {
	t.Helper()

	state := NewAgentHealthState("agent-guard", "", nil)
	state.circuitState.Store(int32(pin))
	if prepare != nil {
		prepare(state)
	}

	state.mu.Lock()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			transition(state)
		}()
	}
	// Settle: wait for the goroutines to finish their entry atomic read and block on the lock
	// (margin far larger than goroutine startup latency, not a precise timing dependency).
	time.Sleep(50 * time.Millisecond)
	// The overwrite happens-before Unlock, so recheck is guaranteed to read flip.
	state.circuitState.Store(int32(flip))
	state.mu.Unlock()

	wg.Wait()
	return state.CircuitState()
}

// TestAgentHealthTransitionOnSuccessRecheckGuards covers the two in-lock recheck-fail branches in
// transitionOnSuccess (HalfOpen→Closed and Open→HalfOpen).
func TestAgentHealthTransitionOnSuccessRecheckGuards(t *testing.T) {
	t.Run("half-open stale read returns without closing", func(t *testing.T) {
		final := runTransitionUnderContendedLock(t,
			CircuitHalfOpen, CircuitOpen,
			nil,
			func(s *AgentHealthState) { s.transitionOnSuccess() },
		)
		// If the guarded body ran it would write Closed; staying Open proves the recheck-return path.
		assert.Equal(t, CircuitOpen, final)
	})

	t.Run("open stale read returns without half-opening", func(t *testing.T) {
		final := runTransitionUnderContendedLock(t,
			CircuitOpen, CircuitClosed,
			// openedAt set to an hour ago: time.Since >= CircuitOpenTimeout holds, which is required to
			// enter the locked path and reach the recheck.
			func(s *AgentHealthState) { s.circuitOpenedAt.Store(time.Now().Add(-time.Hour).UnixNano()) },
			func(s *AgentHealthState) { s.transitionOnSuccess() },
		)
		// If the guarded body ran it would write HalfOpen; staying Closed proves the recheck-return path.
		assert.Equal(t, CircuitClosed, final)
	})
}

// TestAgentHealthTransitionOnFailureRecheckGuards covers the two in-lock recheck-fail branches in
// transitionOnFailure (Closed→Open and HalfOpen→Open).
func TestAgentHealthTransitionOnFailureRecheckGuards(t *testing.T) {
	t.Run("closed stale read returns without opening", func(t *testing.T) {
		final := runTransitionUnderContendedLock(t,
			CircuitClosed, CircuitHalfOpen,
			// Consecutive failure count reaches the threshold, otherwise the locked path is never entered.
			func(s *AgentHealthState) { atomic.StoreInt32(&s.consecutiveFailures, s.config.FailureThreshold) },
			func(s *AgentHealthState) { s.transitionOnFailure() },
		)
		// If the guarded body ran it would write Open; staying HalfOpen proves the recheck-return path.
		assert.Equal(t, CircuitHalfOpen, final)
	})

	t.Run("half-open stale read returns without opening", func(t *testing.T) {
		final := runTransitionUnderContendedLock(t,
			CircuitHalfOpen, CircuitClosed,
			nil,
			func(s *AgentHealthState) { s.transitionOnFailure() },
		)
		// If the guarded body ran it would write Open; staying Closed proves the recheck-return path.
		assert.Equal(t, CircuitClosed, final)
	})
}

// ---- StartTaskRequest: failover rounds exhausted ----

// TestDispatcherStartTaskRequestFailoverLoopExhausted: 3 candidates, no local session, and all
// forwards fail → after 3 rounds of attempts the loop tail is reached (returning lastErr, rather than the
// failover-exhausted 503 wrapping from the next round's pick failure).
func TestDispatcherStartTaskRequestFailoverLoopExhausted(t *testing.T) {
	d := NewDispatcher(nil)
	registerTestAgent(t, d, "agent-1")
	registerTestAgent(t, d, "agent-2")
	registerTestAgent(t, d, "agent-3")

	fwd := &stubRemoteForwarder{err: errors.New("no route")}
	d.SetRemoteForwarder(fwd)

	_, err := d.StartTaskRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "test-func"})
	require.Error(t, err)
	assert.ErrorIs(t, err, errAgentUnreachable)
	assert.Len(t, fwd.calls, 3)
	// The raw error from the last round is returned, not the failover exhausted wrapper.
	assert.NotContains(t, err.Error(), "failover exhausted")
	assert.Contains(t, err.Error(), "no route")
}

// ---- ListFunctionAgents: skip empty/nil AgentID entries ----

// TestDispatcherListFunctionAgentsSkipsMalformedEntries: with empty AgentID and nil entries mixed
// into the registry (defensive guards), it must not panic and must not produce an empty ID.
func TestDispatcherListFunctionAgentsSkipsMalformedEntries(t *testing.T) {
	d := NewDispatcher(nil)
	registerTestAgent(t, d, "agent-live")

	d.store.Mu().Lock()
	agents := d.store.AgentsUnsafe()
	agents[""] = &reg.AgentSession{
		AgentID:  "",
		ExpireAt: time.Now().Add(time.Hour),
		Functions: map[string]reg.FunctionMeta{
			"test-func": {Enabled: true},
		},
	}
	agents["ghost"] = nil
	d.store.Mu().Unlock()

	ids := d.ListFunctionAgents("test-func")
	require.Len(t, ids, 1)
	assert.Equal(t, "agent-live", ids[0])
}

// ---- callAgentRoutedCancel: forward failure ----

// TestDispatcherCancelTaskForwardErrorSurfacesUnreachable: no local session and forwarding to the
// owner also fails → the cancel error carries forward context and errAgentUnreachable, and local task
// routing is not cleared (cleanup only happens after a successful cancel).
func TestDispatcherCancelTaskForwardErrorSurfacesUnreachable(t *testing.T) {
	d := NewDispatcher(nil)
	d.RegisterTask("task-fwd-err", "agent-1")

	fwd := &stubRemoteForwarder{err: errors.New("no route")}
	d.SetRemoteForwarder(fwd)

	err := d.CancelTask(context.Background(), "task-fwd-err")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "forward to owner of agent-1")
	assert.ErrorIs(t, err, errAgentUnreachable)
	assert.Len(t, fwd.calls, 1)

	agentID, ok := d.TaskAgentID("task-fwd-err")
	require.True(t, ok, "routing must survive a failed cancel")
	assert.Equal(t, "agent-1", agentID)
}

// ---- StartTaskOnAgent / CancelTaskOnAgent: targeted delivery paths ----

func TestDispatcherStartTaskOnAgentValidationAndMarshal(t *testing.T) {
	t.Run("nil request", func(t *testing.T) {
		d := NewDispatcher(nil)
		_, err := d.StartTaskOnAgent(context.Background(), "agent-1", nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "agent id is required")
	})

	t.Run("blank agent id", func(t *testing.T) {
		d := NewDispatcher(nil)
		_, err := d.StartTaskOnAgent(context.Background(), "   ", &sdkv1.InvokeRequest{FunctionId: "test-func"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "agent id is required")
	})

	t.Run("nil metadata initialized and agentId injected before call error", func(t *testing.T) {
		d := NewDispatcher(nil)
		req := &sdkv1.InvokeRequest{FunctionId: "test-func"}
		_, err := d.StartTaskOnAgent(context.Background(), "agent-direct", req)
		require.Error(t, err)
		require.NotNil(t, req.Metadata, "metadata must be lazily initialized")
		assert.Equal(t, "agent-direct", req.Metadata["agentId"])
	})

	t.Run("marshal error", func(t *testing.T) {
		d := NewDispatcher(nil)
		_, err := d.StartTaskOnAgent(context.Background(), "agent-direct", &sdkv1.InvokeRequest{
			FunctionId: "test-func",
			Metadata:   map[string]string{"bad": "\xff\xfe"},
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "marshal request")
	})
}

func TestDispatcherStartTaskOnAgentHAHealthTracking(t *testing.T) {
	t.Run("call error records failure", func(t *testing.T) {
		d := NewDispatcherWithHA(nil, nil, nil, true, StrategyMinID, nil)
		defer func() { _ = d.Close() }()
		d.GetHealthTracker().RegisterAgent("agent-direct", "")
		// No session resolver: callAgent must fail.
		_, err := d.StartTaskOnAgent(context.Background(), "agent-direct", &sdkv1.InvokeRequest{FunctionId: "test-func"})
		require.Error(t, err)

		stats, statErr := d.GetHealthTracker().GetStatistics("agent-direct")
		require.NoError(t, statErr)
		assert.Greater(t, stats.FailedRequests, int64(0))
		assert.Equal(t, int32(0), stats.ActiveConnections, "defer must decrement the connection count")
	})

	t.Run("success records success and returns raw bytes", func(t *testing.T) {
		d := NewDispatcherWithHA(nil, nil, nil, true, StrategyMinID, nil)
		defer func() { _ = d.Close() }()
		d.GetHealthTracker().RegisterAgent("agent-direct", "")

		respBody := mustMarshal(t, &sdkv1.StartTaskResponse{TaskId: "task-direct"})
		caller := &fakeSessionCaller{respBody: respBody}
		d.SetSessionResolver(&fakeSessionResolver{callers: map[string]transport.SessionCaller{
			"agent-direct": caller,
		}})

		got, err := d.StartTaskOnAgent(context.Background(), "agent-direct", &sdkv1.InvokeRequest{FunctionId: "test-func"})
		require.NoError(t, err)
		assert.Equal(t, respBody, got)
		assert.Equal(t, 1, caller.callCount())

		stats, statErr := d.GetHealthTracker().GetStatistics("agent-direct")
		require.NoError(t, statErr)
		assert.Greater(t, stats.SuccessfulRequests, int64(0))
		assert.Equal(t, int32(0), stats.ActiveConnections)
	})
}

func TestDispatcherCancelTaskOnAgentPaths(t *testing.T) {
	t.Run("blank agent id", func(t *testing.T) {
		d := NewDispatcher(nil)
		_, err := d.CancelTaskOnAgent(context.Background(), "", "task-1")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "agent id and task id are required")
	})

	t.Run("blank task id", func(t *testing.T) {
		d := NewDispatcher(nil)
		_, err := d.CancelTaskOnAgent(context.Background(), "  ", "task-1")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "agent id and task id are required")
	})

	t.Run("marshal error from invalid task id utf8", func(t *testing.T) {
		d := NewDispatcher(nil)
		_, err := d.CancelTaskOnAgent(context.Background(), "agent-1", "\xff")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "marshal request")
	})

	t.Run("call error surfaces", func(t *testing.T) {
		d := NewDispatcher(nil)
		// No session resolver: callAgent must fail.
		_, err := d.CancelTaskOnAgent(context.Background(), "agent-1", "task-1")
		require.Error(t, err)
	})

	t.Run("success returns raw response bytes", func(t *testing.T) {
		d := NewDispatcher(nil)
		caller := &fakeSessionCaller{respBody: []byte{0x01, 0x02}}
		d.SetSessionResolver(&fakeSessionResolver{callers: map[string]transport.SessionCaller{
			"agent-1": caller,
		}})

		got, err := d.CancelTaskOnAgent(context.Background(), "agent-1", "task-1")
		require.NoError(t, err)
		assert.Equal(t, []byte{0x01, 0x02}, got)
		assert.Equal(t, 1, caller.callCount())
	})
}

// ---- TaskRunWriterAdapter.MarkRunFailed ----

// TestTaskRunWriterAdapterMarkRunFailed: nil-model short circuit plus the real-database path mark the
// row failed (the three columns status/error_message/finished_at).
func TestTaskRunWriterAdapterMarkRunFailed(t *testing.T) {
	t.Parallel()

	t.Run("nil runs model is a no-op", func(t *testing.T) {
		w := NewTaskRunWriterAdapter(nil)
		require.NoError(t, w.MarkRunFailed(context.Background(), "task-x", "boom"))
	})

	t.Run("marks row failed with error and finish time", func(t *testing.T) {
		db := openDispatchTestDB(t)
		runs := model.NewTaskRunModel(db)
		require.NoError(t, runs.Create(context.Background(), &model.TaskRun{
			TaskID:     "task-mark",
			FunctionID: "test-func",
			AgentID:    "agent-1",
			Status:     "dispatching",
		}))

		w := NewTaskRunWriterAdapter(runs)
		require.NoError(t, w.MarkRunFailed(context.Background(), "task-mark", "agent unreachable"))

		run, err := runs.FindByTaskID(context.Background(), "task-mark")
		require.NoError(t, err)
		require.NotNil(t, run)
		assert.Equal(t, "failed", run.Status)
		assert.Equal(t, "agent unreachable", run.ErrorMessage)
		require.NotNil(t, run.FinishedAt, "finished_at must be stamped")
	})
}
