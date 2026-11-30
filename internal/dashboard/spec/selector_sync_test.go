package spec

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// sync-selectors planner test matrix: input/output policy ladders covered level by level.
// ---------------------------------------------------------------------------

func syncTestResourcePage(filters ...FilterSpec) PageSpec {
	return PageSpec{
		PageKey: "players",
		Type:    PageTypeResource,
		Title:   LocalizedText{"zh-CN": "玩家"},
		Resource: &ResourcePageSpec{
			ListView: &ListViewSpec{
				Filters: filters,
				RowSchema: JSONSchema(
					`{"type":"object","properties":{"uid":{"type":"string"},"name":{"type":"string"}}}`,
				),
			},
		},
	}
}

func syncTestTaskPage() PageSpec {
	return PageSpec{
		PageKey: "mail-send",
		Type:    PageTypeTask,
		Title:   LocalizedText{"zh-CN": "发邮件"},
		Task:    &TaskPageSpec{},
	}
}

func syncTestBinding(input []InputAssignment, output []OutputAssignment) PageFunctionBinding {
	return PageFunctionBinding{
		ID:         "list",
		FunctionID: "player.list",
		Usage:      BindingUsageQuery,
		Selectors: &BindingSelectors{
			Input:  SelectorAST{Assignments: input},
			Output: output,
		},
		Execution: PageBindingExecution{Mode: PageExecutionModeSync},
	}
}

func findSyncInputEntry(report BindingSelectorSyncReport, target string) (SelectorSyncInputEntry, bool) {
	for _, entry := range report.Input {
		if entry.Target == target {
			return entry, true
		}
	}
	return SelectorSyncInputEntry{}, false
}

func findSyncOutputEntry(report BindingSelectorSyncReport, stateKey string) (SelectorSyncOutputEntry, bool) {
	for _, entry := range report.Output {
		if entry.StateKey == stateKey {
			return entry, true
		}
	}
	return SelectorSyncOutputEntry{}, false
}

func syncAssignmentTargets(binding PageFunctionBinding) []string {
	out := make([]string, 0, len(binding.Selectors.Input.Assignments))
	for _, assignment := range binding.Selectors.Input.Assignments {
		out = append(out, assignment.Target)
	}
	return out
}

// Unaffected assignments are all kept: form/literal/selection+Transform
// customizations stay as-is, Changed=false.
func TestPlanBindingSelectorSyncKeepsUnaffectedCustomSources(t *testing.T) {
	page := syncTestResourcePage(FilterSpec{Key: "player_id", Title: LocalizedText{"zh-CN": "玩家"}, Type: "text"})
	inputSchema := JSONSchema(`{
		"type":"object",
		"properties":{
			"player_id":{"type":"string"},
			"page":{"type":"integer"},
			"extra":{"type":"array","items":{"type":"object"}}
		},
		"required":["player_id"]
	}`)
	outputSchema := JSONSchema(`{"type":"object","properties":{"rows":{"type":"array","items":{"type":"object"}}}}`)
	binding := syncTestBinding(
		[]InputAssignment{
			{Target: "/player_id", Source: ValueSource{Kind: SourceForm, Path: "/player_id"}},
			{Target: "/page", Source: ValueSource{Kind: SourceLiteral, Value: json.RawMessage(`1`)}},
			{Target: "/extra", Source: ValueSource{
				Kind:      SourceSelection,
				Path:      "/items",
				Transform: &TransformSpec{Type: TransformPick},
			}},
		},
		[]OutputAssignment{{StateKey: "items", Source: "/rows", Shape: OutputShapeCollection}},
	)
	fn := FunctionSpec{ID: "player.list", InputSchema: inputSchema, OutputSchema: outputSchema}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{})

	assert.False(t, report.Changed)
	for _, target := range []string{"/player_id", "/page", "/extra"} {
		entry, ok := findSyncInputEntry(report, target)
		require.True(t, ok, "entry for %s", target)
		assert.Equal(t, SelectorSyncKept, entry.Action, target)
	}
	require.Len(t, synced.Selectors.Input.Assignments, 3)
	// literal value and selection+pick Transform stay as-is
	assert.Equal(t, json.RawMessage(`1`), synced.Selectors.Input.Assignments[1].Source.Value)
	require.NotNil(t, synced.Selectors.Input.Assignments[2].Source.Transform)
	assert.Equal(t, TransformPick, synced.Selectors.Input.Assignments[2].Source.Transform.Type)
	entry, ok := findSyncOutputEntry(report, "items")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncKept, entry.Action)
}

