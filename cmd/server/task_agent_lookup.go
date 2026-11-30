package main

import (
	"context"
	"fmt"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/dispatch"
)

// taskRunAgentLookup implements dispatch.TaskAgentLookup: it resolves the
// agent hosting a task from the shared task_runs row. Used as the fallback
// for cross-instance cancellation — task routing (in-memory map + local
// taskStore) is per-instance, so when a cancel request lands on an instance
// other than the initiator both of them miss, and the shared DB row is the
// only reliable source (the initiating instance writes AgentID at dispatch
// time).
type taskRunAgentLookup struct {
	m *model.TaskRunModel
}

func (l *taskRunAgentLookup) AgentForTask(ctx context.Context, taskID string) (string, error) {
	if l == nil || l.m == nil {
		return "", fmt.Errorf("task run model unavailable")
	}
	run, err := l.m.FindByTaskID(ctx, taskID)
	if err != nil {
		return "", err
	}
	if run == nil || run.AgentID == "" {
		return "", fmt.Errorf("task run %s has no agent", taskID)
	}
	return run.AgentID, nil
}

var _ dispatch.TaskAgentLookup = (*taskRunAgentLookup)(nil)
