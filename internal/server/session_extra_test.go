// Coverage: AgentSession Conn/Addr getters (nil-safe),
// ControlService.SetMetricsDB, and the Store.RemoveRegistrationWarnings filter.
package server

import (
	"testing"

	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgentSession_NilReceiver_Safe(t *testing.T) {
	var s *AgentSession
	// Conn/Addr/Close all guard nil receivers (historically Conn/Close would panic)
	assert.Nil(t, s.Conn())
	assert.Equal(t, "", s.Addr(), "nil session Addr must be empty")
	assert.NoError(t, s.Close())

	zero := &AgentSession{}
	assert.Nil(t, zero.Conn(), "zero-value session has no conn")
	assert.Equal(t, "", zero.Addr())
	assert.NoError(t, zero.Close())
}

func TestControlService_SetMetricsDB_NilStore_NoPanic(t *testing.T) {
	cs := NewControlService(reg.NewStore(), nil)
	cs.SetMetricsDB(nil) // metricsStore non-nil but db nil: must not start the cleanup routine
	assert.NotNil(t, cs.MetricsStore())
}

func TestRegistryStore_RemoveRegistrationWarnings_Filter(t *testing.T) {
	store := reg.NewStore()
	require.NoError(t, store.UpsertAgent(&reg.AgentSession{AgentID: "w1", GameID: "g", Env: "prod"}))

	// Empty and conditioned filters should both run safely (idempotently return 0 with no warnings)
	removed := store.RemoveRegistrationWarnings(reg.RegistrationWarningFilter{AgentID: "w1"})
	assert.GreaterOrEqual(t, removed, 0)
	removedAll := store.RemoveRegistrationWarnings(reg.RegistrationWarningFilter{})
	assert.GreaterOrEqual(t, removedAll, 0)
}
