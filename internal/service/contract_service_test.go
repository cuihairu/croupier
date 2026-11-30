package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupTestDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)

	err = db.AutoMigrate(
		&model.Admin{},
		&model.Role{},
		&model.Permission{},
		&model.AdminRole{},
		&model.RolePermission{},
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
	)
	require.NoError(t, err)

	t.Cleanup(func() {
		sqlDB, err := db.DB()
		require.NoError(t, err)
		require.NoError(t, sqlDB.Close())
	})

	return db
}

func newPublishAuthorizedContext(t *testing.T, db *gorm.DB, username string) context.Context {
	t.Helper()
	admin := model.Admin{Username: username, Status: 1, PasswordHash: "test"}
	require.NoError(t, db.Create(&admin).Error)
	role := model.Role{Name: username + "-role", Description: "proposal publisher"}
	require.NoError(t, db.Create(&role).Error)
	require.NoError(t, db.Create(&model.AdminRole{AdminID: admin.ID, RoleID: role.ID}).Error)
	permission := model.Permission{
		ID: "pages:publish", Name: "pages:publish", Resource: "pages", Action: "publish",
		Category: "dashboard",
	}
	require.NoError(t, db.Where("id = ?", permission.ID).FirstOrCreate(&permission).Error)
	require.NoError(t, db.Create(&model.RolePermission{RoleID: role.ID, PermissionID: permission.ID}).Error)

	ctx := context.WithValue(context.Background(), "username", username)
	return svc.WithGameScope(ctx, svc.GameScope{GameID: "demo-game", Env: "development"})
}

func TestContractService_RebuildContractFromFunctionMeta(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Test rebuilding contract
	meta := FunctionMetaInput{
		ID:                "player.ban",
		Version:           "1.0.0",
		Enabled:           true,
		Summary:           "Ban a player",
		Description:       "Ban a player from the game",
		InputSchema:       `{"type":"object","properties":{"playerId":{"type":"string"}}}`,
		OutputSchema:      `{"type":"object","properties":{"success":{"type":"boolean"}}}`,
		Resource:          "player",
		Operation:         "ban",
		Capability:        "action",
		Execution:         "sync",
		ApprovalRequired:  true,
		ApprovalPolicyKey: "two_person",
		Risk:              "high",
		Permission:        "player.ban.invoke",
		Tags:              []string{"player", "admin"},
	}

	err := service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta)
	require.NoError(t, err)

	// Verify contract was created
	contract, err := service.GetContract(ctx, "demo-game", "development", "player.ban")
	require.NoError(t, err)
	assert.Equal(t, "player.ban", contract.FunctionID)
	assert.Equal(t, "1.0.0", contract.Version)
	assert.Equal(t, "player", contract.ResourceKey)
	assert.Equal(t, "ban", contract.OperationKey)
	assert.Equal(t, dbenum.CapabilityAction, contract.Capability)
	assert.Equal(t, "sync", contract.Execution)
	assert.Equal(t, true, contract.Approval["required"])
	assert.Equal(t, "two_person", contract.Approval["policyKey"])
	assert.Equal(t, dbenum.RiskHigh, contract.Risk)
	assert.Equal(t, "sdk", contract.Source)
}

// Design-debt regression (contract write path function_id not normalized / asymmetric trim): the
// projection layer (contract_projection) TrimSpaces gameID/env/function_id on read, while the write
// side previously wrote gameID/env/version raw -- when registration inputs carried leading/trailing
// whitespace, the stored row and the projection layer's normalization were asymmetric and the publish
// chain's FindByScopeAndFunctionID exact match missed. After the fix, normalize before writing: stored values must already be trimmed, and the projection layer reads back the same contract by whitespace-free scope.
func TestContractService_RebuildContractTrimsScopeFields(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Register with leading/trailing whitespace on every scope field.
	err := service.RebuildContractFromFunctionMeta(ctx, "  demo-game  ", "  development  ", "sdk", FunctionMetaInput{
		ID:          "  player.trim  ",
		Version:     "  1.0.0  ",
		Enabled:     true,
		Resource:    "  player  ",
		Operation:   "  trim  ",
		Capability:  "action",
		Execution:   "sync",
		InputSchema: `{"type":"object"}`,
		Permission:  "  player.trim.invoke  ",
	})
	require.NoError(t, err)

	// Stored values must already be trimmed (the row is found exactly by whitespace-free values).
	var stored model.FunctionContract
	require.NoError(t, db.Where("function_id = ?", "player.trim").First(&stored).Error)
	assert.Equal(t, "demo-game", stored.GameID)
	assert.Equal(t, "development", stored.Env)
	assert.Equal(t, "player.trim", stored.FunctionID)
	assert.Equal(t, "1.0.0", stored.Version)
	assert.Equal(t, "player", stored.ResourceKey)
	assert.Equal(t, "trim", stored.OperationKey)
	assert.Equal(t, "player.trim.invoke", stored.Permission)

	// No row with whitespace in scope fields may remain in the DB (guards against trim regression writing padded rows).
	var paddedCount int64
	require.NoError(t, db.Model(&model.FunctionContract{}).
		Where("game_id LIKE ? OR env LIKE ? OR function_id LIKE ?", "% %", "% %", "% %").
		Count(&paddedCount).Error)
	assert.Zero(t, paddedCount, "不得存在带空白的 game_id/env/function_id 落库")

	// The projection layer reads back by whitespace-free scope; map keys and spec.ID have no whitespace.
	specs, err := FunctionSpecsByScope(ctx, model.NewFunctionContractModel(db), "demo-game", "development")
	require.NoError(t, err)
	require.Contains(t, specs, "player.trim")
	assert.Equal(t, "player.trim", specs["player.trim"].ID)
}

func TestContractService_RebuildContractRejectsUnstableKeys(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	err := service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID:          "Player.Ban",
		Version:     "1.0.0",
		Enabled:     true,
		Resource:    "player",
		Operation:   "banPlayer",
		Capability:  "action",
		InputSchema: `{"type":"object"}`,
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "function contract validation failed")
	contracts, listErr := service.ListContracts(ctx, "demo-game", "development")
	require.NoError(t, listErr)
	assert.Empty(t, contracts)
}

func TestContractService_RebuildContractRejectsPresentationSchema(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	err := service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID:          "player.list",
		Version:     "1.0.0",
		Enabled:     true,
		Resource:    "player",
		Operation:   "list",
		Capability:  "collection_query",
		Execution:   "sync",
		InputSchema: `{"type":"object","x-menu":"Players"}`,
	})

	require.Error(t, err)
	assert.ErrorContains(t, err, `forbidden presentation field "x-menu" at inputSchema.x-menu`)
	contracts, listErr := service.ListContracts(ctx, "demo-game", "development")
	require.NoError(t, listErr)
	assert.Empty(t, contracts)
}

func TestContractService_RebuildResourceCapability(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Create some contracts first
	contracts := []FunctionMetaInput{
		{
			ID:         "player.list",
			Version:    "1.0.0",
			Enabled:    true,
			Resource:   "player",
			Operation:  "list",
			Capability: "collection_query",
			Execution:  "sync",
		},
		{
			ID:         "player.get",
			Version:    "1.0.0",
			Enabled:    true,
			Resource:   "player",
			Operation:  "get",
			Capability: "item_query",
			Execution:  "sync",
		},
		{
			ID:         "player.create",
			Version:    "1.0.0",
			Enabled:    true,
			Resource:   "player",
			Operation:  "create",
			Capability: "create",
			Execution:  "sync",
		},
	}

	for _, meta := range contracts {
		err := service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta)
		require.NoError(t, err)
	}

	// Rebuild resource capability
	err := service.RebuildResourceCapability(ctx, "demo-game", "development", "player")
	require.NoError(t, err)

	// Verify resource capability was created
	cap, err := service.ListResourceCapabilities(ctx, "demo-game", "development")
	require.NoError(t, err)
	assert.Len(t, cap, 1)
	assert.Equal(t, "player", cap[0].ResourceKey)
}

