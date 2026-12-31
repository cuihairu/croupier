package service

// This file adds coverage for reachable branches not yet covered by
// contract_history.go / contract_service.go: B2 version history write-path
// guards and serialization failures; error aggregation of each derived action
// after real deletion in the removal-grace sweep (FinalizeExpiredContract
// Removals); template regeneration dedup; and more. Tests only, no product code changes. All fault injection is deterministic: gorm callbacks (errors injected at the Before phase keyed by table name/Dest shape) and sqlite triggers (RAISE ABORT / RAISE IGNORE); no timing dependence.

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/testdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// setupCoverageEDB: file-based sqlite + full model set (including
// function_contract_versions): trigger-based cases require the connection pool to share one physical database (":memory:" gives each connection its own database and fails randomly);
// AppendVersion for removal history depends on the version table existing -- the success path must not be masked by silent degradation.
func setupCoverageEDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/cov_e.db"), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, db.AutoMigrate(
		&model.FunctionContract{},
		&model.FunctionContractVersion{},
		&model.ResourceCapability{},
		&model.CapabilitySemantics{},
		&model.CapabilitySemanticVersion{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.BlockedProposalIssue{},
		&model.PageSpec{},
		&model.PublishedPageSpec{},
		&model.PageVersion{},
		&model.TermDictionary{},
		&model.Alert{},
	))
	return db
}

// covEValidSchema is a valid input schema (the snapshot can serialize normally).
const covEValidSchema = `{"type":"object","properties":{"id":{"type":"string"}}}`

// covESeedPendingContract inserts a pending contract already past its grace window directly: it bypasses the registration chain,
// controls removal_pending_at precisely (a fixed past moment, with no dependence on clock movement between MarkRemovalPending and
// the sweep call) and the schema shape; the sweep chain only consumes row state.
func covESeedPendingContract(t *testing.T, db *gorm.DB, gameID, env, functionID, resourceKey string, pendingAge time.Duration, inputSchema string) {
	t.Helper()
	pending := time.Now().Add(-pendingAge)
	require.NoError(t, db.Create(&model.FunctionContract{
		GameID:           gameID,
		Env:              env,
		FunctionID:       functionID,
		ResourceKey:      resourceKey,
		InputSchema:      model.JSON(inputSchema),
		RemovalPendingAt: &pending,
	}).Error)
}

// covEInjectQueryFail makes only the given table's SELECTs fail (Query/Row chains) while writes pass through:
// it separates "early read succeeds, later read fails" branches (failing every table would blow up the early query first).
func covEInjectQueryFail(db *gorm.DB, table string) (remove func()) {
	name := "test.cov_e.failquery." + table
	fail := func(tx *gorm.DB) {
		if matchTable(tx, table) {
			_ = tx.AddError(errors.New("injected query failure for " + table))
		}
	}
	_ = db.Callback().Query().Before("gorm:query").Register(name, fail)
	_ = db.Callback().Row().Before("gorm:row").Register(name, fail)
	return func() {
		_ = db.Callback().Query().Remove(name)
		_ = db.Callback().Row().Remove(name)
	}
}

// ---------------------------------------------------------------------------
// contract_history.go
// ---------------------------------------------------------------------------

// contractContentChanged: when the existing row is soft-deleted (deleted_at non-zero), treat it as a content change --
// re-registration semantics are revival, so history must be written (the same criterion as UpsertContract's
// Unscoped hit on a soft-deleted row).
func TestCoverageE_ContractContentChangedSoftDeletedExisting(t *testing.T) {
	existing := &model.FunctionContract{Model: gorm.Model{
		DeletedAt: gorm.DeletedAt{Time: time.Now(), Valid: true},
	}}
	assert.True(t, contractContentChanged(existing, &model.FunctionContract{}))
	assert.True(t, contractContentChanged(nil, &model.FunctionContract{}), "无既有行恒为变化")
}

// appendContractVersion: no-op when the version model is not injected (trimmed construction) -- history is derived
// audit data; a missing table/model must not block the registration main flow.
func TestCoverageE_AppendContractVersionNilModelGuard(t *testing.T) {
	s := &ContractService{}
	require.NoError(t, s.appendContractVersion(context.Background(), nil, &model.FunctionContract{FunctionID: "fn"}, nil))
	require.NoError(t, s.appendContractVersion(context.Background(), nil, nil, nil))
}

