package dispatch

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apperrors "github.com/cuihairu/croupier/internal/errors"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
)

// E9: execution-side explainability of version-floor blocking. When a function
// is blocked by its function-level minimum-version floor (both conditions:
// registration warning + floor still configured), dispatch with no candidates
// returns the dedicated error code FUNCTION_VERSION_BELOW_MINIMUM, distinguished
// by code from "no live agent" (SERVICE_UNAVAILABLE); a stale warning whose
// floor was deleted must not misreport a block.
func TestDispatcherVersionFloorBlockedError(t *testing.T) {
	store := reg.NewStore()
	require.NoError(t, store.SetFunctionVersionFloor("game-1", "dev", "player.ban", "2.0.0", "admin"))
	store.UpsertRegistrationWarning(context.Background(), reg.FunctionRegistrationWarning{
		GameID:     "game-1",
		Env:        "dev",
		AgentID:    "agent-old",
		FunctionID: "player.ban",
		Version:    "1.0.0",
		Code:       reg.WarningCodeFunctionVersionBelowMinimum,
		Message:    "function_id=player.ban version=1.0.0 below configured minimum 2.0.0: function registration rejected",
	})
	d := NewDispatcher(store)

	codeOf := func(t *testing.T, err error) apperrors.ErrorCode {
		t.Helper()
		require.Error(t, err)
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		return appErr.Code
	}

	// Synchronous invoke path (scoped routing, no candidates)
	_, err := d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{
		FunctionId: "player.ban",
		Metadata:   map[string]string{"gameId": "game-1", "env": "dev"},
	})
	assert.Equal(t, apperrors.ErrCodeFunctionVersionBelowMinimum, codeOf(t, err))
	assert.Contains(t, err.Error(), "blocked by version floor")
	assert.Contains(t, err.Error(), "1.0.0", "错误信息应带上被拦版本")

	// The broadcast path attributes the same way
	_, err = d.InvokeBroadcast(context.Background(), &sdkv1.InvokeRequest{
		FunctionId: "player.ban",
		Metadata:   map[string]string{"gameId": "game-1", "env": "dev"},
	})
	assert.Equal(t, apperrors.ErrCodeFunctionVersionBelowMinimum, codeOf(t, err))

	// Function with no floor-block evidence: keeps the original no-live-agent semantics
	_, err = d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{
		FunctionId: "player.list",
		Metadata:   map[string]string{"gameId": "game-1", "env": "dev"},
	})
	assert.Equal(t, apperrors.ErrCodeServiceUnavailable, codeOf(t, err))

	// Warning present but floor deleted: a stale warning must not misreport
	// "no live agent" as a floor block
	require.NoError(t, store.DeleteFunctionVersionFloor("game-1", "dev", "player.ban"))
	_, err = d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{
		FunctionId: "player.ban",
		Metadata:   map[string]string{"gameId": "game-1", "env": "dev"},
	})
	assert.Equal(t, apperrors.ErrCodeServiceUnavailable, codeOf(t, err))

	// Non-scoped routing does no floor attribution (warnings/floors are both filtered by scope)
	require.NoError(t, store.SetFunctionVersionFloor("game-1", "dev", "player.ban", "2.0.0", "admin"))
	_, err = d.InvokeRequest(context.Background(), &sdkv1.InvokeRequest{FunctionId: "player.ban"})
	assert.Equal(t, apperrors.ErrCodeServiceUnavailable, codeOf(t, err))
}
