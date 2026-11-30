package function

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Edge-branch coverage for contract_versions_logic: scope/permission entry, input clamping,
// uninitialized DB and fault injection (closed underlying connection), missing/corrupt snapshot diff degradation.

func newVersionsLogicDB(t *testing.T) (*ContractVersionsLogic, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrate(db))
	return NewContractVersionsLogic(context.Background(), &svc.ServiceContext{DB: db}), db
}

func insertRawVersion(t *testing.T, db *gorm.DB, ver *model.FunctionContractVersion) {
	t.Helper()
	require.NoError(t, db.Create(ver).Error)
}

func TestContractVersionsLogic_RequireScope(t *testing.T) {
	logic := NewContractVersionsLogic(context.Background(), &svc.ServiceContext{})
	scope := logic.RequireScope()
	assert.Empty(t, scope.GameID)
	assert.Empty(t, scope.Env)

	scoped := NewContractVersionsLogic(svc.WithGameScope(context.Background(),
		svc.GameScope{GameID: "  g  ", Env: " e "}), &svc.ServiceContext{})
	scope = scoped.RequireScope()
	assert.Equal(t, "g", scope.GameID, "scope 应去除首尾空白")
	assert.Equal(t, "e", scope.Env)
}

func TestContractVersionsLogic_CheckAccessAnonymousAllowed(t *testing.T) {
	// No username (SDK/internal calls) passes through, the same admission surface as
	// DescriptorsLogic.checkReadPermission.
	logic := NewContractVersionsLogic(context.Background(), &svc.ServiceContext{})
	assert.NoError(t, logic.CheckAccess())
}

func TestContractVersionsLogic_ListNilDeps(t *testing.T) {
	logic := NewContractVersionsLogic(context.Background(), &svc.ServiceContext{})
	_, err := logic.List("g", "e", "f", 1, 10)
	assert.Error(t, err)

	logic = NewContractVersionsLogic(context.Background(), nil)
	_, err = logic.List("g", "e", "f", 1, 10)
	assert.Error(t, err)
}

func TestContractVersionsLogic_ListClampsPaging(t *testing.T) {
	logic, db := newVersionsLogicDB(t)
	seedVersions(t, db)

	// out-of-range page/pageSize are clamped back to the default window
	resp, err := logic.List("g", "e", "player.ban", 0, 0)
	require.NoError(t, err)
	assert.Equal(t, 1, resp.Page)
	assert.Equal(t, 20, resp.Size)

	resp, err = logic.List("g", "e", "player.ban", 1, 101)
	require.NoError(t, err)
	assert.Equal(t, 100, resp.Size, "pageSize 上限 100")
}

func TestContractVersionsLogic_ListDBFailure(t *testing.T) {
	logic, db := newVersionsLogicDB(t)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	_, err = logic.List("g", "e", "player.ban", 1, 10)
	assert.Error(t, err)
}

func TestContractVersionsLogic_DetailMissingDepsAndRows(t *testing.T) {
	// DB not initialized
	logic := NewContractVersionsLogic(context.Background(), &svc.ServiceContext{})
	_, err := logic.Detail("g", "e", "player.ban", 1)
	assert.Error(t, err)

	// seq does not exist → NotFound
	logic, db := newVersionsLogicDB(t)
	seedVersions(t, db)
	_, err = logic.Detail("g", "e", "player.ban", 999)
	assert.Error(t, err)

	// DB failure
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
	_, err = logic.Detail("g", "e", "player.ban", 1)
	assert.Error(t, err)
}

func TestContractVersionsLogic_DiffFindFailures(t *testing.T) {
	logic, db := newVersionsLogicDB(t)
	seedVersions(t, db)

	// from does not exist
	_, err := logic.Diff("g", "e", "player.ban", 424242, 2)
	assert.Error(t, err)
	// to does not exist
	_, err = logic.Diff("g", "e", "player.ban", 1, 424242)
	assert.Error(t, err)
}

func TestContractVersionsLogic_DiffCorruptSnapshots(t *testing.T) {
	logic, db := newVersionsLogicDB(t)
	// Insert rows directly to control Snapshot contents: seq1 empty, seq2 corrupt, seq3 valid.
	insertRawVersion(t, db, &model.FunctionContractVersion{
		GameID: "g", Env: "e", FunctionID: "f", Seq: 1, Version: "1.0.0", ChangeType: "created",
	})
	insertRawVersion(t, db, &model.FunctionContractVersion{
		GameID: "g", Env: "e", FunctionID: "f", Seq: 2, Version: "1.1.0", ChangeType: "updated",
		Snapshot: model.JSON(`{invalid-json`),
	})
	insertRawVersion(t, db, &model.FunctionContractVersion{
		GameID: "g", Env: "e", FunctionID: "f", Seq: 3, Version: "1.2.0", ChangeType: "updated",
		Snapshot: model.JSON(`{"id":"f","version":"1.2.0"}`),
	})
	insertRawVersion(t, db, &model.FunctionContractVersion{
		GameID: "g", Env: "e", FunctionID: "f", Seq: 4, Version: "1.3.0", ChangeType: "updated",
		Snapshot: model.JSON(`{"id":"f","version":"1.3.0"}`),
	})

	// from snapshot missing
	_, err := logic.Diff("g", "e", "f", 1, 3)
	assert.ErrorContains(t, err, "快照")
	// to snapshot corrupt
	_, err = logic.Diff("g", "e", "f", 3, 2)
	assert.ErrorContains(t, err, "快照")
	// both valid → normal diff (version field changed)
	diff, err := logic.Diff("g", "e", "f", 3, 4)
	require.NoError(t, err)
	assert.False(t, diff.Breaking)
}

func TestContractVersionsLogic_DiffDBFailure(t *testing.T) {
	logic, db := newVersionsLogicDB(t)
	seedVersions(t, db)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	_, err = logic.Diff("g", "e", "player.ban", 1, 2)
	assert.Error(t, err)
}