// Trusted prev schema: unique diff rename candidate hit -> renamed(high), source customization kept.
func TestPlanBindingSelectorSyncRenameFromTrustedPrev(t *testing.T) {
	page := syncTestResourcePage(FilterSpec{Key: "player_id", Title: LocalizedText{"zh-CN": "玩家"}, Type: "text"})
	prevSchema := JSONSchema(`{"type":"object","properties":{"uid":{"type":"string"}},"required":["uid"]}`)
	newSchema := JSONSchema(`{"type":"object","properties":{"player_id":{"type":"string"}},"required":["player_id"]}`)
	binding := syncTestBinding(
		[]InputAssignment{{Target: "/uid", Source: ValueSource{Kind: SourceForm, Path: "/uid"}}},
		nil,
	)
	fn := FunctionSpec{ID: "player.list", InputSchema: newSchema, PreviousInputSchema: prevSchema}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{PrevTrusted: true})

	entry, ok := findSyncInputEntry(report, "/uid")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncRenamed, entry.Action)
	assert.Equal(t, "/player_id", entry.NewTarget)
	assert.Equal(t, SelectorSyncConfidenceHigh, entry.Confidence)
	assert.True(t, report.Changed)
	require.Len(t, synced.Selectors.Input.Assignments, 1)
	assert.Equal(t, "/player_id", synced.Selectors.Input.Assignments[0].Target)
	// source form path untouched — the form field name did not change
	assert.Equal(t, SourceForm, synced.Selectors.Input.Assignments[0].Source.Kind)
	assert.Equal(t, "/uid", synced.Selectors.Input.Assignments[0].Source.Path)
}

// Prev has a candidate but untrusted (digest mismatch/multi-hop drift) -> same hit but confidence=low.
func TestPlanBindingSelectorSyncRenameFromUntrustedPrev(t *testing.T) {
	page := syncTestResourcePage()
	prevSchema := JSONSchema(`{"type":"object","properties":{"uid":{"type":"string"}}}`)
	newSchema := JSONSchema(`{"type":"object","properties":{"player_id":{"type":"string"}}}`)
	binding := syncTestBinding(
		[]InputAssignment{{Target: "/uid", Source: ValueSource{Kind: SourceForm, Path: "/uid"}}},
		nil,
	)
	fn := FunctionSpec{ID: "player.list", InputSchema: newSchema, PreviousInputSchema: prevSchema}

	report, _ := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{PrevTrusted: false})

	entry, ok := findSyncInputEntry(report, "/uid")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncRenamed, entry.Action)
	assert.Equal(t, SelectorSyncConfidenceLow, entry.Confidence)
}

// No prev: heuristic (same parent x unoccupied x assignable) unique hit -> renamed(low).
func TestPlanBindingSelectorSyncRenameHeuristicWithoutPrev(t *testing.T) {
	page := syncTestResourcePage()
	newSchema := JSONSchema(`{"type":"object","properties":{"player_id":{"type":"string"}}}`)
	binding := syncTestBinding(
		[]InputAssignment{{Target: "/uid", Source: ValueSource{Kind: SourceForm, Path: "/uid"}}},
		nil,
	)
	fn := FunctionSpec{ID: "player.list", InputSchema: newSchema}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{})

	entry, ok := findSyncInputEntry(report, "/uid")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncRenamed, entry.Action)
	assert.Equal(t, "/player_id", entry.NewTarget)
	assert.Equal(t, SelectorSyncConfidenceLow, entry.Confidence)
	require.Len(t, synced.Selectors.Input.Assignments, 1)
	assert.Equal(t, "/player_id", synced.Selectors.Input.Assignments[0].Target)
}

