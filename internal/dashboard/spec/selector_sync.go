package spec

import (
	"strings"
)

// ---------------------------------------------------------------------------
// Planner for one-click stale selector sync (sync-selectors).
//
// After a contract schema changes, page-bound selectors get stale diagnostics
// (vanished target / type drift / missing required) and publishing is blocked
// with 422. Per binding the planner emits a "precise fix": only affected
// assignments change and all others stay (incl. Source/Kind/Path/Value/Transform
// customizations); pure function on a deep copy, dry-run and apply share one implementation, no preview/persist divergence.
//
// Unfixable cases (composite needs form, form lacks a same-name field, required
// output not derivable) are reported as manual_required entries; required mappings are never silently dropped.
// ---------------------------------------------------------------------------

// SelectorSyncAction is the action enum for sync report entries.
type SelectorSyncAction string

const (
	SelectorSyncKept         SelectorSyncAction = "kept"
	SelectorSyncRenamed      SelectorSyncAction = "renamed"
	SelectorSyncRemoved      SelectorSyncAction = "removed"
	SelectorSyncAdded        SelectorSyncAction = "added"
	SelectorSyncTypeChanged  SelectorSyncAction = "type_changed"
	SelectorSyncShapeUpdated SelectorSyncAction = "shape_updated"
	SelectorSyncManual       SelectorSyncAction = "manual_required"
)

// SelectorSyncConfidence is the confidence of a remap decision: high = exact match
// on the prev schema (unique diff candidate and prev identical to the publish-time
// schema); low = heuristic (unique same-parent/same-type candidate with no/untrusted prev).
type SelectorSyncConfidence string

const (
	SelectorSyncConfidenceHigh SelectorSyncConfidence = "high"
	SelectorSyncConfidenceLow  SelectorSyncConfidence = "low"
)

// SelectorSyncInputEntry is the sync decision for one input assignment.
type SelectorSyncInputEntry struct {
	Target     string                 `json:"target"`
	Action     SelectorSyncAction     `json:"action"`
	NewTarget  string                 `json:"newTarget,omitempty"`
	SourceKind ValueSourceKind        `json:"sourceKind,omitempty"`
	Confidence SelectorSyncConfidence `json:"confidence,omitempty"`
	Reason     string                 `json:"reason"`
}

// SelectorSyncOutputEntry is the sync decision for one output assignment.
type SelectorSyncOutputEntry struct {
	StateKey   string                 `json:"stateKey"`
	Source     string                 `json:"source"`
	Action     SelectorSyncAction     `json:"action"`
	NewSource  string                 `json:"newSource,omitempty"`
	NewShape   OutputResultShape      `json:"newShape,omitempty"`
	Required   bool                   `json:"required"`
	Confidence SelectorSyncConfidence `json:"confidence,omitempty"`
	Reason     string                 `json:"reason"`
}

// BindingSelectorSyncReport is the sync report for a single binding.
type BindingSelectorSyncReport struct {
	BindingID          string                    `json:"bindingId"`
	FunctionID         string                    `json:"functionId"`
	Changed            bool                      `json:"changed"`
	ExecutionModeFixed bool                      `json:"executionModeFixed,omitempty"`
	Input              []SelectorSyncInputEntry  `json:"input,omitempty"`
	Output             []SelectorSyncOutputEntry `json:"output,omitempty"`
	Manual             []Diagnostic              `json:"manual,omitempty"`
}

// OutputRechooser re-derives the default output mapping for a usage. The
// production implementation is injected by the generator package (RecomputeDefaultOutputs)
// to avoid a spec<->generator import cycle; tests may inject a stub.
type OutputRechooser func(usage PageBindingUsage, outputSchema JSONSchema) []OutputAssignment

// SelectorSyncOptions holds the planner's tunable parameters.
type SelectorSyncOptions struct {
	// PrevTrusted indicates fn's previous schema matches, by digest comparison, the
	// schema this binding had at publish time (service layer decides via freshness
	// dual-algorithm digestMatch). When true, prev diff rename candidates get
	// confidence=high; otherwise prev is untrusted and renames use the heuristic (low).
	PrevTrusted bool
	// RecomputeDefaults is the generator-injected default output derivation, used
	// to re-derive required outputs (items/detail/dataset etc.); may be nil (degraded).
	RecomputeDefaults OutputRechooser
	// IdentityOf returns the resource identity field name (CapabilitySemantics.IdentityField).
	// The service layer injects it after one lookup on the page's resourceKey; nil or
	// unmatched, required-gap backfill falls back to the same-name form path (current behavior).
	IdentityOf func(resourceKey string) (field string, ok bool)
}