func TestContractService_ListContracts(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Create contracts
	meta1 := FunctionMetaInput{
		ID:         "player.list",
		Version:    "1.0.0",
		Enabled:    true,
		Resource:   "player",
		Operation:  "list",
		Capability: "collection_query",
	}
	meta2 := FunctionMetaInput{
		ID:         "mail.send",
		Version:    "1.0.0",
		Enabled:    true,
		Resource:   "mail",
		Operation:  "send",
		Capability: "action",
	}

	err := service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta1)
	require.NoError(t, err)
	err = service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta2)
	require.NoError(t, err)

	// List all contracts
	contracts, err := service.ListContracts(ctx, "demo-game", "development")
	require.NoError(t, err)
	assert.Len(t, contracts, 2)

	// List by resource
	playerContracts, err := service.contractModel.ListByResourceKey(ctx, "demo-game", "development", "player")
	require.NoError(t, err)
	assert.Len(t, playerContracts, 1)
	assert.Equal(t, "player.list", playerContracts[0].FunctionID)
}

func TestContractService_RebuildProposalsForResource(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Create contract
	meta := FunctionMetaInput{
		ID:           "player.list",
		Version:      "1.0.0",
		Enabled:      true,
		Resource:     "player",
		Operation:    "list",
		Capability:   "collection_query",
		Execution:    "sync",
		InputSchema:  `{"type":"object","properties":{"page":{"type":"integer"},"page_size":{"type":"integer"}}}`,
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"name":{"type":"string"}}}},"total":{"type":"integer"}}}`,
	}
	err := service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta)
	require.NoError(t, err)

	// Build resource capability
	err = service.RebuildResourceCapability(ctx, "demo-game", "development", "player")
	require.NoError(t, err)

	// Rebuild proposals
	err = service.RebuildProposalsForResource(ctx, "demo-game", "development", "player")
	require.NoError(t, err)

	proposal, err := model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "resource:player")
	require.NoError(t, err)
	assert.Equal(t, "resource--player", proposal.PageKey)
	assert.Equal(t, "resource", proposal.PageType)
	// With collection_query and identity field, quality should be ready
	assert.Equal(t, "ready", proposal.Quality)
	assert.NotEmpty(t, proposal.PageSpec)
	assert.Len(t, proposal.FunctionDigest, 64)
	assert.Len(t, proposal.SemanticsDigest, 64)
}

func TestContractService_RebuildProposalForFunctionWithoutResource(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	meta := FunctionMetaInput{
		ID:           "player.ban",
		Version:      "1.0.0",
		Enabled:      true,
		Operation:    "ban",
		Capability:   "action",
		Execution:    "sync",
		Summary:      "Ban player",
		InputSchema:  `{"type":"object","properties":{"player_id":{"type":"string"}}}`,
		OutputSchema: `{"type":"object","properties":{"success":{"type":"boolean"}}}`,
	}
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta))
	require.NoError(t, service.RebuildProposalForFunction(ctx, "demo-game", "development", "player.ban"))

	proposal, err := model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "operation:player.ban")
	require.NoError(t, err)
	assert.Equal(t, "operation--player.ban", proposal.PageKey)
	assert.Equal(t, "operation", proposal.PageType)
	assert.Equal(t, "", proposal.ResourceKey)
	assert.NotEmpty(t, proposal.PageSpec)
	assert.Len(t, proposal.FunctionDigest, 64)
	assert.Len(t, proposal.SemanticsDigest, 64)
}

func TestContractService_RebuildProposalForCRUDFunctionWithoutResource(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	meta := FunctionMetaInput{
		ID:           "player.create",
		Version:      "1.0.0",
		Enabled:      true,
		Operation:    "create",
		Capability:   "create",
		Execution:    "sync",
		InputSchema:  `{"type":"object","properties":{"name":{"type":"string"}}}`,
		OutputSchema: `{"type":"object","properties":{"id":{"type":"string"}}}`,
	}
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta))
	require.NoError(t, service.RebuildProposalForFunction(ctx, "demo-game", "development", "player.create"))

	proposal, err := model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "operation:player.create")
	require.NoError(t, err)
	assert.Equal(t, "operation--player.create", proposal.PageKey)
	assert.Equal(t, "operation", proposal.PageType)
	assert.Equal(t, "", proposal.ResourceKey)
}

func TestContractService_RebuildProposalsForResourceFallsBackToStandaloneCRUDProposal(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID:           "player.create",
		Version:      "1.0.0",
		Enabled:      true,
		Resource:     "player",
		Operation:    "create",
		Capability:   "create",
		Execution:    "sync",
		InputSchema:  `{"type":"object","properties":{"name":{"type":"string"}}}`,
		OutputSchema: `{"type":"object","properties":{"id":{"type":"string"}}}`,
	}))
	require.NoError(t, service.RebuildResourceCapability(ctx, "demo-game", "development", "player"))
	require.NoError(t, service.RebuildProposalsForResource(ctx, "demo-game", "development", "player"))

	proposal, err := model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "operation:player.create")
	require.NoError(t, err)
	assert.Equal(t, "operation--player.create", proposal.PageKey)
	assert.Equal(t, "operation", proposal.PageType)
	assert.Equal(t, "player", proposal.ResourceKey)
	assert.Equal(t, "basic", proposal.Quality)
	assert.NotEmpty(t, proposal.PageSpec)

	_, err = model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "resource:player")
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound))
}

func TestContractService_RebuildProposalsForResourceRequiresVerifiableIdentity(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)
	meta := FunctionMetaInput{
		ID:          "inventory.list",
		Version:     "1.0.0",
		Enabled:     true,
		Resource:    "inventory",
		Operation:   "list",
		Capability:  "collection_query",
		Execution:   "sync",
		InputSchema: `{"type":"object","properties":{"page":{"type":"integer"},"page_size":{"type":"integer"}}}`,
	}

	meta.OutputSchema = `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"name":{"type":"string"}}}},"total":{"type":"integer"}}}`
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta))
	require.NoError(t, service.RebuildResourceCapability(ctx, "demo-game", "development", "inventory"))
	require.NoError(t, service.RebuildProposalsForResource(ctx, "demo-game", "development", "inventory"))
	_, err := model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "resource:inventory")
	require.NoError(t, err)

	meta.OutputSchema = `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"},"quantity":{"type":"integer"}}}},"total":{"type":"integer"}}}`
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta))
	require.NoError(t, service.RebuildResourceCapability(ctx, "demo-game", "development", "inventory"))
	require.NoError(t, service.RebuildProposalsForResource(ctx, "demo-game", "development", "inventory"))

	_, err = model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "resource:inventory")
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound), "stale Resource Proposal must be removed when identity is no longer verifiable")
	standalone, err := model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "operation:inventory.list")
	require.NoError(t, err)
	assert.Equal(t, "operation", standalone.PageType)
	assert.Equal(t, "basic", standalone.Quality)
	semantics, err := model.NewCapabilitySemanticsModel(db).FindByScopeAndResourceKey(ctx, "demo-game", "development", "inventory")
	require.NoError(t, err)
	assert.Empty(t, semantics.IdentityField)
	assert.Contains(t, string(semantics.Diagnostics), "resource_identity_not_verifiable")

	meta.OutputSchema = `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"name":{"type":"string"}}}},"total":{"type":"integer"}}}`
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta))
	require.NoError(t, service.RebuildResourceCapability(ctx, "demo-game", "development", "inventory"))
	require.NoError(t, service.RebuildProposalsForResource(ctx, "demo-game", "development", "inventory"))

	resourceProposal, err := model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "resource:inventory")
	require.NoError(t, err)
	assert.Equal(t, "ready", resourceProposal.Quality)
	_, err = model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "operation:inventory.list")
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound), "standalone fallback must be removed after the function is consumed by a Resource Proposal")
}

