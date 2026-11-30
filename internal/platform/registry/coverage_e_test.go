package registry_test

// Coverage targets (group E): DB paths and error branches in
// store_fnfloor.go / store_sdkfloor.go — fallback on batch/single-query
// failure, pre-write query failure, raise UPDATE and first-row CREATE failures
// that only warn, and nil receiver guards. The ban on importing internal/model
// applies only to files inside the package (import cycle); the external test
// package registry_test is unaffected (as in existing tests). Errors are
// injected with gorm callbacks (Before phase, by table name), which is
// deterministic and has no timing dependency.

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/registry"
)

// covEMatchTable resolves the statement's target table at the callback fire
// point: on the Query chain Statement.Table may not be resolved yet (gorm
// fills Dest back in as Model before Execute, so a manual Parse is needed).
func covEMatchTable(tx *gorm.DB, table string) bool {
	if tx.Statement == nil {
		return false
	}
	if tx.Statement.Table == "" && tx.Statement.Model != nil {
		_ = tx.Statement.Parse(tx.Statement.Model)
	}
	return tx.Statement.Table == table
}

// covEInjectQueryFail fails only SELECTs on the given table (Query/Row
// chains), letting writes through — used for the "fallback on read failure"
// and "pre-write query failure" branches.
func covEInjectQueryFail(db *gorm.DB, table string) (remove func()) {
	name := "test.cov_e.failquery." + table
	fail := func(tx *gorm.DB) {
		if covEMatchTable(tx, table) {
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

// covEInjectWriteFail fails only writes (Create/Update callback chains) on
// the given table. Raising the high watermark is an Update("sdk_version") and
// persisting the first row is a Create, so both go through these chains.
func covEInjectWriteFail(db *gorm.DB, table string) (remove func()) {
	name := "test.cov_e.failwrite." + table
	fail := func(tx *gorm.DB) {
		if covEMatchTable(tx, table) {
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

// nil receiver guards: with a zero-value Store pointer (trimmed construction),
// the floor read/write entry points short-circuit — reads return empty values,
// observation is a no-op, and setting returns an explicit error.
func TestCoverageE_NilStoreGuards(t *testing.T) {
	var s *registry.Store
	assert.Empty(t, s.GetFunctionVersionFloors("demo", "dev"))
	assert.Empty(t, s.GetFunctionVersionFloor("demo", "dev", "player.ban"))
	assert.NoError(t, s.DeleteFunctionVersionFloor("demo", "dev", "player.ban"))
	assert.Empty(t, s.GetSDKVersionFloor("demo", "dev", "go"))
	s.ObserveSDKVersion("demo", "dev", "go", "1.0.0") // must not panic
	assert.Error(t, s.SetFunctionVersionFloor("demo", "dev", "player.ban", "1.0.0", "admin"))
}

// DB error branches for function_version_floors: a failed batch query falls
// back to an empty table (a missing floor only relaxes the verdict, it does
// not block registration), a failed single query returns an empty string, and
// a non-NotFound error from the pre-write First is propagated verbatim (so
// callers can tell "not found" from "query broken").
func TestCoverageE_FnFloorDBErrorBranches(t *testing.T) {
	db := setupFnFloorDB(t)
	s := registry.NewStoreWithDB(db)

	remove := covEInjectQueryFail(db, "function_version_floors")
	assert.Empty(t, s.GetFunctionVersionFloors("demo", "dev"), "批量查询失败降级空表")
	assert.Empty(t, s.GetFunctionVersionFloor("demo", "dev", "player.ban"), "单查询失败返回空串")
	err := s.SetFunctionVersionFloor("demo", "dev", "player.ban", "1.0.0", "admin")
	require.Error(t, err, "写入前置查询失败原样上抛")
	assert.Contains(t, err.Error(), "injected query failure")
	remove()

	// Behavior recovers after the injected error is removed (proving the injection did not damage the DB).
	require.NoError(t, s.SetFunctionVersionFloor("demo", "dev", "player.ban", "1.0.0", "admin"))
	assert.Equal(t, "1.0.0", s.GetFunctionVersionFloor("demo", "dev", "player.ban"))
}

// DB error branches for sdk_version_highwatermarks: a failed query returns "";
// a failed raise UPDATE on an existing row and a failed first-row CREATE both
// only warn and leave no partial state (a missing floor state only affects the
// next verdict, it does not block registration); a pre-observation query
// failure (non-NotFound) abandons this observation.
func TestCoverageE_SDKFloorDBErrorBranches(t *testing.T) {
	db := setupSDKFloorDB(t)
	s := registry.NewStoreWithDB(db)

	// Query failure: reads return empty and observation is abandoned (no rows written).
	removeQ := covEInjectQueryFail(db, "sdk_version_highwatermarks")
	assert.Empty(t, s.GetSDKVersionFloor("demo", "dev", "go"))
	s.ObserveSDKVersion("demo", "dev", "go", "1.0.0")
	removeQ()
	var count int64
	require.NoError(t, db.Table("sdk_version_highwatermarks").Count(&count).Error)
	assert.Zero(t, count, "前置查询失败的观测不得落行")

	// Raise failure on an existing row: UPDATE is injected with an error and the row keeps its old value (no partial state).
	require.NoError(t, db.Create(&model.SDKVersionHighwatermark{
		GameID: "demo", Env: "dev", SdkLanguage: "go", SdkVersion: "0.3.0",
	}).Error)
	removeW := covEInjectWriteFail(db, "sdk_version_highwatermarks")
	s.ObserveSDKVersion("demo", "dev", "go", "1.0.0")
	removeW()
	var stored string
	require.NoError(t, db.Raw(`SELECT sdk_version FROM sdk_version_highwatermarks WHERE sdk_language = 'go'`).Scan(&stored).Error)
	assert.Equal(t, "0.3.0", stored, "抬升失败不写半态")

	// First observation with no row: CREATE failure only warns.
	removeW2 := covEInjectWriteFail(db, "sdk_version_highwatermarks")
	s.ObserveSDKVersion("demo", "dev", "python", "1.0.0")
	removeW2()
	require.NoError(t, db.Table("sdk_version_highwatermarks").
		Where("sdk_language = ?", "python").Count(&count).Error)
	assert.Zero(t, count, "首行创建失败不得残留半行")
}