// Ambiguous rename (two same-parent same-type new fields) -> removed.
func TestPlanBindingSelectorSyncRenameAmbiguousRemoved(t *testing.T) {
	page := syncTestResourcePage()
	newSchema := JSONSchema(`{
		"type":"object",
		"properties":{
			"player_id":{"type":"string"},
			"server_id":{"type":"string"}
		}
	}`)
	binding := syncTestBinding(
		[]InputAssignment{{Target: "/uid", Source: ValueSource{Kind: SourceForm, Path: "/uid"}}},
		nil,
	)
	fn := FunctionSpec{ID: "player.list", InputSchema: newSchema}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{})

	entry, ok := findSyncInputEntry(report, "/uid")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncRemoved, entry.Action)
	assert.Empty(t, entry.NewTarget)
	assert.Empty(t, syncAssignmentTargets(synced))
}

// Required set difference: non-composite page and the form has a same-name field -> add a form mapping (added).
func TestPlanBindingSelectorSyncAddsRequiredFromForm(t *testing.T) {
	page := syncTestResourcePage(
		FilterSpec{Key: "player_id", Title: LocalizedText{"zh-CN": "玩家"}, Type: "text"},
		FilterSpec{Key: "region", Title: LocalizedText{"zh-CN": "区服"}, Type: "text"},
	)
	newSchema := JSONSchema(`{
		"type":"object",
		"properties":{
			"player_id":{"type":"string"},
			"region":{"type":"string"}
		},
		"required":["player_id","region"]
	}`)
	binding := syncTestBinding(
		[]InputAssignment{{Target: "/player_id", Source: ValueSource{Kind: SourceForm, Path: "/player_id"}}},
		nil,
	)
	fn := FunctionSpec{ID: "player.list", InputSchema: newSchema}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{})

	entry, ok := findSyncInputEntry(report, "/region")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncAdded, entry.Action)
	assert.Equal(t, SourceForm, entry.SourceKind)
	require.Len(t, synced.Selectors.Input.Assignments, 2)
	added := synced.Selectors.Input.Assignments[1]
	assert.Equal(t, "/region", added.Target)
	assert.Equal(t, SourceForm, added.Source.Kind)
	assert.Equal(t, "/region", added.Source.Path)
}

// Required set difference: the form lacks a same-name field -> manual_required (no silent mapping).
func TestPlanBindingSelectorSyncRequiredMissingFormManual(t *testing.T) {
	page := syncTestResourcePage(FilterSpec{Key: "player_id", Title: LocalizedText{"zh-CN": "玩家"}, Type: "text"})
	newSchema := JSONSchema(`{
		"type":"object",
		"properties":{
			"player_id":{"type":"string"},
			"token":{"type":"string"}
		},
		"required":["player_id","token"]
	}`)
	binding := syncTestBinding(
		[]InputAssignment{{Target: "/player_id", Source: ValueSource{Kind: SourceForm, Path: "/player_id"}}},
		nil,
	)
	fn := FunctionSpec{ID: "player.list", InputSchema: newSchema}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{})

	entry, ok := findSyncInputEntry(report, "/token")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncManual, entry.Action)
	require.Len(t, synced.Selectors.Input.Assignments, 1)
}

// S2 identity semantic hit: when filling required inputs, the resource
// identity field automatically takes a row source (IdentityOf injects
// CapabilitySemantics.IdentityField). Three gates = isSourceAllowed
// (HasDetailView/IsRowAction) + RowSchema contains the field + assignable type; all must pass to take row, otherwise fall back to the same-name form path (see the later fallback cases).
func TestPlanBindingSelectorSyncIdentityRowSource(t *testing.T) {
	page := syncTestResourcePage(FilterSpec{Key: "keyword", Title: LocalizedText{"zh-CN": "关键字"}, Type: "text"})
	page.ResourceKey = "player"
	page.Resource.DetailView = &DetailViewSpec{}
	newSchema := JSONSchema(`{
		"type":"object",
		"properties":{"uid":{"type":"string"},"keyword":{"type":"string"}},
		"required":["uid","keyword"]
	}`)
	binding := syncTestBinding(
		[]InputAssignment{{Target: "/keyword", Source: ValueSource{Kind: SourceForm, Path: "/keyword"}}},
		nil,
	)
	fn := FunctionSpec{ID: "player.detail", InputSchema: newSchema}

	identityOf := func(resourceKey string) (string, bool) {
		assert.Equal(t, "player", resourceKey, "identity lookup key must be the page resourceKey")
		return "uid", true
	}
	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{IdentityOf: identityOf})

	entry, ok := findSyncInputEntry(report, "/uid")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncAdded, entry.Action)
	assert.Equal(t, SourceRow, entry.SourceKind)
	assert.Equal(t, SelectorSyncConfidenceHigh, entry.Confidence)
	assert.Contains(t, entry.Reason, "identity")
	require.Len(t, synced.Selectors.Input.Assignments, 2)
	added := synced.Selectors.Input.Assignments[1]
	assert.Equal(t, "/uid", added.Target)
	assert.Equal(t, SourceRow, added.Source.Kind)
	assert.Equal(t, "/uid", added.Source.Path)
}

