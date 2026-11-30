package generator

// SUI-025: same-source default form derivation for the published page (Go generator) and
// the debug page (web schemaHints.ts); semantics aligned with web/src/utils/schemaHints.ts
// derivePresentationSpec / deriveLeaf. Both sides' tests read the shared fixture
// testdata/form_presentation_parity.json and assert equality (field order, widgets, groups, layout hints).
// - Top-level fields are emitted in JSON declaration order (map parsing loses order);
//   x-order is a stable sort key, declaration order as tiebreak;
// - Nested object child and array item fields use JSON Pointer identity (RFC 6901,
//   ~0/~1 escaping, `-` array segment), emitted only with hints; depth cap matches the frontend;
// - Widget comes from x-widget; when absent one is derived by type (does not count as a hint);
// - Groups come from x-ui-groups + x-group; undeclared groups auto-added in field occurrence order;
// - Layout comes from x-ui-layout (controlled enum, defaults to vertical);
// - With no hints at all, fields/groups are not emitted (no config = standard vertical
//   form; the renderer synthesizes fields from the schema and humanizes labels, see
//   deriveDefaultPresentationSpec); derivation no longer emits label humanize / placeholder fallbacks.
// Changing either side requires syncing the other and updating the shared fixture.

import (
	"bytes"
	"encoding/json"
	"math"
	"sort"
	"strings"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
)

// nestedFieldDepth is the recursion depth cap for nested presentation fields (same as frontend NESTED_FIELD_DEPTH).
const nestedFieldDepth = 8

type orderedEntry struct {
	key   string
	value json.RawMessage
}

// orderedJSONObject parses a JSON object preserving declaration order. Non-object input returns nil.
func orderedJSONObject(raw json.RawMessage) []orderedEntry {
	if len(raw) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	token, err := dec.Token()
	if err != nil {
		return nil
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return nil
	}
	var entries []orderedEntry
	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return entries
		}
		key, ok := keyToken.(string)
		if !ok {
			return entries
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return entries
		}
		entries = append(entries, orderedEntry{key: key, value: value})
	}
	return entries
}

// escapePointerToken escapes a JSON Pointer token (~ -> ~0, / -> ~1), same rule as the frontend.
func escapePointerToken(key string) string {
	key = strings.ReplaceAll(key, "~", "~0")
	return strings.ReplaceAll(key, "/", "~1")
}

// formFieldDerived is the intermediate state of field derivation: field + group
// membership + whether an explicit hint is present + declared x-order (incl. 0; nil = undeclared).
type formFieldDerived struct {
	field    spec.FormFieldSpec
	group    string
	included bool
	order    *float64
}

// rawOrderFloat parses x-order as any finite number (same rule as the frontend asOrder;
// illegal / non-finite values are treated as undeclared).
func rawOrderFloat(raw json.RawMessage) *float64 {
	if len(raw) == 0 {
		return nil
	}
	var value float64
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil
	}
	if math.IsInf(value, 0) || math.IsNaN(value) {
		return nil
	}
	return &value
}

func deriveFormLeaf(key string, prop map[string]json.RawMessage) formFieldDerived {
	derived := formFieldDerived{field: spec.FormFieldSpec{Key: key}}

	if widget := hintWidget(rawString(prop["x-widget"])); widget != "" {
		derived.field.Widget = widget
		derived.included = true
	}
	if label := hintLocalized(prop["x-label"]); label != nil {
		derived.field.Label = label
		derived.included = true
	}
	if placeholder := hintLocalized(prop["x-placeholder"]); placeholder != nil {
		derived.field.Placeholder = placeholder
		derived.included = true
	}
	if description := hintLocalized(prop["x-description"]); description != nil {
		derived.field.Description = description
		derived.included = true
	}
	if role := hintFieldRole(rawString(prop["x-field-role"])); role != "" {
		derived.field.Role = role
		derived.included = true
	}
	if unit := hintLocalized(prop["x-field-unit"]); unit != nil {
		derived.field.Unit = unit
		derived.included = true
	}
	if hintFieldPerTarget(prop["x-field-per-target"]) {
		derived.field.PerTarget = true
		derived.included = true
	}
	if width := rawInt(prop["x-width"]); width >= 1 && width <= 12 {
		derived.field.Width = width
		derived.included = true
	}
	if disabled := rawBool(prop["x-disabled"]); disabled != nil {
		derived.field.Disabled = disabled
		derived.included = true
	}
	if condition := hintCondition(prop["x-visible-when"]); condition != nil {
		derived.field.VisibleWhen = condition
		derived.included = true
	}
	if enumOptions := hintEnumOptions(prop["x-enum-options"]); len(enumOptions) > 0 {
		derived.field.EnumOptions = enumOptions
		derived.included = true
	}
	// F9: remote option source derivation (published/debug pages consume it alike; widget still from x-widget)
	if remote := hintRemoteOptions(prop["x-options-source"]); remote != nil {
		derived.field.RemoteOptions = remote
		derived.included = true
	}
	if widgetProps := hintWidgetProps(prop["x-widget-props"]); len(widgetProps) > 0 {
		derived.field.WidgetProps = widgetProps
		derived.included = true
	}
	if group := strings.TrimSpace(rawString(prop["x-group"])); group != "" {
		derived.group = group
		derived.included = true
	}
	if order := rawOrderFloat(prop["x-order"]); order != nil {
		derived.order = order
		derived.included = true
		if truncated := math.Trunc(*order); truncated == *order {
			derived.field.Order = int(*order)
		}
	}

	// x-widget absent: derive a default widget by type (type default is not a hint, does not flip included)
	if derived.field.Widget == "" {
		derived.field.Widget = defaultWidgetForSchema(prop)
	}
	return derived
}

