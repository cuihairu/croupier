package model

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var contractTestDBCounter int

// setupContractTestDB creates an in-memory SQLite database for contract model testing.
func setupContractTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	contractTestDBCounter++
	dbName := fmt.Sprintf("file:memdb%d?mode=memory&cache=shared", contractTestDBCounter)
	db, err := gorm.Open(sqlite.Open(dbName), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	err = db.AutoMigrate(
		&FunctionContract{},
		&ResourceCapability{},
		&CapabilitySemantics{},
		&CapabilitySemanticVersion{},
		&PageSpec{},
		&PublishedPageSpec{},
		&PageVersion{},
		&GameEnvBinding{},
	)
	require.NoError(t, err)
	return db
}

// ===== FunctionContractModel Tests =====

func TestNewFunctionContractModel(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewFunctionContractModel(db)
	assert.NotNil(t, m)
}

func TestFunctionContractModel_UpsertContract_Create(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewFunctionContractModel(db)
	ctx := context.Background()

	contract := &FunctionContract{
		GameID:     "game1",
		Env:        "prod",
		FunctionID: "player.ban",
		Version:    "1.0.0",
		Enabled:    true,
		Capability: dbenum.CapabilityAction,
		Execution:  "task",
		Risk:       dbenum.RiskHigh,
	}
	err := m.UpsertContract(ctx, contract)
	require.NoError(t, err)
	assert.NotZero(t, contract.ID)
}

func TestFunctionContractModel_UpsertContract_Update(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewFunctionContractModel(db)
	ctx := context.Background()

	contract := &FunctionContract{
		GameID:     "game1",
		Env:        "prod",
		FunctionID: "player.ban",
		Version:    "1.0.0",
		Enabled:    true,
	}
	require.NoError(t, m.UpsertContract(ctx, contract))
	origID := contract.ID

	// Upsert again with update
	contract.Version = "2.0.0"
	contract.Enabled = false
	err := m.UpsertContract(ctx, contract)
	require.NoError(t, err)
	assert.Equal(t, origID, contract.ID, "should preserve original ID")
}

func TestFunctionContractModel_FindByScopeAndFunctionID(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewFunctionContractModel(db)
	ctx := context.Background()

	contract := &FunctionContract{
		GameID:     "game1",
		Env:        "prod",
		FunctionID: "player.ban",
		Version:    "1.0.0",
	}
	require.NoError(t, m.UpsertContract(ctx, contract))

	found, err := m.FindByScopeAndFunctionID(ctx, "game1", "prod", "player.ban")
	require.NoError(t, err)
	assert.Equal(t, "player.ban", found.FunctionID)

	found, err = m.FindByScopeAndFunctionID(ctx, "game1", "prod", " player.ban ")
	require.NoError(t, err)
	assert.Equal(t, "player.ban", found.FunctionID)

	_, err = m.FindByScopeAndFunctionID(ctx, "game1", "prod", "nonexistent")
	assert.Error(t, err)
}

func TestFunctionContractModel_ListByScope(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewFunctionContractModel(db)
	ctx := context.Background()

	require.NoError(t, m.UpsertContract(ctx, &FunctionContract{
		GameID: "game1", Env: "prod", FunctionID: "player.ban",
	}))
	require.NoError(t, m.UpsertContract(ctx, &FunctionContract{
		GameID: "game1", Env: "prod", FunctionID: "player.kick",
	}))
	require.NoError(t, m.UpsertContract(ctx, &FunctionContract{
		GameID: "game1", Env: "dev", FunctionID: "player.ban",
	}))

	contracts, err := m.ListByScope(ctx, "game1", "prod")
	require.NoError(t, err)
	assert.Len(t, contracts, 2)
}

func TestFunctionContractModel_ListByResourceKey(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewFunctionContractModel(db)
	ctx := context.Background()

	require.NoError(t, m.UpsertContract(ctx, &FunctionContract{
		GameID: "game1", Env: "prod", FunctionID: "player.ban", ResourceKey: "player",
	}))
	require.NoError(t, m.UpsertContract(ctx, &FunctionContract{
		GameID: "game1", Env: "prod", FunctionID: "player.kick", ResourceKey: "player",
	}))

	contracts, err := m.ListByResourceKey(ctx, "game1", "prod", "player")
	require.NoError(t, err)
	assert.Len(t, contracts, 2)
}