func TestContractService_RebuildProposalsForResourceConsumesCRUDInResourceProposal(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID:           "player.list",
		Version:      "1.0.0",
		Enabled:      true,
		Resource:     "player",
		Operation:    "list",
		Capability:   "collection_query",
		Execution:    "sync",
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"name":{"type":"string"}}}},"total":{"type":"integer"}}}`,
	}))
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID:           "player.create",
		Version:      "1.0.0",
		Enabled:      true,
		Resource:     "player",
		Operation:    "create",
		Capability:   "create",
		Execution:    "sync",
		InputSchema:  `{"type":"object","properties":{"name":{"type":"string"}}}`,
		OutputSchema: `{"type":"object","properties":{"id":{"type":"string"}}}`,
	}))
	require.NoError(t, service.RebuildResourceCapability(ctx, "demo-game", "development", "player"))
	require.NoError(t, service.RebuildProposalsForResource(ctx, "demo-game", "development", "player"))

	resourceProposal, err := model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "resource:player")
	require.NoError(t, err)
	assert.Equal(t, "resource", resourceProposal.PageType)

	_, err = model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "operation:player.create")
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound))
}

func TestContractService_RebuildProposalsForResourceKeepsUnsafeActionStandalone(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID: "player.list", Version: "1.0.0", Enabled: true, Resource: "player", Operation: "list", Capability: "collection_query", Execution: "sync",
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"}}}}}}`,
	}))
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID: "player.ban", Version: "1.0.0", Enabled: true, Resource: "player", Operation: "ban", Capability: "action", Execution: "sync",
		InputSchema: `{"type":"object","properties":{"id":{"type":"string"},"reason":{"type":"string"}},"required":["id","reason"]}`,
	}))
	require.NoError(t, service.RebuildResourceCapability(ctx, "demo-game", "development", "player"))

	semantics, err := model.NewCapabilitySemanticsModel(db).FindByScopeAndResourceKey(ctx, "demo-game", "development", "player")
	require.NoError(t, err)
	semantics.Actions = model.JSON(`[{"functionId":"player.ban","subject":"resource_item","identityInput":"/id"}]`)
	_, _err1 := model.NewCapabilitySemanticsModel(db).UpsertSemantics(ctx, semantics)
	require.NoError(t, _err1)
	require.NoError(t, service.RebuildProposalsForResource(ctx, "demo-game", "development", "player"))

	proposalModel := model.NewPageProposalModel(db)
	resourceProposal, err := proposalModel.FindByScopeAndKey(ctx, "demo-game", "development", "resource:player")
	require.NoError(t, err)
	var resourcePage spec.PageSpec
	require.NoError(t, json.Unmarshal(resourceProposal.PageSpec, &resourcePage))
	require.NotNil(t, resourcePage.Resource)
	// id (the required identity) + reason are now merged into the resource page as inline form row actions;
	// the standalone operation page is reclaimed (the CRUD absorption rule).
	require.Len(t, resourcePage.Resource.ListView.RowActions, 1)
	action := resourcePage.Resource.ListView.RowActions[0]
	assert.Equal(t, "action.ban", action.BindingID)
	require.NotNil(t, action.Form, "identity+fields action must carry a form")
	assert.NotContains(t, string(action.Form.JSONSchema), "\"id\"")
	assert.True(t, pageHasBinding(resourcePage.Bindings, "action.ban"))

	_, err = proposalModel.FindByScopeAndKey(ctx, "demo-game", "development", "operation:player.ban")
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound), "standalone operation page should be reclaimed")
}

func pageHasBinding(bindings []spec.PageFunctionBinding, bindingID string) bool {
	for _, binding := range bindings {
		if binding.ID == bindingID {
			return true
		}
	}
	return false
}

func TestContractService_RebuildProposalsPreservesAcceptedStatus(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	meta := FunctionMetaInput{
		ID:           "player.list",
		Version:      "1.0.0",
		Enabled:      true,
		Resource:     "player",
		Operation:    "list",
		Capability:   "collection_query",
		Execution:    "sync",
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"}}}},"total":{"type":"integer"}}}`,
	}
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta))
	require.NoError(t, service.RebuildResourceCapability(ctx, "demo-game", "development", "player"))
	require.NoError(t, service.RebuildProposalsForResource(ctx, "demo-game", "development", "player"))

	proposalModel := model.NewPageProposalModel(db)
	proposal, err := proposalModel.FindByScopeAndKey(ctx, "demo-game", "development", "resource:player")
	require.NoError(t, err)
	proposal.Status = dbenum.ProposalStatusAccepted
	proposal.UpdatedBy = "operator"
	require.NoError(t, proposalModel.UpsertProposal(ctx, proposal))

	require.NoError(t, service.RebuildProposalsForResource(ctx, "demo-game", "development", "player"))

	proposal, err = proposalModel.FindByScopeAndKey(ctx, "demo-game", "development", "resource:player")
	require.NoError(t, err)
	assert.Equal(t, dbenum.ProposalStatusAccepted, proposal.Status)
	assert.Equal(t, "operator", proposal.UpdatedBy)
}

func TestContractService_ScopeIsolation(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Create contract in scope 1
	meta := FunctionMetaInput{
		ID:         "player.list",
		Version:    "1.0.0",
		Enabled:    true,
		Resource:   "player",
		Operation:  "list",
		Capability: "collection_query",
	}
	err := service.RebuildContractFromFunctionMeta(ctx, "game-1", "prod", "sdk", meta)
	require.NoError(t, err)

	// Verify scope 1 has the contract
	contracts1, err := service.ListContracts(ctx, "game-1", "prod")
	require.NoError(t, err)
	assert.Len(t, contracts1, 1)

	// Verify scope 2 has no contracts
	contracts2, err := service.ListContracts(ctx, "game-2", "prod")
	require.NoError(t, err)
	assert.Len(t, contracts2, 0)
}

func TestOperationSpecFromContract(t *testing.T) {
	// Test nil contract
	spec := OperationSpecFromContract(nil)
	assert.Empty(t, spec.FunctionID)

	// Test with contract
	contract := &model.FunctionContract{
		FunctionID:   "player.list",
		ResourceKey:  "player",
		OperationKey: "list",
		Capability:   dbenum.CapabilityCollectionQuery,
		Execution:    "sync",
		Risk:         dbenum.RiskSafe,
		Permission:   "player:list",
		Enabled:      true,
	}
	spec = OperationSpecFromContract(contract)
	assert.Equal(t, "player.list", spec.FunctionID)
	assert.Equal(t, "player", spec.ResourceKey)
	assert.Equal(t, "list", spec.Operation)
	assert.Equal(t, "collection_query", string(spec.Capability))
	assert.Equal(t, "sync", string(spec.Execution))
	assert.Equal(t, "safe", string(spec.Risk))
	assert.Equal(t, "player:list", spec.Permission)
	assert.True(t, spec.Enabled)
}

func TestFunctionSpecFromContract(t *testing.T) {
	// Test nil contract
	spec := FunctionSpecFromContract(nil)
	assert.Empty(t, spec.ID)

	// Test with contract
	contract := &model.FunctionContract{
		FunctionID:   "player.list",
		Version:      "1.0.0",
		Enabled:      true,
		Deprecated:   false,
		InputSchema:  []byte(`{"type":"object"}`),
		OutputSchema: []byte(`{"type":"array"}`),
		ResourceKey:  "player",
		OperationKey: "list",
		Capability:   dbenum.CapabilityCollectionQuery,
		Execution:    "sync",
		Risk:         dbenum.RiskSafe,
		Permission:   "player:list",
	}
	spec = FunctionSpecFromContract(contract)
	assert.Equal(t, "player.list", spec.ID)
	assert.Equal(t, "1.0.0", spec.Version)
	assert.True(t, spec.Enabled)
	assert.False(t, spec.Deprecated)
	assert.Equal(t, "player", spec.Resource)
	assert.Equal(t, "list", spec.Operation)
}

func TestJsonMapToApprovalPolicy(t *testing.T) {
	// Test empty map
	policy := ApprovalPolicyFromJSONMap(nil)
	assert.False(t, policy.Required)
	assert.Empty(t, policy.PolicyKey)

	// Test with values
	values := map[string]interface{}{
		"required":  true,
		"policyKey": "high-risk",
	}
	policy = ApprovalPolicyFromJSONMap(values)
	assert.True(t, policy.Required)
	assert.Equal(t, "high-risk", policy.PolicyKey)

	// Test with policy_key (snake_case)
	values2 := map[string]interface{}{
		"required":   true,
		"policy_key": "admin-approval",
	}
	policy2 := ApprovalPolicyFromJSONMap(values2)
	assert.True(t, policy2.Required)
	assert.Equal(t, "admin-approval", policy2.PolicyKey)
}