// appendContractVersion: snapshot serialization failure must hand the error back to the caller (the caller degrades it
// to a warning). Reachable construction: write invalid JSON text into the InputSchema column -- normalizeJSONSchema
// passes it through as-is and spec.JSONSchema.MarshalJSON returns it as-is, so encoding/json's compact
// validation fails and json.Marshal errors out.
func TestCoverageE_AppendContractVersionMarshalFailure(t *testing.T) {
	db := setupCoverageEDB(t)
	svc := NewContractService(db)
	err := svc.appendContractVersion(context.Background(), nil, &model.FunctionContract{
		GameID: "g-e", Env: "e-e", FunctionID: "fn.bad-schema",
		InputSchema: model.JSON(`{"type":"object"`), // invalid JSON, truncated
	}, nil)
	require.Error(t, err)
}

// appendRemovedContractVersion: nil guard + the same serialization failure branch.
func TestCoverageE_AppendRemovedContractVersionBranches(t *testing.T) {
	s := &ContractService{}
	require.NoError(t, s.appendRemovedContractVersion(context.Background(), &model.FunctionContract{FunctionID: "fn"}))

	db := setupCoverageEDB(t)
	svc := NewContractService(db)
	err := svc.appendRemovedContractVersion(context.Background(), &model.FunctionContract{
		GameID: "g-e", Env: "e-e", FunctionID: "fn.bad-schema",
		OutputSchema: model.JSON(`{"type":`), // invalid JSON
	})
	require.Error(t, err)
}

// ---------------------------------------------------------------------------
// contract_service.go: registration / backfill / audit
// ---------------------------------------------------------------------------

// CreateUnboundContract: when a contract already exists for the same (game_id, env, function_id), return (false, nil)
// idempotently -- an operation whose bound contract already exists is not degraded by a duplicate upload.
func TestCoverageE_CreateUnboundContractIdempotentWhenExists(t *testing.T) {
	db := setupCoverageEDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	created, err := svc.CreateUnboundContract(ctx, "g-e", "e-e", "openapi", unboundMaterialInput("player.get"))
	require.NoError(t, err)
	assert.True(t, created, "首传新建 unbound 契约")

	created, err = svc.CreateUnboundContract(ctx, "g-e", "e-e", "openapi", unboundMaterialInput("player.get"))
	require.NoError(t, err)
	assert.False(t, created, "重复上传幂等：已存在即不重建")
}

// rebuildContract: when executionState is passed empty (legacy call shape), normalize to bound before persisting
// -- aligned with UpsertContract's internal normalization; otherwise zero-value rows never compare equal in the
// semantic comparison and the "skip write when content unchanged" shortcut breaks.
func TestCoverageE_RebuildContractBlankExecutionStateNormalized(t *testing.T) {
	db := setupCoverageEDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	require.NoError(t, svc.rebuildContract(ctx, "g-e", "e-e", "sdk", sdkRegistrationInput("fn.blank-state"), spec.ExecutionState("")))

	stored, err := model.NewFunctionContractModel(db).FindByScopeAndFunctionID(ctx, "g-e", "e-e", "fn.blank-state")
	require.NoError(t, err)
	assert.Equal(t, string(spec.ExecutionStateBound), stored.ExecutionState)
}

