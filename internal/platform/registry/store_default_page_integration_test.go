package registry_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/api/page"
	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/cache"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	logicutils "github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/model"
	registry "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/service"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/cuihairu/croupier/internal/testdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestRegistrationMaterializesDefaultOperationProposal(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&registry.AgentSessionDB{}, &model.Admin{}, &model.Role{}, &model.Permission{}, &model.AdminRole{}, &model.RolePermission{}, &model.FunctionContract{}, &model.FunctionContractVersion{}, &model.ResourceCapability{}, &model.CapabilitySemantics{}, &model.CapabilitySemanticVersion{}, &model.PageProposal{}, &model.PageProposalVersion{}, &model.BlockedProposalIssue{}, &model.PageSpec{}, &model.PublishedPageSpec{}, &model.PageVersion{}))
	store := registry.NewStoreWithDB(db)
	store.SetContractService(service.NewContractService(db))
	err = store.UpsertAgent(&registry.AgentSession{AgentID: "agent-1", GameID: "demo-game", Env: "development", Functions: map[string]registry.FunctionMeta{
		"inventory.consume": {Enabled: true, Version: "1.0.0", Resource: "inventory", Operation: "consume", Capability: "action", Execution: "sync", Risk: "warning", InputSchema: `{"type":"object","properties":{"player_id":{"type":"string"},"item_id":{"type":"string"}},"required":["player_id","item_id"]}`, OutputSchema: `{"type":"object","properties":{"status":{"type":"string"}}}`},
	}})
	require.NoError(t, err)
	contract, err := model.NewFunctionContractModel(db).FindByScopeAndFunctionID(context.Background(), "demo-game", "development", "inventory.consume")
	require.NoError(t, err)
	assert.JSONEq(t, `{"type":"object","properties":{"player_id":{"type":"string"},"item_id":{"type":"string"}},"required":["player_id","item_id"]}`, string(contract.InputSchema))
	ctx := context.Background()
	proposal, err := model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "operation:inventory.consume")
	require.NoError(t, err)
	assert.Equal(t, "operation", proposal.PageType)
	assert.Equal(t, "basic", proposal.Quality)
	assert.NotEmpty(t, proposal.PageSpec)
	var generated spec.PageSpec
	require.NoError(t, json.Unmarshal(proposal.PageSpec, &generated))
	require.NotNil(t, generated.Operation)
	require.NotNil(t, generated.Operation.Form)
	assert.JSONEq(t, string(contract.InputSchema), string(generated.Operation.Form.JSONSchema))

	pageSvcCtx := &svc.ServiceContext{
		DB:                     db,
		AdminModel:             model.NewAdminModel(db),
		RoleModel:              model.NewRoleModel(db),
		PermissionModel:        model.NewPermissionModel(db),
		PageSpecModel:          model.NewPageSpecModel(db),
		PublishedPageSpecModel: model.NewPublishedPageSpecModel(db),
		PageVersionModel:       model.NewPageVersionModel(db),
		MenuModel:              model.NewMenuItemModel(db),
		RegistryStore:          store,
		AuditService:           audit.NewAuditService(audit.NewInMemoryAuditStore(), nil),
		Cache:                  cache.NewNullCache(),
		CacheHelper:            cache.NewCacheHelper(cache.NewNullCache()),
	}
	pageSvc := page.NewService(pageSvcCtx)
	publishCtx := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "demo-game", Env: "development"})
	publishCtx = context.WithValue(publishCtx, "username", "integration-publisher")
	admin := model.Admin{Username: "integration-publisher", Status: 1, PasswordHash: "test"}
	require.NoError(t, db.Create(&admin).Error)
	role := model.Role{Name: "integration-publisher", Description: "registry publish integration"}
	require.NoError(t, db.Create(&role).Error)
	require.NoError(t, db.Create(&model.AdminRole{AdminID: admin.ID, RoleID: role.ID}).Error)
	require.NoError(t, db.FirstOrCreate(&model.Permission{ID: "pages:publish", Name: "pages:publish", Resource: "pages", Action: "publish", Category: "dashboard"}, model.Permission{ID: "pages:publish"}).Error)
	require.NoError(t, db.Create(&model.RolePermission{RoleID: role.ID, PermissionID: "pages:publish"}).Error)
	proposalSvc := service.NewProposalService(db)
	proposalSvc.SetPermissionGuard(func(permissionCtx context.Context, actor string) (string, error) {
		if _, _, err := logicutils.RequireAnyPermission(
			permissionCtx, pageSvcCtx, "无权发布页面", "admin:all", "pages:publish",
		); err != nil {
			return "", err
		}
		return actor, nil
	})
	proposalSvc.SetPublishValidator(pageSvc)
	proposalSvc.SetProposalDraftPublisher(pageSvc.PublishProposalDraftForService())
	ctx = publishCtx
	published, err := proposalSvc.AcceptAndPublishProposal(ctx, "demo-game", "development", proposal.ProposalKey)
	require.NoError(t, err)
	assert.Equal(t, proposal.PageKey, published.PageKey)
	var page *model.PublishedPageSpec
	for range 20 {
		page, err = model.NewPublishedPageSpecModel(db).FindLatestByScopeAndPageKey(ctx, "demo-game", "development", proposal.PageKey)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	require.NoError(t, err)
	assert.NotEmpty(t, page.SpecJSON)
}

