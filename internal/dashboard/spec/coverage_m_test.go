package spec

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// Group M supplemental tests: publish validation / selector parameter
// validation / remaining sync-selectors planner branches (static section matrix, transform parameter guards, output re-derivation ladder).
// ---------------------------------------------------------------------------

func mStaticSection(key string, bindingID string, view string, form *FormPresentationSpec) CompositeSection {
	return CompositeSection{
		Key:       key,
		BindingID: bindingID,
		View:      view,
		Static:    true,
		Form:      form,
	}
}

func mDiagCodes(diags []Diagnostic) []string {
	codes := make([]string, 0, len(diags))
	for _, diag := range diags {
		codes = append(codes, diag.Code)
	}
	return codes
}

// The four publish-blocking cases for static form sections + a clean case.
func TestValidatePublishableCompositePageStaticSections(t *testing.T) {
	page := PageSpec{
		Type: PageTypeComposite,
		Composite: &CompositePageSpec{Sections: []CompositeSection{
			// static but references a binding -> conflict
			mStaticSection("s1", "b1", "form", &FormPresentationSpec{JSONSchema: JSONSchema(`{"type":"object"}`)}),
			// static but the view is not form
			mStaticSection("s2", "", "table", &FormPresentationSpec{JSONSchema: JSONSchema(`{"type":"object"}`)}),
			// static + form view but missing Form presentation
			mStaticSection("s3", "", "form", nil),
			// static + form view but empty jsonSchema
			mStaticSection("s4", "", "form", &FormPresentationSpec{JSONSchema: JSONSchema("")}),
		}},
	}
	codes := mDiagCodes(ValidatePublishablePageShape(page))
	assert.Contains(t, codes, "composite_section_static_binding_conflict")
	assert.Contains(t, codes, "composite_section_static_view_invalid")
	// s3 / s4 both hit schema_missing (two entry points: nil Form and zero-length jsonSchema)
	assert.Contains(t, codes, "composite_section_static_schema_missing")

	// Clean static section: produces no static-related diagnostics.
	clean := PageSpec{
		Type: PageTypeComposite,
		Composite: &CompositePageSpec{Sections: []CompositeSection{
			mStaticSection("only", "", "form", &FormPresentationSpec{
				JSONSchema: JSONSchema(`{"type":"object","properties":{"q":{"type":"string"}}}`),
			}),
		}},
	}
	assert.Empty(t, ValidatePublishablePageShape(clean))
}

// validRenameParams: map key/value guards (empty key, empty value, non-string value).
func TestValidRenameParamsGuardClauses(t *testing.T) {
	assert.False(t, validRenameParams(nil))
	assert.False(t, validRenameParams(&TransformSpec{}))
	// Blank from key: silently yields an empty object, must be rejected
	assert.False(t, validRenameParams(&TransformSpec{
		Params: map[string]json.RawMessage{"": json.RawMessage(`"to"`)},
	}))
	// Blank to value
	assert.False(t, validRenameParams(&TransformSpec{
		Params: map[string]json.RawMessage{"from": json.RawMessage(`"   "`)},
	}))
	// to is not a JSON string (unmarshal fails)
	assert.False(t, validRenameParams(&TransformSpec{
		Params: map[string]json.RawMessage{"from": json.RawMessage(`1`)},
	}))
	assert.True(t, validRenameParams(&TransformSpec{
		Params: map[string]json.RawMessage{"from": json.RawMessage(`"to"`)},
	}))
}

// validDefaultParams: nil / missing value key / present value key.
func TestValidDefaultParamsGuardClauses(t *testing.T) {
	assert.False(t, validDefaultParams(nil))
	assert.False(t, validDefaultParams(&TransformSpec{}))
	assert.True(t, validDefaultParams(&TransformSpec{
		Params: map[string]json.RawMessage{"value": json.RawMessage(`0`)},
	}))
}

