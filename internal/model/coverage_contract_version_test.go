package model

// This file fills in-package statement coverage for the function contract version history
// (function_contract_version.go), execution log aggregation (execution_log.go CallStatsByFunction),
// the removal grace error branches (function_contract_model.go), and the menu count error branch (menu.go CountByScope).
// These paths are invoked indirectly in the service layer, but coverage is computed per package,
// so they must be proven within the model package itself.

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// covContractVersionRow builds a history row (non-empty snapshot payload for FindBySeq/List
// Snapshot assertions).
func covContractVersionRow(gameID, env, functionID string, seq int64) *FunctionContractVersion {
	return &FunctionContractVersion{
		GameID:     gameID,
		Env:        env,
		FunctionID: functionID,
		Seq:        seq,
		Version:    "1.0.0",
		Source:     "sdk",
		ChangeType: "updated",
		Snapshot:   JSON(`{"functionId":"` + functionID + `","seq":` + strconv.FormatInt(seq, 10) + `}`),
		Diff:       JSON(`[]`),
	}
}

// TestCoverage_FunctionContractVersionModel_Append covers the constructor, nil defense,
// the two seq increment paths (maxSeq nil -> 1; non-nil -> max+1), and trim's
// "return directly when below retention limit" path — AppendVersion's success path always crosses trim.
func TestCoverage_FunctionContractVersionModel_Append(t *testing.T) {
	db := setupAllModelsDB(t)
	ctx := context.Background()

	// nil input is treated as a no-op (callers may pass a nil snapshot for the removed terminal state).
	m := NewFunctionContractVersionModel(db)
	require.NoError(t, m.AppendVersion(ctx, nil))

	v1 := covContractVersionRow("cov-g", "dev", "cov.fn", 0)
	require.NoError(t, m.AppendVersion(ctx, v1))
	assert.Equal(t, int64(1), v1.Seq, "首条历史 seq 应为 1（maxSeq=nil 分支）")

	v2 := covContractVersionRow("cov-g", "dev", "cov.fn", 0)
	require.NoError(t, m.AppendVersion(ctx, v2))
	assert.Equal(t, int64(2), v2.Seq, "已有历史时 seq 应为 max+1")

	// retention<=0 makes trim fall back to the default retention limit internally; the row count is far below 50,
	// so it takes the "keepIDs < retention returns directly" branch and deletes nothing.
	mZero := &FunctionContractVersionModel{db: db, retention: 0}
	v3 := covContractVersionRow("cov-g", "dev", "cov.fn", 0)
	require.NoError(t, mZero.AppendVersion(ctx, v3))
	var total int64
	require.NoError(t, db.Model(&FunctionContractVersion{}).
		Where("game_id = ? AND env = ? AND function_id = ?", "cov-g", "dev", "cov.fn").
		Count(&total).Error)
	assert.Equal(t, int64(3), total, "未超保留上限时不应淘汰任何历史")
}