type noopRegistryPublishValidator struct{}

func (noopRegistryPublishValidator) ValidatePageSpecInScope(
	context.Context, string, string, spec.PageSpec, bool,
) []spec.Diagnostic {
	return nil
}

func TestUpsertAgentDoesNotInferSDKResourceOrCapability(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&registry.AgentSessionDB{}, &model.FunctionContract{}, &model.FunctionContractVersion{}, &model.ResourceCapability{}, &model.CapabilitySemantics{}, &model.CapabilitySemanticVersion{}, &model.PageProposal{}, &model.PageProposalVersion{}, &model.BlockedProposalIssue{}, &model.PageSpec{}, &model.PublishedPageSpec{}, &model.PageVersion{}))

	store := registry.NewStoreWithDB(db)
	store.SetContractService(service.NewContractService(db))
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID: "agent-1",
		GameID:  "demo-game",
		Env:     "development",
		Functions: map[string]registry.FunctionMeta{
			"player.list": {
				Enabled:      true,
				Version:      "1.0.0",
				InputSchema:  `{"type":"object","properties":{"page":{"type":"integer"}}}`,
				OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"}}}}}}`,
			},
		},
	}))

	contract, err := model.NewFunctionContractModel(db).FindByScopeAndFunctionID(context.Background(), "demo-game", "development", "player.list")
	require.NoError(t, err)
	assert.Empty(t, contract.ResourceKey)
	assert.Empty(t, contract.OperationKey)
	assert.Empty(t, contract.Capability)

	proposalModel := model.NewPageProposalModel(db)
	proposal, err := proposalModel.FindByScopeAndKey(context.Background(), "demo-game", "development", "operation:player.list")
	require.NoError(t, err)
	assert.Equal(t, "operation", proposal.PageType)
	assert.Equal(t, "operation--player.list", proposal.PageKey)

	_, err = proposalModel.FindByScopeAndKey(context.Background(), "demo-game", "development", "resource:player")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	capabilities, err := model.NewResourceCapabilityModel(db).ListByScope(context.Background(), "demo-game", "development")
	require.NoError(t, err)
	assert.Empty(t, capabilities)
}

