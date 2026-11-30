package model

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTaskRunModel_ReapStale(t *testing.T) {
	db := newModelTestDB(t, &TaskRun{})
	m := NewTaskRunModel(db)
	ctx := context.Background()
	now := time.Now()

	seed := func(taskID, agentID, status string, updatedAt time.Time) {
		run := &TaskRun{
			TaskID:     taskID,
			FunctionID: "f",
			AgentID:    agentID,
			GameID:     "g",
			Env:        "e",
			Status:     status,
			StartedAt:  &now,
		}
		require.NoError(t, m.Create(ctx, run))
		require.NoError(t, db.Model(&TaskRun{}).Where("task_id = ?", taskID).
			Update("updated_at", updatedAt).Error)
	}

	// active+stale → timed_out (global reaping across agents).
	seed("t-stale-a", "agent-a", "running", now.Add(-10*time.Minute))
	seed("t-stale-b", "agent-b", "running", now.Add(-10*time.Minute))
	// fresh rows are not reaped.
	seed("t-fresh", "agent-a", "running", now.Add(-1*time.Minute))
	// terminal/unknown/timed_out rows are not reaped.
	seed("t-done", "agent-a", "succeeded", now.Add(-10*time.Minute))
	seed("t-unknown", "agent-a", "unknown", now.Add(-10*time.Minute))
	seed("t-timeout", "agent-a", "timed_out", now.Add(-10*time.Minute))
	// cancel_requested is reaped.
	seed("t-cancel-req", "agent-a", "cancel_requested", now.Add(-10*time.Minute))

	since := now.Add(-5 * time.Minute)
	reaped, err := m.ReapStale(ctx, []string{"running", "cancel_requested", "queued", "dispatching"}, since, "timed_out", "no event past watchdog budget; execution state unknown")
	require.NoError(t, err)
	require.EqualValues(t, 3, reaped) // t-stale-a, t-stale-b, t-cancel-req

	// Reaped rows: status/message/finished_at are set.
	for _, taskID := range []string{"t-stale-a", "t-stale-b", "t-cancel-req"} {
		run, err := m.FindByTaskID(ctx, taskID)
		require.NoError(t, err)
		require.Equal(t, "timed_out", run.Status, taskID)
		require.Equal(t, "no event past watchdog budget; execution state unknown", run.Message)
		require.NotNil(t, run.FinishedAt)
	}

	// Unreaped rows: status unchanged (fresh stays running; terminal/unknown untouched).
	require.Equal(t, "running", func() string { r, _ := m.FindByTaskID(ctx, "t-fresh"); return r.Status }())
	require.Equal(t, "succeeded", func() string { r, _ := m.FindByTaskID(ctx, "t-done"); return r.Status }())
	require.Equal(t, "unknown", func() string { r, _ := m.FindByTaskID(ctx, "t-unknown"); return r.Status }())
	require.Equal(t, "timed_out", func() string { r, _ := m.FindByTaskID(ctx, "t-timeout"); return r.Status }())
	// terminal rows are unaffected by reaping: message is not overwritten.
	timeoutRun, err := m.FindByTaskID(ctx, "t-timeout")
	require.NoError(t, err)
	require.Empty(t, timeoutRun.Message)

	// Empty activeStatuses is a no-op.
	n, err := m.ReapStale(ctx, nil, since, "timed_out", "msg")
	require.NoError(t, err)
	require.Zero(t, n)
	n, err = m.ReapStale(ctx, []string{}, since, "timed_out", "msg")
	require.NoError(t, err)
	require.Zero(t, n)
}

// TestTaskRunModel_CountActiveByAgents (OPS-002 destroy guard): counts in-flight tasks by agent set and
// active status set - terminal/unknown excluded, accumulated across agents, empty input
// is a no-op (runs without managed agents carry no load).
func TestTaskRunModel_CountActiveByAgents(t *testing.T) {
	db := newModelTestDB(t, &TaskRun{})
	m := NewTaskRunModel(db)
	ctx := context.Background()

	seed := func(taskID, agentID, status string) {
		run := &TaskRun{
			TaskID:     taskID,
			FunctionID: "f",
			AgentID:    agentID,
			GameID:     "g",
			Env:        "e",
			Status:     status,
		}
		require.NoError(t, m.Create(ctx, run))
	}

	seed("c-active-a", "agent-a", "running")
	seed("c-active-b", "agent-a", "queued")
	seed("c-active-c", "agent-b", "running")
	seed("c-done", "agent-a", "succeeded")
	seed("c-unknown", "agent-a", "unknown")

	active := []string{"queued", "dispatching", "running", "cancel_requested"}

	// Active tasks accumulated across agents (agent-a:2 + agent-b:1; succeeded/unknown excluded).
	n, err := m.CountActiveByAgents(ctx, []string{"agent-a", "agent-b"}, active)
	require.NoError(t, err)
	require.EqualValues(t, 3, n)

	// Single agent.
	n, err = m.CountActiveByAgents(ctx, []string{"agent-b"}, active)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)

	// No active agents (all terminal) → 0.
	n, err = m.CountActiveByAgents(ctx, []string{"agent-none"}, active)
	require.NoError(t, err)
	require.Zero(t, n)

	// Empty agentIDs is a no-op (no DB access, returns 0).
	n, err = m.CountActiveByAgents(ctx, nil, active)
	require.NoError(t, err)
	require.Zero(t, n)
	n, err = m.CountActiveByAgents(ctx, []string{}, active)
	require.NoError(t, err)
	require.Zero(t, n)

	// Empty active status set is a no-op.
	n, err = m.CountActiveByAgents(ctx, []string{"agent-a"}, nil)
	require.NoError(t, err)
	require.Zero(t, n)
}

