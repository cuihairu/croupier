package generator

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
)

// CompositeSectionInput is one section input of a composite page: function +
// view shape + linkage declarations. The function contract decides the
// selector skeleton; view parameters may override it.
// CompositeInputAssignmentInput is an explicit parameter mapping entry
// (wire -> generator).
type CompositeInputAssignmentInput struct {
	Target string
	Kind   string
	Key    string
	Path   string
	Value  json.RawMessage
}

type CompositeSectionInput struct {
	// Key unique section identifier (distinguishes multiple instances of the same function; default = sanitized function id).
	Key string
	// Group dialog grouping (dialog sections render into the same dialog; tab sections render into the same Tabs).
	Group      string
	FunctionID string
	View       string // table|fields|form|actions|toolbar
	Title      string
	Span       int
	AutoRun    bool
	RefreshOn  []string
	Display    string // ""(inline) | dialog | tab
	// Tab tab label (with display=tab, sections aggregate into the matching Tabs page by label).
	Tab string
	// CardTitle card group title (with display=card: the group title when sections of the
	// same group render into one card; defaults to the group name).
	CardTitle  string
	RowActions []CompositeRowActionInput     // view=table
	Toolbar    []CompositeToolbarActionInput // view=toolbar
	// Columns explicit visible-column override (view=table): nil = contract default; empty slice = hide all.
	Columns []string
	// Pagination explicit pagination override (view=table): nil = generator default (composite
	// pages have no resource-semantic context, always nil i.e. off); non-nil with Enabled=true
	// is placed as-is, letting the editor enable server-side pagination on published tables.
	Pagination *spec.PaginationSpec
	// Selection explicit row-selection config (view=table, D2 batch target check): nil or
	// Multiple=false keeps the existing single-select radio; Multiple=true is placed as-is,
	// enabling checkbox multi-select and the selection bar on published tables (the generator
	// does not infer an identity column; the renderer resolves it as Selection.IdentityKey -> Table.IdentityKey).
	Selection *spec.CompositeSelectionSpec
	OnSuccess []string
	// Events generic event bindings (publish trigger points).
	Events []spec.CompositeEventBinding
	// VisibleWhen section-level conditional visibility (evaluated against page state; not rendered when false).
	VisibleWhen *spec.ConditionSpec
	// CascadePolicy refreshOn cascade failure policy (clear|keep|pause; empty = pause).
	CascadePolicy string
	// InputAssignments explicit parameter mapping (overrides auto-mapped entries with the same target).
	InputAssignments []spec.InputAssignment
}

// CompositeRowActionInput is a table row action input.
type CompositeRowActionInput struct {
	Label         string
	TargetSection string
	Params        map[string]string
	Danger        bool
	Chain         []spec.CompositeActionStep
}

// CompositeToolbarActionInput is a toolbar button input.
type CompositeToolbarActionInput struct {
	Label         string
	TargetSection string
	Params        map[string]string
	Danger        bool
	Chain         []spec.CompositeActionStep
}

