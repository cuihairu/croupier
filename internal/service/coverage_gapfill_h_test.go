package service

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// AcceptProposal: the draft persistence (the page_specs write) is blocked by a
// trigger -> the "create page draft from proposal" error branch.
func TestAcceptProposal_DraftUpsertBlockedV9H(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := newPublishAuthorizedContext(t, db, "gapfill_publisher")
	svc := NewProposalService(db)
	svc.SetProposalDraftPublisher(acceptAndPublishFallback{db: db})

	require.NoError(t, db.Create(&model.FunctionContract{
		GameID: "demo-game", Env: "development", FunctionID: "player.query", Enabled: true, Version: "1.0.0",
	}).Error)

	proposal, err := buildOperationProposal("op--upsert-blocked", "player.query", nil)
	require.NoError(t, err)
	require.NoError(t, svc.proposalModel.UpsertProposal(ctx, proposal))

	// Block only the page_specs writes: the proposal snapshot (page_proposal_versions)
	// stays writable, so the failure lands precisely on pageModel.Upsert.
	abortWritesV9(t, db, &model.PageSpec{}, "INSERT", "UPDATE")

	_, err = svc.AcceptProposal(ctx, "demo-game", "development", proposal.ProposalKey)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create page draft from proposal")
}

// AcceptAndPublishProposal: normalization and the snapshot contract share a
// TRIM-exact query, so a contract with a whitespace-padded function_id can hit the
// same row and no longer fails due to read/write normalization drift.
func TestAcceptAndPublish_BuildBindingContractsMissV9H(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := newPublishAuthorizedContext(t, db, "gapfill_contract_publisher")
	svc := NewProposalService(db)
	svc.SetProposalDraftPublisher(acceptAndPublishFallback{db: db})

	require.NoError(t, db.Create(&model.FunctionContract{
		GameID: "demo-game", Env: "development", FunctionID: " player.query", Enabled: true, Version: "1.0.0",
	}).Error)

	proposal, err := buildOperationProposal("op--ws-fid", "player.query", nil)
	require.NoError(t, err)
	require.NoError(t, svc.proposalModel.UpsertProposal(ctx, proposal))

	_, err = svc.AcceptAndPublishProposal(ctx, "demo-game", "development", proposal.ProposalKey)
	require.NoError(t, err)
}

// CreateCompositeProposal: a panic is explicitly converted into an error via
// recover (a nil proposalModel triggers a deterministic nil pointer, verifying that
// the defer recover does not let a 500 empty response escape).
func TestCreateCompositeProposal_PanicRecoveredV9H(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()

	require.NoError(t, db.Create(&model.FunctionContract{
		GameID: "demo-game", Env: "development", FunctionID: "player.list", Enabled: true, Version: "1.0.0",
		Capability: dbenum.CapabilityCollectionQuery,
	}).Error)

	// proposalModel set to nil: after the generation chain completes, the first
	// proposalModel call in upsertGeneratedProposal panics with a nil pointer and is
	// caught by the recover at the top of the function.
	svc := NewContractService(db)
	svc.proposalModel = nil

	_, err := svc.CreateCompositeProposal(ctx, "demo-game", "development", "composite--panic", []CompositeSectionRequest{
		{Key: "s1", FunctionID: "player.list", View: "table"},
		{Key: "s2", FunctionID: "player.list", View: "fields"},
	}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "internal error creating composite page")
}
