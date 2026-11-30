// Coverage target (batch B): the "registration warning without version"
// branch of noLiveAgentError — the gate-blocked evidence holds but the
// warning's Version is empty (legacy data / old write path), so the error
// message falls back to "unknown" instead of an empty string, staying
// readable and complementing the existing tests.
package dispatch

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apperrors "github.com/cuihairu/croupier/internal/errors"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
)

func TestDispatcherCovB_NoLiveAgentError_WarningWithoutVersion(t *testing.T) {
	store := reg.NewStore()
	require.NoError(t, store.SetFunctionVersionFloor("game-1", "dev", "player.ban", "2.0.0", "admin"))
	// Warning Version left empty: both gate-block evidence conditions
	// (warning + floor) still hold
	store.UpsertRegistrationWarning(context.Background(), reg.FunctionRegistrationWarning{
		GameID:     "game-1",
		Env:        "dev",
		AgentID:    "agent-legacy",
		FunctionID: "player.ban",
		Version:    "",
		Code:       reg.WarningCodeFunctionVersionBelowMinimum,
		Message:    "function_id=player.ban below configured minimum 2.0.0: function registration rejected",
	})
	d := NewDispatcher(store)

	err := d.noLiveAgentError("player.ban", "game-1", "dev", true)

	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, apperrors.ErrCodeFunctionVersionBelowMinimum, appErr.Code)
	// Empty version falls back to unknown; the error message shows no
	// empty-version placeholder
	assert.Contains(t, err.Error(), "registered version unknown")
}