// GenerateCompositePage generates a free-form composite page: each section binds one
// function (table = query list / fields = detail key-value / form = input action / actions
// = button group); sections link via page_state — function output is written to stateKey
// (OutputAssignment), and dependent sections declare RefreshOn to re-run on state change.
//
// The selector skeleton is generated from the function contract: required inputs map to
// page_state (linkage key or section key), outputs map to {stateKey: section.key}.
func GenerateCompositePage(
	pageKey string,
	inputs []CompositeSectionInput,
	contracts []*model.FunctionContract,
	opts GenerateOptions,
) (spec.GeneratedPageSpec, bool) {
	opts = normalizeOptions(opts)
	pageKey = strings.TrimSpace(pageKey)
	if pageKey == "" || len(inputs) == 0 {
		return spec.GeneratedPageSpec{}, false
	}
	locale := opts.DefaultLocale

	byID := map[string]*model.FunctionContract{}
	for _, c := range contracts {
		if c != nil && strings.TrimSpace(c.FunctionID) != "" {
			byID[strings.TrimSpace(c.FunctionID)] = c
		}
	}

	sections := []spec.CompositeSection{}
	bindings := []spec.PageFunctionBinding{}
	var diags []spec.Diagnostic

	for _, in := range inputs {
		fid := strings.TrimSpace(in.FunctionID)
		contract, ok := byID[fid]
		if !ok {
			diags = append(diags, spec.Diagnostic{
				Field:   "composite.sections." + fid,
				Code:    "function_missing",
				Message: fmt.Sprintf("function %s not found; section skipped", fid),
			})
			continue
		}
		key := strings.TrimSpace(in.Key)
		if key == "" {
			key = sanitizeSourceKey(fid)
		}
		view := in.View
		if view == "" {
			view = defaultCompositeView(contract)
		}

		section := spec.CompositeSection{
			Key:              key,
			BindingID:        key,
			Title:            spec.LocalizedText{locale: firstNonEmptyStr(in.Title, fid)},
			View:             view,
			Span:             in.Span,
			AutoRun:          in.AutoRun,
			RefreshOn:        in.RefreshOn,
			Display:          in.Display,
			Group:            in.Group,
			OnSuccessRefresh: in.OnSuccess,
			Events:           in.Events,
		}
		// Tab label (display=tab): single entry in the system default language (same pattern as Title)
		if t := strings.TrimSpace(in.Tab); t != "" {
			section.Tab = spec.LocalizedText{locale: t}
		}
		// Card group title (display=card): single entry, same pattern as Tab
		if ct := strings.TrimSpace(in.CardTitle); ct != "" {
			section.CardTitle = spec.LocalizedText{locale: ct}
		}
		// Section-level conditional visibility (passed through from the editor; the generator
		// performs no semantic validation — publish validation is centralized in validatePublishableCompositePage).
		section.VisibleWhen = in.VisibleWhen
		// Cascade failure policy (U9): passed through from the editor; the renderer handles upstream failures per policy.
		section.CascadePolicy = in.CascadePolicy
		if len(in.Toolbar) > 0 {
			tb := &spec.CompositeToolbarSpec{}
			for _, ta := range in.Toolbar {
				tb.Actions = append(tb.Actions, spec.CompositeToolbarAction{
					Label:         spec.LocalizedText{locale: ta.Label},
					TargetSection: ta.TargetSection,
					Params:        ta.Params,
					Chain:         ta.Chain,
					Danger:        ta.Danger,
				})
			}
			section.Toolbar = tb
		}
		if view == "table" {
			lv := buildListViewFromContract(contract, nil)
			if lv != nil {
				if in.Columns != nil {
					selected := make(map[string]bool, len(in.Columns))
					for _, key := range in.Columns {
						if key = strings.TrimSpace(key); key != "" {
							selected[key] = true
						}
					}
					columns := make([]spec.ColumnSpec, 0, len(selected))
					for _, key := range in.Columns {
						if key = strings.TrimSpace(key); key == "" || !selected[key] {
							continue
						}
						delete(selected, key)
						for _, column := range lv.Columns {
							if column.Key == key {
								column.Visible = true
								columns = append(columns, column)
								break
							}
						}
					}
					lv.Columns = columns
				}
				// D3: sortable columns are marked mechanically by data type (number/datetime have a
				// clear order) without relying on resource-semantic context — unlike pagination/row
				// selection (opt-in), sorting does not imply an implicit request assumption about the
				// bound function: pagination off = local sorting; on = sortBy/sortOrder pushed down with it.
				for i := range lv.Columns {
					if dt := lv.Columns[i].DataType; dt == "number" || dt == "datetime" {
						lv.Columns[i].Sortable = true
					}
				}
				// Explicit pagination config takes precedence over contract inference: composite pages
				// have no resource-semantic context, so the inferred result is always nil (server-side
				// pagination off); editor-enabled pagination is placed into the published section here.
				pagination := lv.Pagination
				if in.Pagination != nil {
					pagination = in.Pagination
				}
				section.Table = &spec.CompositeTableSpec{
					Columns:     lv.Columns,
					Pagination:  pagination,
					RowSchema:   lv.RowSchema,
					IdentityKey: lv.IdentityKey,
					Selection:   in.Selection,
				}
			}
		}
		if view == "table" && len(in.RowActions) > 0 {
			// For view == "table", all return paths from buildListViewFromContract above are non-nil
			// (defaultListView fallback), so section.Table is always assigned; the nil guard was dead code, removed.
			for _, ra := range in.RowActions {
				section.Table.RowActions = append(section.Table.RowActions, spec.CompositeRowAction{
					Label:         spec.LocalizedText{locale: ra.Label},
					TargetSection: ra.TargetSection,
					Params:        ra.Params,
					Chain:         ra.Chain,
					Danger:        ra.Danger,
				})
			}
		}
		if view == "form" || view == "actions" {
			// Dialog/inline form rendering requires the input schema (FormPresentationSpec)
			if fp := buildFormFromContract(contract); fp != nil {
				section.Form = fp
			}
		}

		binding := spec.PageFunctionBinding{
			ID:         key,
			FunctionID: fid,
			Usage:      compositeUsage(view),
			Execution: spec.PageBindingExecution{
				Mode:           spec.PageExecutionModeSync,
				RequireConfirm: view == "form" && strings.Contains(contract.Risk.String(), "danger"),
			},
		}
		selectors := &spec.BindingSelectors{}
		if len(contract.InputSchema) > 0 {
			selectors.Input = compositeInputSelector(spec.JSONSchema(contract.InputSchema))
			// Explicit parameter mapping: override auto-mapped entries by target (P0 explicit data-flow contract)
			for _, ia := range in.InputAssignments {
				assign := ia
				replaced := false
				for i := range selectors.Input.Assignments {
					if selectors.Input.Assignments[i].Target == assign.Target {
						selectors.Input.Assignments[i] = assign
						replaced = true
						break
					}
				}
				if !replaced {
					selectors.Input.Assignments = append(selectors.Input.Assignments, assign)
				}
			}
		}
		selectors.Output = compositeOutputAssignments(contract, view, key)
		if len(selectors.Input.Assignments) > 0 || len(selectors.Output) > 0 {
			binding.Selectors = selectors
		}

		sections = append(sections, section)
		bindings = append(bindings, binding)
	}

	if len(sections) == 0 {
		return spec.GeneratedPageSpec{Diagnostics: diags}, false
	}

	title := localizedTitleFallback(strings.ReplaceAll(pageKey, "--", " "), opts.DefaultLocale)
	return spec.GeneratedPageSpec{
		PageSpec: spec.PageSpec{
			PageKey:    pageKey,
			Type:       spec.PageTypeComposite,
			Title:      title,
			Category:   spec.PageCategorySpec{Key: "composite"},
			Navigation: &spec.NavigationSpec{Title: title},
			Composite:  &spec.CompositePageSpec{Sections: sections},
			Bindings:   bindings,
		},
		Quality:     spec.GeneratedPageQualityBasic,
		Diagnostics: diags,
	}, true
}