// rebuildContract: failure to clear the grace marker only degrades to a warning and does not block registration
// (the next sweep may wrongly delete once at most, and this round's registration restores it). The error is
// injected precisely by Dest shape -- ClearRemovalPending's UpdateColumn statement Dest is a map containing the
// removal_pending_at key, while UpsertContract's Save statement Dest is a struct, so they do not interfere.
func TestCoverageE_RebuildContractClearRemovalPendingFailureIsDegraded(t *testing.T) {
	db := setupCoverageEDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g-e", "e-e", "sdk", sdkRegistrationInput("fn.grace")))
	require.NoError(t, svc.MarkContractRemovalPending(ctx, "g-e", "e-e", "fn.grace"))

	name := "test.cov_e.fail_clear_pending"
	_ = db.Callback().Update().Before("gorm:update").Register(name, func(tx *gorm.DB) {
		if !matchTable(tx, "function_contracts") {
			return
		}
		if dest, ok := tx.Statement.Dest.(map[string]interface{}); ok {
			if _, hit := dest["removal_pending_at"]; hit {
				_ = tx.AddError(errors.New("injected clear removal pending failure"))
			}
		}
	})
	defer func() { _ = db.Callback().Update().Remove(name) }()

	second := sdkRegistrationInput("fn.grace")
	second.Version = "2.0.0" // content change forces Save, bypassing the "no change, skip write" shortcut
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g-e", "e-e", "sdk", second),
		"清除 pending 失败不得把注册带崩")

	// The history chain is unaffected by the clear failure: created + updated, two rows.
	var versions int64
	require.NoError(t, db.Model(&model.FunctionContractVersion{}).
		Where("game_id = ? AND env = ? AND function_id = ?", "g-e", "e-e", "fn.grace").
		Count(&versions).Error)
	assert.Equal(t, int64(2), versions)
}

// backfillInputFromClassification: nil argument guards (defensive direct calls do not panic).
func TestCoverageE_BackfillInputFromClassificationNilGuards(t *testing.T) {
	backfillInputFromClassification(nil, &model.FunctionContract{ResourceKey: "player"})
	input := &spec.FunctionContractInput{}
	backfillInputFromClassification(input, nil)
	assert.Empty(t, input.Resource)
}

// covEFailingAuditStore always fails audit writes: it drives the auditSvc.Log
// error branch of logAutoBindingAudit (audit write failure only warns; the registration main flow is unaffected).
type covEFailingAuditStore struct {
	*audit.InMemoryAuditStore
}

func (s *covEFailingAuditStore) Create(*audit.AuditRecord) error {
	return errors.New("cov-e audit create failure")
}

func TestCoverageE_LogAutoBindingAuditFailureIsDegraded(t *testing.T) {
	db := setupCoverageEDB(t)
	svc := NewContractService(db).WithAuditService(
		audit.NewAuditService(&covEFailingAuditStore{audit.NewInMemoryAuditStore()}, nil))
	// Both the non-nil and nil previous shapes trigger once each; both only warn and never propagate.
	svc.logAutoBindingAudit(context.Background(), "g-e", "e-e", "sdk", "fn.x", &model.FunctionContract{Source: "openapi"})
	svc.logAutoBindingAudit(context.Background(), "g-e", "e-e", "sdk", "fn.x", nil)
}

// MarkContractRemovalPending: returns silently when the contract model is not injected (trimmed construction); a failed
// marking wraps and returns the error (sweep-chain and registration-chain callers rely on it to decide whether to retry).
func TestCoverageE_MarkContractRemovalPendingBranches(t *testing.T) {
	require.NoError(t, (&ContractService{}).MarkContractRemovalPending(context.Background(), "g", "e", "fn"))

	db := setupCoverageEDB(t)
	ctx := context.Background()
	svc := NewContractService(db)
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g-e", "e-e", "sdk", sdkRegistrationInput("fn.mark")))

	remove := injectWriteFailCallback(db, "function_contracts")
	defer remove()
	err := svc.MarkContractRemovalPending(ctx, "g-e", "e-e", "fn.mark")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "mark function contract")
}

// ---------------------------------------------------------------------------
// FinalizeExpiredContractRemovals: error aggregation branches of derived actions after real deletion
// ---------------------------------------------------------------------------

// Model not injected (trimmed construction): the whole sweep short-circuits and returns (0, nil).
func TestCoverageE_FinalizeNilContractModelGuard(t *testing.T) {
	finalized, err := (&ContractService{}).FinalizeExpiredContractRemovals(context.Background(), time.Minute)
	require.NoError(t, err)
	assert.Zero(t, finalized)
}

// Candidate listing failure: the whole round returns early with a wrapped error.
func TestCoverageE_FinalizeListExpiredPendingRemovalsFailure(t *testing.T) {
	db := setupCoverageEDB(t)
	svc := NewContractService(db)
	covESeedPendingContract(t, db, "g-e", "e-e", "fn.list-fail", "", time.Hour, covEValidSchema)

	remove := injectFailCallback(db, "function_contracts")
	defer remove()

	finalized, err := svc.FinalizeExpiredContractRemovals(context.Background(), 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "list expired pending removals")
	assert.Zero(t, finalized)
}