func TestJsonMapToLocalizedText(t *testing.T) {
	// Test empty map
	text := LocalizedTextFromJSONMap(nil)
	assert.Nil(t, text)

	// Test with values
	values := map[string]interface{}{
		"zh-CN": "玩家列表",
		"en":    "Player List",
	}
	text = LocalizedTextFromJSONMap(values)
	assert.Equal(t, "玩家列表", text["zh-CN"])
	assert.Equal(t, "Player List", text["en"])

	// Test with empty values
	values2 := map[string]interface{}{
		"zh-CN": "",
		"en":    "  ",
	}
	text2 := LocalizedTextFromJSONMap(values2)
	assert.Nil(t, text2)
}

func TestResourceProposalKey(t *testing.T) {
	assert.Equal(t, "resource:player", resourceProposalKey("player"))
	assert.Equal(t, "resource:inventory", resourceProposalKey("inventory"))
	assert.Empty(t, resourceProposalKey(""))
	assert.Empty(t, resourceProposalKey("  "))
}

func TestStandaloneProposalKey(t *testing.T) {
	assert.Equal(t, "operation:mail.send", standaloneProposalKey("operation", "mail.send"))
	assert.Equal(t, "task:reward.batch", standaloneProposalKey("task", "reward.batch"))
	assert.Equal(t, "report:analytics.retention", standaloneProposalKey("report", "analytics.retention"))
	assert.Empty(t, standaloneProposalKey("operation", ""))
}

func TestIsCRUDCapability(t *testing.T) {
	assert.True(t, isCRUDCapability("collection_query"))
	assert.True(t, isCRUDCapability("item_query"))
	assert.True(t, isCRUDCapability("create"))
	assert.True(t, isCRUDCapability("update"))
	assert.True(t, isCRUDCapability("delete"))
	assert.False(t, isCRUDCapability("action"))
	assert.False(t, isCRUDCapability("task"))
	assert.False(t, isCRUDCapability("report"))
	assert.False(t, isCRUDCapability(""))
}

func TestPreserveReviewedSemantics(t *testing.T) {
	// Test nil inputs
	preserveReviewedSemantics(nil, nil, nil)
	preserveReviewedSemantics(nil, &model.CapabilitySemantics{}, nil)
	preserveReviewedSemantics(&model.CapabilitySemantics{}, nil, nil)

	// Test preserving platform_review source
	next := &model.CapabilitySemantics{
		Source: "sdk_explicit",
	}
	existing := &model.CapabilitySemantics{
		Source:            "platform_review",
		UpdatedBy:         "admin",
		IdentityField:     "player_id",
		IdentityFieldType: "string",
		CollectionQueryID: 1,
		CollectionPath:    "/items",
		PageFieldName:     "page",
		PageSizeFieldName: "page_size",
	}
	preserveReviewedSemantics(next, existing, map[uint]struct{}{existing.CollectionQueryID: {}})
	assert.Equal(t, "platform_review", next.Source)
	assert.Equal(t, "admin", next.UpdatedBy)
	assert.Equal(t, "player_id", next.IdentityField)
	assert.Equal(t, "string", next.IdentityFieldType)
	assert.Equal(t, uint(1), next.CollectionQueryID)
	assert.Equal(t, "/items", next.CollectionPath)
	assert.Equal(t, "page", next.PageFieldName)
	assert.Equal(t, "page_size", next.PageSizeFieldName)

	// Test not overwriting with empty values
}

func TestSchemaScalarTypeV2(t *testing.T) {
	tests := []struct {
		input    map[string]json.RawMessage
		expected string
	}{
		{map[string]json.RawMessage{"type": []byte(`"string"`)}, "string"},
		{map[string]json.RawMessage{"type": []byte(`"number"`)}, "number"},
		{map[string]json.RawMessage{"type": []byte(`"integer"`)}, "integer"},
		{map[string]json.RawMessage{"type": []byte(`"boolean"`)}, "boolean"},
		{map[string]json.RawMessage{}, ""},
	}

	for _, tt := range tests {
		result := schemaScalarType(tt.input)
		assert.Equal(t, tt.expected, result)
	}
}

func TestParseJSONSchemaV2(t *testing.T) {
	// Test valid JSON
	schema := parseJSONSchema([]byte(`{"type":"object","properties":{"name":{"type":"string"}}}`))
	assert.NotNil(t, schema)

	// Test empty
	schema = parseJSONSchema([]byte{})
	assert.Nil(t, schema)

	// Test nil
	schema = parseJSONSchema(nil)
	assert.Nil(t, schema)
}

func TestSchemaStringV2(t *testing.T) {
	tests := []struct {
		input    json.RawMessage
		expected string
	}{
		{json.RawMessage(`"hello"`), "hello"},
		{json.RawMessage(`"world"`), "world"},
		{json.RawMessage(`""`), ""},
		{json.RawMessage(`null`), ""},
		{json.RawMessage(`123`), ""},
	}

	for _, tt := range tests {
		result := schemaString(tt.input)
		assert.Equal(t, tt.expected, result)
	}
}

func TestTaskSemanticsByStartFunction(t *testing.T) {
	// Test nil semantics
	result := taskSemanticsByStartFunction(nil)
	assert.Empty(t, result)

	// Test empty tasks
	sem := &model.CapabilitySemantics{
		Tasks: []byte(`[]`),
	}
	result = taskSemanticsByStartFunction(sem)
	assert.Empty(t, result)

	// Test with tasks
	sem2 := &model.CapabilitySemantics{
		Tasks: []byte(`[{"start":{"functionId":"task.start"},"taskId":{"resultPath":"/id"}}]`),
	}
	result = taskSemanticsByStartFunction(sem2)
	assert.Len(t, result, 1)
	assert.Contains(t, result, "task.start")

	// Test with invalid JSON
	sem3 := &model.CapabilitySemantics{
		Tasks: []byte(`invalid json`),
	}
	result = taskSemanticsByStartFunction(sem3)
	assert.Empty(t, result)

	// Test with empty function ID
	sem4 := &model.CapabilitySemantics{
		Tasks: []byte(`[{"start":{"functionId":""},"taskId":{"resultPath":"/id"}}]`),
	}
	result = taskSemanticsByStartFunction(sem4)
	assert.Empty(t, result)

	// Test with multiple tasks
	sem5 := &model.CapabilitySemantics{
		Tasks: []byte(`[{"start":{"functionId":"task1"},"taskId":{"resultPath":"/id"}},{"start":{"functionId":"task2"},"taskId":{"resultPath":"/id"}}]`),
	}
	result = taskSemanticsByStartFunction(sem5)
	assert.Len(t, result, 2)
	assert.Contains(t, result, "task1")
	assert.Contains(t, result, "task2")
}

func TestReportSemanticsByQueryFunction(t *testing.T) {
	// Test nil semantics
	result := reportSemanticsByQueryFunction(nil)
	assert.Empty(t, result)

	// Test empty reports
	sem := &model.CapabilitySemantics{
		Reports: []byte(`[]`),
	}
	result = reportSemanticsByQueryFunction(sem)
	assert.Empty(t, result)

	// Test with reports
	sem2 := &model.CapabilitySemantics{
		Reports: []byte(`[{"query":{"functionId":"report.query"},"datasetPath":"/data"}]`),
	}
	result = reportSemanticsByQueryFunction(sem2)
	assert.Len(t, result, 1)
	assert.Contains(t, result, "report.query")

	// Test with invalid JSON
	sem3 := &model.CapabilitySemantics{
		Reports: []byte(`invalid json`),
	}
	result = reportSemanticsByQueryFunction(sem3)
	assert.Empty(t, result)

	// Test with empty function ID
	sem4 := &model.CapabilitySemantics{
		Reports: []byte(`[{"query":{"functionId":""},"datasetPath":"/data"}]`),
	}
	result = reportSemanticsByQueryFunction(sem4)
	assert.Empty(t, result)

	// Test with multiple reports
	sem5 := &model.CapabilitySemantics{
		Reports: []byte(`[{"query":{"functionId":"report1"},"datasetPath":"/data1"},{"query":{"functionId":"report2"},"datasetPath":"/data2"}]`),
	}
	result = reportSemanticsByQueryFunction(sem5)
	assert.Len(t, result, 2)
	assert.Contains(t, result, "report1")
	assert.Contains(t, result, "report2")
}