func TestUpsertAgentFinalizesExpiredRemovalsAbsentFromSnapshot(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&registry.AgentSessionDB{}, &model.FunctionContract{}, &model.FunctionContractVersion{}, &model.ResourceCapability{}, &model.CapabilitySemantics{}, &model.CapabilitySemanticVersion{}, &model.PageProposal{}, &model.PageProposalVersion{}, &model.BlockedProposalIssue{}, &model.PageSpec{}, &model.PublishedPageSpec{}, &model.PageVersion{}))

	store := registry.NewStoreWithDB(db)
	contractSvc := service.NewContractService(db)
	store.SetContractService(contractSvc)
	first := &registry.AgentSession{
		AgentID: "agent-1",
		GameID:  "demo-game",
		Env:     "development",
		Functions: map[string]registry.FunctionMeta{
			"player.list": {
				Enabled:      true,
				Version:      "1.0.0",
				Resource:     "player",
				Operation:    "list",
				Capability:   "collection_query",
				Execution:    "sync",
				OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"}}}},"total":{"type":"integer"}}}`,
			},
		},
	}
	require.NoError(t, store.UpsertAgent(first))

	ctx := context.Background()
	contractModel := model.NewFunctionContractModel(db)
	proposalModel := model.NewPageProposalModel(db)
	_, err = contractModel.FindByScopeAndFunctionID(ctx, "demo-game", "development", "player.list")
	require.NoError(t, err)
	_, err = proposalModel.FindByScopeAndKey(ctx, "demo-game", "development", "resource:player")
	require.NoError(t, err)

	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID:   "agent-1",
		GameID:    "demo-game",
		Env:       "development",
		Functions: map[string]registry.FunctionMeta{},
	}))

	// Removal grace period: when the snapshot disappears, only a pending
	// marker is set; the contract and derived rows are retained during the
	// grace period.
	contract, err := contractModel.FindByScopeAndFunctionID(ctx, "demo-game", "development", "player.list")
	require.NoError(t, err)
	assert.NotNil(t, contract.RemovalPendingAt)
	_, err = proposalModel.FindByScopeAndKey(ctx, "demo-game", "development", "resource:player")
	assert.NoError(t, err, "宽限期内资源提案保留")

	// Grace-period expiry cleanup: actually delete the contract and
	// cascade-clean all derived state for the resource dimension.
	testdb.BackdatePendingRemoval(t, db, "demo-game", "development", "player.list")
	finalized, err := contractSvc.FinalizeExpiredContractRemovals(ctx, 0)
	require.NoError(t, err)
	assert.Equal(t, 1, finalized)

	_, err = contractModel.FindByScopeAndFunctionID(ctx, "demo-game", "development", "player.list")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = proposalModel.FindByScopeAndKey(ctx, "demo-game", "development", "resource:player")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = model.NewResourceCapabilityModel(db).FindByScopeAndResourceKey(ctx, "demo-game", "development", "player")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = model.NewCapabilitySemanticsModel(db).FindByScopeAndResourceKey(ctx, "demo-game", "development", "player")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestUpsertAgentKeepsContractDeclaredByAnotherAgent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&registry.AgentSessionDB{}, &model.FunctionContract{}, &model.FunctionContractVersion{}, &model.ResourceCapability{}, &model.CapabilitySemantics{}, &model.CapabilitySemanticVersion{}, &model.PageProposal{}, &model.PageProposalVersion{}, &model.BlockedProposalIssue{}, &model.PageSpec{}, &model.PublishedPageSpec{}, &model.PageVersion{}))

	store := registry.NewStoreWithDB(db)
	store.SetContractService(service.NewContractService(db))
	function := registry.FunctionMeta{
		Enabled:      true,
		Version:      "1.0.0",
		InputSchema:  `{"type":"object"}`,
		OutputSchema: `{"type":"object","properties":{"success":{"type":"boolean"}}}`,
	}
	for _, agentID := range []string{"agent-1", "agent-2"} {
		require.NoError(t, store.UpsertAgent(&registry.AgentSession{
			AgentID: agentID,
			GameID:  "demo-game",
			Env:     "development",
			Functions: map[string]registry.FunctionMeta{
				"mail.send": function,
			},
		}))
	}

	require.NoError(t, store.UpsertAgent(&registry.AgentSession{
		AgentID:   "agent-1",
		GameID:    "demo-game",
		Env:       "development",
		Functions: map[string]registry.FunctionMeta{},
	}))

	contract, err := model.NewFunctionContractModel(db).FindByScopeAndFunctionID(context.Background(), "demo-game", "development", "mail.send")
	require.NoError(t, err)
	assert.Equal(t, "mail.send", contract.FunctionID)
	_, err = model.NewPageProposalModel(db).FindByScopeAndKey(context.Background(), "demo-game", "development", "operation:mail.send")
	require.NoError(t, err)
}