// S2 not injected (IdentityOf=nil): required identity fields keep current
// behavior — no same-name form field -> manual_required (no silent row source).
func TestPlanBindingSelectorSyncIdentityNotInjectedFallsBack(t *testing.T) {
	page := syncTestResourcePage(FilterSpec{Key: "keyword", Title: LocalizedText{"zh-CN": "关键字"}, Type: "text"})
	page.Resource.DetailView = &DetailViewSpec{}
	newSchema := JSONSchema(`{
		"type":"object",
		"properties":{"uid":{"type":"string"}},
		"required":["uid"]
	}`)
	binding := syncTestBinding(nil, nil)
	fn := FunctionSpec{ID: "player.detail", InputSchema: newSchema}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{})

	entry, ok := findSyncInputEntry(report, "/uid")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncManual, entry.Action)
	assert.Empty(t, syncAssignmentTargets(synced))
}

// S2 gate one: query pages without DetailView do not take a row source
// (adding row would fail publish-level validation with 422) — fall back to the same-name form path.
func TestPlanBindingSelectorSyncIdentityWithoutDetailViewFallsBack(t *testing.T) {
	page := syncTestResourcePage(
		FilterSpec{Key: "uid", Title: LocalizedText{"zh-CN": "玩家"}, Type: "text"},
	)
	newSchema := JSONSchema(`{
		"type":"object",
		"properties":{"uid":{"type":"string"}},
		"required":["uid"]
	}`)
	binding := syncTestBinding(nil, nil)
	fn := FunctionSpec{ID: "player.list", InputSchema: newSchema}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{
		IdentityOf: func(string) (string, bool) { return "uid", true },
	})

	entry, ok := findSyncInputEntry(report, "/uid")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncAdded, entry.Action)
	assert.Equal(t, SourceForm, entry.SourceKind, "must fall back to the same-name form source")
	require.Len(t, synced.Selectors.Input.Assignments, 1)
	assert.Equal(t, SourceForm, synced.Selectors.Input.Assignments[0].Source.Kind)
}

// S2 gate two: RowSchema lacks the identity field (the row context has no
// value for it) — fall back to the same-name form path.
func TestPlanBindingSelectorSyncIdentityRowSchemaMissingFallsBack(t *testing.T) {
	page := PageSpec{
		PageKey:     "players",
		Type:        PageTypeResource,
		ResourceKey: "player",
		Title:       LocalizedText{"zh-CN": "玩家"},
		Resource: &ResourcePageSpec{
			ListView: &ListViewSpec{
				// RowSchema only has name — no uid
				RowSchema: JSONSchema(`{"type":"object","properties":{"name":{"type":"string"}}}`),
				Filters: []FilterSpec{
					{Key: "uid", Title: LocalizedText{"zh-CN": "玩家"}, Type: "text"},
				},
			},
			DetailView: &DetailViewSpec{},
		},
	}
	newSchema := JSONSchema(`{
		"type":"object",
		"properties":{"uid":{"type":"string"}},
		"required":["uid"]
	}`)
	binding := syncTestBinding(nil, nil)
	fn := FunctionSpec{ID: "player.detail", InputSchema: newSchema}

	report, _ := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{
		IdentityOf: func(string) (string, bool) { return "uid", true },
	})

	entry, ok := findSyncInputEntry(report, "/uid")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncAdded, entry.Action)
	assert.Equal(t, SourceForm, entry.SourceKind, "row schema lacks the identity field; must fall back to form")
}