// PlanBindingSelectorSync computes and applies the selector sync for a single
// binding, returning the report and a synced copy (the input binding is not modified).
func PlanBindingSelectorSync(
	page PageSpec,
	binding PageFunctionBinding,
	fn FunctionSpec,
	opts SelectorSyncOptions,
) (BindingSelectorSyncReport, PageFunctionBinding) {
	report := BindingSelectorSyncReport{
		BindingID:  strings.TrimSpace(binding.ID),
		FunctionID: strings.TrimSpace(binding.FunctionID),
	}

	synced := binding // value copy; Selectors is rebuilt as a new instance
	changed := false

	// Precompute the prev diff; an invalid prev (corrupted data) does not panic --
	// it degrades to no prev (heuristic path), same as passing nil.
	prevInputDiff := usableSchemaDiff(fn.PreviousInputSchema, fn.InputSchema)
	prevOutputDiff := usableSchemaDiff(fn.PreviousOutputSchema, fn.OutputSchema)

	syncedSelectors := BindingSelectors{}
	if binding.Selectors != nil {
		syncedSelectors.Input = binding.Selectors.Input
		syncedSelectors.Output = binding.Selectors.Output
	}

	inputChanged, inputEntries := syncInputAssignments(page, binding, fn, prevInputDiff, opts)
	syncedSelectors.Input = SelectorAST{Assignments: inputEntries.assignments}
	report.Input = inputEntries.entries
	changed = changed || inputChanged

	outputChanged, outputEntries := syncOutputAssignments(page, binding, fn, prevOutputDiff, opts)
	syncedSelectors.Output = outputEntries.assignments
	report.Output = outputEntries.entries
	changed = changed || outputChanged

	// Execution mode alignment (same rule as freshness's execution_mode_stale):
	// task functions require task mode, others sync. Query functions bound for
	// task helper queries (status/events/result) are sync and unaffected.
	if want := syncExecutionMode(fn); binding.Execution.Mode != want {
		synced.Execution.Mode = want
		report.ExecutionModeFixed = true
		changed = true
	}

	synced.Selectors = &syncedSelectors
	report.Changed = changed
	return report, synced
}

// syncExecutionMode follows the same rule as freshness.executionModeForFunction.
func syncExecutionMode(fn FunctionSpec) PageExecutionMode {
	if fn.Execution == FunctionExecutionTask {
		return PageExecutionModeTask
	}
	return PageExecutionModeSync
}

// usableSchemaDiff computes the old->new field diff; any invalid schema (the diff layer
// reports schema_diff_invalid_schema) yields an empty diff, behaving as if there were no prev.
func usableSchemaDiff(oldSchema JSONSchema, newSchema JSONSchema) SchemaDiffResult {
	result := DiffJSONSchemaFields(oldSchema, newSchema)
	for _, diag := range result.Diagnostics {
		if diag.Code == "schema_diff_invalid_schema" {
			return SchemaDiffResult{}
		}
	}
	return result
}

type inputSyncResult struct {
	assignments []InputAssignment
	entries     []SelectorSyncInputEntry
}