// TestCoverage_FunctionContractVersionModel_AppendErrors covers AppendVersion's
// two error branches: MAX(seq) scan failure (connection pool closed), and insert failure
// (sqlite RAISE trigger pinpointed to block INSERT).
func TestCoverage_FunctionContractVersionModel_AppendErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("scan error", func(t *testing.T) {
		m := NewFunctionContractVersionModel(newClosedDB(t))
		err := m.AppendVersion(ctx, covContractVersionRow("cov-g", "dev", "cov.fn", 0))
		assert.Error(t, err)
	})

	t.Run("create error", func(t *testing.T) {
		db := setupAllModelsDB(t)
		// The trigger blocks INSERT only: after the MAX(seq) scan succeeds, Create is blocked.
		b2Trigger(t, db, `CREATE TRIGGER cov_stop_fcv_ins BEFORE INSERT ON function_contract_versions BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
		m := NewFunctionContractVersionModel(db)
		err := m.AppendVersion(ctx, covContractVersionRow("cov-g", "dev", "cov.fn", 0))
		assert.Error(t, err)
	})
}

// TestCoverage_FunctionContractVersionModel_TrimDirect calls trim directly to cover
// all its branches: below-limit return, evict oldest, Pluck failure, DELETE failure.
// Constructing the in-package struct directly allows any retention (the constructor fixes 50; seeding
// 50+ rows one by one is slow and obscures the eviction semantics).
func TestCoverage_FunctionContractVersionModel_TrimDirect(t *testing.T) {
	t.Run("few rows below retention", func(t *testing.T) {
		db := setupAllModelsDB(t)
		m := &FunctionContractVersionModel{db: db, retention: FunctionContractVersionRetention}
		require.NoError(t, db.Create(covContractVersionRow("cov-g", "dev", "cov.fn", 1)).Error)
		require.NoError(t, m.trim(db, "cov-g", "dev", "cov.fn"))
	})

	t.Run("retention fallback when zero", func(t *testing.T) {
		db := setupAllModelsDB(t)
		m := &FunctionContractVersionModel{db: db, retention: 0}
		require.NoError(t, db.Create(covContractVersionRow("cov-g", "dev", "cov.fn", 1)).Error)
		require.NoError(t, db.Create(covContractVersionRow("cov-g", "dev", "cov.fn", 2)).Error)
		// retention=0 falls back to 50; 2 < 50 -> no deletion.
		require.NoError(t, m.trim(db, "cov-g", "dev", "cov.fn"))
		var total int64
		require.NoError(t, db.Model(&FunctionContractVersion{}).Count(&total).Error)
		assert.Equal(t, int64(2), total)
	})

	t.Run("evict oldest beyond retention", func(t *testing.T) {
		db := setupAllModelsDB(t)
		m := &FunctionContractVersionModel{db: db, retention: 1}
		require.NoError(t, db.Create(covContractVersionRow("cov-g", "dev", "cov.fn", 1)).Error)
		require.NoError(t, db.Create(covContractVersionRow("cov-g", "dev", "cov.fn", 2)).Error)
		require.NoError(t, m.trim(db, "cov-g", "dev", "cov.fn"))
		var kept []FunctionContractVersion
		require.NoError(t, db.Unscoped().Order("seq ASC").Find(&kept).Error)
		require.Len(t, kept, 1, "保留上限 1 应淘汰最老一条")
		assert.Equal(t, int64(2), kept[0].Seq, "应保留 seq 最新的历史")
	})

	t.Run("pluck error", func(t *testing.T) {
		// Connection pool closed: the keepIDs query fails directly.
		db := newClosedDB(t)
		m := &FunctionContractVersionModel{db: db, retention: 1}
		assert.Error(t, m.trim(db, "cov-g", "dev", "cov.fn"))
	})

	t.Run("delete error", func(t *testing.T) {
		db := setupAllModelsDB(t)
		m := &FunctionContractVersionModel{db: db, retention: 1}
		require.NoError(t, db.Create(covContractVersionRow("cov-g", "dev", "cov.fn", 1)).Error)
		require.NoError(t, db.Create(covContractVersionRow("cov-g", "dev", "cov.fn", 2)).Error)
		// The trigger blocks DELETE only: keepIDs hits the retention limit, then the eviction statement is blocked.
		b2Trigger(t, db, `CREATE TRIGGER cov_stop_fcv_del BEFORE DELETE ON function_contract_versions BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
		assert.Error(t, m.trim(db, "cov-g", "dev", "cov.fn"))
	})
}