func TestFunctionContractModel_DeleteByScopeAndFunctionID(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewFunctionContractModel(db)
	ctx := context.Background()

	require.NoError(t, m.UpsertContract(ctx, &FunctionContract{
		GameID: "game1", Env: "prod", FunctionID: "player.ban",
	}))

	err := m.DeleteByScopeAndFunctionID(ctx, "game1", "prod", "player.ban")
	require.NoError(t, err)

	_, err = m.FindByScopeAndFunctionID(ctx, "game1", "prod", "player.ban")
	assert.Error(t, err)
}

// ===== ResourceCapabilityModel Tests =====

func TestNewResourceCapabilityModel(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewResourceCapabilityModel(db)
	assert.NotNil(t, m)
}

func TestResourceCapabilityModel_UpsertCapability_Create(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewResourceCapabilityModel(db)
	ctx := context.Background()

	cap := &ResourceCapability{
		GameID:      "game1",
		Env:         "prod",
		ResourceKey: "player",
	}
	err := m.UpsertCapability(ctx, cap)
	require.NoError(t, err)
	assert.NotZero(t, cap.ID)
}

func TestResourceCapabilityModel_UpsertCapability_Update(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewResourceCapabilityModel(db)
	ctx := context.Background()

	cap := &ResourceCapability{
		GameID:      "game1",
		Env:         "prod",
		ResourceKey: "player",
		CategoryKey: "user",
	}
	require.NoError(t, m.UpsertCapability(ctx, cap))
	origID := cap.ID

	cap.CategoryKey = "account"
	require.NoError(t, m.UpsertCapability(ctx, cap))
	assert.Equal(t, origID, cap.ID)
}

func TestResourceCapabilityModel_FindByScopeAndResourceKey(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewResourceCapabilityModel(db)
	ctx := context.Background()

	require.NoError(t, m.UpsertCapability(ctx, &ResourceCapability{
		GameID: "game1", Env: "prod", ResourceKey: "player",
	}))

	found, err := m.FindByScopeAndResourceKey(ctx, "game1", "prod", "player")
	require.NoError(t, err)
	assert.Equal(t, "player", found.ResourceKey)

	_, err = m.FindByScopeAndResourceKey(ctx, "game1", "prod", "nonexistent")
	assert.Error(t, err)
}

func TestResourceCapabilityModel_ListByScope(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewResourceCapabilityModel(db)
	ctx := context.Background()

	require.NoError(t, m.UpsertCapability(ctx, &ResourceCapability{
		GameID: "game1", Env: "prod", ResourceKey: "player",
	}))
	require.NoError(t, m.UpsertCapability(ctx, &ResourceCapability{
		GameID: "game1", Env: "prod", ResourceKey: "order",
	}))

	caps, err := m.ListByScope(ctx, "game1", "prod")
	require.NoError(t, err)
	assert.Len(t, caps, 2)
}

func TestResourceCapabilityModel_UpsertCapability_RestoresSoftDeletedRecord(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewResourceCapabilityModel(db)
	ctx := context.Background()

	cap := &ResourceCapability{GameID: "game1", Env: "prod", ResourceKey: "player"}
	require.NoError(t, m.UpsertCapability(ctx, cap))
	originalID := cap.ID
	require.NoError(t, m.DeleteByScopeAndResourceKey(ctx, "game1", "prod", "player"))

	recreated := &ResourceCapability{GameID: "game1", Env: "prod", ResourceKey: "player"}
	require.NoError(t, m.UpsertCapability(ctx, recreated))
	assert.Equal(t, originalID, recreated.ID)
}

// ===== CapabilitySemanticsModel Tests =====

func TestNewCapabilitySemanticsModel(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewCapabilitySemanticsModel(db)
	assert.NotNil(t, m)
}

func TestCapabilitySemanticsModel_UpsertSemantics_Create(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewCapabilitySemanticsModel(db)
	ctx := context.Background()

	sem := &CapabilitySemantics{
		GameID:      "game1",
		Env:         "prod",
		ResourceKey: "player",
	}
	_, err := m.UpsertSemantics(ctx, sem)
	require.NoError(t, err)
	assert.Equal(t, 1, sem.Version)
}

