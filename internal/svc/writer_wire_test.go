package svc

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// R1 regression guard: NewServiceContext must wire writer/model into ServiceContext.
// A missed assignment once left production traces permanently empty (audit had calls while execution_logs stayed empty).
func TestExecutionLogWriterWired(t *testing.T) {
	ctx := NewServiceContext(newSvcConfig(t, false))
	t.Cleanup(ctx.Close)
	require.NotNil(t, ctx)

	assert.NotNil(t, ctx.ExecutionLogWriter, "writer must be wired into ServiceContext")
	assert.NotNil(t, ctx.ExecutionLogModel, "execution log model must be wired")

	// multiGame: router is injected and the writer holds a non-nil route
	mg := NewServiceContext(newSvcConfig(t, true))
	t.Cleanup(mg.Close)
	require.NotNil(t, mg)
	assert.NotNil(t, mg.ExecutionLogWriter)
	assert.NotNil(t, mg.ExecutionLogModel)
}
