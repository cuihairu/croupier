package registry_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/db/dbctx"
	"github.com/cuihairu/croupier/internal/model"
	registry "github.com/cuihairu/croupier/internal/platform/registry"
	contractsvc "github.com/cuihairu/croupier/internal/service"
	"github.com/cuihairu/croupier/internal/testdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// Contract materialization failure (authoritative state write failure) must
// roll back the entire registration: the session is invisible and all
// projections are restored.
func TestUpsertAgentRollsBackPersistentStateWhenMaterializationFails(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&registry.AgentSessionDB{},
		&model.FunctionContract{},
		&model.ResourceCapability{},
		&model.CapabilitySemantics{},
		&model.CapabilitySemanticVersion{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.BlockedProposalIssue{},
	))

	store := registry.NewStoreWithDB(db)
	store.SetContractService(&contractFailingMaterializer{service: contractsvc.NewContractService(db)})
	err = store.UpsertAgent(&registry.AgentSession{
		AgentID: "agent-1",
		GameID:  "demo-game",
		Env:     "development",
		Functions: map[string]registry.FunctionMeta{
			"mail.send": {
				Enabled:      true,
				Version:      "1.0.0",
				InputSchema:  `{"type":"object","properties":{"message":{"type":"string"}}}`,
				OutputSchema: `{"type":"object","properties":{"ok":{"type":"boolean"}}}`,
			},
		},
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "injected contract failure")

	var sessions int64
	require.NoError(t, db.Model(&registry.AgentSessionDB{}).Where("agent_id = ?", "agent-1").Count(&sessions).Error)
	assert.Zero(t, sessions)
	_, err = model.NewFunctionContractModel(db).FindByScopeAndFunctionID(context.Background(), "demo-game", "development", "mail.send")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = model.NewPageProposalModel(db).FindByScopeAndKey(context.Background(), "demo-game", "development", "operation:mail.send")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	store.Mu().RLock()
	assert.Nil(t, store.AgentsUnsafe()["agent-1"])
	store.Mu().RUnlock()
}

// Proposal rebuild has moved out of the registration transaction: a
// post-commit failure degrades to a proposal_rebuild_failed warning and does
// not affect the registration result (contract + capabilities + session);
// a manual proposals rebuild is the backstop.
func TestUpsertAgentSurvivesProposalRebuildFailureAfterCommit(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&registry.AgentSessionDB{},
		&model.FunctionContract{},
		&model.ResourceCapability{},
		&model.CapabilitySemantics{},
		&model.CapabilitySemanticVersion{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.BlockedProposalIssue{},
	))

	store := registry.NewStoreWithDB(db)
	store.SetContractService(&transactionalFailingMaterializer{service: contractsvc.NewContractService(db)})
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID: "agent-prop",
		GameID:  "demo-game",
		Env:     "development",
		Functions: map[string]registry.FunctionMeta{
			"mail.send": {
				Enabled:      true,
				Version:      "1.0.0",
				InputSchema:  `{"type":"object","properties":{"message":{"type":"string"}}}`,
				OutputSchema: `{"type":"object","properties":{"ok":{"type":"boolean"}}}`,
			},
		},
	}))

	// the contract (authoritative state) is committed and visible.
	_, err = model.NewFunctionContractModel(db).FindByScopeAndFunctionID(context.Background(), "demo-game", "development", "mail.send")
	require.NoError(t, err)
	store.Mu().RLock()
	require.NotNil(t, store.AgentsUnsafe()["agent-prop"])
	store.Mu().RUnlock()

	// the proposal (derived data) is missing, but the failure is exposed as a
	// UI-visible warning.
	_, err = model.NewPageProposalModel(db).FindByScopeAndKey(context.Background(), "demo-game", "development", "operation:mail.send")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	warnings := store.ListRegistrationWarnings(registry.RegistrationWarningFilter{Code: registry.WarningCodeProposalRebuildFailed})
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0].Message, "function mail.send")
	assert.Equal(t, "agent-prop", warnings[0].AgentID)

	// backstop: after manually rebuilding the proposal (standalone uses
	// RebuildProposalForFunction) the proposal is available.
	store.SetContractService(contractsvc.NewContractService(db))
	require.NoError(t, contractsvc.NewContractService(db).RebuildProposalForFunction(context.Background(), "demo-game", "development", "mail.send"))
	_, err = model.NewPageProposalModel(db).FindByScopeAndKey(context.Background(), "demo-game", "development", "operation:mail.send")
	require.NoError(t, err)
}

