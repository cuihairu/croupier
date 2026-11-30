package versioning

// Design-debt regression tests: contractsForPage used to continue past any
// contract query error inside its loop, so a contract table failure was
// silently swallowed into "no contracts" and always returned a nil error,
// turning the callers' error checks (GetChangeChain /
// functionSpecsByID / regenerateStandaloneProposal) into dead code.
// Decided fix: ErrRecordNotFound is treated as the normal business state of a
// missing contract and skipped; other errors are wrapped as "load contract %s"
// and propagated.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// When a contract query errors (non-NotFound; a table failure is injected here
// via DropTable), the error must propagate, and the message must point at the
// specific functionID.
func TestContractsForPage_QueryErrorPropagates(t *testing.T) {
	db := setupTestDB(t)
	svc := NewService(db)
	require.NoError(t, db.Migrator().DropTable("function_contracts"))

	pageSpec := spec.PageSpec{
		Bindings: []spec.PageFunctionBinding{
			{ID: "b1", FunctionID: "fn1"},
		},
	}
	contracts, err := svc.contractsForPage(context.Background(), "game1", "prod", pageSpec)
	require.Error(t, err)
	assert.Nil(t, contracts)
	assert.Contains(t, err.Error(), "load contract fn1")
	assert.NotContains(t, strings.ToLower(err.Error()), "not found", "表故障不得被误判为契约缺失")
}

// A missing contract (gorm.ErrRecordNotFound) is a normal business state: skip
// that binding without an error.
func TestContractsForPage_NotFoundSkipsSilently(t *testing.T) {
	db := setupTestDB(t)
	svc := NewService(db)

	pageSpec := spec.PageSpec{
		Bindings: []spec.PageFunctionBinding{
			{ID: "b1", FunctionID: "nonexistent"},
		},
	}
	contracts, err := svc.contractsForPage(context.Background(), "game1", "prod", pageSpec)
	require.NoError(t, err)
	assert.Empty(t, contracts)
}

// GetChangeChain: the page exists but the contract table is broken ->
// "list contracts" is wrapped and propagated; it must not silently return an
// empty chain (otherwise the table failure is masked as "no function changes").
func TestGetChangeChain_ContractQueryErrorPropagates(t *testing.T) {
	db := setupTestDB(t)
	svc := NewService(db)

	page := spec.PageSpec{
		PageKey: "operation--player.ban",
		Type:    spec.PageTypeOperation,
		Bindings: []spec.PageFunctionBinding{
			{ID: "run", FunctionID: "player.ban", Usage: spec.BindingUsageAction},
		},
	}
	require.NoError(t, createVersioningTestPage(db, "demo-game", "development", page))
	// GetChangeChain queries the page first, then contracts; the page table is kept
	// and only the contract table is broken.
	require.NoError(t, db.Migrator().DropTable("function_contracts"))

	chain, err := svc.GetChangeChain(context.Background(), &GetChangeChainRequest{
		GameID:  "demo-game",
		Env:     "development",
		PageKey: page.PageKey,
	})
	require.Error(t, err)
	assert.Nil(t, chain)
	assert.Contains(t, err.Error(), "list contracts")
	assert.Contains(t, err.Error(), "load contract player.ban")
}

// functionSpecsByID: the error from contractsForPage propagates verbatim to the caller.
func TestFunctionSpecsByID_ContractQueryErrorPropagates(t *testing.T) {
	db := setupTestDB(t)
	svc := NewService(db)
	require.NoError(t, db.Migrator().DropTable("function_contracts"))

	pageSpec := spec.PageSpec{
		Bindings: []spec.PageFunctionBinding{
			{ID: "b1", FunctionID: "fn1"},
		},
	}
	specs, err := svc.functionSpecsByID(context.Background(), "game1", "prod", pageSpec)
	require.Error(t, err)
	assert.Nil(t, specs)
	assert.Contains(t, err.Error(), "load contract fn1")
}

// regenerateStandaloneProposal: after the main contract query succeeds, a
// contract query failure inside functionSpecsByID must abort regeneration -
// inject a targeted error keyed on functionID via Before("gorm:query"), so the
// main contract (player.ban) stays queryable while the secondary binding
// (boom-fn) fails.
func TestRegenerateStandaloneProposal_ContractQueryErrorAborts(t *testing.T) {
	db := setupTestDB(t)
	svc := NewService(db)
	ctx := context.Background()

	require.NoError(t, model.NewFunctionContractModel(db).UpsertContract(ctx, &model.FunctionContract{
		GameID:      "demo-game",
		Env:         "development",
		FunctionID:  "player.ban",
		Version:     "1.0.0",
		Enabled:     true,
		ResourceKey: "player",
		Capability:  dbenum.CapabilityAction,
		UpdatedAt:   time.Now(),
	}))
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:contract_boom", func(tx *gorm.DB) {
		if tx.Statement == nil || tx.Statement.Table != "function_contracts" {
			return
		}
		// Statement.Vars is only populated at the BuildQuerySQL stage of gorm:query,
		// so an After hook must be used to override the error keyed on the params
		// (at the Before stage Vars is always empty).
		for _, v := range tx.Statement.Vars {
			if s, ok := v.(string); ok && s == "boom-fn" {
				tx.Error = errors.New("injected contract query failure")
				return
			}
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Query().Remove("test:contract_boom") })

	pageSpec := spec.PageSpec{
		PageKey: "operation--player.ban",
		Type:    spec.PageTypeOperation,
		Bindings: []spec.PageFunctionBinding{
			{ID: "run", FunctionID: "player.ban", Usage: spec.BindingUsageAction},
			{ID: "row", FunctionID: "boom-fn", Usage: spec.BindingUsageQuery},
		},
	}
	err := svc.regenerateStandaloneProposal(ctx, "demo-game", "development", pageSpec, &model.PageSpec{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "injected contract query failure")
}