// Claim failure (DeleteIfRemovalPending errors) aggregates into the returned error while the remaining candidates
// continue: the control flow holds (this case has a single candidate and stops there). Contract deletion is a
// soft delete (UPDATE deleted_at), so a BEFORE UPDATE trigger intercepts exactly this "deletion" via non-null NEW.deleted_at.
func TestCoverageE_FinalizeClaimPendingRemovalFailureAggregated(t *testing.T) {
	db := setupCoverageEDB(t)
	svc := NewContractService(db)
	covESeedPendingContract(t, db, "g-e", "e-e", "fn.claim", "", time.Hour, covEValidSchema)

	require.NoError(t, db.Exec(`CREATE TRIGGER cov_e_abort_soft_delete BEFORE UPDATE ON function_contracts
		WHEN NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL
		BEGIN SELECT RAISE(ABORT, 'soft delete blocked'); END`).Error)

	finalized, err := svc.FinalizeExpiredContractRemovals(context.Background(), 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "claim pending removal")
	assert.Zero(t, finalized)
	// The row was not claimed by this instance: still findable and the pending marker remains.
	contract, findErr := model.NewFunctionContractModel(db).FindByScopeAndFunctionID(context.Background(), "g-e", "e-e", "fn.claim")
	require.NoError(t, findErr)
	require.NotNil(t, contract.RemovalPendingAt)
}

// DeleteIfRemovalPending hits 0 rows (another HA instance claimed first, or the contract was re-registered within the
// grace window): no error, no finalized count, no derived actions. RAISE(IGNORE) makes the soft-delete UPDATE skip the
// row -- the statement succeeds with changes=0, equivalent to the conditional delete missing.
func TestCoverageE_FinalizeClaimLostToConcurrentInstanceSkips(t *testing.T) {
	db := setupCoverageEDB(t)
	svc := NewContractService(db)
	covESeedPendingContract(t, db, "g-e", "e-e", "fn.lost", "", time.Hour, covEValidSchema)

	require.NoError(t, db.Exec(`CREATE TRIGGER cov_e_ignore_soft_delete BEFORE UPDATE ON function_contracts
		WHEN NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL
		BEGIN SELECT RAISE(IGNORE); END`).Error)

	finalized, err := svc.FinalizeExpiredContractRemovals(context.Background(), 0)
	require.NoError(t, err)
	assert.Zero(t, finalized, "认领未命中不计 finalized、不产生错误")
	_, findErr := model.NewFunctionContractModel(db).FindByScopeAndFunctionID(context.Background(), "g-e", "e-e", "fn.lost")
	require.NoError(t, findErr, "行仍在（未被本实例删除）")
}

// removed version history write failure: the real delete is not rolled back (finalized still counts 1); the error
// aggregates into the return. Reachable construction same as TestCoverageE_AppendContractVersionMarshalFailure --
// the schema column holds invalid JSON text, so snapshot serialization fails.
func TestCoverageE_FinalizeRemovedHistoryFailureAggregated(t *testing.T) {
	db := setupCoverageEDB(t)
	svc := NewContractService(db)
	covESeedPendingContract(t, db, "g-e", "e-e", "fn.bad-schema", "", time.Hour, `{"type":"object"`)

	finalized, err := svc.FinalizeExpiredContractRemovals(context.Background(), 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "removed history")
	assert.Equal(t, 1, finalized, "衍生动作失败不回退真删计数")
}

// standalone proposal removal failure: aggregated return. page_proposals' DeleteByScopeAndKey is an Unscoped hard
// delete -- seed the target row first, then block it with a BEFORE DELETE trigger (a DELETE hitting 0 rows does not
// fire row-level triggers, so the row must exist beforehand).
func TestCoverageE_FinalizeStandaloneProposalRemovalFailureAggregated(t *testing.T) {
	db := setupCoverageEDB(t)
	svc := NewContractService(db)
	covESeedPendingContract(t, db, "g-e", "e-e", "fn.standalone", "", time.Hour, covEValidSchema)
	require.NoError(t, db.Create(&model.PageProposal{
		GameID: "g-e", Env: "e-e", ProposalKey: "operation:fn.standalone", PageKey: "p-standalone",
	}).Error)
	require.NoError(t, db.Exec(`CREATE TRIGGER cov_e_abort_proposal_delete BEFORE DELETE ON page_proposals
		BEGIN SELECT RAISE(ABORT, 'proposal delete blocked'); END`).Error)

	finalized, err := svc.FinalizeExpiredContractRemovals(context.Background(), 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "standalone proposals")
	assert.Equal(t, 1, finalized)
}

