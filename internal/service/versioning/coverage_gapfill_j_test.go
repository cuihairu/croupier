package versioning

// Coverage gap-fill: only targets reachable branches in service.go that are
// not yet covered. Does not modify product code or existing tests.

import (
	"context"
	"errors"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Only intercepts the Row chain (gorm Scan): Find (Query chain) passes.
func injectVersioningFailRowOnly(db *gorm.DB, table string) (remove func()) {
	name := "zz.failrow." + table
	fail := func(tx *gorm.DB) {
		if versioningMatchTable(tx, table) {
			_ = tx.AddError(errors.New("injected row failure for " + table))
		}
	}
	_ = db.Callback().Row().Before("gorm:row").Register(name, fail)
	return func() {
		_ = db.Callback().Row().Remove(name)
	}
}

func injectVersioningFailWrite(db *gorm.DB, table string) (remove func()) {
	name := "zz.failw." + table
	fail := func(tx *gorm.DB) {
		if versioningMatchTable(tx, table) {
			_ = tx.AddError(errors.New("injected write failure for " + table))
		}
	}
	_ = db.Callback().Create().Before("gorm:create").Register(name, fail)
	_ = db.Callback().Update().Before("gorm:update").Register(name, fail)
	return func() {
		_ = db.Callback().Create().Remove(name)
		_ = db.Callback().Update().Remove(name)
	}
}

func versioningMatchTable(tx *gorm.DB, table string) bool {
	if tx.Statement == nil {
		return false
	}
	if tx.Statement.Table == "" && tx.Statement.Model != nil {
		_ = tx.Statement.Parse(tx.Statement.Model)
	}
	return tx.Statement.Table == table
}

// The historical unreachable argument (L130/L670/L731, contractsForPage error
// propagation) is now obsolete and fixed: contractsForPage originally continued
// past any error from FindByScopeAndFunctionID, so the error on the only return
// path was always nil. The design debt has been decided to be fixed - missing
// contract (ErrRecordNotFound) is still skipped, other errors are wrapped as
// "load contract %s" and propagated, and the error-wrapping branches in
// GetChangeChain / functionSpecsByID / regenerateStandaloneProposal are now
// reachable (see contracts_load_error_test.go).
// L700 (empty proposalKey) is likewise unreachable: mainContract is found via
// a non-empty functionID, and proposalKeyForPage always returns a non-empty key
// for a non-empty functionID.

// L739: json.Marshal(PageSpec) fails inside upsertGeneratedProposal
// (generated.PageSpec carries an invalid JSONSchema RawMessage).
func TestUpsertGeneratedProposal_MarshalError(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewService(db)

	generated := spec.GeneratedPageSpec{
		PageSpec: spec.PageSpec{
			PageKey: "operation--bad",
			Type:    spec.PageTypeOperation,
			Operation: &spec.OperationPageSpec{
				Form: &spec.FormPresentationSpec{JSONSchema: spec.JSONSchema(`{invalid`)},
			},
		},
	}
	err := svc.upsertGeneratedProposal(ctx, "demo-game", "development", "operation--bad", nil, generated)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "marshal generated page spec")
}

// L784: json.Marshal(proposal) fails inside createProposalVersionSnapshot
// (the persisted proposal's PageSpec is an invalid JSON RawMessage).
func TestCreateProposalVersionSnapshot_MarshalError(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	proposal := &model.PageProposal{
		GameID: "demo-game", Env: "development",
		ProposalKey: "operation:bad", PageKey: "operation--bad",
		PageType: "operation", Quality: "basic",
		Status:   dbenum.ProposalStatusPending,
		PageSpec: model.JSON(`not-json`),
	}
	require.NoError(t, model.NewPageProposalModel(db).UpsertProposal(ctx, proposal))

	_, err := createProposalVersionSnapshot(ctx, model.NewPageProposalVersionModel(db), proposal, "boom", "tester")
	require.Error(t, err)
}

// L795: CreateVersion fails inside createProposalVersionSnapshot.
func TestCreateProposalVersionSnapshot_CreateError(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	proposal := &model.PageProposal{
		GameID: "demo-game", Env: "development",
		ProposalKey: "operation:err", PageKey: "operation--err",
		PageType: "operation", Quality: "basic",
		Status:   dbenum.ProposalStatusPending,
		PageSpec: jsonValue(spec.PageSpec{PageKey: "operation--err"}),
	}
	require.NoError(t, model.NewPageProposalModel(db).UpsertProposal(ctx, proposal))

	remove := injectVersioningFailWrite(db, "page_proposal_versions")
	defer remove()
	_, err := createProposalVersionSnapshot(ctx, model.NewPageProposalVersionModel(db), proposal, "boom", "tester")
	require.Error(t, err)
}

// L1581: GetNextVersion (page_versions) fails inside the RollbackDraft transaction.
func TestRollbackDraft_NextVersionError(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := NewService(db)

	page := spec.PageSpec{
		PageKey:     "resource--player",
		Type:        spec.PageTypeResource,
		ResourceKey: "player",
		Title:       spec.LocalizedText{"zh-CN": "玩家"},
		Category:    spec.PageCategorySpec{Key: "player"},
		Bindings: []spec.PageFunctionBinding{{
			ID: "query", FunctionID: "player.list", Usage: spec.BindingUsageQuery,
			Execution: spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
		}},
	}
	require.NoError(t, createVersioningTestPage(db, "demo-game", "development", page))
	require.NoError(t, createVersioningTestPageVersion(db, "demo-game", "development", page, 3, "v3"))

	// findPageVersion goes through Find (Query chain) and passes; GetNextVersion inside
	// the transaction goes through Scan (Row chain) and is intercepted.
	remove := injectVersioningFailRowOnly(db, "page_versions")
	defer remove()
	_, err := svc.RollbackDraft(ctx, &RollbackRequest{
		GameID: "demo-game", Env: "development", PageKey: "resource--player",
		Version: 3, ExpectedDraftRevision: 1,
	})
	require.Error(t, err)
}