func TestFailedAgentRegistrationRetryAndRestartAreConsistent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&registry.AgentSessionDB{},
		&model.FunctionContract{},
		&model.ResourceCapability{},
		&model.CapabilitySemantics{},
		&model.CapabilitySemanticVersion{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.BlockedProposalIssue{},
	))

	session := &registry.AgentSession{
		AgentID:  "agent-retry",
		GameID:   "demo-game",
		Env:      "development",
		ExpireAt: time.Now().Add(time.Hour),
		LastSeen: time.Now(),
		Functions: map[string]registry.FunctionMeta{
			"mail.send": {
				Enabled:      true,
				Version:      "1.0.0",
				InputSchema:  `{"type":"object","properties":{"message":{"type":"string"}}}`,
				OutputSchema: `{"type":"object","properties":{"ok":{"type":"boolean"}}}`,
			},
		},
	}
	store := registry.NewStoreWithDB(db)
	store.SetContractService(&contractFailingMaterializer{service: contractsvc.NewContractService(db)})
	require.Error(t, store.UpsertAgent(session))

	store.SetContractService(contractsvc.NewContractService(db))
	require.NoError(t, store.UpsertAgent(session))
	contract, err := model.NewFunctionContractModel(db).FindByScopeAndFunctionID(context.Background(), "demo-game", "development", "mail.send")
	require.NoError(t, err)
	assert.Equal(t, "mail.send", contract.FunctionID)
	proposal, err := model.NewPageProposalModel(db).FindByScopeAndKey(context.Background(), "demo-game", "development", "operation:mail.send")
	require.NoError(t, err)
	assert.Equal(t, "operation--mail.send", proposal.PageKey)

	restarted := registry.NewStoreWithDB(db)
	require.NoError(t, restarted.LoadFromDB(context.Background(), registry.NewAgentSessionModel(db)))
	restarted.Mu().RLock()
	recovered := restarted.AgentsUnsafe()["agent-retry"]
	restarted.Mu().RUnlock()
	require.NotNil(t, recovered)
	assert.Equal(t, session.Functions, recovered.Functions)
}

func TestUpsertAgentCompensatesGameProjectionWhenMetaSessionWriteFails(t *testing.T) {
	metaDB := openRegistrationTestDB(t)
	gameDB := openRegistrationTestDB(t)
	store := registry.NewStoreWithDB(metaDB)
	store.SetContractService(contractsvc.NewContractService(gameDB))
	store.SetScopeContextResolver(func(gameID, env string) context.Context {
		return dbctx.WithDB(context.Background(), gameDB)
	})

	// The game projection succeeds first. Make the meta session write fail by
	// removing only its session table; compensation must remove the projection.
	require.NoError(t, metaDB.Migrator().DropTable(&registry.AgentSessionDB{}))
	session := &registry.AgentSession{
		AgentID:  "agent-cross-db",
		GameID:   "demo-game",
		Env:      "development",
		ExpireAt: time.Now().Add(time.Hour),
		LastSeen: time.Now(),
		Functions: map[string]registry.FunctionMeta{
			"mail.send": {
				Enabled:      true,
				Version:      "1.0.0",
				InputSchema:  `{"type":"object","properties":{"message":{"type":"string"}}}`,
				OutputSchema: `{"type":"object","properties":{"ok":{"type":"boolean"}}}`,
			},
		},
	}
	err := store.UpsertAgent(session)
	require.Error(t, err)

	// Compensation uses removal grace: the reverse diff marks the just-written
	// contract pending (without actually deleting it); the contract and proposal
	// are retained during the grace window and eventually finalized by the sweeper.
	compensated, err := model.NewFunctionContractModel(gameDB).
		FindByScopeAndFunctionID(context.Background(), "demo-game", "development", "mail.send")
	require.NoError(t, err)
	assert.NotNil(t, compensated.RemovalPendingAt, "补偿应打摘除宽限标记而非真删")
	_, err = model.NewPageProposalModel(gameDB).
		FindByScopeAndKey(context.Background(), "demo-game", "development", "operation:mail.send")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "提案重建在补偿发生时尚未执行（meta 先失败），本就不存在")

	var operation registry.AgentRegistrationOperationDB
	require.NoError(t, metaDB.Where("agent_id = ?", "agent-cross-db").First(&operation).Error)
	assert.Equal(t, "compensated", operation.Status)
	store.Mu().RLock()
	assert.Nil(t, store.AgentsUnsafe()["agent-cross-db"])
	store.Mu().RUnlock()
	// when the meta commit fails, post-commit rebuild has not happened yet
	// (not executed ≠ failed), so no warning should be produced.
	assert.Empty(t, store.ListRegistrationWarnings(registry.RegistrationWarningFilter{Code: registry.WarningCodeProposalRebuildFailed}))

	// Retrying the exact snapshot after the meta store recovers creates one
	// consistent session/projection pair, and a fresh process restores it.
	require.NoError(t, metaDB.AutoMigrate(&registry.AgentSessionDB{}))
	require.NoError(t, store.UpsertAgent(session))
	rebuilt, err := model.NewFunctionContractModel(gameDB).
		FindByScopeAndFunctionID(context.Background(), "demo-game", "development", "mail.send")
	require.NoError(t, err)
	assert.Nil(t, rebuilt.RemovalPendingAt, "重试注册应清除补偿留下的 pending 标记")
	_, err = model.NewPageProposalModel(gameDB).
		FindByScopeAndKey(context.Background(), "demo-game", "development", "operation:mail.send")
	require.NoError(t, err)

	restarted := registry.NewStoreWithDB(metaDB)
	restarted.SetContractService(contractsvc.NewContractService(gameDB))
	restarted.SetScopeContextResolver(func(gameID, env string) context.Context {
		return dbctx.WithDB(context.Background(), gameDB)
	})
	require.NoError(t, restarted.LoadFromDB(context.Background(), registry.NewAgentSessionModel(metaDB)))
	restarted.Mu().RLock()
	recovered := restarted.AgentsUnsafe()[session.AgentID]
	restarted.Mu().RUnlock()
	require.NotNil(t, recovered)
	assert.Equal(t, session.Functions, recovered.Functions)
}

