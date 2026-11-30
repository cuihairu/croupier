package scheduler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dueScheduleWithActor is a due schedule with a creator (ARCH-024 automation principal).
func dueScheduleWithActor(id uint, actor string, now time.Time) model.TaskSchedule {
	s := dueSchedule(id, "30 10 * * *", "", 0, 5, Slot(now))
	s.Actor = actor
	return s
}

func TestManager_GovernAllowDispatches(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueScheduleWithActor(1, "boss", now)}
	d := &fakeDispatcher{}
	m := NewManager(store, d)
	var sawActor string
	m.SetGovernHook(func(_ context.Context, s *model.TaskSchedule) (GovernDecision, error) {
		sawActor = s.Actor
		return GovernAllow, nil
	})

	m.tick(now)

	// Governance allows: re-authorizing as the schedule creator then dispatching normally.
	require.Len(t, d.calls, 1)
	assert.Equal(t, "boss", sawActor)
	for _, l := range store.runLogs {
		assert.Equal(t, "dispatched", l.Status)
		assert.Equal(t, "run-ok", l.TaskRunID)
	}
}

func TestManager_GovernApprovalRequiredSkipsDispatch(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueScheduleWithActor(1, "boss", now)}
	d := &fakeDispatcher{}
	m := NewManager(store, d)
	m.SetGovernHook(func(_ context.Context, _ *model.TaskSchedule) (GovernDecision, error) {
		return GovernApprovalRequired, nil
	})

	m.tick(now)

	// Policy requires approval: no dispatch, run-log records approval_required.
	assert.Empty(t, d.calls)
	for _, l := range store.runLogs {
		assert.Equal(t, "approval_required", l.Status)
	}
	// Advance the next trigger time (do not retry the same slot).
	updates := store.updates[1]
	require.NotEmpty(t, updates)
	_, has := updates[len(updates)-1]["next_triggered_at"]
	assert.True(t, has)
}

func TestManager_GovernDeniedSkipsDispatch(t *testing.T) {
	now := time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{dueScheduleWithActor(1, "boss", now)}
	d := &fakeDispatcher{}
	m := NewManager(store, d)
	m.SetGovernHook(func(_ context.Context, _ *model.TaskSchedule) (GovernDecision, error) {
		return GovernDenied, errors.New("function_disabled")
	})

	m.tick(now)

	// Governance denies (disabled/revoked/insufficient permission): no dispatch, run-log records failed + reason.
	assert.Empty(t, d.calls)
	for _, l := range store.runLogs {
		assert.Equal(t, "failed", l.Status)
		assert.Contains(t, l.Message, "function_disabled")
	}
	updates := store.updates[1]
	require.NotEmpty(t, updates)
	_, has := updates[len(updates)-1]["next_triggered_at"]
	assert.True(t, has)
}

// The governance hook does not apply to the in-process generator with Kind=incident_report: that path bypasses the
// function dispatch chain, so function-level governance (disable/assign/policy) does not apply and the hook must not be reached.
func TestManager_GovernNotAppliedToLocalRunner(t *testing.T) {
	now := time.Date(2026, 10, 7, 9, 0, 0, 0, time.UTC)
	store := newFakeStore()
	store.schedules = []model.TaskSchedule{localSchedule(1, now)}
	d := &fakeDispatcher{}
	lr := &localRunnerStub{}
	m := NewManager(store, d)
	m.SetLocalRunner(lr)
	// If the hook is called, fail it - the local generator path must not reach governance.
	m.SetGovernHook(func(_ context.Context, _ *model.TaskSchedule) (GovernDecision, error) {
		return GovernDenied, errors.New("must not be called")
	})

	m.tick(now)

	require.Len(t, lr.calls, 1)
	assert.Empty(t, d.calls)
}