// syncInputAssignments input strategy ladder (per assignment, in order):
//  1. target exists, type unchanged, source assignable -> kept (customizations kept as-is)
//  2. target exists but type drifted -> keep the assignment + report type_changed
//     (never drop -- dropping a required assignment fails publish validation)
//  3. target vanished -> prev diff rename candidate (high when prevTrusted); else
//     heuristic (same parent pointer x same type x unoccupied x source assignable, unique
//     match only); zero or multiple candidates -> removed
//  4. required-gap backfill: S2 semantic hit (required field = resource identity field, and the
//     row source passes all three gates) -> auto-wire the row source; otherwise non-composite
//     pages add a same-name form mapping (gate: the page form schema must contain that path);
//     composite pages are always manual_required (composite inputs only come from page_state/literal).
func syncInputAssignments(
	page PageSpec,
	binding PageFunctionBinding,
	fn FunctionSpec,
	prevDiff SchemaDiffResult,
	opts SelectorSyncOptions,
) (bool, inputSyncResult) {
	out := inputSyncResult{}
	if binding.Selectors == nil {
		return false, out
	}
	newSchema := fn.InputSchema
	ctx := SelectorContextForBinding(page, binding)
	occupied := map[string]struct{}{}
	changed := false

	for _, assignment := range binding.Selectors.Input.Assignments {
		target := assignment.Target
		entry := SelectorSyncInputEntry{
			Target:     target,
			SourceKind: assignment.Source.Kind,
		}
		switch {
		case !schemaHasPath(newSchema, target):
			// 3. target vanished -> rename / removed
			newTarget, confidence, reason, ok := rechooseInputTarget(assignment, newSchema, prevDiff, occupied, ctx, opts)
			if ok {
				renamed := assignment
				renamed.Target = newTarget
				out.assignments = append(out.assignments, renamed)
				occupied[newTarget] = struct{}{}
				entry.Action = SelectorSyncRenamed
				entry.NewTarget = newTarget
				entry.Confidence = confidence
				entry.Reason = reason
				changed = true
			} else {
				entry.Action = SelectorSyncRemoved
				entry.Reason = "target no longer exists in the input schema and no unique rename candidate matched"
				changed = true
			}
		case hasChange(prevDiff.Changes, target, SchemaFieldTypeChanged) || !isAssignable(newSchema, target, assignment.Source, ctx):
			// 2. Type drift: keep the assignment, report for manual review
			out.assignments = append(out.assignments, assignment)
			occupied[target] = struct{}{}
			entry.Action = SelectorSyncTypeChanged
			entry.Reason = "target type changed or source is no longer assignable; kept for manual review"
		default:
			// 1. kept
			out.assignments = append(out.assignments, assignment)
			occupied[target] = struct{}{}
			entry.Action = SelectorSyncKept
			entry.Reason = "target unchanged and source assignable"
		}
		out.entries = append(out.entries, entry)
	}

	// 4. Required-gap backfill (S2: an identity-field semantic hit auto-wires the row
	// source; failing the three gates falls back to the form same-name path -- never worse than today)
	if required, err := requiredPointers(newSchema); err == nil {
		identityTarget := identityTargetForPage(page, fn, opts)
		for _, path := range sortedMapKeys(required) {
			if _, done := occupied[path]; done {
				continue
			}
			entry := SelectorSyncInputEntry{Target: path}
			rowSource := ValueSource{Kind: SourceRow, Path: path}
			switch {
			case page.Type == PageTypeComposite:
				entry.Action = SelectorSyncManual
				entry.Reason = "composite page inputs must come from page_state or literal; add the mapping manually"
			case identityTarget != "" && path == identityTarget &&
				isSourceAllowed(SourceRow, ctx) &&
				validateSourcePath(SourceRow, path, ctx) &&
				isAssignable(newSchema, path, rowSource, ctx):
				// S2 semantic hit: the identity field takes its value from the
				// row context per resource semantics (same construction as generator applyIdentityRowSelector).
				out.assignments = append(out.assignments, InputAssignment{
					Target: path,
					Source: rowSource,
				})
				occupied[path] = struct{}{}
				entry.Action = SelectorSyncAdded
				entry.SourceKind = SourceRow
				entry.Confidence = SelectorSyncConfidenceHigh
				entry.Reason = "identity field matched capability semantics; mapped from the row source"
				changed = true
			default:
				formSchema := FormSchemaForBinding(page, binding)
				if !schemaHasPath(formSchema, path) {
					entry.Action = SelectorSyncManual
					entry.Reason = "required input field has no same-name form field; add a mapping or extend the page form"
				} else {
					pointer := path
					out.assignments = append(out.assignments, InputAssignment{
						Target: pointer,
						Source: ValueSource{Kind: SourceForm, Path: pointer},
					})
					occupied[path] = struct{}{}
					entry.Action = SelectorSyncAdded
					entry.SourceKind = SourceForm
					entry.Reason = "new required input field mapped to the same-name form field; verify it is not a row/detail identity field"
					changed = true
				}
			}
			out.entries = append(out.entries, entry)
		}
	}
	return changed, out
}

