package openapi

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/registry"
	dashboardservice "github.com/cuihairu/croupier/internal/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// This file collects the remaining error branches of CreateSource/UpdateSource/
// CreateBinding/DeleteBinding, createUnboundContractsForSource/
// removeSupersededUnboundContract, unboundFunctionID, RuntimeSources, and
// rebuildProposalsForUnboundContracts. Error injection relies on the two
// established repo techniques:
//  1. gorm callbacks injecting errors by table name (the main callback short-
//     circuits when db.Error != nil, so the SQL never actually goes out);
//  2. the dashboardservice.SetContractTemplateRegenerator process-level
//     injection point (the two warn branches where template rebuild failure
//     only logs).

// newCoverageFService reuses the package's standard test wiring (no connection-
// pool narrowing: while CreateBinding's scopedTransaction holds a connection,
// the in-transaction contract/proposal rebuild re-acquires a connection from
// the root pool, and MaxOpenConns(1) turns that into a self-deadlock —
// confirmed via goroutine dumps).
func newCoverageFService(t *testing.T) *Service {
	t.Helper()
	return setupOpenAPITestService(t)
}

// coverageFStatementTable returns the current statement's target table name
// (falls back to the parsed schema's table name when Statement.Table is empty).
func coverageFStatementTable(tx *gorm.DB) string {
	if tx.Statement == nil {
		return ""
	}
	if tx.Statement.Table != "" {
		return tx.Statement.Table
	}
	if tx.Statement.Schema != nil {
		return tx.Statement.Schema.Table
	}
	return ""
}

// injectCoverageFQueryFailure makes every SELECT against the target table fail
// (snapshot/query paths).
func injectCoverageFQueryFailure(t *testing.T, db *gorm.DB, table string) {
	t.Helper()
	require.NoError(t, db.Callback().Query().Before("gorm:Query").Register("coverage_f_fail_query_"+table, func(tx *gorm.DB) {
		if coverageFStatementTable(tx) == table {
			tx.AddError(errors.New("coverageF injected query failure on " + table))
		}
	}))
}

// injectCoverageFCreateFailure makes every INSERT into the target table fail
// (persistence path).
func injectCoverageFCreateFailure(t *testing.T, db *gorm.DB, table string) {
	t.Helper()
	require.NoError(t, db.Callback().Create().Before("gorm:Create").Register("coverage_f_fail_create_"+table, func(tx *gorm.DB) {
		if coverageFStatementTable(tx) == table {
			tx.AddError(errors.New("coverageF injected create failure on " + table))
		}
	}))
}

// injectCoverageFWriteFailure makes both soft delete (DELETE handler) and
// update (UPDATE handler) against the target table fail — FunctionContract
// embeds gorm.Model, so soft deletes go through the DELETE handler; both are
// covered to guard against model shape changes.
func injectCoverageFWriteFailure(t *testing.T, db *gorm.DB, table string) {
	t.Helper()
	require.NoError(t, db.Callback().Delete().Before("gorm:Delete").Register("coverage_f_fail_delete_"+table, func(tx *gorm.DB) {
		if coverageFStatementTable(tx) == table {
			tx.AddError(errors.New("coverageF injected delete failure on " + table))
		}
	}))
	require.NoError(t, db.Callback().Update().Before("gorm:Update").Register("coverage_f_fail_update_"+table, func(tx *gorm.DB) {
		if coverageFStatementTable(tx) == table {
			tx.AddError(errors.New("coverageF injected update failure on " + table))
		}
	}))
}

// coverageFPlayerListSpec is the single-operation baseline doc: GET /players
// with operationId player.list and explicit x-resource/x-operation declarations
// (no reliance on the REST classifier's inference).
func coverageFPlayerListSpec(t *testing.T) json.RawMessage {
	t.Helper()
	return rawSpec(t, map[string]interface{}{
		"openapi": "3.0.3",
		"info":    map[string]interface{}{"title": "Player API", "version": "1.0.0"},
		"paths": map[string]interface{}{
			"/players": map[string]interface{}{
				"get": map[string]interface{}{
					"operationId": "player.list",
					"x-resource":  "player",
					"x-operation": "list",
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "OK"},
					},
				},
			},
		},
	})
}

