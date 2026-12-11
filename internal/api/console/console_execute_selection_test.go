package console

import (
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/stretchr/testify/require"
)

// TestBuildBindingPayloadFromSelectorsSelection is the regression suite for the
// selection source kinds used by batch actions (e.g. ban-management's
// action.batchUnban → ban.batch_unban {ids}):
//
//   - a selection context the caller built without resolving the assignment
//     (e.g. [{"id":"x"}] straight against "/id") is not an empty selection — it
//     must be refused instead of being dropped, which let the function run
//     with {"ids":[]} and report success;
//   - a missing selection context is refused the same way;
//   - the pick transform is the supported list-page form and yields the ids.
func TestBuildBindingPayloadFromSelectorsSelection(t *testing.T) {
	selection := json.RawMessage(`[{"id":"ban-1"},{"id":"ban-2"}]`)

	plain := selectionBinding(nil)
	_, err := buildBindingPayloadFromSelectors(plain, ConsoleBindingExecutionContext{Selection: selection})
	require.Error(t, err, "unresolved selection paths must not be silently dropped")
	require.Contains(t, err.Error(), "selection")

	_, err = buildBindingPayloadFromSelectors(plain, ConsoleBindingExecutionContext{})
	require.Error(t, err, "missing selection context must not dispatch an empty payload")

	pick := selectionBinding(&spec.TransformSpec{Type: spec.TransformPick})
	payload, err := buildBindingPayloadFromSelectors(pick, ConsoleBindingExecutionContext{Selection: selection})
	require.NoError(t, err)
	require.JSONEq(t, `{"ids":["ban-1","ban-2"]}`, string(payload))

	_, err = buildBindingPayloadFromSelectors(pick, ConsoleBindingExecutionContext{})
	require.Error(t, err, "pick over a missing selection must be refused, not dispatched empty")
}

// TestExecuteBindingUntransformedSelectionNotDispatched proves the guard sits
// before dispatch: the caller is never invoked and no success is recorded.
func TestExecuteBindingUnresolvedSelectionNotDispatched(t *testing.T) {
	service, ctx := newConsoleTestService(t, "function:invoke", "player:query")
	require.NoError(t, seedConsolePublishedPageWithSchemaAndSelector(
		service.svcCtx, ctx,
		`{"type":"object","properties":{"ids":{"type":"array","items":{"type":"string"}}}}`,
		`{"type":"object"}`,
		*plainSelector(),
	))
	caller := &countingConsoleCaller{payload: []byte(`{"success":true}`)}
	service.svcCtx.Dispatcher.SetSessionResolver(fakeConsoleSessionResolver{caller: caller})

	_, err := service.ExecuteBinding(ctx, &ConsoleExecuteBindingRequest{
		PageKey:   "player.manage",
		BindingID: "player.query",
		Context:   ConsoleBindingExecutionContext{Selection: json.RawMessage(`[{"id":"ban-1"}]`)},
	})
	require.Error(t, err)
	require.Zero(t, caller.calls, "the function must not run with a silently emptied selection")
}

func selectionBinding(transform *spec.TransformSpec) spec.PageFunctionBinding {
	return spec.PageFunctionBinding{
		ID:         "action.batchUnban",
		FunctionID: "player.query",
		Usage:      spec.BindingUsageAction,
		Selectors:  &spec.BindingSelectors{Input: *plainSelectorWith(transform)},
		Execution:  spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
	}
}

func plainSelector() *spec.SelectorAST {
	return plainSelectorWith(nil)
}

func plainSelectorWith(transform *spec.TransformSpec) *spec.SelectorAST {
	return &spec.SelectorAST{Assignments: []spec.InputAssignment{{
		Target: "/ids",
		Source: spec.ValueSource{Kind: spec.SourceSelection, Path: "/id", Transform: transform},
	}}}
}