// S2 non-identity required fields are unaffected (semantics only match the identity field).
func TestPlanBindingSelectorSyncNonIdentityRequiredStaysForm(t *testing.T) {
	page := syncTestResourcePage(FilterSpec{Key: "token", Title: LocalizedText{"zh-CN": "令牌"}, Type: "text"})
	page.Resource.DetailView = &DetailViewSpec{}
	newSchema := JSONSchema(`{
		"type":"object",
		"properties":{"uid":{"type":"string"},"token":{"type":"string"}},
		"required":["uid","token"]
	}`)
	binding := syncTestBinding(
		[]InputAssignment{{Target: "/uid", Source: ValueSource{Kind: SourceForm, Path: "/uid"}}},
		nil,
	)
	fn := FunctionSpec{ID: "player.detail", InputSchema: newSchema}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{
		IdentityOf: func(string) (string, bool) { return "uid", true },
	})

	// /uid is already occupied (kept); /token is not identity -> same-name form added
	entry, ok := findSyncInputEntry(report, "/token")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncAdded, entry.Action)
	assert.Equal(t, SourceForm, entry.SourceKind)
	require.Len(t, synced.Selectors.Input.Assignments, 2)
	assert.Equal(t, SourceForm, synced.Selectors.Input.Assignments[1].Source.Kind)
}

// Composite pages: required inputs are always manual_required (inputs
// should only come from page_state/literal; no automatic form mapping).
func TestPlanBindingSelectorSyncCompositeRequiredManual(t *testing.T) {
	page := PageSpec{
		PageKey: "overview",
		Type:    PageTypeComposite,
		Title:   LocalizedText{"zh-CN": "总览"},
		Composite: &CompositePageSpec{Sections: []CompositeSection{{
			Key:       "bag",
			BindingID: "bag",
			View:      "table",
		}}},
	}
	newSchema := JSONSchema(`{
		"type":"object",
		"properties":{"uid":{"type":"string"}},
		"required":["uid"]
	}`)
	binding := syncTestBinding(nil, nil)
	fn := FunctionSpec{ID: "bag.list", InputSchema: newSchema}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{})

	entry, ok := findSyncInputEntry(report, "/uid")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncManual, entry.Action)
	assert.Empty(t, syncAssignmentTargets(synced))
}

// Target exists but its type drifted: keep the assignment + type_changed
// (avoids dropping required). Covers both decision paths: the prev diff type_changed record and the isAssignable failure.
func TestPlanBindingSelectorSyncTypeChangedKept(t *testing.T) {
	page := syncTestResourcePage(FilterSpec{Key: "count", Title: LocalizedText{"zh-CN": "数量"}, Type: "number"})
	prevSchema := JSONSchema(`{"type":"object","properties":{"count":{"type":"integer"}}}`)
	newSchema := JSONSchema(`{"type":"object","properties":{"count":{"type":"string"}},"required":["count"]}`)
	prevBinding := syncTestBinding(
		[]InputAssignment{
			{Target: "/count", Source: ValueSource{Kind: SourceLiteral, Value: json.RawMessage(`1`)}},
		},
		nil,
	)
	fn := FunctionSpec{
		ID:                  "player.list",
		InputSchema:         newSchema,
		PreviousInputSchema: prevSchema,
	}

	report, synced := PlanBindingSelectorSync(page, prevBinding, fn, SelectorSyncOptions{PrevTrusted: true})

	entry, ok := findSyncInputEntry(report, "/count")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncTypeChanged, entry.Action)
	require.Len(t, synced.Selectors.Input.Assignments, 1)
	assert.Equal(t, "/count", synced.Selectors.Input.Assignments[0].Target)

	// Path two: no prev; a form number source cannot be assigned into a string target
	formBinding := syncTestBinding(
		[]InputAssignment{{Target: "/count", Source: ValueSource{Kind: SourceForm, Path: "/count"}}},
		nil,
	)
	report2, synced2 := PlanBindingSelectorSync(page, formBinding, fn, SelectorSyncOptions{})
	entry2, ok := findSyncInputEntry(report2, "/count")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncTypeChanged, entry2.Action)
	require.Len(t, synced2.Selectors.Input.Assignments, 1)
}