// coverageFTwoOpsSpec is a two-operation doc: player.get is added on top of
// player.list so UpdateSource scenarios produce a "newly created unbound
// contract".
func coverageFTwoOpsSpec(t *testing.T) json.RawMessage {
	t.Helper()
	return rawSpec(t, map[string]interface{}{
		"openapi": "3.0.3",
		"info":    map[string]interface{}{"title": "Player API", "version": "1.1.0"},
		"paths": map[string]interface{}{
			"/players": map[string]interface{}{
				"get": map[string]interface{}{
					"operationId": "player.list",
					"x-resource":  "player",
					"x-operation": "list",
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "OK"},
					},
				},
			},
			"/players/{id}": map[string]interface{}{
				"get": map[string]interface{}{
					"operationId": "player.get",
					"x-resource":  "player",
					"x-operation": "get",
					"parameters": []interface{}{
						map[string]interface{}{
							"name":     "id",
							"in":       "path",
							"required": true,
							"schema":   map[string]interface{}{"type": "string"},
						},
					},
					"responses": map[string]interface{}{
						"200": map[string]interface{}{"description": "OK"},
					},
				},
			},
		},
	})
}

// unboundFunctionID normalization: characters outside [a-z0-9._-] are replaced
// with '-' (exercises the replacement branch); input consisting only of
// separators trims to empty (exercises the empty branch).
// The "fn- prefix" branch (out[0] not in a-z0-9) is unreachable: Trim's cutset
// ".-_" is exactly the set of all non-alphanumeric members of the character
// set, so the first character of any non-empty result is always in [a-z0-9];
// see the in-package function comment.
func TestUnboundFunctionIDNormalization(t *testing.T) {
	assert.Equal(t, "list-players", unboundFunctionID("List Players"), "空格归一为 '-'")
	assert.Equal(t, "", unboundFunctionID("..."), "全分隔符 Trim 后为空")
	assert.Equal(t, "", unboundFunctionID(" .- "), "分隔符与空格混排 Trim 后为空")
	assert.Equal(t, "abc123", unboundFunctionID("ABC123"), "大写折叠")
	assert.Equal(t, "list.players", unboundFunctionID("List.Players"), "点号保留")
}