// identityTargetForPage resolves the resource identity pointer for the current
// binding context (/<identityField>, JSON Pointer escaped like generator
// applyIdentityRowSelector). resourceKey: pageSpec.ResourceKey, falling back to
// fn.Resource; "" when uninjected/unmatched (caller falls back to the form path).
func identityTargetForPage(page PageSpec, fn FunctionSpec, opts SelectorSyncOptions) string {
	if opts.IdentityOf == nil {
		return ""
	}
	resourceKey := strings.TrimSpace(page.ResourceKey)
	if resourceKey == "" {
		resourceKey = strings.TrimSpace(fn.Resource)
	}
	if resourceKey == "" {
		return ""
	}
	field, ok := opts.IdentityOf(resourceKey)
	field = strings.TrimSpace(field)
	if !ok || field == "" {
		return ""
	}
	return "/" + escapeJSONPointerToken(field)
}

// rechooseInputTarget finds a remap target for a vanished target. Prefers a prev diff
// rename candidate (unique match); otherwise the heuristic: a new-schema field with
// the same parent pointer, matching type, unoccupied, source-assignable; unique match only.
func rechooseInputTarget(
	assignment InputAssignment,
	newSchema JSONSchema,
	prevDiff SchemaDiffResult,
	occupied map[string]struct{},
	ctx SelectorContext,
	opts SelectorSyncOptions,
) (string, SelectorSyncConfidence, string, bool) {
	if len(prevDiff.RenameCandidates) > 0 {
		var matches []FieldRenameCandidate
		for _, candidate := range prevDiff.RenameCandidates {
			if candidate.OldPath == assignment.Target {
				matches = append(matches, candidate)
			}
		}
		usable := filterUnoccupied(matches, occupied)
		if len(usable) == 1 && isAssignable(newSchema, usable[0].NewPath, assignment.Source, ctx) {
			confidence := SelectorSyncConfidenceLow
			reason := "heuristically matched by same parent and type (previous schema unverified)"
			if opts.PrevTrusted {
				confidence = SelectorSyncConfidenceHigh
				reason = "renamed according to the verified previous schema diff (same parent and type)"
			}
			return usable[0].NewPath, confidence, reason, true
		}
	}

	// Heuristic: same parent x unoccupied x current source assignable (type
	// consistency is consumed by isAssignable through the source -- a vanished
	// target has no type left in the new schema), unique match only.
	parent := parentPointer(assignment.Target)
	newFields, ok := schemaFieldSnapshots(newSchema)
	if !ok {
		return "", "", "", false
	}
	var candidates []string
	for path := range newFields {
		if parentPointer(path) != parent {
			continue
		}
		if _, taken := occupied[path]; taken {
			continue
		}
		if !isAssignable(newSchema, path, assignment.Source, ctx) {
			continue
		}
		candidates = append(candidates, path)
	}
	if len(candidates) == 1 {
		return candidates[0], SelectorSyncConfidenceLow, "heuristically matched the only new field under the same parent that accepts the current source", true
	}
	return "", "", "", false
}

func filterUnoccupied(candidates []FieldRenameCandidate, occupied map[string]struct{}) []FieldRenameCandidate {
	out := make([]FieldRenameCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		if _, taken := occupied[candidate.NewPath]; taken {
			continue
		}
		out = append(out, candidate)
	}
	return out
}

type outputSyncResult struct {
	assignments []OutputAssignment
	entries     []SelectorSyncOutputEntry
}