// defaultCompositeView infers the default view from function capability.
func defaultCompositeView(c *model.FunctionContract) string {
	switch c.Capability.String() {
	case "collection_query":
		return "table"
	case "item_query":
		return "fields"
	default:
		return "form"
	}
}

// compositeUsage infers binding usage from the view.
func compositeUsage(view string) spec.PageBindingUsage {
	switch view {
	case "table", "fields":
		return spec.BindingUsageQuery
	default:
		return spec.BindingUsageAction
	}
}

// compositeInputSelector: required fields default to mapping the same-named form path.
// When a section executes, the renderer merges "this section's form values + explicit editor
// overrides" into context.form and sends it (CompositeRenderer.runSection), so the default
// source is form rather than page_state — page_state only carries section output, and an
// empty path means pouring the whole state object into the target parameter (scalars always 422).
// Cross-section linkage still relies on explicit editor inputAssignments (page_state + full path) overriding this default by target.
func compositeInputSelector(schema spec.JSONSchema) spec.SelectorAST {
	ast := spec.SelectorAST{}
	for _, target := range sortedRequired(requiredProperties(schema)) {
		pointer := "/" + target
		ast.Assignments = append(ast.Assignments, spec.InputAssignment{
			Target: pointer,
			Source: spec.ValueSource{
				Kind: spec.SourceForm,
				Path: pointer,
			},
		})
	}
	return ast
}

// requiredProperties extracts top-level required field names.
func requiredProperties(schema spec.JSONSchema) map[string]bool {
	out := map[string]bool{}
	// Tolerate a mixed required array element-by-element (accept only string items); return empty on invalid shapes
	var envelope struct {
		Required []any `json:"required"`
	}
	if err := json.Unmarshal(schema, &envelope); err != nil {
		return out
	}
	for _, r := range envelope.Required {
		if s, ok := r.(string); ok {
			out[s] = true
		}
	}
	return out
}

// compositeOutputAssignments: the output root / common fields are written to stateKey=sectionKey
// for downstream sections (RefreshOn: [sectionKey]) to consume.
func compositeOutputAssignments(c *model.FunctionContract, view, sectionKey string) []spec.OutputAssignment {
	// Always object: page state stores the whole response object (the table view reads
	// data.items in the renderer). The collection shape requires the schema top level to be an
	// array, which does not match the {items,total} wrapper of business functions and is rejected by publish validation.
	_ = view
	return []spec.OutputAssignment{
		{StateKey: sectionKey, Source: "", Shape: spec.OutputShapeObject},
	}
}

func sortedRequired(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