// Blocked issue resolution failure: aggregated return. Resolve is Updates(map) (the Update callback chain), so a
// table-level write error hits it (an UPDATE hitting 0 rows still executes callbacks).
func TestCoverageE_FinalizeResolveBlockedIssueFailureAggregated(t *testing.T) {
	db := setupCoverageEDB(t)
	svc := NewContractService(db)
	covESeedPendingContract(t, db, "g-e", "e-e", "fn.issue", "", time.Hour, covEValidSchema)

	remove := injectWriteFailCallback(db, "blocked_proposal_issues")
	defer remove()

	finalized, err := svc.FinalizeExpiredContractRemovals(context.Background(), 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "blocked issue")
	assert.Equal(t, 1, finalized)
}

// Resource capability rebuild failure: aggregated return. After the last contract is swept, RebuildResourceCapability
// goes through removeResourceDerivedState -- capability row deletion is a soft delete (UPDATE deleted_at); a BEFORE
// UPDATE trigger intercepts exactly this deletion; row-level triggers need a matching row, so a capability row is seeded.
func TestCoverageE_FinalizeRebuildCapabilityFailureAggregated(t *testing.T) {
	db := setupCoverageEDB(t)
	svc := NewContractService(db)
	covESeedPendingContract(t, db, "g-e", "e-e", "fn.capfail", "player", time.Hour, covEValidSchema)
	require.NoError(t, db.Create(&model.ResourceCapability{
		GameID: "g-e", Env: "e-e", ResourceKey: "player",
	}).Error)

	require.NoError(t, db.Exec(`CREATE TRIGGER cov_e_abort_cap_delete BEFORE UPDATE ON resource_capabilities
		WHEN NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL
		BEGIN SELECT RAISE(ABORT, 'capability soft delete blocked'); END`).Error)

	finalized, err := svc.FinalizeExpiredContractRemovals(context.Background(), 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "resource player capability")
	assert.Equal(t, 1, finalized)
}

// After real deletion the capability lookup returns NotFound -> resource page proposal removal fails: aggregated
// return. The capability row was already soft-deleted by the earlier RebuildResourceCapability (First auto-filters
// soft-deleted rows -> NotFound), then removeResourceProposal's hard delete is blocked by a BEFORE DELETE trigger
// (the seeded resource:player row makes the hit count non-zero).
func TestCoverageE_FinalizeResourceProposalRemovalFailureAggregated(t *testing.T) {
	db := setupCoverageEDB(t)
	svc := NewContractService(db)
	covESeedPendingContract(t, db, "g-e", "e-e", "fn.last", "player", time.Hour, covEValidSchema)
	require.NoError(t, db.Create(&model.PageProposal{
		GameID: "g-e", Env: "e-e", ProposalKey: "resource:player", PageKey: "p-player",
	}).Error)
	require.NoError(t, db.Exec(`CREATE TRIGGER cov_e_abort_resource_proposal_delete BEFORE DELETE ON page_proposals
		BEGIN SELECT RAISE(ABORT, 'resource proposal delete blocked'); END`).Error)

	finalized, err := svc.FinalizeExpiredContractRemovals(context.Background(), 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "resource player proposal removal")
	assert.Equal(t, 1, finalized)
}

// After real deletion the capability lookup errors (not NotFound): aggregated return. Earlier, RebuildResourceCapability
// on the zero-surviving-contracts path only deletes and never reads the capability table -- the SELECT error hits
// exactly the capability query at the sweep tail without affecting the earlier chain.
func TestCoverageE_FinalizeCapabilityLookupFailureAggregated(t *testing.T) {
	db := setupCoverageEDB(t)
	svc := NewContractService(db)
	covESeedPendingContract(t, db, "g-e", "e-e", "fn.qfail", "player", time.Hour, covEValidSchema)

	remove := covEInjectQueryFail(db, "resource_capabilities")
	defer remove()

	finalized, err := svc.FinalizeExpiredContractRemovals(context.Background(), 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "resource player capability lookup")
	assert.Equal(t, 1, finalized)
}

