package service

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// T3/D2 acceptance: execution state does not participate in the contract digest --
// contract content and binding state are orthogonal. Flipping the binding state
// (T6 auto-bind) must not cause needless churn in the semantics/proposal digest or
// the proposal version snapshots. computeDigest json.Marshal's the model row
// directly; the exclusion comes from model.FunctionContract.ExecutionState's
// json:"-" tag (mechanism locked).
func TestExecutionStateExcludedFromContractDigest(t *testing.T) {
	base := &model.FunctionContract{
		GameID:      "g",
		Env:         "e",
		FunctionID:  "player.get",
		Version:     "1",
		ResourceKey: "player",
		Capability:  4,
		Execution:   "sync",
		InputSchema: model.JSON(`{"type":"object"}`),
	}
	bound := *base
	bound.ExecutionState = string(spec.ExecutionStateBound)
	unbound := *base
	unbound.ExecutionState = string(spec.ExecutionStateUnbound)

	assert.Equal(t, computeDigest(&bound), computeDigest(&unbound),
		"仅 ExecutionState 不同的契约 digest 必须一致（json:\"-\" 机制）")
	assert.Equal(t,
		computeDigest([]*model.FunctionContract{&bound}),
		computeDigest([]*model.FunctionContract{&unbound}),
		"semantics/proposal 的 contracts 列表 digest 同样不受影响")

	// The normalization layer output (the computeDigest(result.Function) path) does
	// not set ExecutionState (the empty string is excluded via omitted) -- the
	// registration digest sequence is unaffected by T3; the T2 digest-unchanged
	// re-registration case staying green with the T3 code in place is its
	// regression lock.
	fnJSON := toJSON(spec.FunctionSpec{ID: "player.get"})
	assert.NotContains(t, string(fnJSON), "executionState",
		"归一层输出不含 executionState，注册 digest 序列不变")
}

// T3 acceptance: runtime/SDK registration writes bound; a DB-side unbound row is
// not overwritten by schema-unchanged re-registration (UpsertContract skips the
// write) -- flipping it back is T6 auto-bind's responsibility.
func TestContractRegistrationWritesBound(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewContractService(db)

	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g-t3", "e-t3", "agent-1", t2ContractInput("player.get")))
	contractModel := model.NewFunctionContractModel(db)
	stored, err := contractModel.FindByScopeAndFunctionID(ctx, "g-t3", "e-t3", "player.get")
	require.NoError(t, err)
	assert.Equal(t, string(spec.ExecutionStateBound), stored.ExecutionState,
		"注册即存在可执行后端，新契约必须写 bound")

	// Simulate a T4 artifact: after the row is flipped to unbound, re-registration
	// flips it back to bound per T6 auto-bind (ExecutionState participates in
	// contractSemanticallyEqual -- the state change is not swallowed by the
	// "skip write when content is unchanged" path; the digest still excludes the
	// state column, so downstream is untouched).
	require.NoError(t, db.Exec("UPDATE function_contracts SET execution_state = 'unbound' WHERE function_id = 'player.get'").Error)
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g-t3", "e-t3", "agent-1", t2ContractInput("player.get")))
	stored, err = contractModel.FindByScopeAndFunctionID(ctx, "g-t3", "e-t3", "player.get")
	require.NoError(t, err)
	assert.Equal(t, string(spec.ExecutionStateBound), stored.ExecutionState,
		"T6 自动绑定：同 schema 重注册也必须把 unbound 行翻转为 bound")
}

// T3 acceptance: the projection layer passes executionState through and normalizes
// empty values in existing rows to bound (the projection-layer counterpart of the
// migration DEFAULT).
func TestFunctionSpecExecutionStateProjection(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want spec.ExecutionState
	}{
		{"存量空值归一 bound", "", spec.ExecutionStateBound},
		{"unbound 透传", "unbound", spec.ExecutionStateUnbound},
		{"bound 透传", "bound", spec.ExecutionStateBound},
		{"非法值归一 bound", "pending", spec.ExecutionStateBound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FunctionSpecFromContract(&model.FunctionContract{
				FunctionID:     "player.get",
				ExecutionState: tc.raw,
			})
			assert.Equal(t, tc.want, got.ExecutionState)
		})
	}

	// Wire shape (the DTO consumed by the T8/T9 frontend): the projection always
	// writes an explicit value -- both bound/unbound appear (bound is a non-empty
	// string and is not dropped by omitempty); only the programmatically constructed
	// empty value is omitted.
	boundJSON := toJSON(FunctionSpecFromContract(&model.FunctionContract{FunctionID: "f"}))
	assert.Contains(t, string(boundJSON), `"executionState":"bound"`)
	unboundJSON := toJSON(FunctionSpecFromContract(&model.FunctionContract{FunctionID: "f", ExecutionState: "unbound"}))
	assert.Contains(t, string(unboundJSON), `"executionState":"unbound"`)
}