// Required output (items) source gone: with no rename candidates,
// RecomputeDefaults re-derives it -> renamed; the later ValidateRequiredOutputAssignments must pass.
func TestPlanBindingSelectorSyncRequiredOutputRechosen(t *testing.T) {
	page := syncTestResourcePage()
	newSchema := JSONSchema(`{"type":"object","properties":{"rows":{"type":"array","items":{"type":"object"}}}}`)
	binding := syncTestBinding(
		nil,
		[]OutputAssignment{{StateKey: "items", Source: "/data", Shape: OutputShapeCollection}},
	)
	fn := FunctionSpec{
		ID:           "player.list",
		OutputSchema: newSchema,
	}
	rechooser := func(usage PageBindingUsage, schema JSONSchema) []OutputAssignment {
		assert.Equal(t, BindingUsageQuery, usage)
		return []OutputAssignment{{StateKey: "items", Source: "/rows", Shape: OutputShapeCollection}}
	}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{RecomputeDefaults: rechooser})

	entry, ok := findSyncOutputEntry(report, "items")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncRenamed, entry.Action)
	assert.Equal(t, "/rows", entry.NewSource)
	assert.True(t, entry.Required)
	assert.True(t, report.Changed)
	require.Len(t, synced.Selectors.Output, 1)
	assert.Equal(t, "/rows", synced.Selectors.Output[0].Source)
	assert.Empty(t, ValidateRequiredOutputAssignments(synced, page))
}

// Required output source gone and the prev diff has a unique rename candidate (trusted) -> renamed(high).
func TestPlanBindingSelectorSyncRequiredOutputRenameFromPrev(t *testing.T) {
	page := syncTestResourcePage()
	prevSchema := JSONSchema(`{"type":"object","properties":{"data":{"type":"array","items":{"type":"object"}}}}`)
	newSchema := JSONSchema(`{"type":"object","properties":{"rows":{"type":"array","items":{"type":"object"}}}}`)
	binding := syncTestBinding(
		nil,
		[]OutputAssignment{{StateKey: "items", Source: "/data", Shape: OutputShapeCollection}},
	)
	fn := FunctionSpec{
		ID:                   "player.list",
		OutputSchema:         newSchema,
		PreviousOutputSchema: prevSchema,
	}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{PrevTrusted: true})

	entry, ok := findSyncOutputEntry(report, "items")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncRenamed, entry.Action)
	assert.Equal(t, "/rows", entry.NewSource)
	assert.Equal(t, SelectorSyncConfidenceHigh, entry.Confidence)
	require.Len(t, synced.Selectors.Output, 1)
	assert.Equal(t, "/rows", synced.Selectors.Output[0].Source)
	assert.Empty(t, ValidateRequiredOutputAssignments(synced, page))
}

// When required output derivation fails entirely, fall back to the root
// object (Source=""): the generator's default taskStatus mapping for task pages is the whole object.
func TestPlanBindingSelectorSyncRequiredOutputRootFallback(t *testing.T) {
	page := syncTestTaskPage()
	binding := PageFunctionBinding{
		ID:         "status",
		FunctionID: "mail.send",
		Usage:      BindingUsageTaskStatus,
		Selectors: &BindingSelectors{
			Output: []OutputAssignment{{StateKey: "taskStatus", Source: "/status", Shape: OutputShapeObject}},
		},
		Execution: PageBindingExecution{Mode: PageExecutionModeSync},
	}
	fn := FunctionSpec{
		ID:           "mail.send",
		OutputSchema: JSONSchema(`{"type":"object","properties":{"progress":{"type":"integer"}}}`),
	}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{})

	entry, ok := findSyncOutputEntry(report, "taskStatus")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncRenamed, entry.Action)
	assert.True(t, entry.Required)
	assert.Equal(t, SelectorSyncConfidenceHigh, entry.Confidence)
	require.Len(t, synced.Selectors.Output, 1)
	assert.Equal(t, "", synced.Selectors.Output[0].Source)
	assert.Empty(t, ValidateRequiredOutputAssignments(synced, page))
}

// Required output cannot be derived (no rename, no rechoose, root type
// mismatch) -> keep the original assignment + manual_required, never drop it as missing.
func TestPlanBindingSelectorSyncRequiredOutputManualKeepsAssignment(t *testing.T) {
	page := syncTestResourcePage()
	newSchema := JSONSchema(`{"type":"object","properties":{"detail":{"type":"object"}}}`)
	binding := syncTestBinding(
		nil,
		[]OutputAssignment{{StateKey: "items", Source: "/data", Shape: OutputShapeCollection}},
	)
	fn := FunctionSpec{ID: "player.list", OutputSchema: newSchema}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{})

	entry, ok := findSyncOutputEntry(report, "items")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncManual, entry.Action)
	assert.True(t, entry.Required)
	// The original assignment stays as-is: required-output validation still
	// passes (a stale source is reported by ValidateOutputAssignments, not a missing assignment)
	require.Len(t, synced.Selectors.Output, 1)
	assert.Equal(t, "/data", synced.Selectors.Output[0].Source)
	assert.Empty(t, ValidateRequiredOutputAssignments(synced, page))
}