// TestCoverage_FunctionContractVersionModel_ListByFunctionPaged covers paging
// success (Snapshot cleared, seq descending, offset paging) and two error branches
// (Count failure via closed DB; Find failure via a gorm After-phase callback injecting an error by SQL text —
// Count's SQL contains count(*), Find's does not, so they are distinguished; in the After phase
// Statement.SQL is built and can be matched by text).
func TestCoverage_FunctionContractVersionModel_ListByFunctionPaged(t *testing.T) {
	ctx := context.Background()

	seed := func(t *testing.T) *gorm.DB {
		t.Helper()
		db := setupAllModelsDB(t)
		for seq := int64(1); seq <= 3; seq++ {
			require.NoError(t, db.Create(covContractVersionRow("cov-g", "dev", "cov.fn", seq)).Error)
		}
		return db
	}

	t.Run("paged and snapshot stripped", func(t *testing.T) {
		m := NewFunctionContractVersionModel(seed(t))
		vers, total, err := m.ListByFunctionPaged(ctx, "cov-g", "dev", "cov.fn", 2, 0)
		require.NoError(t, err)
		assert.Equal(t, int64(3), total)
		require.Len(t, vers, 2)
		assert.Equal(t, int64(3), vers[0].Seq, "历史应最新在前")
		assert.Equal(t, int64(2), vers[1].Seq)
		for _, v := range vers {
			assert.Nil(t, v.Snapshot, "列表载荷不应携带 Snapshot")
		}

		tail, total, err := m.ListByFunctionPaged(ctx, "cov-g", "dev", "cov.fn", 2, 2)
		require.NoError(t, err)
		assert.Equal(t, int64(3), total)
		require.Len(t, tail, 1)
		assert.Equal(t, int64(1), tail[0].Seq)
	})

	t.Run("count error", func(t *testing.T) {
		m := NewFunctionContractVersionModel(newClosedDB(t))
		_, _, err := m.ListByFunctionPaged(ctx, "cov-g", "dev", "cov.fn", 10, 0)
		assert.Error(t, err)
	})

	t.Run("find error", func(t *testing.T) {
		db := seed(t)
		require.NoError(t, db.Callback().Query().After("gorm:query").Register("cov:fcv_find_fail", func(tx *gorm.DB) {
			if tx.Error != nil {
				return
			}
			sql := tx.Statement.SQL.String()
			if strings.Contains(sql, "function_contract_versions") && !strings.Contains(sql, "count(*)") {
				_ = tx.AddError(errors.New("injected find error"))
			}
		}))
		m := NewFunctionContractVersionModel(db)
		_, _, err := m.ListByFunctionPaged(ctx, "cov-g", "dev", "cov.fn", 10, 0)
		assert.Error(t, err)
	})
}

// TestCoverage_FunctionContractVersionModel_FindBySeq covers the three single-row query
// paths: hit (largest id wins on tied seq), miss normalized to
// ErrRecordNotFound, and non-NotFound underlying errors passed through untouched.
func TestCoverage_FunctionContractVersionModel_FindBySeq(t *testing.T) {
	ctx := context.Background()

	t.Run("found latest id on tied seq", func(t *testing.T) {
		db := setupAllModelsDB(t)
		m := NewFunctionContractVersionModel(db)
		first := covContractVersionRow("cov-g", "dev", "cov.fn", 1)
		require.NoError(t, db.Create(first).Error)
		// Tied seq (legitimate product of multi-instance HA races): reads stably take the newest by id DESC;
		// the auto-increment primary key guarantees second.ID > first.ID, so no timing wait is needed.
		second := covContractVersionRow("cov-g", "dev", "cov.fn", 1)
		require.NoError(t, db.Create(second).Error)

		got, err := m.FindBySeq(ctx, "cov-g", "dev", "cov.fn", 1)
		require.NoError(t, err)
		assert.Equal(t, second.ID, got.ID, "并列 seq 应返回 id 最大的行")
		assert.NotNil(t, got.Snapshot, "单条查询应携带完整快照")
	})

	t.Run("not found", func(t *testing.T) {
		db := setupAllModelsDB(t)
		require.NoError(t, db.Create(covContractVersionRow("cov-g", "dev", "cov.fn", 1)).Error)
		m := NewFunctionContractVersionModel(db)
		_, err := m.FindBySeq(ctx, "cov-g", "dev", "cov.fn", 99)
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	})

	t.Run("query error", func(t *testing.T) {
		m := NewFunctionContractVersionModel(newClosedDB(t))
		_, err := m.FindBySeq(ctx, "cov-g", "dev", "cov.fn", 1)
		assert.Error(t, err)
		assert.NotErrorIs(t, err, gorm.ErrRecordNotFound)
	})
}