// The resource still has surviving contracts (the capability lookup hits the default branch) -> resource page
// proposal rebuild failure: aggregated return. The page_proposals write error only blocks UpsertProposal's Save
// (Update chain); the earlier standalone hard delete goes through the Delete chain and is unaffected.
func TestCoverageE_FinalizeResourceProposalRebuildFailureAggregated(t *testing.T) {
	db := setupCoverageEDB(t)
	ctx := context.Background()
	svc := NewContractService(db)

	// The surviving function is collection_query (the prerequisite for a resource page proposal to exist); the removed function is action.
	register := func(id, capability string) {
		require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g-e", "e-e", "sdk", FunctionMetaInput{
			ID:           id,
			Version:      "1.0.0",
			Enabled:      true,
			InputSchema:  `{"type":"object","properties":{"playerId":{"type":"string"}}}`,
			OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"}}}},"total":{"type":"integer"}}}`,
			Resource:     "player",
			Operation:    "op",
			Capability:   capability,
			Execution:    "sync",
		}))
	}
	register("player.ban", "action")
	register("player.list", "collection_query")
	require.NoError(t, svc.RebuildResourceCapability(ctx, "g-e", "e-e", "player"))
	require.NoError(t, svc.RebuildProposalsForResource(ctx, "g-e", "e-e", "player"))

	// Set the grace start directly to one hour ago: no dependence on clock movement between Mark and the sweep.
	past := time.Now().Add(-time.Hour)
	require.NoError(t, db.Model(&model.FunctionContract{}).
		Where("game_id = ? AND env = ? AND function_id = ?", "g-e", "e-e", "player.ban").
		UpdateColumn("removal_pending_at", past).Error)

	remove := injectWriteFailCallback(db, "page_proposals")
	defer remove()

	finalized, err := svc.FinalizeExpiredContractRemovals(context.Background(), 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "resource player proposal rebuild")
	assert.Equal(t, 1, finalized)
}

// Both candidates in the same scope are really deleted: the template regeneration list must be deduplicated --
// RegenerateContractTemplates is called only once per (game_id, env). Asserts stable properties (call count),
// independent of candidate iteration order.
func TestCoverageE_FinalizeTemplateRegenScopeDeduplicated(t *testing.T) {
	db := setupCoverageEDB(t)
	svc := NewContractService(db)
	covESeedPendingContract(t, db, "g-e", "e-e", "fn.a", "", 2*time.Hour, covEValidSchema)
	covESeedPendingContract(t, db, "g-e", "e-e", "fn.b", "", time.Hour, covEValidSchema)

	var calls int32
	SetContractTemplateRegenerator(func(context.Context, string, string) error {
		atomic.AddInt32(&calls, 1)
		return nil
	})
	defer SetContractTemplateRegenerator(nil)

	finalized, err := svc.FinalizeExpiredContractRemovals(context.Background(), 0)
	require.NoError(t, err)
	assert.Equal(t, 2, finalized)
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "同 scope 模板收口去重为一次")
}

// Template regeneration failure: aggregated return (template content embeds contract shapes; stale dead-function
// templates mislead operators, so the failure must be visible to ops). Injects an always-failing regenerator via
// the package-level injection point SetContractTemplateRegenerator (the repo's established test injection technique).
func TestCoverageE_FinalizeTemplateRegenFailureAggregated(t *testing.T) {
	db := setupCoverageEDB(t)
	svc := NewContractService(db)
	covESeedPendingContract(t, db, "g-e", "e-e", "fn.tpl", "", time.Hour, covEValidSchema)

	SetContractTemplateRegenerator(func(context.Context, string, string) error {
		return errors.New("cov-e template regen boom")
	})
	defer SetContractTemplateRegenerator(nil)

	finalized, err := svc.FinalizeExpiredContractRemovals(context.Background(), 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "templates g-e/e-e")
	assert.Equal(t, 1, finalized, "模板失败不回退真删计数")
}