// BUG-031 residual regression: each agent re-registration upserts the semantics row and refreshes
// UpdatedAt/ID and other DB metadata; the old computeDigest(semantics) fed the whole struct
// (timestamps included) into the digest, judging "changed" even when content was identical -- in production, each agent restart added +4 snapshot versions per proposal.
func TestSemanticsComparableDigest_StableAcrossRegistrationRefresh(t *testing.T) {
	base := &model.CapabilitySemantics{
		GameID: "g", Env: "e", ResourceKey: "player",
		Version: 3, IdentityField: "player_id", Source: "sdk_explicit",
		Reports: model.JSON(`{"items":[{"functionId":"ops.restart"}],"b":1}`),
	}

	// The read-back shape after re-registration: semantically equivalent content (jsonb key-order/whitespace drift) with all DB metadata changed.
	refreshed := &model.CapabilitySemantics{
		GameID: "g", Env: "e", ResourceKey: "player",
		Version: 3, IdentityField: "player_id", Source: "sdk_explicit",
		Reports:   model.JSON(`{"b": 1, "items": [{"functionId": "ops.restart"}]}`),
		UpdatedAt: time.Now(),
		UpdatedBy: "system",
	}
	refreshed.ID = 99
	refreshed.CreatedAt = time.Now().Add(-time.Hour)

	// The old whole-struct digest is indeed unstable (the root of this bug): same content with different metadata differs.
	assert.NotEqual(t, computeDigest(base), computeDigest(refreshed),
		"old whole-struct digest must be unstable across refresh (documents the residual bug)")

	assert.Equal(t, semanticsComparableDigest(base), semanticsComparableDigest(refreshed),
		"metadata-only refresh must not change the semantics digest")

	changed := *refreshed
	changed.IdentityField = "id"
	assert.NotEqual(t, semanticsComparableDigest(base), semanticsComparableDigest(&changed),
		"real content change must still be detected")

	// nil (no resource/no semantics row) must still produce a stable 64-character digest (column contract),
	// and be equivalent to the all-zero semantics row -- regression: it once returned an empty string and broke the no-resource proposal assertion.
	nilDigest := semanticsComparableDigest(nil)
	assert.Len(t, nilDigest, 64)
	assert.NotEmpty(t, nilDigest)
	assert.Equal(t, nilDigest, semanticsComparableDigest(&model.CapabilitySemantics{}))
	assert.Equal(t, nilDigest, semanticsComparableDigest(nil))
}

func TestSemanticsComparableDigest_IgnoresRowVersion(t *testing.T) {
	v3 := &model.CapabilitySemantics{
		Version: 3, IdentityField: "player_id", Source: "sdk_explicit",
		Actions: model.JSON(`{"a":1}`),
	}
	v4 := *v3
	v4.Version = 4
	assert.Equal(t, semanticsComparableDigest(v3), semanticsComparableDigest(&v4),
		"row version is lifecycle metadata, not semantic content — must not change digest")
}

func TestGeneratedProposalChanged(t *testing.T) {
	// JSONB read-back normalization regression: page_proposals.page_spec/diagnostics are jsonb,
	// Postgres reorders keys/strips whitespace -- fresh marshal and DB read-back bytes are never equal.
	// The digest must use canonical JSON: otherwise every rebuild round the guard reports "changed",
	// proposal version snapshots get flooded (production evidence: one proposal accumulated 261 versions,
	// +11 per rebuild round), and the pages UI fills with piles of phantom changes needing manual handling.
	existingJSONB := &model.PageProposal{
		PageSpec: model.JSON(`{"b":1,"a":{"y":1,"x":[2,3]}}`),
	}
	nextJSONB := &model.PageProposal{
		// Same semantics, different key order/whitespace -- the equivalent shape after jsonb normalization.
		PageSpec: model.JSON(`{"a": {"x": [2, 3], "y": 1}, "b": 1}`),
	}
	assert.False(t, generatedProposalChanged(existingJSONB, nextJSONB),
		"semantically identical PageSpec with different key order must not be reported as changed")

	// Truly different semantics must still be judged changed (canonicalization must not blind the guard).
	assert.True(t, generatedProposalChanged(existingJSONB, &model.PageProposal{
		PageSpec: model.JSON(`{"b":2,"a":{"y":1,"x":[2,3]}}`),
	}))

	// Test with different digests
	existing := &model.PageProposal{
		FunctionDigest: "digest1",
	}
	next := &model.PageProposal{
		FunctionDigest: "digest2",
	}
	changed := generatedProposalChanged(existing, next)
	assert.True(t, changed)

	// Test with same digests
	existing2 := &model.PageProposal{
		FunctionDigest: "digest1",
	}
	next2 := &model.PageProposal{
		FunctionDigest: "digest1",
	}
	changed = generatedProposalChanged(existing2, next2)
	assert.False(t, changed)

	// Test with nil existing
	changed = generatedProposalChanged(nil, &model.PageProposal{})
	assert.True(t, changed)

	// Test with nil next
	changed = generatedProposalChanged(&model.PageProposal{}, nil)
	assert.True(t, changed)

	// Test with both nil
	changed = generatedProposalChanged(nil, nil)
	assert.True(t, changed)
}

func TestContractService_BlockedIssueIsScopedToFunction(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID: "player.ban", Version: "1.0.0", Enabled: false, Resource: "player", Operation: "ban",
		Capability: "action", Execution: "sync",
	}))
	require.NoError(t, service.RebuildProposalForFunction(ctx, "demo-game", "development", "player.ban"))

	issues, err := model.NewBlockedProposalIssueModel(db).ListByScopeAndResourceKey(ctx, "demo-game", "development", "player")
	require.NoError(t, err)
	require.Len(t, issues, 1)
	assert.Equal(t, "player.ban", issues[0].FunctionID)

	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID: "player.mail", Version: "1.0.0", Enabled: true, Resource: "player", Operation: "mail",
		Capability: "action", Execution: "sync",
	}))
	require.NoError(t, service.RebuildProposalForFunction(ctx, "demo-game", "development", "player.mail"))

	issues, err = model.NewBlockedProposalIssueModel(db).ListByScopeAndResourceKey(ctx, "demo-game", "development", "player")
	require.NoError(t, err)
	require.Len(t, issues, 1)
	assert.Equal(t, "player.ban", issues[0].FunctionID)

	_, err = model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "operation:player.ban")
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound))
}

