package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/testdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// setupTestDBFileV9 has the same migration set as setupTestDB but uses a temporary file database:
// multiple connections in the pool share one physical database, so trigger/table changes are
// stably visible to later queries (":memory:" gives each connection its own database and trigger-based cases fail randomly).
// synchronous(OFF): the file database's AutoMigrate fsync would drag down the package timeout on slow disks.
func setupTestDBFileV9(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.TempDir()+"/cov9.db?_pragma=synchronous(OFF)"), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, db.AutoMigrate(
		&model.Admin{},
		&model.Role{},
		&model.Permission{},
		&model.AdminRole{},
		&model.RolePermission{},
		&model.FunctionContract{},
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

// tableNameV9 resolves the physical table name for a gorm model.
func tableNameV9(t *testing.T, db *gorm.DB, mdl interface{}) string {
	t.Helper()
	stmt := &gorm.Statement{DB: db}
	require.NoError(t, stmt.Parse(mdl))
	return stmt.Table
}

// stubTableV9 replaces the original table with an empty table holding only an id column: a SELECT
// naming specific columns reports "no such column", used to trigger the query error branch (not missing-table).
func stubTableV9(t *testing.T, db *gorm.DB, mdl interface{}) {
	t.Helper()
	table := tableNameV9(t, db, mdl)
	require.NoError(t, db.Exec("DROP TABLE IF EXISTS "+table).Error)
	require.NoError(t, db.Exec("CREATE TABLE "+table+" (id integer primary key)").Error)
}

// abortWritesV9 creates a RAISE(ABORT) trigger on a table: SELECTs work, writes fail.
func abortWritesV9(t *testing.T, db *gorm.DB, mdl interface{}, events ...string) {
	t.Helper()
	table := tableNameV9(t, db, mdl)
	for _, event := range events {
		sql := "CREATE TRIGGER abort_" + table + "_" + event + " BEFORE " + event +
			" ON " + table + " BEGIN SELECT RAISE(ABORT, '" + event + " blocked'); END"
		require.NoError(t, db.Exec(sql).Error)
	}
}

// abortDeletesWhenV9 creates a DELETE blocking trigger with a WHEN condition,
// used to make only specific rows' hard deletes fail (the standalone proposal delete path is an
// Unscoped DELETE; only the DELETE statement can be intercepted; the condition references the deleted row via OLD).
func abortDeletesWhenV9(t *testing.T, db *gorm.DB, mdl interface{}, when string) {
	t.Helper()
	table := tableNameV9(t, db, mdl)
	sql := "CREATE TRIGGER abort_" + table + "_delete_when BEFORE DELETE ON " + table +
		" WHEN " + when + " BEGIN SELECT RAISE(ABORT, 'DELETE blocked'); END"
	require.NoError(t, db.Exec(sql).Error)
}

func registerPlayerListV9(t *testing.T, svc *ContractService, ctx context.Context, gameID, env, resource, functionID string) {
	t.Helper()
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, gameID, env, "sdk", FunctionMetaInput{
		ID:           functionID,
		Version:      "1.0.0",
		Enabled:      true,
		Resource:     resource,
		Operation:    "list",
		Capability:   "collection_query",
		Execution:    "sync",
		InputSchema:  `{"type":"object","properties":{"page":{"type":"integer"},"page_size":{"type":"integer"}}}`,
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"name":{"type":"string"}}}},"total":{"type":"integer"}}}`,
	}))
}

// WithAlertModel (0% -> injection/chaining) and mustParseRisk fallback branches.
func TestWithAlertModelAndMustParseRiskV9(t *testing.T) {
	db := setupTestDBFileV9(t)
	svc := NewContractService(db)
	alerts := model.NewAlertModel(db)
	returned := svc.WithAlertModel(alerts)
	assert.Same(t, svc, returned)
	svc.WithAlertModel(nil)

	assert.Equal(t, dbenum.RiskSafe, mustParseRisk("totally-unknown"))
	assert.Equal(t, dbenum.RiskHigh, mustParseRisk("high"))
}

// Pure function branches: requiredSchemaFields invalid JSON, inferCollectionFields nil contract,
// empty convChain, and both composite page branches of pageShapeMatchesType.
func TestPureHelpersV9(t *testing.T) {
	assert.Nil(t, requiredSchemaFields(map[string]json.RawMessage{"required": json.RawMessage(`[1,2]`)}))
	assert.Nil(t, requiredSchemaFields(nil))

	inferCollectionFields(&model.CapabilitySemantics{}, nil)

	assert.Nil(t, convChain(nil))

	assert.True(t, pageShapeMatchesType(spec.PageSpec{
		Type:      spec.PageTypeComposite,
		Composite: &spec.CompositePageSpec{Sections: []spec.CompositeSection{{}}},
	}))
	assert.False(t, pageShapeMatchesType(spec.PageSpec{
		Type:      spec.PageTypeComposite,
		Composite: &spec.CompositePageSpec{},
	}))
}

// inferIdentityField: non-scalar candidate field (skip -> no candidates) and multiple candidates (ambiguous) branches.
func TestInferIdentityFieldBranchesV9(t *testing.T) {
	sem := &model.CapabilitySemantics{ResourceKey: "player", CollectionQueryID: 1}
	contract := &model.FunctionContract{
		FunctionID:   "player.list",
		OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"object"}}}}}}`),
	}
	contract.ID = 1
	inferIdentityField(sem, []*model.FunctionContract{contract})
	assert.Empty(t, sem.IdentityField)
	assert.Contains(t, string(sem.Diagnostics), "resource_identity_not_verifiable")

	semAmbiguous := &model.CapabilitySemantics{ResourceKey: "player", CollectionQueryID: 1}
	ambiguous := &model.FunctionContract{
		FunctionID:   "player.list",
		OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"player_id":{"type":"string"}}}}}}`),
	}
	ambiguous.ID = 1
	inferIdentityField(semAmbiguous, []*model.FunctionContract{ambiguous})
	assert.Empty(t, semAmbiguous.IdentityField)
	assert.Contains(t, string(semAmbiguous.Diagnostics), "resource_identity_ambiguous")
}

// schema diff: mixed findings (breaking + compatible) -> non-breaking entries are skipped by continue;
// the same breaking change reappearing -> the alert is skipped by fingerprint dedup.
func TestSchemaDiffMixedFindingsAndAlertDedupV9(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewContractService(db)

	base := FunctionMetaInput{
		ID:           "mail.purge",
		Version:      "1.0.0",
		Enabled:      true,
		Resource:     "mail",
		Operation:    "purge",
		Capability:   "action",
		Execution:    "sync",
		InputSchema:  `{"type":"object","properties":{"keep":{"type":"string"}}}`,
		OutputSchema: `{"type":"object","properties":{"a":{"type":"string"},"b":{"type":"string"}}}`,
	}
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g9", "e9", "sdk", base))

	// v2: remove b (breaking) + add c (compatible) -> mixed findings + an alert persisted.
	v2 := base
	v2.OutputSchema = `{"type":"object","properties":{"a":{"type":"string"},"c":{"type":"string"}}}`
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g9", "e9", "sdk", v2))

	var alertCount int64
	require.NoError(t, db.Model(&model.Alert{}).Count(&alertCount).Error)
	require.Equal(t, int64(1), alertCount)

	// Fall back to v1 (removing c -> a new alert with a different fingerprint).
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g9", "e9", "sdk", base))
	require.NoError(t, db.Model(&model.Alert{}).Count(&alertCount).Error)
	require.Equal(t, int64(2), alertCount)

	// v2 again: breaking findings exactly identical to the first time -> hits the existing alert, skips creation.
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g9", "e9", "sdk", v2))
	require.NoError(t, db.Model(&model.Alert{}).Count(&alertCount).Error)
	assert.Equal(t, int64(2), alertCount)
}

// Alert write failures only log; audit service write failures likewise do not affect the registration main flow.
func TestWarnAndAuditFailurePathsV9(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()

	// The audit store points at a closed database: Log must fail -> the slog.Warn branch.
	auditStore, err := audit.NewSQLAuditStore(newClosedServiceDB(t))
	require.NoError(t, err)
	svc := NewContractService(db).WithAuditService(audit.NewAuditService(auditStore, nil))

	base := FunctionMetaInput{
		ID:           "gift.clear",
		Version:      "1.0.0",
		Enabled:      true,
		Resource:     "gift",
		Operation:    "clear",
		Capability:   "action",
		Execution:    "sync",
		OutputSchema: `{"type":"object","properties":{"x":{"type":"string"}}}`,
	}
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g9", "e9", "sdk", base))

	// Alert insert blocked by a trigger: Create fails -> the warn branch.
	abortWritesV9(t, db, &model.Alert{}, "INSERT")
	base.OutputSchema = `{"type":"object","properties":{"y":{"type":"string"}}}`
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g9", "e9", "sdk", base))
}

// RebuildResourceCapability's various write/query error branches.
func TestRebuildResourceCapabilityErrorBranchesV9(t *testing.T) {
	ctx := context.Background()

	t.Run("capability find error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		registerPlayerListV9(t, svc, ctx, "g9", "e9", "player", "player.list")
		require.NoError(t, svc.RebuildResourceCapability(ctx, "g9", "e9", "player"))
		stubTableV9(t, db, &model.ResourceCapability{})
		err := svc.RebuildResourceCapability(ctx, "g9", "e9", "player")
		assert.ErrorContains(t, err, "find existing resource capability")
	})

	t.Run("capability upsert error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		registerPlayerListV9(t, svc, ctx, "g9", "e9", "player", "player.list")
		abortWritesV9(t, db, &model.ResourceCapability{}, "INSERT")
		err := svc.RebuildResourceCapability(ctx, "g9", "e9", "player")
		assert.ErrorContains(t, err, "upsert resource capability")
	})

	t.Run("semantics find error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		registerPlayerListV9(t, svc, ctx, "g9", "e9", "player", "player.list")
		stubTableV9(t, db, &model.CapabilitySemantics{})
		err := svc.RebuildResourceCapability(ctx, "g9", "e9", "player")
		assert.ErrorContains(t, err, "find existing capability semantics")
	})

	t.Run("semantics upsert error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		registerPlayerListV9(t, svc, ctx, "g9", "e9", "player", "player.list")
		abortWritesV9(t, db, &model.CapabilitySemantics{}, "INSERT")
		err := svc.RebuildResourceCapability(ctx, "g9", "e9", "player")
		assert.ErrorContains(t, err, "upsert capability semantics")
	})

	t.Run("semantic version create error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		registerPlayerListV9(t, svc, ctx, "g9", "e9", "player", "player.list")
		abortWritesV9(t, db, &model.CapabilitySemanticVersion{}, "INSERT")
		err := svc.RebuildResourceCapability(ctx, "g9", "e9", "player")
		assert.ErrorContains(t, err, "create semantic version")
	})

	t.Run("semantics delete error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		registerPlayerListV9(t, svc, ctx, "g9", "e9", "player", "player.list")
		require.NoError(t, svc.RebuildResourceCapability(ctx, "g9", "e9", "player"))
		require.NoError(t, svc.contractModel.DeleteByScopeAndFunctionID(ctx, "g9", "e9", "player.list"))
		// Soft delete goes through UPDATE: blocking UPDATE makes the deletion fail.
		abortWritesV9(t, db, &model.CapabilitySemantics{}, "UPDATE")
		err := svc.RebuildResourceCapability(ctx, "g9", "e9", "player")
		assert.ErrorContains(t, err, "delete capability semantics")
	})
}

// RebuildProposalsForResource: digest drift write-back, list errors, proposal write errors,
// standalone proposal write errors, resolveBlockedIssue errors, and consumed reclaim plus reclaim failure.
func TestRebuildProposalsErrorBranchesV9(t *testing.T) {
	ctx := context.Background()
	gameID, env := "g9", "e9"

	buildResource := func(t *testing.T) (*gorm.DB, *ContractService) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		registerPlayerListV9(t, svc, ctx, gameID, env, "player", "player.list")
		require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, gameID, env, "sdk", FunctionMetaInput{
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
		require.NoError(t, svc.RebuildResourceCapability(ctx, gameID, env, "player"))
		require.NoError(t, svc.RebuildProposalsForResource(ctx, gameID, env, "player"))
		return db, svc
	}

	t.Run("digest drift triggers semantics update", func(t *testing.T) {
		db, svc := buildResource(t)
		require.NoError(t, db.Model(&model.CapabilitySemantics{}).
			Where("game_id = ? AND env = ? AND resource_key = ?", gameID, env, "player").
			Update("source_digest", "stale-digest").Error)
		require.NoError(t, svc.RebuildProposalsForResource(ctx, gameID, env, "player"))
		semantics, err := model.NewCapabilitySemanticsModel(db).FindByScopeAndResourceKey(ctx, gameID, env, "player")
		require.NoError(t, err)
		assert.NotEqual(t, "stale-digest", semantics.SourceDigest)
	})

	t.Run("list contracts error", func(t *testing.T) {
		db, svc := buildResource(t)
		stubTableV9(t, db, &model.FunctionContract{})
		err := svc.RebuildProposalsForResource(ctx, gameID, env, "player")
		assert.ErrorContains(t, err, "list contracts")
	})

	t.Run("rebuild all continues on per-resource error", func(t *testing.T) {
		db, svc := buildResource(t)
		stubTableV9(t, db, &model.FunctionContract{})
		assert.NoError(t, svc.RebuildAllProposals(ctx, gameID, env))
	})

	t.Run("resource proposal upsert error", func(t *testing.T) {
		db, svc := buildResource(t)
		// The resource page proposal already exists: upsert goes through UPDATE; creation goes through INSERT; block both.
		abortWritesV9(t, db, &model.PageProposal{}, "INSERT", "UPDATE")
		err := svc.RebuildProposalsForResource(ctx, gameID, env, "player")
		assert.Error(t, err)
	})

	t.Run("standalone proposal upsert error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, gameID, env, "sdk", FunctionMetaInput{
			ID:           "player.get",
			Version:      "1.0.0",
			Enabled:      true,
			Resource:     "player",
			Operation:    "get",
			Capability:   "item_query",
			Execution:    "sync",
			InputSchema:  `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`,
			OutputSchema: `{"type":"object","properties":{"player":{"type":"object"}}}`,
		}))
		require.NoError(t, svc.RebuildResourceCapability(ctx, gameID, env, "player"))
		abortWritesV9(t, db, &model.PageProposal{}, "INSERT")
		err := svc.RebuildProposalsForResource(ctx, gameID, env, "player")
		assert.Error(t, err)
	})

	t.Run("resolve blocked issue error", func(t *testing.T) {
		db, svc := buildResource(t)
		// Seed an open blocked issue so the resolve UPDATE can hit a row.
		require.NoError(t, db.Create(&model.BlockedProposalIssue{
			GameID: gameID, Env: env, ResourceKey: "player", Status: "open", UpdatedBy: "system",
		}).Error)
		abortWritesV9(t, db, &model.BlockedProposalIssue{}, "UPDATE")
		err := svc.RebuildProposalsForResource(ctx, gameID, env, "player")
		assert.ErrorContains(t, err, "resolve blocked proposal issue")
	})

	t.Run("consumed standalone proposal reclaimed", func(t *testing.T) {
		_, svc := buildResource(t)
		// Seed a stale standalone proposal: it should be reclaimed after the resource page absorbs player.list.
		require.NoError(t, svc.proposalModel.UpsertProposal(ctx, &model.PageProposal{
			GameID: gameID, Env: env, ProposalKey: "operation:player.list",
			PageKey: "operation--player.list", PageType: "operation", ResourceKey: "player",
			Quality: "basic", Status: dbenum.ProposalStatusPending,
			PageSpec: model.JSON(`{"pageKey":"operation--player.list","type":"operation"}`),
		}))
		require.NoError(t, svc.RebuildProposalsForResource(ctx, gameID, env, "player"))
		_, err := svc.proposalModel.FindByScopeAndKey(ctx, gameID, env, "operation:player.list")
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	})

	t.Run("consumed standalone proposal delete error", func(t *testing.T) {
		db, svc := buildResource(t)
		require.NoError(t, svc.proposalModel.UpsertProposal(ctx, &model.PageProposal{
			GameID: gameID, Env: env, ProposalKey: "operation:player.list",
			PageKey: "operation--player.list", PageType: "operation", ResourceKey: "player",
			Quality: "basic", Status: dbenum.ProposalStatusPending,
			PageSpec: model.JSON(`{"pageKey":"operation--player.list","type":"operation"}`),
		}))
		// Block only the standalone proposal row's deletion (the delete path has changed to a hard-delete DELETE),
		// the resource page proposal's upsert is unaffected.
		abortDeletesWhenV9(t, db, &model.PageProposal{}, "OLD.proposal_key = 'operation:player.list'")
		err := svc.RebuildProposalsForResource(ctx, gameID, env, "player")
		assert.ErrorContains(t, err, "delete standalone proposal")
	})
}

// RebuildProposalForFunction: semantics present (task/report semantics assembly) and semantics query error branches.
func TestRebuildProposalForFunctionSemanticsBranchesV9(t *testing.T) {
	ctx := context.Background()
	gameID, env := "g9", "e9"

	register := func(t *testing.T, svc *ContractService) {
		registerPlayerListV9(t, svc, ctx, gameID, env, "player", "player.list")
		require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, gameID, env, "sdk", FunctionMetaInput{
			ID:           "player.kick",
			Version:      "1.0.0",
			Enabled:      true,
			Resource:     "player",
			Operation:    "kick",
			Capability:   "action",
			Execution:    "sync",
			InputSchema:  `{"type":"object","properties":{"uid":{"type":"string"},"reason":{"type":"string"}},"required":["uid","reason"]}`,
			OutputSchema: `{"type":"object","properties":{"ok":{"type":"boolean"}}}`,
		}))
	}

	t.Run("semantics found", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		register(t, svc)
		require.NoError(t, svc.RebuildResourceCapability(ctx, gameID, env, "player"))
		require.NoError(t, svc.RebuildProposalForFunction(ctx, gameID, env, "player.kick"))
		_, err := svc.proposalModel.FindByScopeAndKey(ctx, gameID, env, "operation:player.kick")
		assert.NoError(t, err)
	})

	t.Run("semantics find error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		register(t, svc)
		require.NoError(t, svc.RebuildResourceCapability(ctx, gameID, env, "player"))
		stubTableV9(t, db, &model.CapabilitySemantics{})
		err := svc.RebuildProposalForFunction(ctx, gameID, env, "player.kick")
		assert.ErrorContains(t, err, "find capability semantics")
	})
}

// RemoveFunctionContract: failure branches of contract delete, standalone reclaim, and blocked issue resolve.
func TestRemoveFunctionContractErrorBranchesV9(t *testing.T) {
	ctx := context.Background()
	gameID, env := "g9", "e9"

	seed := func(t *testing.T) (*gorm.DB, *ContractService) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		registerPlayerListV9(t, svc, ctx, gameID, env, "player", "player.list")
		require.NoError(t, svc.RebuildResourceCapability(ctx, gameID, env, "player"))
		return db, svc
	}

	t.Run("contract delete error", func(t *testing.T) {
		db, svc := seed(t)
		abortWritesV9(t, db, &model.FunctionContract{}, "UPDATE")
		_, err := svc.RemoveFunctionContract(ctx, gameID, env, "player.list")
		assert.ErrorContains(t, err, "delete function contract")
	})

	t.Run("standalone delete error", func(t *testing.T) {
		db, svc := seed(t)
		// Seed a standalone proposal: a hard-delete DELETE needs to hit a row to fire the RAISE.
		require.NoError(t, svc.proposalModel.UpsertProposal(ctx, &model.PageProposal{
			GameID: gameID, Env: env, ProposalKey: "operation:player.list",
			PageKey: "operation--player.list", PageType: "operation", ResourceKey: "player",
			Quality: "basic", Status: dbenum.ProposalStatusPending,
			PageSpec: model.JSON(`{"pageKey":"operation--player.list","type":"operation"}`),
		}))
		abortWritesV9(t, db, &model.PageProposal{}, "DELETE")
		_, err := svc.RemoveFunctionContract(ctx, gameID, env, "player.list")
		assert.ErrorContains(t, err, "delete standalone proposal")
	})

	t.Run("blocked issue resolve error", func(t *testing.T) {
		db, svc := seed(t)
		require.NoError(t, db.Create(&model.BlockedProposalIssue{
			GameID: gameID, Env: env, ResourceKey: "player", FunctionID: "player.list", Status: "open", UpdatedBy: "system",
		}).Error)
		abortWritesV9(t, db, &model.BlockedProposalIssue{}, "UPDATE")
		_, err := svc.RemoveFunctionContract(ctx, gameID, env, "player.list")
		assert.ErrorContains(t, err, "resolve blocked proposal issue")
	})
}

// upsertGeneratedProposal: empty key short-circuit, find-existing failure, proposal write failure, snapshot failure.
func TestUpsertGeneratedProposalDirectPathsV9(t *testing.T) {
	ctx := context.Background()

	t.Run("empty keys are no-ops", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		require.NoError(t, svc.upsertGeneratedProposal(ctx, "g9", "e9", "", nil, nil, spec.GeneratedPageSpec{PageSpec: spec.PageSpec{PageKey: "k"}}))
		require.NoError(t, svc.upsertGeneratedProposal(ctx, "g9", "e9", "operation:k", nil, nil, spec.GeneratedPageSpec{}))
	})

	t.Run("find existing error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		stubTableV9(t, db, &model.PageProposal{})
		err := svc.upsertGeneratedProposal(ctx, "g9", "e9", "operation:direct", nil, nil,
			spec.GeneratedPageSpec{PageSpec: spec.PageSpec{PageKey: "operation--direct", Type: spec.PageTypeOperation}})
		assert.ErrorContains(t, err, "find existing page proposal")
	})

	t.Run("upsert error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		abortWritesV9(t, db, &model.PageProposal{}, "INSERT")
		err := svc.upsertGeneratedProposal(ctx, "g9", "e9", "operation:direct", nil, nil,
			spec.GeneratedPageSpec{PageSpec: spec.PageSpec{PageKey: "operation--direct", Type: spec.PageTypeOperation}})
		assert.ErrorContains(t, err, "upsert page proposal")
	})

	t.Run("snapshot error", func(t *testing.T) {
		db := setupTestDBFileV9(t)
		svc := NewContractService(db)
		require.NoError(t, db.Migrator().DropTable(&model.PageProposalVersion{}))
		err := svc.upsertGeneratedProposal(ctx, "g9", "e9", "operation:direct", nil, nil,
			spec.GeneratedPageSpec{PageSpec: spec.PageSpec{PageKey: "operation--direct", Type: spec.PageTypeOperation}})
		assert.ErrorContains(t, err, "snapshot page proposal")
	})
}

// createProposalVersionSnapshot: GetNextVersion succeeds but CreateVersion fails.
func TestCreateProposalVersionSnapshotCreateErrorV9(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	proposal := &model.PageProposal{
		GameID: "g9", Env: "e9", ProposalKey: "operation:x",
		PageKey: "operation--x", PageType: "operation", Quality: "basic",
		Status: dbenum.ProposalStatusPending,
	}
	require.NoError(t, db.Create(proposal).Error)
	abortWritesV9(t, db, &model.PageProposalVersion{}, "INSERT")
	_, err := createProposalVersionSnapshot(ctx, model.NewPageProposalVersionModel(db), proposal, "reason", "actor")
	assert.Error(t, err)
}