func TestCapabilitySemanticsModel_UpsertSemantics_Update(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewCapabilitySemanticsModel(db)
	ctx := context.Background()

	sem := &CapabilitySemantics{
		GameID:      "game1",
		Env:         "prod",
		ResourceKey: "player_upd",
	}
	_, _err1 := m.UpsertSemantics(ctx, sem)
	require.NoError(t, _err1)
	assert.Equal(t, 1, sem.Version)

	sem.IdentityField = "id"
	_, _err2 := m.UpsertSemantics(ctx, sem)
	require.NoError(t, _err2)
	assert.Equal(t, 2, sem.Version)
}

func TestCapabilitySemanticsModel_FindByScopeAndResourceKey(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewCapabilitySemanticsModel(db)
	ctx := context.Background()

	_, _err3 := m.UpsertSemantics(ctx, &CapabilitySemantics{
		GameID: "game1", Env: "prod", ResourceKey: "player",
	})
	require.NoError(t, _err3)

	found, err := m.FindByScopeAndResourceKey(ctx, "game1", "prod", "player")
	require.NoError(t, err)
	assert.Equal(t, "player", found.ResourceKey)

	_, err = m.FindByScopeAndResourceKey(ctx, "game1", "prod", "nonexistent")
	assert.Error(t, err)
}

func TestCapabilitySemanticsModel_ListByScope(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewCapabilitySemanticsModel(db)
	ctx := context.Background()

	_, _err4 := m.UpsertSemantics(ctx, &CapabilitySemantics{
		GameID: "game1", Env: "prod", ResourceKey: "player_lscope",
	})
	require.NoError(t, _err4)
	_, _err5 := m.UpsertSemantics(ctx, &CapabilitySemantics{
		GameID: "game1", Env: "prod", ResourceKey: "order_lscope",
	})
	require.NoError(t, _err5)

	sems, err := m.ListByScope(ctx, "game1", "prod")
	require.NoError(t, err)
	assert.Len(t, sems, 2)
}

func TestCapabilitySemanticsModel_Update(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewCapabilitySemanticsModel(db)
	ctx := context.Background()

	_, _err6 := m.UpsertSemantics(ctx, &CapabilitySemantics{
		GameID: "game1", Env: "prod", ResourceKey: "player",
	})
	require.NoError(t, _err6)

	sem, err := m.FindByScopeAndResourceKey(ctx, "game1", "prod", "player")
	require.NoError(t, err)

	sem.IdentityField = "player_id"
	sem.IdentityFieldType = "string"
	err = m.Update(ctx, sem)
	require.NoError(t, err)

	found, err := m.FindByScopeAndResourceKey(ctx, "game1", "prod", "player")
	require.NoError(t, err)
	assert.Equal(t, "player_id", found.IdentityField)
}

func TestCapabilitySemanticsModel_UpsertSemantics_RestoresHistoryAfterDelete(t *testing.T) {
	db := setupContractTestDB(t)
	semModel := NewCapabilitySemanticsModel(db)
	versionModel := NewCapabilitySemanticVersionModel(db)
	ctx := context.Background()

	sem := &CapabilitySemantics{GameID: "game1", Env: "prod", ResourceKey: "player"}
	_, _err7 := semModel.UpsertSemantics(ctx, sem)
	require.NoError(t, _err7)
	originalID := sem.ID
	require.NoError(t, versionModel.CreateVersion(ctx, &CapabilitySemanticVersion{
		SemanticsID: originalID, Version: sem.Version, Semantics: JSON(`{}`),
	}))
	require.NoError(t, semModel.DeleteByScopeAndResourceKey(ctx, "game1", "prod", "player"))

	rebuilt := &CapabilitySemantics{GameID: "game1", Env: "prod", ResourceKey: "player", IdentityField: "id"}
	_, _err8 := semModel.UpsertSemantics(ctx, rebuilt)
	require.NoError(t, _err8)
	assert.Equal(t, originalID, rebuilt.ID)
	assert.Equal(t, 2, rebuilt.Version)
	require.NoError(t, versionModel.CreateVersion(ctx, &CapabilitySemanticVersion{
		SemanticsID: rebuilt.ID, Version: rebuilt.Version, Semantics: JSON(`{}`),
	}))

	versions, err := versionModel.ListBySemanticsID(ctx, rebuilt.ID)
	require.NoError(t, err)
	assert.Len(t, versions, 2)
	assert.Equal(t, 2, versions[0].Version)
	assert.Equal(t, 1, versions[1].Version)
}