func TestContractService_RebuildResourceCapabilityRecordsSourceConflict(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "openapi", FunctionMetaInput{
		ID: "player.list.rest", Version: "1.0.0", Enabled: true, Resource: "player", Operation: "list-rest",
		Capability: "collection_query", Execution: "sync",
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"}}}}}}`,
	}))
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID: "player.list.sdk", Version: "1.0.0", Enabled: true, Resource: "player", Operation: "list-sdk",
		Capability: "collection_query", Execution: "sync",
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"player_id":{"type":"string"}}}}}}`,
	}))

	require.NoError(t, service.RebuildResourceCapability(ctx, "demo-game", "development", "player"))
	semantics, err := model.NewCapabilitySemanticsModel(db).FindByScopeAndResourceKey(ctx, "demo-game", "development", "player")
	require.NoError(t, err)

	contracts, err := model.NewFunctionContractModel(db).ListByResourceKey(ctx, "demo-game", "development", "player")
	require.NoError(t, err)
	var sdkID uint
	for _, contract := range contracts {
		if contract.FunctionID == "player.list.sdk" {
			sdkID = contract.ID
		}
	}
	assert.Equal(t, sdkID, semantics.CollectionQueryID)

	var conflicts []spec.SemanticConflict
	require.NoError(t, json.Unmarshal(semantics.Conflicts, &conflicts))
	require.Len(t, conflicts, 1)
	assert.Equal(t, "collectionQueryID", conflicts[0].Field)
	assert.Empty(t, conflicts[0].Resolution)
}

func TestContractsForIssue(t *testing.T) {
	// Test nil contract
	result := contractsForIssue(nil)
	assert.Nil(t, result)

	// Test with contract
	contract := &model.FunctionContract{
		FunctionID: "player.ban",
	}
	result = contractsForIssue(contract)
	assert.Len(t, result, 1)
	assert.Equal(t, "player.ban", result[0].FunctionID)
}

func TestFindContractByFunctionID(t *testing.T) {
	// Test empty contracts
	result := findContractByFunctionID(nil, "player.list")
	assert.Nil(t, result)

	// Test with contracts
	contracts := []*model.FunctionContract{
		{FunctionID: "player.list"},
		{FunctionID: "player.get"},
		{FunctionID: "player.create"},
	}

	result = findContractByFunctionID(contracts, "player.list")
	assert.NotNil(t, result)
	assert.Equal(t, "player.list", result.FunctionID)

	result = findContractByFunctionID(contracts, "player.get")
	assert.NotNil(t, result)
	assert.Equal(t, "player.get", result.FunctionID)

	result = findContractByFunctionID(contracts, "player.delete")
	assert.Nil(t, result)

	// Test with nil contract in list
	contracts2 := []*model.FunctionContract{
		nil,
		{FunctionID: "player.list"},
	}
	result = findContractByFunctionID(contracts2, "player.list")
	assert.NotNil(t, result)
	assert.Equal(t, "player.list", result.FunctionID)

	// Test with empty function ID
	result = findContractByFunctionID(contracts, "")
	assert.Nil(t, result)

	// Test with whitespace function ID
	result = findContractByFunctionID(contracts, "  player.list  ")
	assert.NotNil(t, result)
	assert.Equal(t, "player.list", result.FunctionID)
}

func TestConsumedPageBindings(t *testing.T) {
	// Test empty bindings
	result := consumedPageBindings(nil, nil)
	assert.Empty(t, result)

	// Test with bindings and contracts
	bindings := []spec.PageFunctionBinding{
		{FunctionID: "player.list"},
		{FunctionID: "player.get"},
	}
	contracts := []*model.FunctionContract{
		{FunctionID: "player.list"},
		{FunctionID: "player.get"},
		{FunctionID: "player.create"},
	}
	result = consumedPageBindings(bindings, contracts)
	assert.Len(t, result, 2)
	assert.Contains(t, result, "player.list")
	assert.Contains(t, result, "player.get")
	assert.NotContains(t, result, "player.create")

	// Test with binding not in contracts
	bindings2 := []spec.PageFunctionBinding{
		{FunctionID: "player.delete"},
	}
	result = consumedPageBindings(bindings2, contracts)
	assert.Empty(t, result)

	// Test with nil contract in list
	contracts2 := []*model.FunctionContract{
		nil,
		{FunctionID: "player.list"},
	}
	bindings3 := []spec.PageFunctionBinding{
		{FunctionID: "player.list"},
	}
	result = consumedPageBindings(bindings3, contracts2)
	assert.Len(t, result, 1)
	assert.Contains(t, result, "player.list")
}

func TestContractService_RebuildContractFromFunctionMeta_WithTags(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Test with tags
	meta := FunctionMetaInput{
		ID:         "player.ban",
		Version:    "1.0.0",
		Enabled:    true,
		Resource:   "player",
		Operation:  "ban",
		Capability: "action",
		Execution:  "sync",
		Tags:       []string{"admin", "moderation"},
	}

	err := service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta)
	require.NoError(t, err)

	contract, err := service.GetContract(ctx, "demo-game", "development", "player.ban")
	require.NoError(t, err)
	assert.NotNil(t, contract.Tags)
}

func TestContractService_RebuildContractFromFunctionMeta_WithApproval(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Test with approval required
	meta := FunctionMetaInput{
		ID:                "player.ban",
		Version:           "1.0.0",
		Enabled:           true,
		Resource:          "player",
		Operation:         "ban",
		Capability:        "action",
		Execution:         "sync",
		ApprovalRequired:  true,
		ApprovalPolicyKey: "two_person",
	}

	err := service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta)
	require.NoError(t, err)

	contract, err := service.GetContract(ctx, "demo-game", "development", "player.ban")
	require.NoError(t, err)
	assert.Equal(t, true, contract.Approval["required"])
	assert.Equal(t, "two_person", contract.Approval["policyKey"])
}

func TestContractService_RebuildContractFromFunctionMeta_UpdateExisting(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Create initial contract
	meta := FunctionMetaInput{
		ID:         "player.ban",
		Version:    "1.0.0",
		Enabled:    true,
		Resource:   "player",
		Operation:  "ban",
		Capability: "action",
		Execution:  "sync",
	}
	err := service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta)
	require.NoError(t, err)

	// Update contract
	meta.Version = "2.0.0"
	meta.Enabled = false
	err = service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta)
	require.NoError(t, err)

	contract, err := service.GetContract(ctx, "demo-game", "development", "player.ban")
	require.NoError(t, err)
	assert.Equal(t, "2.0.0", contract.Version)
	assert.Equal(t, false, contract.Enabled)
}

func TestContractService_RebuildResourceCapability_EmptyResource(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Rebuild for non-existent resource
	err := service.RebuildResourceCapability(ctx, "demo-game", "development", "nonexistent")
	require.NoError(t, err)

	// Verify no capability was created
	caps, err := service.ListResourceCapabilities(ctx, "demo-game", "development")
	require.NoError(t, err)
	assert.Empty(t, caps)
}

func TestContractService_RebuildProposalsForResource_NoSemantics(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Create contract but no semantics
	meta := FunctionMetaInput{
		ID:         "player.list",
		Version:    "1.0.0",
		Enabled:    true,
		Resource:   "player",
		Operation:  "list",
		Capability: "collection_query",
		Execution:  "sync",
	}
	err := service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta)
	require.NoError(t, err)

	// Rebuild proposals without semantics
	err = service.RebuildProposalsForResource(ctx, "demo-game", "development", "player")
	require.NoError(t, err)
}

func TestContractService_RebuildProposalForFunction_EmptyFunctionID(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Test with empty function ID
	err := service.RebuildProposalForFunction(ctx, "demo-game", "development", "")
	require.NoError(t, err)

	// Test with whitespace function ID
	err = service.RebuildProposalForFunction(ctx, "demo-game", "development", "  ")
	require.NoError(t, err)
}

func TestContractService_RebuildProposalForFunction_NonExistentFunction(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Test with non-existent function
	err := service.RebuildProposalForFunction(ctx, "demo-game", "development", "nonexistent")
	require.NoError(t, err)
}

func TestContractService_RebuildProposalForFunction_CRUDWithResource(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Create CRUD function with resource
	meta := FunctionMetaInput{
		ID:         "player.list",
		Version:    "1.0.0",
		Enabled:    true,
		Resource:   "player",
		Operation:  "list",
		Capability: "collection_query",
		Execution:  "sync",
	}
	err := service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta)
	require.NoError(t, err)

	// Rebuild proposal for CRUD function with resource
	err = service.RebuildProposalForFunction(ctx, "demo-game", "development", "player.list")
	require.NoError(t, err)

	// Verify no standalone proposal was created (CRUD with resource should be skipped)
	_, err = model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "operation:player.list")
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound))
}

func TestFunctionSpecsByScope(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	contractModel := model.NewFunctionContractModel(db)

	// Create some contracts
	require.NoError(t, contractModel.UpsertContract(ctx, &model.FunctionContract{
		GameID:      "demo-game",
		Env:         "development",
		FunctionID:  "player.list",
		Version:     "1.0.0",
		Enabled:     true,
		ResourceKey: "player",
	}))
	require.NoError(t, contractModel.UpsertContract(ctx, &model.FunctionContract{
		GameID:      "demo-game",
		Env:         "development",
		FunctionID:  "player.get",
		Version:     "1.0.0",
		Enabled:     true,
		ResourceKey: "player",
	}))

	// Test FunctionSpecsByScope
	specs, err := FunctionSpecsByScope(ctx, contractModel, "demo-game", "development")
	require.NoError(t, err)
	assert.Len(t, specs, 2)
	assert.Contains(t, specs, "player.list")
	assert.Contains(t, specs, "player.get")
	assert.Equal(t, "1.0.0", specs["player.list"].Version)
	assert.Equal(t, "player", specs["player.list"].Resource)

	// Test with empty scope
	specs, err = FunctionSpecsByScope(ctx, contractModel, "nonexistent", "development")
	require.NoError(t, err)
	assert.Empty(t, specs)
}

func TestFunctionSpecsFromContracts(t *testing.T) {
	// Test nil contracts
	specs := FunctionSpecsFromContracts(nil)
	assert.Empty(t, specs)

	// Test with contracts
	contracts := []*model.FunctionContract{
		{FunctionID: "player.list", Version: "1.0.0", Enabled: true, ResourceKey: "player"},
		{FunctionID: "player.get", Version: "1.0.0", Enabled: true, ResourceKey: "player"},
	}
	specs = FunctionSpecsFromContracts(contracts)
	assert.Len(t, specs, 2)
	assert.Contains(t, specs, "player.list")
	assert.Contains(t, specs, "player.get")

	// Test with nil contract in list
	contracts2 := []*model.FunctionContract{
		nil,
		{FunctionID: "player.list", Version: "1.0.0", Enabled: true, ResourceKey: "player"},
	}
	specs = FunctionSpecsFromContracts(contracts2)
	assert.Len(t, specs, 1)
	assert.Contains(t, specs, "player.list")

	// Test with empty function ID
	contracts3 := []*model.FunctionContract{
		{FunctionID: "", Version: "1.0.0", Enabled: true, ResourceKey: "player"},
		{FunctionID: "  ", Version: "1.0.0", Enabled: true, ResourceKey: "player"},
	}
	specs = FunctionSpecsFromContracts(contracts3)
	assert.Empty(t, specs)
}

func TestContractService_RebuildAllProposals(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Create contracts for multiple resources
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID: "player.list", Version: "1.0.0", Enabled: true, Resource: "player", Operation: "list",
		Capability: "collection_query", Execution: "sync",
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"}}}},"total":{"type":"integer"}}}`,
	}))
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", FunctionMetaInput{
		ID: "order.list", Version: "1.0.0", Enabled: true, Resource: "order", Operation: "list",
		Capability: "collection_query", Execution: "sync",
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"}}}},"total":{"type":"integer"}}}`,
	}))

	// Build resource capabilities
	require.NoError(t, service.RebuildResourceCapability(ctx, "demo-game", "development", "player"))
	require.NoError(t, service.RebuildResourceCapability(ctx, "demo-game", "development", "order"))

	// Rebuild all proposals
	err := service.RebuildAllProposals(ctx, "demo-game", "development")
	require.NoError(t, err)

	// Verify proposals were created for both resources
	playerProposal, err := model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "resource:player")
	require.NoError(t, err)
	assert.Equal(t, "resource", playerProposal.PageType)

	orderProposal, err := model.NewPageProposalModel(db).FindByScopeAndKey(ctx, "demo-game", "development", "resource:order")
	require.NoError(t, err)
	assert.Equal(t, "resource", orderProposal.PageType)
}