// TestCoverage_CallStatsByFunction covers per-function aggregation success (total /
// success count / average duration / three-window counts, with no cross-function leakage), the
// zero-data path and the query error path.
func TestCoverage_CallStatsByFunction(t *testing.T) {
	ctx := context.Background()

	t.Run("aggregate windows", func(t *testing.T) {
		db := setupAllModelsDB(t)
		m := NewExecutionLogModel(db)
		now := time.Now().UTC()
		rows := []ExecutionLog{
			{GameID: "cov-g", Env: "dev", FunctionID: "cov.fn", Actor: "u1", Status: "ok", DurationMs: 100, CreatedAt: now},
			{GameID: "cov-g", Env: "dev", FunctionID: "cov.fn", Actor: "u1", Status: "ok", DurationMs: 200, CreatedAt: now.Add(-1 * time.Hour)},
			{GameID: "cov-g", Env: "dev", FunctionID: "cov.fn", Actor: "u1", Status: "error", DurationMs: 300, CreatedAt: now.Add(-48 * time.Hour)},
			// Beyond the 30d window: counted in Total/Ok/AvgMs, not in any window.
			{GameID: "cov-g", Env: "dev", FunctionID: "cov.fn", Actor: "u1", Status: "ok", DurationMs: 50, CreatedAt: now.Add(-31 * 24 * time.Hour)},
			// Other function's data: must not be counted into cov.fn.
			{GameID: "cov-g", Env: "dev", FunctionID: "cov.other", Actor: "u1", Status: "ok", DurationMs: 999, CreatedAt: now},
		}
		require.NoError(t, m.CreateBatch(ctx, rows))

		stats, err := m.CallStatsByFunction(ctx, "cov.fn",
			now.Add(-24*time.Hour), now.Add(-7*24*time.Hour), now.Add(-30*24*time.Hour))
		require.NoError(t, err)
		assert.Equal(t, int64(4), stats.Total, "聚合按 function_id 过滤")
		assert.Equal(t, int64(3), stats.Ok)
		assert.InDelta(t, 162.5, stats.AvgMs, 0.0001, "平均耗时=(100+200+300+50)/4")
		assert.Equal(t, int64(2), stats.Today, "近 24h：仅 now 与 -1h 两条（-48h/-31d 均不计）")
		assert.Equal(t, int64(3), stats.Week, "近 7d 含 -48h 的 error 行")
		assert.Equal(t, int64(3), stats.Month, "近 30d 同上，-31d 的不计")
	})

	t.Run("zero data", func(t *testing.T) {
		db := setupAllModelsDB(t)
		m := NewExecutionLogModel(db)
		now := time.Now().UTC()
		stats, err := m.CallStatsByFunction(ctx, "cov.none",
			now.Add(-24*time.Hour), now.Add(-7*24*time.Hour), now.Add(-30*24*time.Hour))
		require.NoError(t, err)
		assert.Equal(t, int64(0), stats.Total)
		assert.Equal(t, int64(0), stats.Ok)
		assert.InDelta(t, 0.0, stats.AvgMs, 0.0001)
		assert.Equal(t, int64(0), stats.Today)
		assert.Equal(t, int64(0), stats.Week)
		assert.Equal(t, int64(0), stats.Month)
	})

	t.Run("query error", func(t *testing.T) {
		m := NewExecutionLogModel(newClosedDB(t))
		now := time.Now().UTC()
		_, err := m.CallStatsByFunction(ctx, "cov.fn",
			now.Add(-24*time.Hour), now.Add(-7*24*time.Hour), now.Add(-30*24*time.Hour))
		assert.Error(t, err)
	})
}

// TestCoverage_ContractSemanticallyEqual covers the exported wrapper: the version-history write
// path (B2) reuses UpsertContract's criterion through it, so the in-package must directly verify delegation —
// nil defense and equal/not-equal decisions.
func TestCoverage_ContractSemanticallyEqual(t *testing.T) {
	assert.False(t, ContractSemanticallyEqual(nil, &FunctionContract{}), "任一侧为 nil 即不等")
	assert.False(t, ContractSemanticallyEqual(&FunctionContract{}, nil), "任一侧为 nil 即不等")

	a := &FunctionContract{Version: "1.0.0", Enabled: true, ExecutionState: "bound"}
	b := &FunctionContract{Version: "1.0.0", Enabled: true, ExecutionState: "bound"}
	assert.True(t, ContractSemanticallyEqual(a, b), "内容一致应判等")

	b2 := &FunctionContract{Version: "2.0.0", Enabled: true, ExecutionState: "bound"}
	assert.False(t, ContractSemanticallyEqual(a, b2), "版本号变化构成契约变化")
}

// TestCoverage_RemovalPendingErrorBranches covers the res.Error branches of MarkRemovalPending and
// DeleteIfRemovalPending: external tests only cover success paths; an underlying write failure must
// return (false, err) rather than wrongly reporting "no rows affected".
func TestCoverage_RemovalPendingErrorBranches(t *testing.T) {
	m := NewFunctionContractModel(newClosedDB(t))
	ctx := context.Background()

	marked, err := m.MarkRemovalPending(ctx, "cov-g", "dev", "cov.fn")
	assert.Error(t, err)
	assert.False(t, marked)

	deleted, err := m.DeleteIfRemovalPending(ctx, "cov-g", "dev", "cov.fn")
	assert.Error(t, err)
	assert.False(t, deleted)
}