// ===== CapabilitySemanticVersionModel Tests =====

func TestNewCapabilitySemanticVersionModel(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewCapabilitySemanticVersionModel(db)
	assert.NotNil(t, m)
}

func TestCapabilitySemanticVersionModel_CreateVersion(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewCapabilitySemanticVersionModel(db)
	ctx := context.Background()

	// Create semantics first
	semModel := NewCapabilitySemanticsModel(db)
	_, _err9 := semModel.UpsertSemantics(ctx, &CapabilitySemantics{
		GameID: "game1", Env: "prod", ResourceKey: "player",
	})
	require.NoError(t, _err9)
	sem, _ := semModel.FindByScopeAndResourceKey(ctx, "game1", "prod", "player")

	ver := &CapabilitySemanticVersion{
		SemanticsID: sem.ID,
		Version:     1,
		Semantics:   JSON(`{"identityField":"player_id"}`),
	}
	err := m.CreateVersion(ctx, ver)
	require.NoError(t, err)
	assert.NotZero(t, ver.ID)
}

func TestCapabilitySemanticVersionModel_ListBySemanticsID(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewCapabilitySemanticVersionModel(db)
	ctx := context.Background()

	// Create semantics
	semModel := NewCapabilitySemanticsModel(db)
	_, _err10 := semModel.UpsertSemantics(ctx, &CapabilitySemantics{
		GameID: "game1", Env: "prod", ResourceKey: "player_vlist",
	})
	require.NoError(t, _err10)
	sem, _ := semModel.FindByScopeAndResourceKey(ctx, "game1", "prod", "player_vlist")

	require.NoError(t, m.CreateVersion(ctx, &CapabilitySemanticVersion{
		SemanticsID: sem.ID, Version: 1, Semantics: JSON(`{}`),
	}))
	require.NoError(t, m.CreateVersion(ctx, &CapabilitySemanticVersion{
		SemanticsID: sem.ID, Version: 2, Semantics: JSON(`{}`),
	}))

	vers, err := m.ListBySemanticsID(ctx, sem.ID)
	require.NoError(t, err)
	assert.Len(t, vers, 2)
	// Should be ordered by version DESC
	assert.GreaterOrEqual(t, vers[0].Version, vers[1].Version)
}

// ===== PageSpec Tests =====

func TestPageSpecModel_Delete(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewPageSpecModel(db)
	ctx := context.Background()

	ps := &PageSpec{
		GameID:  "game1",
		Env:     "prod",
		PageKey: "resource--player",
		Status:  "active",
	}
	require.NoError(t, m.Upsert(ctx, ps))

	err := m.Delete(ctx, "game1", "prod", "resource--player")
	require.NoError(t, err)

	found, err := m.FindByScopeAndPageKey(ctx, "game1", "prod", "resource--player")
	assert.Error(t, err)
	assert.Nil(t, found)
}

func TestPageSpecModel_ListByScopeAndStatus(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewPageSpecModel(db)
	ctx := context.Background()

	require.NoError(t, m.Upsert(ctx, &PageSpec{
		GameID: "game1", Env: "prod", PageKey: "p1", Status: "active",
	}))
	require.NoError(t, m.Upsert(ctx, &PageSpec{
		GameID: "game1", Env: "prod", PageKey: "p2", Status: "draft",
	}))

	items, err := m.ListByScopeAndStatus(ctx, "game1", "prod", "active")
	require.NoError(t, err)
	assert.Len(t, items, 1)
	assert.Equal(t, "p1", items[0].PageKey)
}

// ===== PublishedPageSpecModel Tests =====