func TestContractService_RebuildAllProposals_EmptyScope(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Rebuild all proposals for empty scope
	err := service.RebuildAllProposals(ctx, "nonexistent", "development")
	require.NoError(t, err)
}

func TestExportHandler_NewExportHandler(t *testing.T) {
	db := setupTestDB(t)
	service := NewDataExportService(db)
	handler := NewExportHandler(service)
	assert.NotNil(t, handler)
	assert.NotNil(t, handler.service)
}

func TestContractService_InferIdentityField(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Create contract with identity field in input schema
	meta := FunctionMetaInput{
		ID:          "player.get",
		Version:     "1.0.0",
		Enabled:     true,
		Resource:    "player",
		Operation:   "get",
		Capability:  "item_query",
		Execution:   "sync",
		InputSchema: `{"type":"object","properties":{"player_id":{"type":"string"}},"required":["player_id"]}`,
	}
	err := service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta)
	require.NoError(t, err)

	// Build resource capability
	err = service.RebuildResourceCapability(ctx, "demo-game", "development", "player")
	require.NoError(t, err)

	// Check semantics
	semantics, err := model.NewCapabilitySemanticsModel(db).FindByScopeAndResourceKey(ctx, "demo-game", "development", "player")
	require.NoError(t, err)
	// Identity field inference depends on the schema structure
	// The test verifies the function runs without error
	assert.NotNil(t, semantics)
}

func TestContractService_SemanticSourceForContract(t *testing.T) {
	// Test with different sources
	tests := []struct {
		source   string
		expected spec.SemanticSource
	}{
		{"sdk", "sdk_explicit"},
		{"openapi", "openapi_rest"},
		{"manual", "sdk_explicit"}, // non-openapi defaults to sdk_explicit
		{"", "sdk_explicit"},       // empty defaults to sdk_explicit
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			contract := &model.FunctionContract{
				Source: tt.source,
			}
			result := semanticSourceForContract(contract)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestContractService_SemanticSourceForContracts(t *testing.T) {
	// Test empty contracts - default is sdk_explicit
	result := semanticSourceForContracts(nil)
	assert.Equal(t, "sdk_explicit", result)

	// Test with single source
	contracts := []*model.FunctionContract{
		{Source: "sdk"},
	}
	result = semanticSourceForContracts(contracts)
	assert.Equal(t, "sdk_explicit", result)

	// Test with multiple same sources
	contracts2 := []*model.FunctionContract{
		{Source: "sdk"},
		{Source: "sdk"},
	}
	result = semanticSourceForContracts(contracts2)
	assert.Equal(t, "sdk_explicit", result)

	// Test with mixed sources (priority: sdk > openapi > manual)
	contracts3 := []*model.FunctionContract{
		{Source: "manual"},
		{Source: "openapi"},
		{Source: "sdk"},
	}
	result = semanticSourceForContracts(contracts3)
	assert.Equal(t, "sdk_explicit", result)

	contracts4 := []*model.FunctionContract{
		{Source: "manual"},
		{Source: "openapi"},
	}
	result = semanticSourceForContracts(contracts4)
	assert.Equal(t, "openapi_rest", result)

	contracts5 := []*model.FunctionContract{
		{Source: "manual"},
	}
	result = semanticSourceForContracts(contracts5)
	assert.Equal(t, "sdk_explicit", result) // default is sdk_explicit
}

func TestContractService_PreserveReviewedSemantics(t *testing.T) {
	// Test preserving platform_review source with all fields
	next := &model.CapabilitySemantics{
		Source: "sdk_explicit",
	}
	existing := &model.CapabilitySemantics{
		Source:            "platform_review",
		UpdatedBy:         "admin",
		IdentityField:     "player_id",
		IdentityFieldType: "string",
		CollectionQueryID: 1,
		CollectionPath:    "/items",
		PageFieldName:     "page",
		PageSizeFieldName: "page_size",
	}
	preserveReviewedSemantics(next, existing, map[uint]struct{}{existing.CollectionQueryID: {}})
	assert.Equal(t, "platform_review", next.Source)
	assert.Equal(t, "admin", next.UpdatedBy)
	assert.Equal(t, "player_id", next.IdentityField)
	assert.Equal(t, "string", next.IdentityFieldType)
	assert.Equal(t, uint(1), next.CollectionQueryID)
	assert.Equal(t, "/items", next.CollectionPath)
	assert.Equal(t, "page", next.PageFieldName)
	assert.Equal(t, "page_size", next.PageSizeFieldName)

	// Test not preserving non-platform_review source
	next2 := &model.CapabilitySemantics{
		Source: "sdk_explicit",
	}
	existing2 := &model.CapabilitySemantics{
		Source:            "sdk",
		UpdatedBy:         "developer",
		IdentityField:     "order_id",
		IdentityFieldType: "string",
		CollectionQueryID: 2,
		CollectionPath:    "/orders",
		PageFieldName:     "page_num",
		PageSizeFieldName: "limit",
	}
	preserveReviewedSemantics(next2, existing2, map[uint]struct{}{existing2.CollectionQueryID: {}})
	assert.Equal(t, "sdk_explicit", next2.Source)
	assert.Empty(t, next2.UpdatedBy)
	assert.Empty(t, next2.IdentityField)
}

func TestContractValidationErrorV2(t *testing.T) {
	// Test empty diagnostics
	result := contractValidationError(nil)
	assert.Nil(t, result)

	// Test with diagnostics
	diags := []spec.Diagnostic{
		{Severity: spec.SeverityError, Message: "error"},
	}
	result2 := contractValidationError(diags)
	assert.NotNil(t, result2)
	assert.Contains(t, result2.Error(), "error")
}

func TestContractService_GeneratedProposalUsesTermDictionary(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	require.NoError(t, db.Create(&model.TermDictionary{
		Domain: "resource", TermKey: "item", Alias: "inventory",
		Display: map[string]string{"zh-CN": "道具", "en-US": "Item"}, SortOrder: 30,
	}).Error)
	require.NoError(t, db.Create(&model.TermDictionary{
		Domain: "operation", TermKey: "consume", Alias: "consume",
		Display: map[string]string{"zh-CN": "消耗", "en-US": "Consume"}, SortOrder: 100,
	}).Error)

	meta := FunctionMetaInput{
		ID:           "inventory.consume",
		Version:      "1.0.0",
		Enabled:      true,
		InputSchema:  `{"type":"object","properties":{"playerId":{"type":"string"},"itemId":{"type":"string"}},"required":["playerId","itemId"]}`,
		OutputSchema: `{"type":"object","properties":{"success":{"type":"boolean"}}}`,
		Resource:     "inventory",
		Operation:    "consume",
		Capability:   "action",
		Execution:    "sync",
		Risk:         "safe",
	}
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta))
	require.NoError(t, service.RebuildProposalForFunction(ctx, "demo-game", "development", "inventory.consume"))

	proposalModel := model.NewPageProposalModel(db)
	proposal, err := proposalModel.FindByScopeAndKey(ctx, "demo-game", "development", "operation:inventory.consume")
	require.NoError(t, err)

	var page spec.PageSpec
	require.NoError(t, json.Unmarshal(proposal.PageSpec, &page))
	assert.Equal(t, "inventory", page.Category.Key)

	// The title has no summary, falling back to the operation term
	assert.Equal(t, "消耗", page.Title["zh-CN"])
	assert.Equal(t, "Consume", page.Title["en-US"])
}