// CreateSource: tracker baseline snapshot failure (injected error on the builtin
// template table query) aborts the upload.
func TestCreateSourceTrackerSnapshotFailure(t *testing.T) {
	service := newCoverageFService(t)
	injectCoverageFQueryFailure(t, service.svcCtx.DB, "component_templates")

	_, err := service.CreateSource(openAPITestContext(), &OpenAPISourceCreateRequest{
		Spec: coverageFPlayerListSpec(t),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "snapshot builtin component templates")
}

// UpdateSource: tracker baseline snapshot failure aborts the update (lookup and
// binding list complete before the injected table, so the error must land on
// the startUploadPipelineTracker line).
func TestUpdateSourceTrackerSnapshotFailure(t *testing.T) {
	service := newCoverageFService(t)
	ctx := openAPITestContext()
	created, err := service.CreateSource(ctx, &OpenAPISourceCreateRequest{Spec: coverageFPlayerListSpec(t)})
	require.NoError(t, err)

	injectCoverageFQueryFailure(t, service.svcCtx.DB, "component_templates")
	_, err = service.UpdateSource(ctx, &OpenAPISourceUpdateRequest{
		SourceID: created.Source.SourceID,
		Spec:     coverageFTwoOpsSpec(t),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "snapshot builtin component templates")
}

// CreateSource: failure of "rebuild page proposals per resource" in the finish
// pipeline (injected error on page_proposals writes) — the error propagates all
// the way up from rebuildProposalsForUnboundContracts.
func TestCreateSourceFinishPipelineProposalRebuildFailure(t *testing.T) {
	service := newCoverageFService(t)
	injectCoverageFCreateFailure(t, service.svcCtx.DB, "page_proposals")

	_, err := service.CreateSource(openAPITestContext(), &OpenAPISourceCreateRequest{
		Spec: coverageFPlayerListSpec(t),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "rebuild unbound page proposals")
}

// UpdateSource: creating the new contract (player.get) in the finish pipeline
// triggers a proposal rebuild failure — the error surfaces from
// finishUploadPipeline as an overall update failure.
func TestUpdateSourceFinishPipelineProposalRebuildFailure(t *testing.T) {
	service := newCoverageFService(t)
	ctx := openAPITestContext()
	created, err := service.CreateSource(ctx, &OpenAPISourceCreateRequest{Spec: coverageFPlayerListSpec(t)})
	require.NoError(t, err)

	injectCoverageFCreateFailure(t, service.svcCtx.DB, "page_proposals")
	_, err = service.UpdateSource(ctx, &OpenAPISourceUpdateRequest{
		SourceID: created.Source.SourceID,
		Spec:     coverageFTwoOpsSpec(t),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "rebuild unbound page proposals")
}

// CreateSource: unbound contract persistence failure (injected error on
// function_contracts writes) — the error is wrapped per operation and returned,
// and the transaction rolls back.
func TestCreateSourceUnboundContractWriteFailure(t *testing.T) {
	service := newCoverageFService(t)
	injectCoverageFCreateFailure(t, service.svcCtx.DB, "function_contracts")

	_, err := service.CreateSource(openAPITestContext(), &OpenAPISourceCreateRequest{
		Spec: coverageFPlayerListSpec(t),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create unbound contract for operation player.list")

	// Transaction rollback: the source row was not persisted.
	_, err = service.svcCtx.OpenAPISourceModel.FindByScopeAndSourceID(openAPITestContext(), "demo-game", "development", "")
	assert.Error(t, err)
}

// CreateBinding: delete failure while cleaning up superseded unbound contracts
// for a differently-named binding fails the whole binding (transaction rollback;
// the error exit of removeSupersededUnboundContract).
func TestCreateBindingSupersededRemovalWriteFailure(t *testing.T) {
	service := newCoverageFService(t)
	// Binding target: a runtime function whose name differs from the
	// operationId (player.list).
	require.NoError(t, service.svcCtx.RegistryStore.UpsertAgent(&registry.AgentSession{
		AgentID:  "agent-players",
		GameID:   "demo-game",
		Env:      "development",
		LastSeen: time.Now(),
		Functions: map[string]registry.FunctionMeta{
			"players.player.list": {Enabled: true, Version: "1.0.0"},
		},
	}))
	ctx := openAPITestContext()
	created, err := service.CreateSource(ctx, &OpenAPISourceCreateRequest{Spec: coverageFPlayerListSpec(t)})
	require.NoError(t, err)

	injectCoverageFWriteFailure(t, service.svcCtx.DB, "function_contracts")
	_, err = service.CreateBinding(ctx, &OpenAPISourceBindingCreateRequest{
		SourceID:    created.Source.SourceID,
		OperationID: "player.list",
		Kind:        "provider",
		FunctionID:  "players.player.list",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "remove superseded unbound contract player.list")
}

// UpdateSource replay: the operation has been superseded by a hand-written
// provider binding; delete failure while the replay cleans up the superseded
// unbound contract fails the whole update (the error exit of upload replay
// cleanup).
func TestUpdateSourceReplaySupersededRemovalWriteFailure(t *testing.T) {
	service := newCoverageFService(t)
	ctx := openAPITestContext()
	created, err := service.CreateSource(ctx, &OpenAPISourceCreateRequest{Spec: coverageFPlayerListSpec(t)})
	require.NoError(t, err)

	// Insert a provider binding row manually (bypassing CreateBinding's
	// immediate cleanup) so the replay takes the boundOperations supersession
	// path.
	require.NoError(t, service.svcCtx.OpenAPISourceBindingModel.Upsert(ctx, &model.OpenAPISourceBinding{
		GameID:      "demo-game",
		Env:         "development",
		SourceID:    created.Source.SourceID,
		BindingID:   "b-replay",
		OperationID: "player.list",
		Kind:        "provider",
		FunctionID:  "players.player.list",
	}))

	injectCoverageFWriteFailure(t, service.svcCtx.DB, "function_contracts")
	_, err = service.UpdateSource(ctx, &OpenAPISourceUpdateRequest{
		SourceID: created.Source.SourceID,
		Spec:     coverageFPlayerListSpec(t),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "remove superseded unbound contract player.list")
}

// The "non-openapi source is kept" branch of removeSupersededUnboundContract:
// once the unbound contract's source is changed to sdk, it is not deleted even
// if the same-named function has been superseded by a provider binding.
// Called directly as a unit test — in the end-to-end UpdateSource replay, the
// in-transaction contract rebuild chain changes the source back to openapi,
// masking the actual flow through this branch.
func TestRemoveSupersededUnboundContractKeepsNonOpenAPISource(t *testing.T) {
	service := newCoverageFService(t)
	ctx := openAPITestContext()
	_, err := service.CreateSource(ctx, &OpenAPISourceCreateRequest{Spec: coverageFPlayerListSpec(t)})
	require.NoError(t, err)

	// Change the unbound contract's source to sdk — the "unbound with openapi
	// source" cleanup predicate no longer holds.
	require.NoError(t, service.svcCtx.DB.Model(&model.FunctionContract{}).
		Where("game_id = ? AND env = ? AND function_id = ?", "demo-game", "development", "player.list").
		Update("source", "sdk").Error)

	contractService := dashboardservice.NewContractService(service.svcCtx.DB)
	require.NoError(t, service.removeSupersededUnboundContract(ctx, contractService, "demo-game", "development", "player.list"))

	contract, err := model.NewFunctionContractModel(service.svcCtx.DB).
		FindByScopeAndFunctionID(ctx, "demo-game", "development", "player.list")
	require.NoError(t, err, "sdk 来源契约不应被清理")
	assert.Equal(t, "sdk", contract.Source)
}

// The "contract absent is a no-op" branch of removeSupersededUnboundContract
// (a query miss means there is nothing to do).
func TestRemoveSupersededUnboundContractNoopWhenAbsent(t *testing.T) {
	service := newCoverageFService(t)
	contractService := dashboardservice.NewContractService(service.svcCtx.DB)
	require.NoError(t, service.removeSupersededUnboundContract(
		openAPITestContext(), contractService, "demo-game", "development", "ghost.fn"))
}

// CreateBinding: template regenerator failure only warns and does not block
// (post-commit closing semantics).
func TestCreateBindingTemplateRegenFailureWarns(t *testing.T) {
	service := newCoverageFService(t)
	dashboardservice.SetContractTemplateRegenerator(func(ctx context.Context, gameID, env string) error {
		return errors.New("coverageF injected regen failure")
	})
	t.Cleanup(func() { dashboardservice.SetContractTemplateRegenerator(nil) })

	ctx := openAPITestContext()
	created, err := service.CreateSource(ctx, &OpenAPISourceCreateRequest{Spec: coverageFPlayerListSpec(t)})
	require.NoError(t, err)

	binding, err := service.CreateBinding(ctx, &OpenAPISourceBindingCreateRequest{
		SourceID:    created.Source.SourceID,
		OperationID: "player.list",
		Kind:        "provider",
		FunctionID:  "player.list",
	})
	require.NoError(t, err, "模板重建失败不应阻断绑定成功路径")
	assert.Equal(t, "player.list", binding.Binding.BindingID)
}

// DeleteBinding: template regenerator failure only warns and does not block
// (post-commit closing semantics).
func TestDeleteBindingTemplateRegenFailureWarns(t *testing.T) {
	service := newCoverageFService(t)
	ctx := openAPITestContext()
	created, err := service.CreateSource(ctx, &OpenAPISourceCreateRequest{Spec: coverageFPlayerListSpec(t)})
	require.NoError(t, err)
	binding, err := service.CreateBinding(ctx, &OpenAPISourceBindingCreateRequest{
		SourceID:    created.Source.SourceID,
		OperationID: "player.list",
		Kind:        "provider",
		FunctionID:  "player.list",
	})
	require.NoError(t, err)

	dashboardservice.SetContractTemplateRegenerator(func(ctx context.Context, gameID, env string) error {
		return errors.New("coverageF injected regen failure")
	})
	t.Cleanup(func() { dashboardservice.SetContractTemplateRegenerator(nil) })

	deleted, err := service.DeleteBinding(ctx, &OpenAPISourceBindingDeleteRequest{
		SourceID:  created.Source.SourceID,
		BindingID: binding.Binding.BindingID,
	})
	require.NoError(t, err, "模板重建失败不应阻断解绑成功路径")
	assert.Equal(t, binding.Binding.BindingID, deleted.Binding.BindingID)
}

// RuntimeSources: two provider sessions in the same scope are output sorted
// by ProviderID.
func TestRuntimeSourcesSortsMultipleProviders(t *testing.T) {
	service, ctx := setupOpenAPITestServiceWithPermissions(t, "openapi_sources:read")
	store := service.svcCtx.RegistryStore
	now := time.Now()
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID:  "agent-zulu",
		GameID:   "demo-game",
		Env:      "development",
		LastSeen: now,
		Providers: []registry.ProviderSession{{
			ProviderID:  "provider:zulu",
			Version:     "openapi-zulu",
			FunctionIDs: []string{"players.player.list"},
		}},
	}))
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID:  "agent-alpha",
		GameID:   "demo-game",
		Env:      "development",
		LastSeen: now,
		Providers: []registry.ProviderSession{{
			ProviderID:  "provider:alpha",
			Version:     "openapi-alpha",
			FunctionIDs: []string{"players.player.get"},
		}},
	}))

	resp, err := service.RuntimeSources(ctx, &RuntimeSourcesListRequest{})
	require.NoError(t, err)
	require.Len(t, resp.Items, 2)
	assert.Equal(t, "provider:alpha", resp.Items[0].ProviderID, "按 ProviderID 稳定排序")
	assert.Equal(t, "provider:zulu", resp.Items[1].ProviderID)
	assert.Equal(t, 2, resp.Total)
}

// The blank operationId continue in createUnboundContractsForSource: on the
// production path all operations come out of extractSourceOperations (a blank
// ID rejects the whole source at extraction time), but the function itself
// makes no such assumption about its input — this direct test passes a blank
// operationId element to verify it is silently skipped without affecting
// normal contract creation for later operations.
// (The "fn-" prefix branch of unboundFunctionID remains the only exemption,
// see docs/development/coverage-exemptions.md: Trim's cutset is exactly the
// set of all non-alphanumeric members of the character set, so the first
// character of any non-empty result is always in [a-z0-9].)
func TestCreateUnboundContractsForSourceSkipsBlankOperationID(t *testing.T) {
	service := newCoverageFService(t)
	source := &model.OpenAPISource{SpecJSON: string(coverageFPlayerListSpec(t))}
	ctx := openAPITestContext()

	created, err := service.createUnboundContractsForSource(ctx, "demo-game", "development", source,
		[]OpenAPISourceOperation{
			{OperationID: "   ", Method: "get", Path: "/players"},
			{OperationID: "player.list", Method: "get", Path: "/players"},
			// No matching definition in the spec and a path of all slashes:
			// DeriveFunctionID normalizes to an empty string — the defensive
			// continue for functionID == "".
			{OperationID: "ghost.op", Method: "get", Path: "///"},
		}, nil)
	require.NoError(t, err)
	require.Len(t, created, 1, "空白 operationId 与空派生 ID 应被跳过，不产生契约")
	assert.Equal(t, "player.list", created[0].ID)
}
