package openapi

import (
	"testing"

	"github.com/cuihairu/croupier/internal/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// unboundSpecFixture has two operations: user.list (no binding -> unbound) and
// listPlayers (can be explicitly bound to the runtime player.list -> bound path).
func unboundSpecFixture() map[string]interface{} {
	return map[string]interface{}{
		"openapi": "3.0.3",
		"info": map[string]interface{}{
			"title":   "Unbound API",
			"version": "1.0.0",
		},
		"paths": map[string]interface{}{
			"/users": map[string]interface{}{
				"get": map[string]interface{}{
					"operationId": "user.list",
					"summary":     "List users",
					"responses": map[string]interface{}{
						"200": map[string]interface{}{
							"description": "Success",
							"content": map[string]interface{}{
								"application/json": map[string]interface{}{
									"schema": map[string]interface{}{"type": "object"},
								},
							},
						},
					},
				},
				"post": map[string]interface{}{
					"operationId": "user.create",
					"summary":     "Create user",
					"responses": map[string]interface{}{
						"201": map[string]interface{}{"description": "Created"},
					},
				},
			},
			"/players": map[string]interface{}{
				"get": map[string]interface{}{
					"operationId": "listPlayers",
					"summary":     "List players",
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "Success"},
					},
				},
			},
		},
	}
}

func contractsByFunctionID(t *testing.T, s *Service) map[string]*model.FunctionContract {
	t.Helper()
	contracts, err := model.NewFunctionContractModel(s.svcCtx.DB).ListByScope(
		openAPITestContext(), "demo-game", "development")
	require.NoError(t, err)
	out := make(map[string]*model.FunctionContract, len(contracts))
	for _, contract := range contracts {
		out[contract.FunctionID] = contract
	}
	return out
}

// T4/D4 acceptance: after uploading a document (no agent involved) contracts
// are persisted directly with executionState=unbound, and functionId is a
// deterministic mapping of operationId.
func TestService_CreateSourceGeneratesUnboundContracts(t *testing.T) {
	t.Parallel()

	service := setupOpenAPITestService(t)
	resp, err := service.CreateSource(openAPITestContext(), &OpenAPISourceCreateRequest{
		Name: "Unbound API",
		Spec: rawSpec(t, unboundSpecFixture()),
	})
	require.NoError(t, err)
	require.NotEmpty(t, resp.Source.SourceID)

	contracts := contractsByFunctionID(t, service)
	// A camelCase operationId (listPlayers) is normalized to the platform
	// functionId character set.
	for _, functionID := range []string{"user.list", "user.create", "listplayers"} {
		contract, ok := contracts[functionID]
		require.True(t, ok, "operation %s should materialize a contract", functionID)
		assert.Equal(t, "unbound", contract.ExecutionState, "%s must be unbound material", functionID)
		assert.Equal(t, "openapi", contract.Source)
	}
}

// T4 acceptance: repeated uploads are idempotent — CreateSource followed by
// UpdateSource with the same document leaves contracts unrebuilt, state
// unchanged, and count stable.
func TestService_UpdateSourceUnboundContractsIdempotent(t *testing.T) {
	t.Parallel()

	service := setupOpenAPITestService(t)
	created, err := service.CreateSource(openAPITestContext(), &OpenAPISourceCreateRequest{
		Name: "Unbound API",
		Spec: rawSpec(t, unboundSpecFixture()),
	})
	require.NoError(t, err)

	_, err = service.UpdateSource(openAPITestContext(), &OpenAPISourceUpdateRequest{
		SourceID: created.Source.SourceID,
		Spec:     rawSpec(t, unboundSpecFixture()),
	})
	require.NoError(t, err)

	contracts := contractsByFunctionID(t, service)
	assert.Len(t, contracts, 3)
	for functionID, contract := range contracts {
		assert.Equal(t, "unbound", contract.ExecutionState, "%s stays unbound on re-upload", functionID)
	}
}

// T4 acceptance: operations with an existing bound contract are not
// downgraded — a bound contract produced by the explicit binding (provider)
// path stays bound after the upload pipeline replays, while unbound operations
// remain unbound.
func TestService_UpdateSourceDoesNotDowngradeBoundContract(t *testing.T) {
	t.Parallel()

	service := setupOpenAPITestService(t)
	created, err := service.CreateSource(openAPITestContext(), &OpenAPISourceCreateRequest{
		Name: "Unbound API",
		Spec: rawSpec(t, unboundSpecFixture()),
	})
	require.NoError(t, err)

	// listPlayers is explicitly bound to the runtime-registered player.list
	// (agent fixture).
	_, err = service.CreateBinding(openAPITestContext(), &OpenAPISourceBindingCreateRequest{
		SourceID:    created.Source.SourceID,
		OperationID: "listPlayers",
		Kind:        "provider",
		FunctionID:  "player.list",
	})
	require.NoError(t, err)

	contracts := contractsByFunctionID(t, service)
	require.NotNil(t, contracts["player.list"])
	require.Equal(t, "bound", contracts["player.list"].ExecutionState,
		"explicit binding path materializes a bound contract")

	_, err = service.UpdateSource(openAPITestContext(), &OpenAPISourceUpdateRequest{
		SourceID: created.Source.SourceID,
		Spec:     rawSpec(t, unboundSpecFixture()),
	})
	require.NoError(t, err)

	contracts = contractsByFunctionID(t, service)
	assert.Equal(t, "bound", contracts["player.list"].ExecutionState,
		"bound contract must not be downgraded by upload pipeline")
	assert.Equal(t, "unbound", contracts["user.list"].ExecutionState)
	assert.Equal(t, "unbound", contracts["user.create"].ExecutionState)
	assert.NotContains(t, contracts, "listplayers",
		"绑定后先前上传在 operationId 名下的 unbound 物料已被取代，重放时清理")
}