// R30-03 (ARCH-015): RecordTaskEventTransactional performs the guard status
// update and event append in a single transaction; success-path events are stored in order, and no event is appended when the terminal-state guard blocks.
func TestTaskRunModel_RecordTaskEventTransactional(t *testing.T) {
	db := newModelTestDB(t, &TaskRun{}, &TaskEvent{})
	m := NewTaskRunModel(db)
	em := NewTaskEventModel(db)
	ctx := context.Background()

	require.NoError(t, m.Create(ctx, &TaskRun{TaskID: "t-1", FunctionID: "f", Status: "queued"}))
	terminal := []string{"succeeded", "failed", "cancelled", "timed_out"}

	// First event: guard passes → status update + seq=1.
	updated, err := m.RecordTaskEventTransactional(ctx, "t-1", terminal,
		map[string]interface{}{"status": "running", "progress": int32(50)},
		&TaskEvent{Type: "progress", Progress: 50, Message: "halfway"})
	require.NoError(t, err)
	require.True(t, updated)
	run, err := m.FindByTaskID(ctx, "t-1")
	require.NoError(t, err)
	require.Equal(t, "running", run.Status)
	require.EqualValues(t, 50, run.Progress)
	events, err := em.ListByTaskID(ctx, "t-1", 0)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.EqualValues(t, 1, events[0].Seq)
	require.Equal(t, "halfway", events[0].Message)

	// Second event: seq=2.
	updated, err = m.RecordTaskEventTransactional(ctx, "t-1", terminal,
		map[string]interface{}{"progress": int32(90)},
		&TaskEvent{Type: "progress", Progress: 90})
	require.NoError(t, err)
	require.True(t, updated)
	events, err = em.ListByTaskID(ctx, "t-1", 0)
	require.NoError(t, err)
	require.Len(t, events, 2)
	require.EqualValues(t, 2, events[1].Seq)

	// Terminal-state guard blocks: task is already terminal → updated=false, no event appended.
	require.NoError(t, m.UpdateByTaskID(ctx, "t-1", map[string]interface{}{"status": "succeeded"}))
	updated, err = m.RecordTaskEventTransactional(ctx, "t-1", terminal,
		map[string]interface{}{"status": "running"},
		&TaskEvent{Type: "started"})
	require.NoError(t, err)
	require.False(t, updated)
	run, err = m.FindByTaskID(ctx, "t-1")
	require.NoError(t, err)
	require.Equal(t, "succeeded", run.Status)
	events, err = em.ListByTaskID(ctx, "t-1", 0)
	require.NoError(t, err)
	require.Len(t, events, 2, "终态 guard 拦截后不得追加事件")

	// Invalid inputs.
	_, err = m.RecordTaskEventTransactional(ctx, "", terminal, map[string]interface{}{}, &TaskEvent{})
	require.Error(t, err)
	_, err = m.RecordTaskEventTransactional(ctx, "t-1", terminal, map[string]interface{}{}, nil)
	require.Error(t, err)
}

// R30-03 (ARCH-015): when the event write fails the status update is rolled back as a whole - no partial write with
// task_runs terminal but task_events missing. Fault injection: drop the task_events table to fail the append,
// and the transaction should roll back the status update.
func TestTaskRunModel_RecordTaskEventTransactional_RollsBackOnAppendFailure(t *testing.T) {
	db := newModelTestDB(t, &TaskRun{}, &TaskEvent{})
	m := NewTaskRunModel(db)
	ctx := context.Background()

	require.NoError(t, m.Create(ctx, &TaskRun{TaskID: "t-rb", FunctionID: "f", Status: "queued"}))
	require.NoError(t, db.Migrator().DropTable(&TaskEvent{}))

	now := time.Now()
	updated, err := m.RecordTaskEventTransactional(ctx, "t-rb",
		[]string{"succeeded", "failed", "cancelled", "timed_out"},
		map[string]interface{}{"status": "failed", "finished_at": &now},
		&TaskEvent{Type: "failed", Message: "boom"})
	require.Error(t, err, "事件表缺失必须报错（不得静默 ACK）")
	require.False(t, updated)

	// The status update must roll back with the transaction: the task stays queued, no partial failed write.
	run, err := m.FindByTaskID(ctx, "t-rb")
	require.NoError(t, err)
	require.Equal(t, "queued", run.Status, "事件写失败必须回滚状态更新")
	assert.Nil(t, run.FinishedAt)
}