// TestCoverage_FunctionContractVersionModel_ListDistinctVersions covers
// ListDistinctVersions' success path (GROUP BY dedup, version <> "" empty-string filter,
// aggregate by scope) and the error branch (query failure).
func TestCoverage_FunctionContractVersionModel_ListDistinctVersions(t *testing.T) {
	ctx := context.Background()

	t.Run("distinct versions per function", func(t *testing.T) {
		db := setupAllModelsDB(t)
		m := NewFunctionContractVersionModel(db)

		// Same function_id, different versions: each should produce one row.
		require.NoError(t, db.Create(covContractVersionRow("cov-g", "dev", "cov.fn", 1)).Error)
		v2 := covContractVersionRow("cov-g", "dev", "cov.fn", 2)
		v2.Version = "2.0.0"
		require.NoError(t, db.Create(v2).Error)

		// Another function's version: must not interfere with cov.fn's aggregation.
		require.NoError(t, db.Create(covContractVersionRow("cov-g", "dev", "cov.other", 1)).Error)

		// Empty version rows: should be excluded by WHERE version <> ''.
		emptyVer := covContractVersionRow("cov-g", "dev", "cov.fn", 3)
		emptyVer.Version = ""
		require.NoError(t, db.Create(emptyVer).Error)

		rows, err := m.ListDistinctVersions(ctx, "cov-g", "dev")
		require.NoError(t, err)
		// Expected: cov.fn -> 1.0.0, 2.0.0; cov.other -> 1.0.0; empty version filtered
		require.Len(t, rows, 3)
		found := map[string][]string{}
		for _, r := range rows {
			found[r.FunctionID] = append(found[r.FunctionID], r.Version)
		}
		assert.ElementsMatch(t, []string{"1.0.0", "2.0.0"}, found["cov.fn"])
		assert.ElementsMatch(t, []string{"1.0.0"}, found["cov.other"])
	})

	t.Run("empty scope returns empty", func(t *testing.T) {
		db := setupAllModelsDB(t)
		m := NewFunctionContractVersionModel(db)
		rows, err := m.ListDistinctVersions(ctx, "cov-empty", "dev")
		require.NoError(t, err)
		assert.Empty(t, rows)
	})

	t.Run("query error", func(t *testing.T) {
		m := NewFunctionContractVersionModel(newClosedDB(t))
		_, err := m.ListDistinctVersions(ctx, "cov-g", "dev")
		assert.Error(t, err)
	})
}

// TestCoverage_MenuItemModel_CountByScope covers CountByScope's success and error
// branches. The success path had never been reached in-package (the seeder is only invoked
// indirectly at the service layer); assertions verify scope filtering and that soft-deleted rows don't count — the
// seeder relies on "count>0 decides scope already has menus" to skip default seeding, and soft-deleted
// rows mixing in would permanently block re-seeding. Error
func TestCoverage_MenuItemModel_CountByScope(t *testing.T) {
	ctx := context.Background()
	db := setupAllModelsDB(t)
	m := NewMenuItemModel(db)

	empty, err := m.CountByScope(ctx, "cov-g", "dev")
	require.NoError(t, err)
	assert.Equal(t, int64(0), empty, "空 scope 计数应为 0")

	for i, key := range []string{"home", "ops", "audit"} {
		require.NoError(t, db.Create(&MenuItem{
			GameID: "cov-g", Env: "dev", MenuKey: key, SortOrder: i,
		}).Error)
	}
	// Soft-delete one row: Count must exclude it (gorm default scope).
	var auditRow MenuItem
	require.NoError(t, db.Where(&MenuItem{GameID: "cov-g", Env: "dev", MenuKey: "audit"}).First(&auditRow).Error)
	require.NoError(t, db.Delete(&MenuItem{}, auditRow.ID).Error)

	count, err := m.CountByScope(ctx, "cov-g", "dev")
	require.NoError(t, err)
	assert.Equal(t, int64(2), count, "软删除行不应计入 scope 计数")

	// Other scopes must not cross-talk.
	other, err := m.CountByScope(ctx, "cov-g", "prod")
	require.NoError(t, err)
	assert.Equal(t, int64(0), other)

	// Error branch: count fails after the connection pool is closed.
	mClosed := NewMenuItemModel(newClosedDB(t))
	closed, err := mClosed.CountByScope(ctx, "cov-g", "dev")
	assert.Error(t, err)
	assert.Equal(t, int64(0), closed)
}