// syncOutputAssignments output strategy ladder:
//  1. source exists and shape matches -> kept
//  2. source exists but shape differs -> re-derive required outputs (rechoose /
//     root object fallback); non-required fixes the shape (array->collection /
//     object->object / else scalar; task/dataset are not auto-guessed) and reports shape_updated
//  3. source vanished: required stateKey (the six-case matrix of ValidateRequiredOutputAssignments)
//     -> rename candidate / rechoose / root object fallback re-derivation; if all
//     fail, keep the original assignment + manual_required (never drop it into
//     missing, or publish validation fails outright with binding_output_selector_invalid);
//     non-required -> rename candidate, else removed
//  4. required output missing entirely (never configured or dropped earlier) -> the
//     same re-derivation as 3 backfills one entry (added); not derivable -> manual_required.
func syncOutputAssignments(
	page PageSpec,
	binding PageFunctionBinding,
	fn FunctionSpec,
	prevDiff SchemaDiffResult,
	opts SelectorSyncOptions,
) (bool, outputSyncResult) {
	out := outputSyncResult{}
	newSchema := fn.OutputSchema
	reqStateKey, reqShape := requiredOutputStateKey(page, binding)
	changed := false

	if binding.Selectors != nil {
		for _, assignment := range binding.Selectors.Output {
			entry := SelectorSyncOutputEntry{
				StateKey: assignment.StateKey,
				Source:   assignment.Source,
				Required: strings.TrimSpace(assignment.StateKey) == reqStateKey && reqStateKey != "",
			}
			sourceExists := len(newSchema) == 0 || schemaHasPath(newSchema, assignment.Source)
			shapeOK := outputShapeMatchesSchema(assignment.Shape, newSchema, assignment.Source)
			switch {
			case sourceExists && shapeOK:
				out.assignments = append(out.assignments, assignment)
				entry.Action = SelectorSyncKept
				entry.Reason = "source exists and shape matches"
			case sourceExists && !shapeOK:
				updated, _, _, ok := rechooseOutputSource(binding.Usage, assignment, newSchema, prevDiff, reqShape, opts, true)
				if entry.Required && ok {
					out.assignments = append(out.assignments, updated)
					entry.Action = SelectorSyncRenamed
					entry.NewSource = updated.Source
					entry.Confidence = SelectorSyncConfidenceHigh
					entry.Reason = "required output source re-derived to match the new schema shape"
					// Re-derivation rewrote the source (apply will persist it), so this
					// must be set -- otherwise dry-run reports "no change" while apply writes one.
					changed = true
				} else if !entry.Required {
					if newShape, ok2 := scalarizedOutputShape(newSchema, assignment.Source); ok2 && newShape != "" {
						updated := assignment
						updated.Shape = newShape
						out.assignments = append(out.assignments, updated)
						entry.Action = SelectorSyncShapeUpdated
						entry.NewShape = newShape
						entry.Reason = "output source type changed; shape updated to match"
						changed = true
					} else {
						out.assignments = append(out.assignments, assignment)
						entry.Action = SelectorSyncTypeChanged
						entry.Reason = "output source type changed; kept for manual review"
					}
				} else {
					// Required but not derivable: keep the original assignment, never drop it into missing
					out.assignments = append(out.assignments, assignment)
					entry.Action = SelectorSyncManual
					entry.Reason = "required output source shape no longer matches and could not be re-derived; map it manually"
				}
			default:
				// source vanished
				updated, confidence, reason, ok := rechooseOutputSource(binding.Usage, assignment, newSchema, prevDiff, reqShape, opts, false)
				if ok {
					out.assignments = append(out.assignments, updated)
					entry.Action = SelectorSyncRenamed
					entry.NewSource = updated.Source
					entry.Confidence = confidence
					entry.Reason = reason
					changed = true
				} else if entry.Required {
					out.assignments = append(out.assignments, assignment)
					entry.Action = SelectorSyncManual
					entry.Reason = "required output source no longer exists and could not be re-derived; map it manually"
				} else {
					entry.Action = SelectorSyncRemoved
					entry.Reason = "output source no longer exists in the schema"
					changed = true
				}
			}
			out.entries = append(out.entries, entry)
		}
	}

	// 4. Required output missing entirely -> re-derive and backfill one entry
	if reqStateKey != "" && !outputHasStateKey(out.assignments, reqStateKey, reqShape) {
		placeholder := OutputAssignment{StateKey: reqStateKey, Source: "", Shape: reqShape}
		entry := SelectorSyncOutputEntry{StateKey: reqStateKey, Required: true}
		if updated, confidence, reason, ok := rechooseOutputSource(binding.Usage, placeholder, newSchema, prevDiff, reqShape, opts, false); ok {
			out.assignments = append(out.assignments, updated)
			entry.Action = SelectorSyncAdded
			entry.NewSource = updated.Source
			entry.Confidence = confidence
			entry.Reason = reason
			changed = true
		} else {
			entry.Action = SelectorSyncManual
			entry.Reason = "required output assignment is missing and could not be derived; map it manually"
		}
		out.entries = append(out.entries, entry)
	}
	return changed, out
}

// requiredOutputStateKey stays in sync with the required stateKey matrix of
// ValidateRequiredOutputAssignments. taskResult takes any shape (reqShape passed empty).
func requiredOutputStateKey(page PageSpec, binding PageFunctionBinding) (string, OutputResultShape) {
	switch {
	case page.Type == PageTypeResource && binding.Usage == BindingUsageQuery:
		return "items", OutputShapeCollection
	case page.Type == PageTypeResource && binding.Usage == BindingUsageDetail:
		return "detail", OutputShapeObject
	case page.Type == PageTypeReport && binding.Usage == BindingUsageReport:
		return "dataset", OutputShapeDataset
	case page.Type == PageTypeTask && binding.Usage == BindingUsageTaskStatus:
		return "taskStatus", OutputShapeObject
	case page.Type == PageTypeTask && binding.Usage == BindingUsageTaskEvents:
		return "taskEvents", OutputShapeCollection
	case page.Type == PageTypeTask && binding.Usage == BindingUsageTaskResult:
		return "taskResult", ""
	default:
		return "", ""
	}
}

