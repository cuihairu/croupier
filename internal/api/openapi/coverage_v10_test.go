package openapi

// Coverage target (group B): hasRegisteredFunction skips nil session entries
// when walking the registry. Use a functionID held by no agent/DB to force a
// full traversal (no early return) so the nil-session continue branch is hit
// deterministically (existing v9 cases can return early before hitting it due
// to random map iteration order, making coverage unstable).

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The nil-session skip in registeredFunctionMetaInScope is likewise affected by
// map iteration order: use a functionID present only in the functions table
// (not in the registry) to force a deterministic traversal of all agents so the
// nil branch is always hit and the DB fallback path returns true.
func TestV10RegisteredFunctionMeta_SkipsNilSessionViaDBFallback(t *testing.T) {
	service, _ := setupOpenAPITestServiceWithPermissions(t, "openapi_sources:read")
	require.NoError(t, service.svcCtx.DB.Create(&model.Function{
		FunctionID: "db.only.fn.v10",
		Name:       "db only",
		GameID:     "demo-game",
		Status:     1,
		Version:    "1.0.0",
	}).Error)

	store := service.svcCtx.RegistryStore
	store.Mu().Lock()
	store.AgentsUnsafe()["nil-agent-v10c"] = nil
	store.Mu().Unlock()

	meta, ok := registeredFunctionMetaInScope(context.Background(), service.svcCtx, "demo-game", "development", "db.only.fn.v10")
	require.True(t, ok, "DB fallback must resolve the function after scanning all agents")
	assert.True(t, meta.Enabled)
	assert.Equal(t, "1.0.0", meta.Version)
}

func TestV10HasRegisteredFunction_SkipsNilSessionDeterministically(t *testing.T) {
	service, _ := setupOpenAPITestServiceWithPermissions(t, "openapi_sources:read")
	store := service.svcCtx.RegistryStore
	store.Mu().Lock()
	store.AgentsUnsafe()["nil-agent-v10"] = nil
	store.Mu().Unlock()

	// The functionID exists in neither any agent nor the functions table: both
	// data sources must be fully traversed (nil session entries skipped) and
	// the result is false.
	assert.False(t, hasRegisteredFunction(context.Background(), service.svcCtx, "definitely.missing.fn.v10"))

	// Shrink it back so other cases sharing the store are unaffected (each
	// case has its own service; this is purely for semantic completeness).
	store.Mu().Lock()
	delete(store.AgentsUnsafe(), "nil-agent-v10")
	store.Mu().Unlock()
}

// A registered function must still be found (nil entries do not break traversal).
func TestV10HasRegisteredFunction_RegisteredStillFound(t *testing.T) {
	service, _ := setupOpenAPITestServiceWithPermissions(t, "openapi_sources:read")
	store := service.svcCtx.RegistryStore
	store.Mu().Lock()
	store.AgentsUnsafe()["nil-agent-v10b"] = nil
	store.Mu().Unlock()

	require.True(t, hasRegisteredFunction(context.Background(), service.svcCtx, "player.list"))
}
