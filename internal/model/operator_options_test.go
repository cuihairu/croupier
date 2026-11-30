package model

// #23/#33: filter-dropdown server-side aggregation (TaskRun.OperatorOptions / ExecutionLog.OperatorOptions)
// and model-layer test cases for /tasks actor filter pushdown.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTaskRunModel_OperatorOptionsAndActorFilter(t *testing.T) {
	db := setupAllModelsDB(t)
	rm := NewTaskRunModel(db)
	ctx := context.Background()

	seed := []*TaskRun{
		{TaskID: "t-1", FunctionID: "fn.a", GameID: "demo", Env: "prod", Status: "succeeded", Actor: "alice"},
		{TaskID: "t-2", FunctionID: "fn.a", GameID: "demo", Env: "prod", Status: "succeeded", Actor: "alice"},
		{TaskID: "t-3", FunctionID: "fn.b", GameID: "demo", Env: "prod", Status: "failed", Actor: "bob"},
		// Empty actor (system-triggered): not a filterable option, must be excluded from aggregation
		{TaskID: "t-4", FunctionID: "fn.b", GameID: "demo", Env: "prod", Status: "succeeded"},
		// Out of scope: not included in aggregation
		{TaskID: "t-5", FunctionID: "fn.a", GameID: "other", Env: "prod", Status: "succeeded", Actor: "carol"},
	}
	for _, item := range seed {
		require.NoError(t, rm.Create(ctx, item))
	}

	rows, err := rm.OperatorOptions(ctx, ListTasksOptions{GameID: "demo", Env: "prod"})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	// Count descending: alice(2) first
	assert.Equal(t, "alice", rows[0].Name)
	assert.Equal(t, int64(2), rows[0].Count)
	assert.Equal(t, "bob", rows[1].Name)
	assert.Equal(t, int64(1), rows[1].Count)

	// Same-dimension linkage: after filtering by function, aggregation leaves only alice
	rows, err = rm.OperatorOptions(ctx, ListTasksOptions{GameID: "demo", Env: "prod", FunctionID: "fn.a"})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "alice", rows[0].Name)

	// List's Actor filter is truly pushed down (previously the /tasks actor param was dropped by the server)
	items, total, err := rm.List(ctx, ListTasksOptions{GameID: "demo", Env: "prod", Actor: "alice"})
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	require.Len(t, items, 2)
	for _, item := range items {
		assert.Equal(t, "alice", item.Actor)
	}
}

func TestExecutionLogModel_OperatorOptions(t *testing.T) {
	db := setupAllModelsDB(t)
	m := NewExecutionLogModel(db)
	ctx := context.Background()

	seed := []ExecutionLog{
		{GameID: "demo", Env: "prod", Source: "invoke", FunctionID: "fn.a", Actor: "alice", Status: "ok"},
		{GameID: "demo", Env: "prod", Source: "invoke", FunctionID: "fn.b", Actor: "alice", Status: "ok"},
		{GameID: "demo", Env: "prod", Source: "invoke", FunctionID: "fn.b", Actor: "bob", Status: "error"},
		// Empty actor: excluded; out of scope: excluded
		{GameID: "demo", Env: "prod", Source: "invoke", FunctionID: "fn.c", Status: "ok"},
		{GameID: "elsewhere", Env: "prod", Source: "invoke", FunctionID: "fn.a", Actor: "carol", Status: "ok"},
	}
	for i := range seed {
		require.NoError(t, m.Create(ctx, &seed[i]))
	}

	rows, err := m.OperatorOptions(ctx, ExecutionLogListOptions{GameID: "demo", Env: "prod"})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, "alice", rows[0].Name)
	assert.Equal(t, int64(2), rows[0].Count)
	assert.Equal(t, "bob", rows[1].Name)

	// Dimension linkage: after filtering by status, only bob remains (under this dimension alice has no error trace)
	rows, err = m.OperatorOptions(ctx, ExecutionLogListOptions{GameID: "demo", Env: "prod", Status: "error"})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "bob", rows[0].Name)
}