// binding.Selectors is nil: the input side returns empty directly; the output side still fills required outputs.
func TestPlanBindingSelectorSyncNilSelectors(t *testing.T) {
	page := PageSpec{
		Type: PageTypeResource,
		Resource: &ResourcePageSpec{ListView: &ListViewSpec{
			RowSchema: JSONSchema(`{"type":"object","properties":{"id":{"type":"string"}}}`),
		}},
	}
	binding := PageFunctionBinding{
		ID:         "list",
		FunctionID: "player.list",
		Usage:      BindingUsageQuery,
		Execution:  PageBindingExecution{Mode: PageExecutionModeSync},
	}
	fn := FunctionSpec{
		ID:           "player.list",
		InputSchema:  JSONSchema(`{}`),
		OutputSchema: JSONSchema(`{"type":"object","properties":{"items":{"type":"array"}}}`),
	}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{})

	assert.Empty(t, report.Input)
	require.NotNil(t, synced.Selectors)
	// Required output items missing and not derivable -> manual_required
	entry, ok := findSyncOutputEntry(report, "items")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncManual, entry.Action)
}

// identityTargetForPage: falls back to an empty string when the semantic lookup misses (ok=false / blank field).
func TestIdentityTargetForPageLookupMiss(t *testing.T) {
	page := PageSpec{ResourceKey: "players"}
	fn := FunctionSpec{}

	notFound := SelectorSyncOptions{IdentityOf: func(resourceKey string) (string, bool) {
		assert.Equal(t, "players", resourceKey)
		return "", false
	}}
	assert.Empty(t, identityTargetForPage(page, fn, notFound))

	blankField := SelectorSyncOptions{IdentityOf: func(string) (string, bool) {
		return "  ", true
	}}
	assert.Empty(t, identityTargetForPage(page, fn, blankField))

	// resourceKey falls back to the function's declared Resource
	fallback := SelectorSyncOptions{IdentityOf: func(resourceKey string) (string, bool) {
		assert.Equal(t, "rewards", resourceKey)
		return "reward_id", true
	}}
	assert.Equal(t, "/reward_id", identityTargetForPage(PageSpec{}, FunctionSpec{Resource: "rewards"}, fallback))
}

// rechooseInputTarget: invalid-schema degradation + each heuristic continue branch + a unique hit.
func TestRechooseInputTargetHeuristicLadder(t *testing.T) {
	source := ValueSource{Kind: SourceForm, Path: "/name"}
	ctx := SelectorContext{FormSchema: JSONSchema(`{"type":"object","properties":{"name":{"type":"string"}}}`)}
	assignment := InputAssignment{Target: "/old", Source: source}

	// New schema is invalid JSON: the snapshot fails, so no candidates
	_, _, _, ok := rechooseInputTarget(assignment, JSONSchema(`{not-json`), SchemaDiffResult{}, map[string]struct{}{}, ctx, SelectorSyncOptions{})
	assert.False(t, ok)

	// Heuristic: under the same parent pointer, occupied / non-assignable type / different parent are all skipped; unique hit /new2
	schema := JSONSchema(`{
		"type":"object",
		"properties":{
			"new1":{"type":"string"},
			"new2":{"type":"string"},
			"count":{"type":"integer"},
			"sub":{"type":"object","properties":{"leaf":{"type":"string"}}}
		}
	}`)
	newTarget, confidence, _, ok := rechooseInputTarget(
		assignment, schema, SchemaDiffResult{}, map[string]struct{}{"/new1": {}}, ctx, SelectorSyncOptions{},
	)
	require.True(t, ok)
	assert.Equal(t, "/new2", newTarget)
	assert.Equal(t, SelectorSyncConfidenceLow, confidence)
}

// filterUnoccupied: occupied rename candidates are filtered out.
func TestFilterUnoccupiedDirect(t *testing.T) {
	got := filterUnoccupied([]FieldRenameCandidate{
		{OldPath: "/a", NewPath: "/x"},
		{OldPath: "/b", NewPath: "/y"},
	}, map[string]struct{}{"/x": {}})
	require.Len(t, got, 1)
	assert.Equal(t, "/y", got[0].NewPath)
}