// TestCoverage_NormalizeJSONContent covers normalizeJSONContent's invalid JSON
// fallback branch (line 367): on json.Unmarshal failure it returns the raw byte string instead of panicking.
func TestCoverage_NormalizeJSONContent(t *testing.T) {
	// Valid JSON: parses normally, returns interface{}
	assert.Equal(t, map[string]interface{}{"a": float64(1)}, normalizeJSONContent(JSON(`{"a":1}`)))

	// Empty input: returns nil (line 362)
	assert.Nil(t, normalizeJSONContent(JSON(``)))

	// Invalid JSON: json.Unmarshal errors, fallback returns string(raw) (line 367)
	// Should theoretically never happen (DB column is jsonb, validated on write), but kept as a defensive branch.
	bad := JSON(`{not valid json}`)
	result := normalizeJSONContent(bad)
	assert.Equal(t, "{not valid json}", result, "非法 JSON 应回退为原始字符串")
}

// TestCoverage_StripVolatileKeys covers stripVolatileKeys' three input branches:
// map (with updatedAt/updatedBy stripped), slice recursion, and default pass-through.
func TestCoverage_StripVolatileKeys(t *testing.T) {
	// map branch: strip updatedAt/updatedBy, recurse into other keys
	inMap := map[string]interface{}{
		"stable":    "keep",
		"updatedAt": "2024-01-01T00:00:00Z",
		"updatedBy": "user1",
		"nested": map[string]interface{}{
			"value":     42,
			"updatedAt": "should be stripped",
		},
	}
	outMap := stripVolatileKeys(inMap).(map[string]interface{})
	assert.Equal(t, "keep", outMap["stable"])
	assert.NotContains(t, outMap, "updatedAt")
	assert.NotContains(t, outMap, "updatedBy")
	assert.Equal(t, 42, outMap["nested"].(map[string]interface{})["value"])
	assert.NotContains(t, outMap["nested"].(map[string]interface{}), "updatedAt")

	// slice branch: recurse per element (line 389-390)
	inSlice := []interface{}{
		map[string]interface{}{"updatedAt": "strip", "keep": 1},
		"plain string",
		42,
	}
	outSlice := stripVolatileKeys(inSlice).([]interface{})
	assert.Equal(t, 1, outSlice[0].(map[string]interface{})["keep"])
	assert.NotContains(t, outSlice[0].(map[string]interface{}), "updatedAt")
	assert.Equal(t, "plain string", outSlice[1])
	assert.Equal(t, 42, outSlice[2])

	// default branch: return original for non-map/non-slice (line 392)
	assert.Equal(t, "plain string", stripVolatileKeys("plain string"))
	assert.Equal(t, 42, stripVolatileKeys(42))
	assert.Equal(t, true, stripVolatileKeys(true))
	assert.Nil(t, stripVolatileKeys(nil))
}

// TestCoverage_StableContentDigest_ErrorBranch documents that StableContentDigest's
// json.Marshal error branch (line 458) is a defensive unreachable.
// Reason: receiver is *CapabilitySemantics, all fields are natively serializable Go types
// (string, uint, interface{} carrying normalized JSON), no cycles, no channel/func.
// json.Marshal only fails on unsupported types (channel, func, cycles) or internal encoder
// error, none of which apply. The branch is kept as a defensive fallback; no fake case reaches it.
func TestCoverage_StableContentDigest_ErrorBranch(t *testing.T) {
	// Only verifies the normal path yields a non-empty digest; no reach scenario for the error branch (see above).
	sem := &CapabilitySemantics{
		IdentityField:     "id",
		IdentityFieldType: "string",
		IdentityPath:      "$.id",
		Source:            "test",
		SourceDigest:      "abc123",
	}
	digest := sem.StableContentDigest()
	assert.Len(t, digest, 64, "SHA256 hex 长度固定 64")
	assert.NotEqual(t, "", digest)
}