func TestLoadFromDBRecoversPendingCrossDatabaseRegistration(t *testing.T) {
	metaDB := openRegistrationTestDB(t)
	gameDB := openRegistrationTestDB(t)
	target := &registry.AgentSession{
		AgentID:  "agent-recover",
		GameID:   "demo-game",
		Env:      "development",
		ExpireAt: time.Now().Add(time.Hour),
		LastSeen: time.Now(),
		Functions: map[string]registry.FunctionMeta{
			"mail.send": {
				Enabled:      true,
				Version:      "1.0.0",
				InputSchema:  `{"type":"object","properties":{"message":{"type":"string"}}}`,
				OutputSchema: `{"type":"object","properties":{"ok":{"type":"boolean"}}}`,
			},
		},
	}
	contractService := contractsvc.NewContractService(gameDB)
	require.NoError(t, contractService.RebuildContractFromFunctionMeta(context.Background(), target.GameID, target.Env, "sdk", spec.FunctionContractInput{
		ID:           "mail.send",
		Version:      "1.0.0",
		Enabled:      true,
		InputSchema:  target.Functions["mail.send"].InputSchema,
		OutputSchema: target.Functions["mail.send"].OutputSchema,
	}))
	require.NoError(t, contractService.RebuildProposalForFunction(context.Background(), target.GameID, target.Env, "mail.send"))
	targetJSON, err := json.Marshal(target)
	require.NoError(t, err)
	require.NoError(t, metaDB.Create(&registry.AgentRegistrationOperationDB{
		OperationID:   "pending-recovery",
		AgentID:       target.AgentID,
		GameID:        target.GameID,
		Env:           target.Env,
		TargetSession: string(targetJSON),
		Status:        "pending",
	}).Error)

	restarted := registry.NewStoreWithDB(metaDB)
	restarted.SetContractService(contractService)
	restarted.SetScopeContextResolver(func(gameID, env string) context.Context {
		return dbctx.WithDB(context.Background(), gameDB)
	})
	require.NoError(t, restarted.LoadFromDB(context.Background(), registry.NewAgentSessionModel(metaDB)))

	// Pending operation replay uses removal grace: the pre-existing contract is
	// kept with a pending mark (not actually deleted); the proposal is likewise
	// retained and eventually finalized by the sweeper.
	compensated, err := model.NewFunctionContractModel(gameDB).
		FindByScopeAndFunctionID(context.Background(), "demo-game", "development", "mail.send")
	require.NoError(t, err)
	assert.NotNil(t, compensated.RemovalPendingAt, "pending 操作补偿应打摘除宽限标记而非真删")
	_, err = model.NewPageProposalModel(gameDB).
		FindByScopeAndKey(context.Background(), "demo-game", "development", "operation:mail.send")
	assert.NoError(t, err, "补偿后提案宽限期内保留")
	var operation registry.AgentRegistrationOperationDB
	require.NoError(t, metaDB.Where("operation_id = ?", "pending-recovery").First(&operation).Error)
	assert.Equal(t, "compensated", operation.Status)
}

func openRegistrationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&registry.AgentSessionDB{},
		&registry.AgentRegistrationOperationDB{},
		&model.FunctionContract{},
		&model.FunctionContractVersion{},
		&model.ResourceCapability{},
		&model.CapabilitySemantics{},
		&model.CapabilitySemanticVersion{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.BlockedProposalIssue{},
	))
	return db
}

// Removed with no survivor: a function disappearing from the registration
// surface goes through removal grace — the contract row is retained and
// marked removal_pending_at (catalog immediately shows 0 instances, calls
// return 503); re-registration within the grace window clears pending
// automatically; when the grace expires the sweeper
// (FinalizeExpiredContractRemovals) actually deletes the contract and
// cascades cleanup of the standalone proposal.
func TestUpsertAgentRemovalGraceLifecycle(t *testing.T) {
	db := openRegistrationTestDB(t)
	store := registry.NewStoreWithDB(db)
	contractSvc := contractsvc.NewContractService(db)
	store.SetContractService(contractSvc)
	ctx := context.Background()

	session := &registry.AgentSession{
		AgentID:  "agent-removal",
		GameID:   "demo-game",
		Env:      "development",
		ExpireAt: time.Now().Add(time.Hour),
		LastSeen: time.Now(),
		Functions: map[string]registry.FunctionMeta{
			"mail.send": {
				Enabled:      true,
				Version:      "1.0.0",
				InputSchema:  `{"type":"object","properties":{"message":{"type":"string"}}}`,
				OutputSchema: `{"type":"object","properties":{"ok":{"type":"boolean"}}}`,
			},
		},
	}
	require.NoError(t, store.UpsertAgent(session))
	_, err := model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "operation:mail.send")
	require.NoError(t, err, "standalone 提案应在首次注册后存在")

	// Re-registering the same agent with an empty function set: the function is
	// Removed with no survivor. A new object must be used — the in-memory
	// registry stores a session pointer, so clearing Functions in place would
	// also empty the previous snapshot and the diff would miss the Removed.
	markEmpty := func() {
		emptySession := *session
		emptySession.Functions = map[string]registry.FunctionMeta{}
		require.NoError(t, store.UpsertAgent(&emptySession))
	}
	markEmpty()

	contract, err := model.NewFunctionContractModel(db).FindByScopeAndFunctionID(ctx, "demo-game", "development", "mail.send")
	require.NoError(t, err, "宽限期内契约行保留不真删")
	assert.NotNil(t, contract.RemovalPendingAt, "消失后应标记 removal_pending_at")
	_, err = model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "operation:mail.send")
	assert.NoError(t, err, "宽限期内 standalone 提案保留")

	// Re-registration within the grace window: pending is cleared
	// automatically. A new object must be passed — the in-memory registry
	// stores a session pointer, so passing the original object makes the
	// previous snapshot share the same source as this registration, the diff
	// misses the Added, and the clearing path does not trigger.
	recovered := *session
	recovered.Functions = map[string]registry.FunctionMeta{
		"mail.send": session.Functions["mail.send"],
	}
	require.NoError(t, store.UpsertAgent(&recovered))
	contract, err = model.NewFunctionContractModel(db).FindByScopeAndFunctionID(ctx, "demo-game", "development", "mail.send")
	require.NoError(t, err)
	assert.Nil(t, contract.RemovalPendingAt, "宽限内重注册应清除 pending")

	// after disappearing again and the grace expiring, the sweeper actually
	// deletes the contract and cascades cleanup of the standalone proposal,
	// retaining the removed version history.
	markEmpty()
	testdb.BackdatePendingRemoval(t, db, "demo-game", "development", "mail.send")
	finalized, err := contractSvc.FinalizeExpiredContractRemovals(ctx, 0)
	require.NoError(t, err)
	assert.Equal(t, 1, finalized)

	_, err = model.NewFunctionContractModel(db).FindByScopeAndFunctionID(ctx, "demo-game", "development", "mail.send")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "宽限过期后契约真删")
	_, err = model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "operation:mail.send")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "真删后 standalone 提案级联清理")

	versions, total, err := model.NewFunctionContractVersionModel(db).ListByFunctionPaged(ctx, "demo-game", "development", "mail.send", 10, 0)
	require.NoError(t, err)
	require.NotZero(t, total, "removed 版本历史应保留")
	assert.Equal(t, "removed", versions[0].ChangeType, "最新一条历史应为 removed（seq DESC 排列）")
}