func TestPublishedPageSpecModel_FindByScopePageKeyAndVersion(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewPublishedPageSpecModel(db)
	ctx := context.Background()

	ps := &PublishedPageSpec{
		GameID:  "game1",
		Env:     "prod",
		PageKey: "resource--player",
		Version: 1,
		Active:  true,
	}
	require.NoError(t, m.Create(ctx, ps))

	found, err := m.FindByScopePageKeyAndVersion(ctx, "game1", "prod", "resource--player", 1)
	require.NoError(t, err)
	assert.Equal(t, "resource--player", found.PageKey)

	_, err = m.FindByScopePageKeyAndVersion(ctx, "game1", "prod", "resource--player", 99)
	assert.Error(t, err)
}

func TestPublishedPageSpecModel_ListByScope(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewPublishedPageSpecModel(db)
	ctx := context.Background()

	require.NoError(t, m.Create(ctx, &PublishedPageSpec{
		GameID: "list_scope", Env: "prod", PageKey: "list_p1", Version: 1, Active: true,
	}))
	require.NoError(t, m.Create(ctx, &PublishedPageSpec{
		GameID: "list_scope", Env: "prod", PageKey: "list_p2", Version: 1, Active: false,
	}))

	items, err := m.ListByScope(ctx, "list_scope", "prod")
	require.NoError(t, err)
	assert.Len(t, items, 2)
}

func TestPublishedPageSpecModel_ListLatestActiveByScope(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewPublishedPageSpecModel(db)
	ctx := context.Background()

	require.NoError(t, m.Create(ctx, &PublishedPageSpec{
		GameID: "latest_scope", Env: "prod", PageKey: "latest_p1", Version: 1, Active: true,
	}))
	require.NoError(t, m.Create(ctx, &PublishedPageSpec{
		GameID: "latest_scope", Env: "prod", PageKey: "latest_p1", Version: 2, Active: true,
	}))
	// Create a non-active record by creating it then deactivating
	inactive := &PublishedPageSpec{
		GameID: "latest_scope", Env: "prod", PageKey: "latest_p2", Version: 1, Active: true,
	}
	require.NoError(t, m.Create(ctx, inactive))
	require.NoError(t, m.DeactivatePage(ctx, "latest_scope", "prod", "latest_p2", time.Now()))

	// Returns all active records (latest_p1 v1 and v2 are active, latest_p2 is not)
	items, err := m.ListLatestActiveByScope(ctx, "latest_scope", "prod")
	require.NoError(t, err)
	assert.Len(t, items, 2)
}

func TestPublishedPageSpecModel_DeactivatePage(t *testing.T) {
	db := setupContractTestDB(t)
	m := NewPublishedPageSpecModel(db)
	ctx := context.Background()

	require.NoError(t, m.Create(ctx, &PublishedPageSpec{
		GameID: "deact_scope", Env: "prod", PageKey: "deact_p1", Version: 1, Active: true,
	}))

	err := m.DeactivatePage(ctx, "deact_scope", "prod", "deact_p1", time.Now())
	require.NoError(t, err)

	found, err := m.FindLatestByScopeAndPageKey(ctx, "deact_scope", "prod", "deact_p1")
	assert.Error(t, err)
	assert.Nil(t, found)
}

// ===== GameEnvBinding Tests =====

func TestGameEnvBindingModel_Create(t *testing.T) {
	db := setupContractTestDB(t)
	ctx := context.Background()

	binding := &GameEnvBinding{
		GameID:       "game1",
		Env:          "prod",
		DatabaseName: "game1_prod",
	}
	err := db.WithContext(ctx).Create(binding).Error
	require.NoError(t, err)
	assert.NotZero(t, binding.ID)
}

