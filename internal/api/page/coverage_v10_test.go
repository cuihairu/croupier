package page

import (
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// validatePublishBindingSelectors: input selector validation errors (the
// errors loop) propagate as binding_selector_* diagnostics with fieldPath
// prefixed by item.Field.
func TestValidatePublishBindingSelectors_InputSelectorErrorsV10(t *testing.T) {
	page := spec.PageSpec{Type: spec.PageTypeResource}
	fn := spec.FunctionSpec{
		Enabled:     true,
		InputSchema: spec.JSONSchema(`{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`),
	}

	// Non-JSON-Pointer target → invalid_path error (with Field);
	// required /q left unassigned → missing_required error.
	binding := spec.PageFunctionBinding{
		ID:         "b1",
		FunctionID: "f1",
		Usage:      spec.BindingUsageQuery,
		Selectors: &spec.BindingSelectors{
			Input: spec.SelectorAST{
				Assignments: []spec.InputAssignment{{
					Target: "not-a-pointer",
					Source: spec.ValueSource{Kind: spec.SourceLiteral},
				}},
			},
		},
		Execution: spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
	}

	diags := validatePublishBindingSelectors("b", binding, fn, page)
	assertDiagnostic(t, diags, "binding_selector_invalid_path", "b.selectors.input.not-a-pointer")
	assertDiagnostic(t, diags, "binding_selector_missing_required", "b.selectors.input./q")
}

// With an empty InputSchema (requiresInputSelectors=false), Selectors.Input is
// not validated at all.
func TestValidatePublishBindingSelectors_InputSkippedWithoutSchemaV10(t *testing.T) {
	page := spec.PageSpec{Type: spec.PageTypeResource}
	fn := spec.FunctionSpec{Enabled: true, InputSchema: spec.JSONSchema(`{}`)}

	binding := spec.PageFunctionBinding{
		ID:         "b1",
		FunctionID: "f1",
		Usage:      spec.BindingUsageQuery,
		Selectors: &spec.BindingSelectors{
			Input: spec.SelectorAST{
				Assignments: []spec.InputAssignment{{
					Target: "not-a-pointer",
					Source: spec.ValueSource{Kind: spec.SourceLiteral},
				}},
			},
		},
		Execution: spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
	}

	diags := validatePublishBindingSelectors("b", binding, fn, page)
	// Empty InputSchema: input selectors skip validation entirely (no
	// binding_selector_* diagnostics); the missing-output diagnostic is
	// unrelated to this test's focus.
	for _, d := range diags {
		assert.NotContains(t, d.Code, "binding_selector_", "input selector must not be validated against empty schema")
	}
}

// A valid input selector (all required assigned, targets legal) produces no
// input-selector diagnostics.
func TestValidatePublishBindingSelectors_InputValidV10(t *testing.T) {
	page := spec.PageSpec{Type: spec.PageTypeResource}
	fn := spec.FunctionSpec{
		Enabled:     true,
		InputSchema: spec.JSONSchema(`{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`),
	}

	binding := spec.PageFunctionBinding{
		ID:         "b1",
		FunctionID: "f1",
		Usage:      spec.BindingUsageQuery,
		Selectors: &spec.BindingSelectors{
			Input: spec.SelectorAST{
				Assignments: []spec.InputAssignment{{
					Target: "/q",
					Source: spec.ValueSource{Kind: spec.SourceForm, Path: "/q"},
				}},
			},
		},
		Execution: spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
	}

	diags := validatePublishBindingSelectors("b", binding, fn, page)
	for _, d := range diags {
		assert.NotContains(t, d.Code, "binding_selector_", "valid input selector must not report selector diagnostics")
	}
}

// ---
// The following tests document defensive branches that are unreachable in
// this package (following the internal/analytics/mq/deadbranch_doc_test.go
// convention):
//
//  1. handler.go ListDrafts (:23) error branch: PageDraftListRequest holds
//     only the ResourceKey/Status string form fields; ShouldBindQuery always
//     succeeds for plain string bindings, so the error branch cannot fire.
//  2. handler.go Versions (:216) / VersionDetail (:237) *PageNotFoundError
//     branches: service.Versions ignores the FindByScopeAndPageKey error
//     (p, _ :=) and service.VersionDetail only returns errorx.NewNotFound;
//     neither produces *PageNotFoundError, so the errors.As branch cannot fire.
//  3. service.go SaveDraft/RegenerateDraft/Publish/Rollback CurrentUsername
//     error branches (:116/:261/:394/:620): requirePage* first goes through
//     RequireAnyPermission→LoadCurrentAdmin→CurrentUsername; with no username
//     the flow fails at the permission check, so later CurrentUsername calls
//     always succeed.
//  4. service.go SetTitle/SetCategoryLabels error branches
//     (:203/:206/:1222/:1225): both are json.Marshal(map[string]string),
//     which always succeeds.
//  5. service.go Rollback's second ExpectedDraftRevision nil check (:644):
//     :626 already rejects nil, so it is never nil here.
//  6. service.go proposalReplacementForDraft proposal==nil (:749):
//     PageProposalModel.Find* is First()-style and returns only (nil, err) or
//     (non-nil, nil), never (nil, nil).
//  7. service.go RebuildAllProposals (:1509): requireScope already guarantees
//     non-empty gameID/env, so the second emptiness check is always false.
//  8. service.go :982-987 input warnings loop and :1002-1007 output warnings
//     loop: spec.ValidateSelector / spec.ValidateOutputAssignments only call
//     addError (addWarning is used only in ValidateSelectorSemantics), so
//     their result.Warnings are always empty.
// ---

func TestValidateSelectorAndOutputNeverWarnV10(t *testing.T) {
	schema := spec.JSONSchema(`{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`)

	selectorResult := spec.ValidateSelector(spec.SelectorAST{
		Assignments: []spec.InputAssignment{{Target: "not-a-pointer", Source: spec.ValueSource{Kind: spec.SourceLiteral}}},
	}, schema, spec.SelectorContext{})
	require.NotEmpty(t, selectorResult.Errors)
	assert.Empty(t, selectorResult.Warnings, "ValidateSelector only reports errors; the input-warnings loop in validatePublishBindingSelectors is dead code")

	outputResult := spec.ValidateOutputAssignments([]spec.OutputAssignment{{
		StateKey: "sel",
		Source:   "not-a-pointer",
		Shape:    spec.OutputShapeScalar,
	}}, spec.JSONSchema(`{}`))
	require.NotEmpty(t, outputResult.Errors)
	assert.Empty(t, outputResult.Warnings, "ValidateOutputAssignments only reports errors; the output-warnings loop in validatePublishBindingSelectors is dead code")
}