type transactionalFailingMaterializer struct {
	service *contractsvc.ContractService
}

// contractFailingMaterializer injects a failure into contract materialization
// (authoritative state): used to verify that an in-transaction failure still
// rolls back the entire registration.
type contractFailingMaterializer struct {
	service *contractsvc.ContractService
}

func (m *contractFailingMaterializer) RebuildContractFromFunctionMeta(ctx context.Context, gameID, env, source string, meta spec.FunctionContractInput) error {
	if err := m.service.RebuildContractFromFunctionMeta(ctx, gameID, env, source, meta); err != nil {
		return err
	}
	return errors.New("injected contract failure")
}

func (m *contractFailingMaterializer) RegenerateContractTemplates(ctx context.Context, gameID, env string) error {
	return m.service.RegenerateContractTemplates(ctx, gameID, env)
}

func (m *contractFailingMaterializer) RemoveFunctionContract(ctx context.Context, gameID, env, functionID string) (string, error) {
	return m.service.RemoveFunctionContract(ctx, gameID, env, functionID)
}

func (m *contractFailingMaterializer) MarkContractRemovalPending(ctx context.Context, gameID, env, functionID string) error {
	return m.service.MarkContractRemovalPending(ctx, gameID, env, functionID)
}

func (m *contractFailingMaterializer) FinalizeExpiredContractRemovals(ctx context.Context, grace time.Duration) (int, error) {
	return m.service.FinalizeExpiredContractRemovals(ctx, grace)
}

func (m *contractFailingMaterializer) RebuildResourceCapability(ctx context.Context, gameID, env, resourceKey string) error {
	return m.service.RebuildResourceCapability(ctx, gameID, env, resourceKey)
}

func (m *contractFailingMaterializer) RebuildProposalsForResource(ctx context.Context, gameID, env, resourceKey string) error {
	return m.service.RebuildProposalsForResource(ctx, gameID, env, resourceKey)
}

func (m *contractFailingMaterializer) RebuildProposalForFunction(ctx context.Context, gameID, env, functionID string) error {
	return m.service.RebuildProposalForFunction(ctx, gameID, env, functionID)
}

func (m *transactionalFailingMaterializer) RebuildContractFromFunctionMeta(ctx context.Context, gameID, env, source string, meta spec.FunctionContractInput) error {
	return m.service.RebuildContractFromFunctionMeta(ctx, gameID, env, source, meta)
}

func (m *transactionalFailingMaterializer) RegenerateContractTemplates(ctx context.Context, gameID, env string) error {
	return m.service.RegenerateContractTemplates(ctx, gameID, env)
}

func (m *transactionalFailingMaterializer) RemoveFunctionContract(ctx context.Context, gameID, env, functionID string) (string, error) {
	return m.service.RemoveFunctionContract(ctx, gameID, env, functionID)
}

func (m *transactionalFailingMaterializer) MarkContractRemovalPending(ctx context.Context, gameID, env, functionID string) error {
	return m.service.MarkContractRemovalPending(ctx, gameID, env, functionID)
}

func (m *transactionalFailingMaterializer) FinalizeExpiredContractRemovals(ctx context.Context, grace time.Duration) (int, error) {
	return m.service.FinalizeExpiredContractRemovals(ctx, grace)
}

func (m *transactionalFailingMaterializer) RebuildResourceCapability(ctx context.Context, gameID, env, resourceKey string) error {
	return m.service.RebuildResourceCapability(ctx, gameID, env, resourceKey)
}

// Proposal injection fails directly (without running a real rebuild): after
// moving out of the transaction the old semantics of erasing the proposal via
// transaction rollback no longer hold, so we simulate the DB failure shape of
// "the proposal really was not written".
func (m *transactionalFailingMaterializer) RebuildProposalsForResource(ctx context.Context, gameID, env, resourceKey string) error {
	return errors.New("injected proposal failure")
}

func (m *transactionalFailingMaterializer) RebuildProposalForFunction(ctx context.Context, gameID, env, functionID string) error {
	return errors.New("injected proposal failure")
}