// Non-required output source gone with no candidate -> removed.
func TestPlanBindingSelectorSyncNonRequiredOutputRemoved(t *testing.T) {
	page := syncTestResourcePage()
	newSchema := JSONSchema(`{"type":"object","properties":{"rows":{"type":"array","items":{"type":"object"}}}}`)
	binding := syncTestBinding(
		nil,
		[]OutputAssignment{
			{StateKey: "items", Source: "/rows", Shape: OutputShapeCollection},
			{StateKey: "total", Source: "/gone", Shape: OutputShapeScalar},
		},
	)
	fn := FunctionSpec{ID: "player.list", OutputSchema: newSchema}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{})

	entry, ok := findSyncOutputEntry(report, "total")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncRemoved, entry.Action)
	require.Len(t, synced.Selectors.Output, 1)
	assert.Equal(t, "items", synced.Selectors.Output[0].StateKey)
}

// Non-required output source exists but the type changed (scalar->array) -> shape_updated.
func TestPlanBindingSelectorSyncOutputShapeUpdated(t *testing.T) {
	page := syncTestResourcePage()
	newSchema := JSONSchema(`{
		"type":"object",
		"properties":{
			"rows":{"type":"array","items":{"type":"object"}},
			"total":{"type":"array","items":{"type":"object"}}
		}
	}`)
	binding := syncTestBinding(
		nil,
		[]OutputAssignment{
			{StateKey: "items", Source: "/rows", Shape: OutputShapeCollection},
			{StateKey: "total", Source: "/total", Shape: OutputShapeScalar},
		},
	)
	fn := FunctionSpec{ID: "player.list", OutputSchema: newSchema}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{})

	entry, ok := findSyncOutputEntry(report, "total")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncShapeUpdated, entry.Action)
	assert.Equal(t, OutputShapeCollection, entry.NewShape)
	require.Len(t, synced.Selectors.Output, 2)
	assert.Equal(t, OutputShapeCollection, synced.Selectors.Output[1].Shape)
	assert.Empty(t, ValidateRequiredOutputAssignments(synced, page))
}

// Required output missing entirely (never configured) -> re-derive and add one (added).
func TestPlanBindingSelectorSyncRequiredOutputMissingAdded(t *testing.T) {
	page := syncTestResourcePage()
	newSchema := JSONSchema(`{"type":"object","properties":{"rows":{"type":"array","items":{"type":"object"}}}}`)
	binding := syncTestBinding(
		nil,
		[]OutputAssignment{{StateKey: "total", Source: "/rows", Shape: OutputShapeScalar}},
	)
	fn := FunctionSpec{ID: "player.list", OutputSchema: newSchema}
	rechooser := func(usage PageBindingUsage, schema JSONSchema) []OutputAssignment {
		return []OutputAssignment{{StateKey: "items", Source: "/rows", Shape: OutputShapeCollection}}
	}

	report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{RecomputeDefaults: rechooser})

	entry, ok := findSyncOutputEntry(report, "items")
	require.True(t, ok)
	assert.Equal(t, SelectorSyncAdded, entry.Action)
	assert.Equal(t, "/rows", entry.NewSource)
	require.Len(t, synced.Selectors.Output, 2)
	assert.Equal(t, "items", synced.Selectors.Output[1].StateKey)
	assert.Empty(t, ValidateRequiredOutputAssignments(synced, page))
}

