package task

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
)

// Task detail, cancellation, and SSE are all sensitive entry points: a missing scope must return 400, and cross-game/env access must return 403.

func TestCurrentTaskScope_MissingScopeIsBadRequest(t *testing.T) {
	_, err := currentTaskScope(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "scope")

	// A game without an env also counts as missing.
	_, err = currentTaskScope(svc.WithGameScope(context.Background(), svc.GameScope{GameID: "g"}))
	require.Error(t, err)

	scope, err := currentTaskScope(svc.WithGameScope(context.Background(),
		svc.GameScope{GameID: "g1", Env: "prod"}))
	require.NoError(t, err)
	assert.Equal(t, "g1", scope.GameID)
	assert.Equal(t, "prod", scope.Env)
}

func TestRequireTaskScope_CrossScopeForbidden(t *testing.T) {
	run := &model.TaskRun{GameID: "g1", Env: "prod"}

	// No injected scope -> allow (for compatibility with non-scoped callers).
	assert.NoError(t, requireTaskScope(context.Background(), run))

	// Matching scope -> allow.
	ctx := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "g1", Env: "prod"})
	assert.NoError(t, requireTaskScope(ctx, run))

	// Cross-game / cross-env / nil run -> reject.
	ctxOtherGame := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "g2", Env: "prod"})
	err := requireTaskScope(ctxOtherGame, run)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "无权")

	ctxOtherEnv := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "g1", Env: "dev"})
	err = requireTaskScope(ctxOtherEnv, run)
	require.Error(t, err)

	err = requireTaskScope(ctx, nil)
	require.Error(t, err)
}