// collectFormFields collects fields in declaration order (DFS: current field first,
// then recursion into object child and array item fields), isomorphic to the frontend
// collectFields. Top level always emitted (keeps ui:order complete); nested only with hints.
func collectFormFields(entries []orderedEntry, out []formFieldDerived, prefix string, depth int) []formFieldDerived {
	if depth > nestedFieldDepth {
		return out
	}
	for _, entry := range entries {
		prop := parseJSONObject(entry.value)
		if prop == nil {
			continue
		}
		identifier := entry.key
		if prefix != "" {
			identifier = prefix + "/" + escapePointerToken(entry.key)
		}
		derived := deriveFormLeaf(identifier, prop)
		if prefix == "" || derived.included {
			out = append(out, derived)
		}
		childPrefix := "/" + escapePointerToken(entry.key)
		if prefix != "" {
			childPrefix = identifier
		}
		if childProps := orderedJSONObject(prop["properties"]); len(childProps) > 0 {
			out = collectFormFields(childProps, out, childPrefix, depth+1)
		}
		// Array items: `-` points to items' child properties (first-item semantics), parsed alike renderer-side
		if items := objectProperty(prop, "items"); items != nil {
			if itemProps := orderedJSONObject(items["properties"]); len(itemProps) > 0 {
				out = collectFormFields(itemProps, out, childPrefix+"/-", depth+1)
			}
		}
	}
	return out
}

func formFieldOrderKey(derived formFieldDerived) float64 {
	if derived.order != nil {
		return *derived.order
	}
	return math.Inf(1)
}

// formLayoutHint parses x-ui-layout (controlled enum; invalid values fall back to vertical).
func formLayoutHint(root map[string]json.RawMessage) spec.FormLayout {
	layout := spec.FormLayout(rawString(root["x-ui-layout"]))
	switch layout {
	case spec.FormLayoutHorizontal, spec.FormLayoutInline, spec.FormLayoutGrid:
		return layout
	}
	return spec.FormLayoutVertical
}

// deriveFormGroups derives groups (isomorphic to the frontend deriveGroups): declared
// groups keep order, fields join by x-group (incl. nested pointers), undeclared groups
// auto-added in field occurrence order (title = humanized key, single zh-CN key — D7); empty declared groups are dropped.
func deriveFormGroups(root map[string]json.RawMessage, ordered []formFieldDerived) []spec.FormGroupSpec {
	var groups []spec.FormGroupSpec
	if rawGroups := root["x-ui-groups"]; len(rawGroups) > 0 {
		var items []json.RawMessage
		if err := json.Unmarshal(rawGroups, &items); err == nil {
			for _, item := range items {
				obj := parseJSONObject(item)
				if obj == nil {
					continue
				}
				key := strings.TrimSpace(rawString(obj["key"]))
				if key == "" {
					continue
				}
				group := spec.FormGroupSpec{Key: key, Fields: []string{}}
				if title := hintLocalized(obj["title"]); title != nil {
					group.Title = title
				}
				if value := rawBool(obj["collapsible"]); value != nil {
					group.Collapsible = *value
				}
				if value := rawBool(obj["collapsed"]); value != nil {
					group.Collapsed = *value
				}
				groups = append(groups, group)
			}
		}
	}

	for _, derived := range ordered {
		if derived.group == "" {
			continue
		}
		idx := -1
		for i := range groups {
			if groups[i].Key == derived.group {
				idx = i
				break
			}
		}
		if idx < 0 {
			// Undeclared group key: auto-added in field occurrence order, title = humanized key
			groups = append(groups, spec.FormGroupSpec{
				Key:    derived.group,
				Title:  spec.LocalizedText{"zh-CN": HumanizeKey(derived.group)},
				Fields: []string{},
			})
			idx = len(groups) - 1
		}
		groups[idx].Fields = append(groups[idx].Fields, derived.field.Key)
	}
	populated := make([]spec.FormGroupSpec, 0, len(groups))
	for _, group := range groups {
		if len(group.Fields) > 0 {
			populated = append(populated, group)
		}
	}
	return populated
}

// formPresentationDerivation is the default form derivation result.
type formPresentationDerivation struct {
	fields   []spec.FormFieldSpec
	groups   []spec.FormGroupSpec
	layout   spec.FormLayout
	hasHints bool
}

// deriveFormPresentation is the main entry of default form derivation (SUI-025),
// matching the frontend derivePresentationSpec: with no hints at all, fields/
// groups are not emitted, only layout (the renderer synthesizes a standard vertical
// form); with any hint, all top-level fields (ui:order stays complete) + hinted nested pointer fields and groups.
func deriveFormPresentation(schema spec.JSONSchema) formPresentationDerivation {
	result := formPresentationDerivation{layout: spec.FormLayoutVertical}
	root := parseJSONObject(jsonRaw(schema))
	if len(root) == 0 {
		return result
	}
	result.layout = formLayoutHint(root)
	collected := collectFormFields(orderedJSONObject(root["properties"]), nil, "", 0)
	// x-order sort: undeclared entries go last in declaration order (stable, tiebreak as frontend)
	sort.SliceStable(collected, func(i, j int) bool {
		return formFieldOrderKey(collected[i]) < formFieldOrderKey(collected[j])
	})
	result.groups = deriveFormGroups(root, collected)
	for i := range collected {
		if collected[i].included {
			result.hasHints = true
			break
		}
	}
	if result.hasHints {
		result.fields = make([]spec.FormFieldSpec, 0, len(collected))
		for _, derived := range collected {
			result.fields = append(result.fields, derived.field)
		}
	}
	return result
}