func TestCapabilitySemanticsModel_UpsertSkipsBumpWhenContentUnchanged(t *testing.T) {
	db := setupContractTestDB(t)
	ctx := context.Background()
	m := NewCapabilitySemanticsModel(db)

	sem := &CapabilitySemantics{
		GameID: "g", Env: "e", ResourceKey: "player",
		IdentityField: "player_id", Source: "sdk_explicit",
		Reports: []byte(`{"items":[]}`),
	}
	changed, err := m.UpsertSemantics(ctx, sem)
	require.NoError(t, err)
	require.True(t, changed, "first upsert must create the row")
	require.Equal(t, 1, sem.Version)
	firstUpdated := sem.UpdatedAt

	// Re-registering the same content: the version must not bump and the row must not be touched (UpdatedAt is not refreshed).
	time.Sleep(10 * time.Millisecond)
	again := &CapabilitySemantics{
		GameID: "g", Env: "e", ResourceKey: "player",
		IdentityField: "player_id", Source: "sdk_explicit",
		Reports: []byte(`{"items":[]}`),
	}
	changed, err = m.UpsertSemantics(ctx, again)
	require.NoError(t, err)
	require.False(t, changed, "content-unchanged upsert must report no change")
	assert.Equal(t, 1, again.Version,
		"content-unchanged upsert must not bump the semantics row version")
	assert.True(t, firstUpdated.Equal(again.UpdatedAt),
		"content-unchanged upsert must not refresh UpdatedAt")

	// Real content change: version +1 and changed is reported.
	changed2 := &CapabilitySemantics{
		GameID: "g", Env: "e", ResourceKey: "player",
		IdentityField: "id", Source: "sdk_explicit",
		Reports: []byte(`{"items":[]}`),
	}
	changed, err = m.UpsertSemantics(ctx, changed2)
	require.NoError(t, err)
	require.True(t, changed, "real content change must report change")
	assert.Equal(t, 2, changed2.Version,
		"real content change must bump the semantics row version")
}

// BUG-031 fourth issue: Provenance entries embed updatedAt/updatedBy (refreshed on every rebuild,
// normalizer/provenance.go), which is lifecycle metadata - it must not change the stable content digest.
func TestCapabilitySemanticsDigest_ProvenanceVolatileKeysIgnored(t *testing.T) {
	prov := func(updatedAt string) JSON {
		return JSON(`{"createID":{"field":"createID","value":17,"source":"sdk_explicit",` +
			`"status":"effective","updatedAt":"` + updatedAt + `","updatedBy":"system",` +
			`"confidence":"high","sourceDigest":"aaa"},"identityField":{"field":"identityField",` +
			`"value":"id","source":"sdk_explicit","status":"effective","updatedAt":"` + updatedAt + `"}}`)
	}
	base := &CapabilitySemantics{
		GameID: "g", Env: "e", ResourceKey: "player", Source: "sdk_explicit",
		Provenance: prov("2026-09-27T08:42:19Z"),
	}
	later := *base
	later.Provenance = prov("2026-09-27T09:13:45Z")
	assert.Equal(t, base.StableContentDigest(), later.StableContentDigest(),
		"provenance updatedAt/updatedBy are lifecycle metadata — must not change digest")

	// A real content change (status flip) must still change the digest
	changed := *base
	changed.Provenance = JSON(`{"createID":{"field":"createID","value":17,"source":"manual_override",` +
		`"status":"effective","updatedAt":"2026-09-27T08:42:19Z","updatedBy":"system","confidence":"high"}}`)
	assert.NotEqual(t, base.StableContentDigest(), changed.StableContentDigest(),
		"real provenance content change (source flip) must change digest")
}

// UpsertSemantics cascade: only Provenance timestamps differ -> content unchanged, must not bump the row version.
func TestCapabilitySemanticsModel_UpsertIgnoresProvenanceTimestamps(t *testing.T) {
	db := setupContractTestDB(t)
	ctx := context.Background()
	m := NewCapabilitySemanticsModel(db)

	first := &CapabilitySemantics{
		GameID: "g", Env: "e", ResourceKey: "player", Source: "sdk_explicit",
		Provenance: JSON(`{"identityField":{"updatedAt":"2026-09-27T08:00:00Z","updatedBy":"system","value":"id"}}`),
	}
	changed, err := m.UpsertSemantics(ctx, first)
	require.NoError(t, err)
	require.True(t, changed)

	time.Sleep(10 * time.Millisecond)
	again := &CapabilitySemantics{
		GameID: "g", Env: "e", ResourceKey: "player", Source: "sdk_explicit",
		Provenance: JSON(`{"identityField":{"updatedAt":"2026-09-27T09:30:00Z","updatedBy":"system","value":"id"}}`),
	}
	changed, err = m.UpsertSemantics(ctx, again)
	require.NoError(t, err)
	assert.False(t, changed, "provenance-timestamp-only drift must not count as change")
	assert.Equal(t, 1, again.Version, "row version must stay 1")
}
