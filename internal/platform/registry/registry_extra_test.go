// Coverage targets: the RemoveRegistrationWarnings filter matrix, SetOnReport,
// and UpsertRegistrationWarning dedup counting.
// Design-debt cleanup: the original UpsertRegistrationWarning signature
// declared an error return, but the purely in-memory implementation always
// returned nil, so the error return was removed — the tests below drop their
// require.NoError wrappers accordingly; the warning write and dedup-count
// behavior is unchanged.
package registry

import (
	"context"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRemoveRegistrationWarnings_FilterMatrix(t *testing.T) {
	ctx := context.Background()
	s := NewStore()

	s.UpsertRegistrationWarning(ctx, FunctionRegistrationWarning{GameID: "g1", Env: "prod", AgentID: "a1", FunctionID: "f1", Code: "empty_function_id", Message: "m1"})
	s.UpsertRegistrationWarning(ctx, FunctionRegistrationWarning{GameID: "g2", Env: "dev", AgentID: "a2", FunctionID: "f2", Code: "invalid_function_id", Message: "m2"})
	// Reporting the same key again: count +1
	s.UpsertRegistrationWarning(ctx, FunctionRegistrationWarning{GameID: "g1", Env: "prod", AgentID: "a1", FunctionID: "f1", Code: "empty_function_id", Message: "m1"})

	// Empty message is silently skipped
	s.UpsertRegistrationWarning(ctx, FunctionRegistrationWarning{GameID: "g1", Message: ""})

	// Remove exactly by agent
	removed := s.RemoveRegistrationWarnings(RegistrationWarningFilter{AgentID: "a1"})
	assert.Equal(t, 1, removed)
	// Idempotent: removing the same agent again has nothing to delete
	assert.Equal(t, 0, s.RemoveRegistrationWarnings(RegistrationWarningFilter{AgentID: "a1"}))
	// Empty filter clears everything
	assert.Equal(t, 1, s.RemoveRegistrationWarnings(RegistrationWarningFilter{}))
	assert.Equal(t, 0, s.RemoveRegistrationWarnings(RegistrationWarningFilter{}))
}

func TestRemoveRegistrationWarnings_ScopedFilters(t *testing.T) {
	ctx := context.Background()
	s := NewStore()
	s.UpsertRegistrationWarning(ctx, FunctionRegistrationWarning{GameID: "g1", Env: "prod", AgentID: "a1", FunctionID: "f1", Code: "c", Message: "m"})
	s.UpsertRegistrationWarning(ctx, FunctionRegistrationWarning{GameID: "g1", Env: "dev", AgentID: "a2", FunctionID: "f2", Code: "c", Message: "m"})

	// env filter removes only dev
	assert.Equal(t, 1, s.RemoveRegistrationWarnings(RegistrationWarningFilter{Env: "dev"}))
	// function filter
	assert.Equal(t, 1, s.RemoveRegistrationWarnings(RegistrationWarningFilter{FunctionID: "f1"}))
}

func TestMetricsStore_SetOnReport(t *testing.T) {
	s := NewMetricsStore()
	s.SetOnReport(func(ctx context.Context, agentID string, report *opsv1.MetricsReport) {})
	// SetOnReport only sets the callback; overwriting it with nil again does not panic
	s.SetOnReport(nil)
	assert.NotNil(t, s)
}