// requiredOutputStateKey matrix stays in sync with ValidateRequiredOutputAssignments.
func TestRequiredOutputStateKeyMatrix(t *testing.T) {
	cases := []struct {
		pageType PageType
		usage    PageBindingUsage
		stateKey string
		shape    OutputResultShape
	}{
		{PageTypeResource, BindingUsageQuery, "items", OutputShapeCollection},
		{PageTypeResource, BindingUsageDetail, "detail", OutputShapeObject},
		{PageTypeReport, BindingUsageReport, "dataset", OutputShapeDataset},
		{PageTypeTask, BindingUsageTaskStatus, "taskStatus", OutputShapeObject},
		{PageTypeTask, BindingUsageTaskEvents, "taskEvents", OutputShapeCollection},
		{PageTypeTask, BindingUsageTaskResult, "taskResult", ""},
		{PageTypeOperation, BindingUsageAction, "", ""},
	}
	for _, tc := range cases {
		stateKey, shape := requiredOutputStateKey(PageSpec{Type: tc.pageType}, PageFunctionBinding{Usage: tc.usage})
		assert.Equal(t, tc.stateKey, stateKey, "%s/%s", tc.pageType, tc.usage)
		assert.Equal(t, tc.shape, shape, "%s/%s", tc.pageType, tc.usage)
	}
}

// Output sync ladder (verified end-to-end via PlanBindingSelectorSync).
func mSyncResourceQueryBinding(output []OutputAssignment) (PageSpec, PageFunctionBinding) {
	page := PageSpec{
		Type: PageTypeResource,
		Resource: &ResourcePageSpec{ListView: &ListViewSpec{
			RowSchema: JSONSchema(`{"type":"object","properties":{"id":{"type":"string"}}}`),
		}},
	}
	binding := PageFunctionBinding{
		ID:         "list",
		FunctionID: "player.list",
		Usage:      BindingUsageQuery,
		Selectors:  &BindingSelectors{Output: output},
		Execution:  PageBindingExecution{Mode: PageExecutionModeSync},
	}
	return page, binding
}

// Required output shape drift + a generator default-derivation hit -> renamed (re-wired to the new array field).
func TestSyncOutputRequiredShapeMismatchRenamed(t *testing.T) {
	page, binding := mSyncResourceQueryBinding([]OutputAssignment{
		{StateKey: "items", Source: "/rows", Shape: OutputShapeCollection},
	})
	fn := FunctionSpec{
		ID:          "player.list",
		InputSchema: JSONSchema(`{}`),
		OutputSchema: JSONSchema(
			`{"type":"object","properties":{"rows":{"type":"object"},"list":{"type":"array","items":{"type":"object"}}}}`,
		),
	}
	opts := SelectorSyncOptions{
		RecomputeDefaults: func(usage PageBindingUsage, outputSchema JSONSchema) []OutputAssignment {
			return []OutputAssignment{{StateKey: "items", Source: "/list", Shape: OutputShapeCollection}}
		},
	}

	report, synced := PlanBindingSelectorSync(page, binding, fn, opts)

	entry, ok := findSyncOutputEntry(report, "items")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncRenamed, entry.Action)
	assert.Equal(t, "/list", entry.NewSource)
	// Re-derivation rewrote the source (apply persists it), so Changed must
	// be set — otherwise dry-run reports "no changes" while apply actually wrote changes.
	assert.True(t, report.Changed)
	require.Len(t, synced.Selectors.Output, 1)
	assert.Equal(t, "/list", synced.Selectors.Output[0].Source)
}

// Non-required output shape drift that cannot be scalarized safely (exotic type) -> keep + type_changed.
func TestSyncOutputNonRequiredExoticTypeKept(t *testing.T) {
	page, binding := mSyncResourceQueryBinding([]OutputAssignment{
		{StateKey: "misc", Source: "/misc", Shape: OutputShapeTask},
	})
	fn := FunctionSpec{
		ID:          "player.list",
		InputSchema: JSONSchema(`{}`),
		OutputSchema: JSONSchema(
			`{"type":"object","properties":{"misc":{"type":"null"}}}`,
		),
	}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{})

	entry, ok := findSyncOutputEntry(report, "misc")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncTypeChanged, entry.Action)
	assert.False(t, entry.Required)
	require.Len(t, synced.Selectors.Output, 1)
	assert.Equal(t, OutputShapeTask, synced.Selectors.Output[0].Shape)
	assert.Equal(t, "/misc", synced.Selectors.Output[0].Source)
}

