package service

import (
	"context"
	"errors"
	"testing"

	componentapi "github.com/cuihairu/croupier/internal/api/component"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// withTestTemplateRegen injects the real component module closure (equivalent to
// the routes.go wiring) and restores the uninjected state after the test (package-level singleton, avoid polluting other cases).
func withTestTemplateRegen(t *testing.T, db *gorm.DB) (*model.ComponentTemplateModel, *int) {
	t.Helper()
	tplModel := model.NewComponentTemplateModel(db)
	contractModel := model.NewFunctionContractModel(db)
	compHandler := componentapi.NewHandler(tplModel, contractModel)
	calls := 0
	SetContractTemplateRegenerator(func(ctx context.Context, gameID, env string) error {
		calls++
		contracts, err := contractModel.ListByScope(ctx, gameID, env)
		if err != nil {
			return err
		}
		return compHandler.RegenerateFromContracts(ctx, contracts)
	})
	t.Cleanup(func() { SetContractTemplateRegenerator(nil) })
	return tplModel, &calls
}

func t2ContractInput(id string) spec.FunctionContractInput {
	return spec.FunctionContractInput{
		ID: id, Resource: "player", Capability: "item_query", Execution: "sync", Enabled: true,
		InputSchema:  `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`,
		OutputSchema: `{"type":"object","properties":{"player":{"type":"object"}}}`,
	}
}

// Contract rebuild no longer triggers template regeneration inline (writing the
// global template table inside a transaction self-deadlocks with the transaction
// write lock on file-based sqlite; the consolidation moved to RegenerateContractTemplates
// after each transaction boundary commit — see registry store_template_regen_test.go).
func TestContractRebuildDoesNotRegenTemplatesInline(t *testing.T) {
	db := setupTestDBFileV9(t)
	require.NoError(t, db.AutoMigrate(&model.ComponentTemplate{}))
	_, calls := withTestTemplateRegen(t, db)

	svc := NewContractService(db)
	require.NoError(t, svc.RebuildContractFromFunctionMeta(context.Background(), "g-t2", "e-t2", "agent-1", t2ContractInput("player.get")))
	assert.Equal(t, 0, *calls, "契约落库不应内联触发模板重建（由事务边界提交后收口）")
}

// T2 acceptance: single consolidation after commit — RegenerateContractTemplates
// pulls the current scope's contracts and rebuilds fully; builtin templates are auto-generated (no manual regenerate endpoint needed).
func TestRegenerateContractTemplatesBuildsTemplates(t *testing.T) {
	db := setupTestDBFileV9(t)
	require.NoError(t, db.AutoMigrate(&model.ComponentTemplate{}))
	tplModel, calls := withTestTemplateRegen(t, db)
	ctx := context.Background()
	svc := NewContractService(db)

	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g-t2", "e-t2", "agent-1", t2ContractInput("player.get")))
	require.NoError(t, svc.RegenerateContractTemplates(ctx, "g-t2", "e-t2"))
	assert.Equal(t, 1, *calls, "收口入口应触发一次模板重建")

	tpl, err := tplModel.FindByKey(ctx, "fn--player.get")
	require.NoError(t, err, "单函数 builtin 模板应自动生成")
	assert.True(t, tpl.Builtin)
}

// When not injected (unit tests / trimmed deployments), the consolidation entry is a no-op returning nil, no panic.
func TestRegenerateContractTemplatesNoopWithoutInjector(t *testing.T) {
	SetContractTemplateRegenerator(nil)
	assert.NoError(t, RegenerateContractTemplates(context.Background(), "g", "e"))
	assert.NoError(t, NewContractService(nil).RegenerateContractTemplates(context.Background(), "g", "e"))
}

// A consolidation failure returns the error to the caller (registration/binding boundaries only warn without rollback per T2 semantics).
func TestRegenerateContractTemplatesReturnsClosureError(t *testing.T) {
	SetContractTemplateRegenerator(func(ctx context.Context, gameID, env string) error {
		return errors.New("regen boom")
	})
	t.Cleanup(func() { SetContractTemplateRegenerator(nil) })

	err := RegenerateContractTemplates(context.Background(), "g-t2", "e-t2")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "regen boom")
}