// Execution mode alignment: a task function bound as sync -> fixed to task;
// a sync function bound as task -> fixed back to sync (no illegal combos).
func TestPlanBindingSelectorSyncExecutionModeFixed(t *testing.T) {
	page := syncTestResourcePage()
	schema := JSONSchema(`{"type":"object","properties":{"q":{"type":"string"}}}`)
	outputSchema := JSONSchema(`{"type":"object","properties":{"rows":{"type":"array","items":{"type":"object"}}}}`)
	binding := syncTestBinding(
		[]InputAssignment{{Target: "/q", Source: ValueSource{Kind: SourceForm, Path: "/q"}}},
		[]OutputAssignment{{StateKey: "items", Source: "/rows", Shape: OutputShapeCollection}},
	)
	taskFn := FunctionSpec{ID: "player.export", Execution: FunctionExecutionTask, InputSchema: schema, OutputSchema: outputSchema}

	report, synced := PlanBindingSelectorSync(page, binding, taskFn, SelectorSyncOptions{})
	assert.True(t, report.ExecutionModeFixed)
	assert.Equal(t, PageExecutionModeTask, synced.Execution.Mode)

	syncFn := FunctionSpec{ID: "player.list", Execution: FunctionExecutionSync, InputSchema: schema, OutputSchema: outputSchema}
	taskBinding := binding
	taskBinding.Execution.Mode = PageExecutionModeTask
	report2, synced2 := PlanBindingSelectorSync(page, taskBinding, syncFn, SelectorSyncOptions{})
	assert.True(t, report2.ExecutionModeFixed)
	assert.Equal(t, PageExecutionModeSync, synced2.Execution.Mode)

	// Already aligned: no fixed flag (Changed is not set because of the mode either)
	report3, synced3 := PlanBindingSelectorSync(page, binding, syncFn, SelectorSyncOptions{})
	assert.False(t, report3.ExecutionModeFixed)
	assert.False(t, report3.Changed)
	assert.Equal(t, PageExecutionModeSync, synced3.Execution.Mode)
}

// Invalid prev (corrupt data) does not panic: usableSchemaDiff degrades to
// an empty diff and the sync still takes the heuristic path to produce a plan.
func TestPlanBindingSelectorSyncInvalidPrevSchemaNoPanic(t *testing.T) {
	page := syncTestResourcePage()
	newSchema := JSONSchema(`{"type":"object","properties":{"player_id":{"type":"string"}}}`)
	binding := syncTestBinding(
		[]InputAssignment{{Target: "/uid", Source: ValueSource{Kind: SourceForm, Path: "/uid"}}},
		nil,
	)
	fn := FunctionSpec{
		ID:                  "player.list",
		InputSchema:         newSchema,
		PreviousInputSchema: JSONSchema(`{not valid json`),
	}

	assert.NotPanics(t, func() {
		report, synced := PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{PrevTrusted: true})
		entry, ok := findSyncInputEntry(report, "/uid")
		require.True(t, ok)
		// Degraded heuristic: unique same-parent candidate, confidence=low (prev unusable)
		assert.Equal(t, SelectorSyncRenamed, entry.Action)
		assert.Equal(t, SelectorSyncConfidenceLow, entry.Confidence)
		require.Len(t, synced.Selectors.Input.Assignments, 1)
		assert.Equal(t, "/player_id", synced.Selectors.Input.Assignments[0].Target)
	})
}

// The planner is a pure function: the input binding is not mutated.
func TestPlanBindingSelectorSyncDoesNotMutateInput(t *testing.T) {
	page := syncTestResourcePage()
	newSchema := JSONSchema(`{
		"type":"object",
		"properties":{
			"player_id":{"type":"string"},
			"extra":{"type":"array"}
		},
		"required":["player_id"]
	}`)
	binding := syncTestBinding(
		[]InputAssignment{
			{Target: "/uid", Source: ValueSource{Kind: SourceForm, Path: "/uid"}},
			{Target: "/extra", Source: ValueSource{Kind: SourceLiteral, Value: json.RawMessage(`[]`)}},
		},
		[]OutputAssignment{{StateKey: "items", Source: "/rows", Shape: OutputShapeCollection}},
	)
	fn := FunctionSpec{ID: "player.list", InputSchema: newSchema}

	_, _ = PlanBindingSelectorSync(page, binding, fn, SelectorSyncOptions{})

	require.NotNil(t, binding.Selectors)
	require.Len(t, binding.Selectors.Input.Assignments, 2)
	assert.Equal(t, "/uid", binding.Selectors.Input.Assignments[0].Target)
	assert.Equal(t, "/extra", binding.Selectors.Input.Assignments[1].Target)
}