// F12: on registration, a schema breaking change is written into the contract's Diagnostics (registration is not blocked).
func TestContractService_SchemaBreakingChangeWritesDiagnostics(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	base := FunctionMetaInput{
		ID:          "player.ban",
		Version:     "1.0.0",
		Enabled:     true,
		Resource:    "player",
		Operation:   "ban",
		Capability:  "action",
		Execution:   "sync",
		InputSchema: `{"type":"object","properties":{"playerId":{"type":"string"},"reason":{"type":"string"}}}`,
	}

	// First registration: no schema diff alert
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", base))
	contract, err := service.GetContract(ctx, "demo-game", "development", "player.ban")
	require.NoError(t, err)
	assert.NotContains(t, string(contract.Diagnostics), "schema_breaking_change")

	// Second registration: removing the reason field = breaking -> Diagnostics gains an alert,
	// and registration itself still succeeds (not blocked)
	breaking := base
	breaking.InputSchema = `{"type":"object","properties":{"playerId":{"type":"string"}}}`
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", breaking))
	contract, err = service.GetContract(ctx, "demo-game", "development", "player.ban")
	require.NoError(t, err)
	assert.Contains(t, string(contract.Diagnostics), "schema_breaking_change")
	assert.Contains(t, string(contract.Diagnostics), "inputSchema$/reason")

	// Compatible change (new optional field): no alert produced
	compatible := base
	compatible.InputSchema = `{"type":"object","properties":{"playerId":{"type":"string"},"reason":{"type":"string"},"level":{"type":"integer"}}}`
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", compatible))
	contract, err = service.GetContract(ctx, "demo-game", "development", "player.ban")
	require.NoError(t, err)
	var schema map[string]interface{}
	require.NoError(t, json.Unmarshal(contract.InputSchema, &schema))
	props, ok := schema["properties"].(map[string]interface{})
	require.True(t, ok)
	assert.Contains(t, props, "level")
}

// F13: contract updates write a function.contract_updated audit (with diff summary); the first registration writes none.
func TestContractService_ContractUpdateAudit(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	store := audit.NewInMemoryAuditStore()
	auditSvc := audit.NewAuditService(store, nil)
	service := NewContractService(db).WithAuditService(auditSvc)

	meta := FunctionMetaInput{
		ID:          "player.ban",
		Version:     "1.0.0",
		Enabled:     true,
		Resource:    "player",
		Operation:   "ban",
		Capability:  "action",
		Execution:   "sync",
		InputSchema: `{"type":"object","properties":{"playerId":{"type":"string"},"reason":{"type":"string"}}}`,
	}

	// First registration writes no contract_updated
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta))
	records, _, err := store.List(audit.AuditFilter{EventType: []audit.AuditEventType{audit.EventFunctionContractUpdated}}, audit.AuditPage{})
	require.NoError(t, err)
	assert.Empty(t, records)

	// Update with a breaking change: write an audit with a diff summary
	meta.InputSchema = `{"type":"object","properties":{"playerId":{"type":"string"}}}`
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta))
	records, _, err = store.List(audit.AuditFilter{EventType: []audit.AuditEventType{audit.EventFunctionContractUpdated}}, audit.AuditPage{})
	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.Equal(t, "function.contract_updated", string(records[0].EventType))
	assert.Equal(t, "player.ban", records[0].Resource.ID)
	breaking := auditBreakList(records[0])
	assert.NotEmpty(t, breaking)

	// Updates without breaking also write an audit (the change fact itself is worth recording), but breaking is empty
	meta.InputSchema = `{"type":"object","properties":{"playerId":{"type":"string"},"note":{"type":"string"}}}`
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta))
	records, _, err = store.List(audit.AuditFilter{EventType: []audit.AuditEventType{audit.EventFunctionContractUpdated}}, audit.AuditPage{})
	require.NoError(t, err)
	assert.Len(t, records, 2)
}

func auditBreakList(record *audit.AuditRecord) []string {
	switch v := record.Details["breaking"].(type) {
	case []interface{}:
		out := make([]string, 0, len(v))
		for _, item := range v {
			out = append(out, fmt.Sprint(item))
		}
		return out
	case []string:
		return v
	default:
		return nil
	}
}

// F: schema breaking changes write to the alert center (dedup: identical changes are not repeated).
func TestContractService_SchemaBreakingChangeCreatesAlert(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	service := NewContractService(db)

	meta := FunctionMetaInput{
		ID:          "player.ban",
		Version:     "1.0.0",
		Enabled:     true,
		Resource:    "player",
		Operation:   "ban",
		Capability:  "action",
		Execution:   "sync",
		InputSchema: `{"type":"object","properties":{"playerId":{"type":"string"},"reason":{"type":"string"}}}`,
	}

	// First registration: no alert
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta))
	alerts, _, err := service.alertModel.List(ctx, model.ListAlertsOptions{Source: "contract"})
	require.NoError(t, err)
	assert.Empty(t, alerts)

	// Duplicate registration with the same schema: still no alert
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta))
	alerts, _, err = service.alertModel.List(ctx, model.ListAlertsOptions{Source: "contract"})
	require.NoError(t, err)
	assert.Empty(t, alerts)

	// breaking: removing the reason field -> an alert is produced
	meta.InputSchema = `{"type":"object","properties":{"playerId":{"type":"string"}}}`
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta))
	alerts, _, err = service.alertModel.List(ctx, model.ListAlertsOptions{Source: "contract"})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, "schema_diff", alerts[0].Type)
	assert.Equal(t, "warning", alerts[0].Level)
	assert.Contains(t, alerts[0].Message, "player.ban")

	// Re-registering the same breaking change: same fingerprint, no duplicate alert
	require.NoError(t, service.RebuildContractFromFunctionMeta(ctx, "demo-game", "development", "sdk", meta))
	alerts, _, err = service.alertModel.List(ctx, model.ListAlertsOptions{Source: "contract"})
	require.NoError(t, err)
	assert.Len(t, alerts, 1)
}

// SDK re-registration (input.TimeoutMs=0, the descriptor lacks this field) must not zero out a budget
// already declared by the OpenAPI upload path; an explicitly declared value overrides it.
func TestBackfillInputFromClassification_PreservesDeclaredTimeout(t *testing.T) {
	existing := &model.FunctionContract{TimeoutMs: 15000}

	input := &spec.FunctionContractInput{ID: "player.ban", TimeoutMs: 0}
	backfillInputFromClassification(input, existing)
	if input.TimeoutMs != 15000 {
		t.Fatalf("undeclared re-registration must keep existing budget, got %d", input.TimeoutMs)
	}

	input = &spec.FunctionContractInput{ID: "player.ban", TimeoutMs: 5000}
	backfillInputFromClassification(input, existing)
	if input.TimeoutMs != 5000 {
		t.Fatalf("explicit declaration must win, got %d", input.TimeoutMs)
	}
}