// Required output shape drift and not derivable -> keep the original mapping + manual_required (never dropped as missing).
func TestSyncOutputRequiredShapeMismatchManual(t *testing.T) {
	page, binding := mSyncResourceQueryBinding([]OutputAssignment{
		{StateKey: "items", Source: "/rows", Shape: OutputShapeCollection},
	})
	fn := FunctionSpec{
		ID:          "player.list",
		InputSchema: JSONSchema(`{}`),
		OutputSchema: JSONSchema(
			`{"type":"object","properties":{"rows":{"type":"object"}}}`,
		),
	}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{})

	entry, ok := findSyncOutputEntry(report, "items")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncManual, entry.Action)
	require.Len(t, synced.Selectors.Output, 1)
	assert.Equal(t, "/rows", synced.Selectors.Output[0].Source)
}

// rechooseOutputSource directly covers the continue branches inside the rename/default-derivation ladder.
func TestRechooseOutputSourceLadderContinues(t *testing.T) {
	schema := JSONSchema(`{"type":"object","properties":{"b":{"type":"array"}}}`)
	assignment := OutputAssignment{StateKey: "items", Source: "/a", Shape: OutputShapeCollection}

	// Rename candidate OldPath does not match assignment.Source -> continue
	_, _, _, ok := rechooseOutputSource(BindingUsageQuery, assignment, schema, SchemaDiffResult{
		RenameCandidates: []FieldRenameCandidate{{OldPath: "/zz", NewPath: "/b"}},
	}, OutputShapeCollection, SelectorSyncOptions{}, false)
	assert.False(t, ok)

	// Rename candidate NewPath is not in the new schema -> continue
	_, _, _, ok = rechooseOutputSource(BindingUsageQuery, assignment, schema, SchemaDiffResult{
		RenameCandidates: []FieldRenameCandidate{{OldPath: "/a", NewPath: "/gone"}},
	}, OutputShapeCollection, SelectorSyncOptions{}, false)
	assert.False(t, ok)

	// Default derivation entry shape does not match reqShape -> continue
	_, _, _, ok = rechooseOutputSource(BindingUsageQuery, assignment, schema, SchemaDiffResult{},
		OutputShapeCollection, SelectorSyncOptions{
			RecomputeDefaults: func(PageBindingUsage, JSONSchema) []OutputAssignment {
				return []OutputAssignment{{StateKey: "items", Source: "/b", Shape: OutputShapeObject}}
			},
		}, false)
	assert.False(t, ok)

	// Default derivation entry source is not in the new schema -> continue
	_, _, _, ok = rechooseOutputSource(BindingUsageQuery, assignment, schema, SchemaDiffResult{},
		OutputShapeCollection, SelectorSyncOptions{
			RecomputeDefaults: func(PageBindingUsage, JSONSchema) []OutputAssignment {
				return []OutputAssignment{{StateKey: "items", Source: "/missing", Shape: OutputShapeCollection}}
			},
		}, false)
	assert.False(t, ok)

	// Default derivation hit: source switched to /b
	updated, confidence, _, ok := rechooseOutputSource(BindingUsageQuery, assignment, schema, SchemaDiffResult{},
		OutputShapeCollection, SelectorSyncOptions{
			RecomputeDefaults: func(PageBindingUsage, JSONSchema) []OutputAssignment {
				return []OutputAssignment{{StateKey: "items", Source: "/b", Shape: OutputShapeCollection}}
			},
		}, false)
	require.True(t, ok)
	assert.Equal(t, "/b", updated.Source)
	assert.Equal(t, SelectorSyncConfidenceLow, confidence)
}

// scalarizedOutputShape: safe shape scalarization matrix.
func TestScalarizedOutputShapeMatrix(t *testing.T) {
	schema := JSONSchema(`{
		"type":"object",
		"properties":{
			"s":{"type":"string"},
			"n":{"type":"number"},
			"b":{"type":"boolean"},
			"o":{"type":"object"},
			"a":{"type":"array"},
			"nil":{"type":"null"},
			"untyped":{}
		}
	}`)
	cases := []struct {
		source string
		shape  OutputResultShape
		ok     bool
	}{
		{"/a", OutputShapeCollection, true},
		{"/o", OutputShapeObject, true},
		{"/s", OutputShapeScalar, true},
		{"/n", OutputShapeScalar, true},
		{"/b", OutputShapeScalar, true},
		{"/nil", "", false},
		{"/untyped", "", false},
		{"/missing", "", false},
	}
	for _, tc := range cases {
		shape, ok := scalarizedOutputShape(schema, tc.source)
		assert.Equal(t, tc.shape, shape, tc.source)
		assert.Equal(t, tc.ok, ok, tc.source)
	}
}