func outputHasStateKey(assignments []OutputAssignment, stateKey string, shape OutputResultShape) bool {
	for _, assignment := range assignments {
		if strings.TrimSpace(assignment.StateKey) != stateKey {
			continue
		}
		if shape == "" || assignment.Shape == shape {
			return true
		}
	}
	return false
}

// rechooseOutputSource re-derives the source for an output assignment (pass shapeMismatch=true
// to skip rename candidates when the shape differs; a vanished source walks the full ladder):
//  1. prev diff rename candidate (unique match, high when prevTrusted)
//  2. an entry with the same stateKey in RecomputeDefaults' default derivation
//  3. root object fallback: Source="" (whole object), when the root type matches
//     the expected shape (how the generator emits taskStatus)
func rechooseOutputSource(
	usage PageBindingUsage,
	assignment OutputAssignment,
	newSchema JSONSchema,
	prevDiff SchemaDiffResult,
	reqShape OutputResultShape,
	opts SelectorSyncOptions,
	shapeMismatch bool,
) (OutputAssignment, SelectorSyncConfidence, string, bool) {
	// 1. rename candidate (only meaningful when the source vanished)
	if !shapeMismatch && len(prevDiff.RenameCandidates) > 0 {
		var usable []FieldRenameCandidate
		for _, candidate := range prevDiff.RenameCandidates {
			if candidate.OldPath != assignment.Source {
				continue
			}
			if !schemaHasPath(newSchema, candidate.NewPath) {
				continue
			}
			usable = append(usable, candidate)
		}
		if len(usable) == 1 && outputShapeMatchesSchema(assignment.Shape, newSchema, usable[0].NewPath) {
			updated := assignment
			updated.Source = usable[0].NewPath
			confidence := SelectorSyncConfidenceLow
			reason := "heuristically renamed by the previous schema diff (previous schema unverified)"
			if opts.PrevTrusted {
				confidence = SelectorSyncConfidenceHigh
				reason = "renamed according to the verified previous schema diff"
			}
			return updated, confidence, reason, true
		}
	}

	// 2. generator default derivation
	if opts.RecomputeDefaults != nil {
		for _, candidate := range opts.RecomputeDefaults(usage, newSchema) {
			if strings.TrimSpace(candidate.StateKey) != strings.TrimSpace(assignment.StateKey) {
				continue
			}
			if reqShape != "" && candidate.Shape != reqShape {
				continue
			}
			updated := assignment
			updated.Source = candidate.Source
			if candidate.Shape != "" {
				updated.Shape = candidate.Shape
			}
			if updated.Source != "" && len(newSchema) > 0 && !schemaHasPath(newSchema, updated.Source) {
				continue
			}
			return updated, SelectorSyncConfidenceLow, "re-derived from the generator default output mapping", true
		}
	}

	// 3. root object fallback (Source="" means whole-object output)
	if len(newSchema) > 0 && outputShapeMatchesSchema(assignment.Shape, newSchema, "") {
		if rootType, ok := schemaTypeAtPath(newSchema, ""); ok && rootType != "" {
			updated := assignment
			updated.Source = ""
			return updated, SelectorSyncConfidenceHigh, "required output source re-derived from the schema root", true
		}
	}
	return OutputAssignment{}, "", "", false
}

// scalarizedOutputShape maps a safe shape from the source's type in the new
// schema: array->collection, object->object, else scalar. task/dataset have
// special semantics and are not auto-guessed (returns false).
func scalarizedOutputShape(newSchema JSONSchema, source string) (OutputResultShape, bool) {
	sourceType, ok := schemaTypeAtPath(newSchema, source)
	if !ok || sourceType == "" {
		return "", false
	}
	switch sourceType {
	case "array":
		return OutputShapeCollection, true
	case "object":
		return OutputShapeObject, true
	case "string", "number", "integer", "boolean":
		return OutputShapeScalar, true
	default:
		return "", false
	}
}
