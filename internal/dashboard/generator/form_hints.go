package generator

import (
	"encoding/json"
	"strings"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
)

// x-ui-* presentation hints (docs/architecture/presentation-hints.md) -> FormFieldSpec
// derivation logic, aligned with derivePresentationSpec in the frontend web/src/utils/schemaHints.ts,
// so widgets/labels declared by SDK authors behave the same on published and debug pages.

// hintWidget checks whether x-widget is a valid value within the controlled enum; invalid values are silently ignored.
func hintWidget(raw string) spec.FormWidget {
	switch spec.FormWidget(raw) {
	case spec.FormWidgetInput,
		spec.FormWidgetTextArea,
		spec.FormWidgetNumber,
		spec.FormWidgetPassword,
		spec.FormWidgetSelect,
		spec.FormWidgetMultiSelect,
		spec.FormWidgetRadio,
		spec.FormWidgetCheckbox,
		spec.FormWidgetSwitch,
		spec.FormWidgetDatePicker,
		spec.FormWidgetTimePicker,
		spec.FormWidgetDateRange,
		spec.FormWidgetUpload,
		spec.FormWidgetImageUpload,
		spec.FormWidgetFileUpload,
		spec.FormWidgetRichText,
		spec.FormWidgetCode,
		spec.FormWidgetCascader,
		spec.FormWidgetTreeSelect,
		spec.FormWidgetColor,
		spec.FormWidgetSlider,
		spec.FormWidgetRate,
		spec.FormWidgetJSON,
		spec.FormWidgetKeyValue,
		spec.FormWidgetArray,
		spec.FormWidgetObject:
		return spec.FormWidget(raw)
	}
	return ""
}

// hintLocalized normalizes x-label/x-placeholder/x-description: bare strings are expanded
// bilingually per the platform contract (zh-CN/en-US); object forms tolerate legacy short keys and output canonical keys.
func hintLocalized(raw json.RawMessage) spec.LocalizedText {
	if len(raw) == 0 {
		return nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		text = strings.TrimSpace(text)
		if text == "" {
			return nil
		}
		return spec.LocalizedText{"zh-CN": text, "en-US": text}
	}
	pairs := parseJSONObject(raw)
	if len(pairs) == 0 {
		return nil
	}
	zh := firstLocalizedStr(pairs, "zh-CN", "zh", "zh_cn")
	en := firstLocalizedStr(pairs, "en-US", "en", "en_us")
	if zh == "" && en == "" {
		return nil
	}
	out := spec.LocalizedText{}
	if zh != "" {
		out["zh-CN"] = zh
	}
	if en != "" {
		out["en-US"] = en
	}
	return out
}

// fieldRoles is the controlled value domain for x-field-role (D5 explicit field semantics). Invalid values are silently ignored.
var fieldRoles = map[string]struct{}{
	"identity": {},
	"status":   {},
	"reason":   {},
	"expiry":   {},
	"amount":   {},
	"quantity": {},
}

// hintFieldRole checks whether x-field-role is a valid value within the controlled enum; invalid values return empty.
func hintFieldRole(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if _, ok := fieldRoles[raw]; !ok {
		return ""
	}
	return raw
}

// hintFieldPerTarget parses x-field-per-target (D2 cross-target totals): only an explicit true
// means "the quantity/amount is counted per selected target; the batch confirm dialog shows the total separately when target count >1".
// Non-true / invalid values are treated as undeclared (no semantic guessing).
func hintFieldPerTarget(raw json.RawMessage) bool {
	b := rawBool(raw)
	return b != nil && *b
}

func firstLocalizedStr(pairs map[string]json.RawMessage, keys ...string) string {
	for _, key := range keys {
		if value := rawString(pairs[key]); value != "" {
			return value
		}
	}
	return ""
}

// hintEnumOptions parses x-enum-options: the value domain follows the schema enum; hints only
// add labels, so non-string values are skipped (consistent with the frontend asEnumOptions).
func hintEnumOptions(raw json.RawMessage) []spec.EnumOption {
	if len(raw) == 0 {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	options := make([]spec.EnumOption, 0, len(items))
	for _, item := range items {
		obj := parseJSONObject(item)
		if obj == nil {
			continue
		}
		value := rawString(obj["value"])
		if value == "" {
			continue
		}
		label := hintLocalized(obj["label"])
		if label == nil {
			continue
		}
		options = append(options, spec.EnumOption{Value: value, Label: label})
	}
	if len(options) == 0 {
		return nil
	}
	return options
}

func hintWidgetProps(raw json.RawMessage) map[string]json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	props := parseJSONObject(raw)
	if len(props) == 0 {
		return nil
	}
	return props
}

// hintRemoteOptions parses x-options-source (F9 remote options source): functionId is required
// (missing/blank is silently ignored, consistent with the frontend asRemoteOptions — published pages fall back to plain widgets);
// labelPath/valuePath/searchParam are optional non-empty strings. Pointers are consumed by the
// renderer (supporting * as an array segment wildcard); function existence is not validated here (runtime RBAC handles fallback degradation).
func hintRemoteOptions(raw json.RawMessage) *spec.RemoteOptionsSpec {
	if len(raw) == 0 {
		return nil
	}
	obj := parseJSONObject(raw)
	if obj == nil {
		return nil
	}
	functionID := strings.TrimSpace(rawString(obj["functionId"]))
	if functionID == "" {
		return nil
	}
	out := &spec.RemoteOptionsSpec{FunctionID: functionID}
	if labelPath := rawString(obj["labelPath"]); labelPath != "" {
		out.LabelPath = labelPath
	}
	if valuePath := rawString(obj["valuePath"]); valuePath != "" {
		out.ValuePath = valuePath
	}
	if searchParam := rawString(obj["searchParam"]); searchParam != "" {
		out.SearchParam = searchParam
	}
	return out
}

// hintCondition parses restricted visibility expressions (equals/notEquals/exists/all/any);
// only in-form JSON Pointers are allowed (starting with /), with the same depth limit as the frontend.
func hintCondition(raw json.RawMessage) *spec.ConditionSpec {
	return parseHintCondition(raw, 0)
}

func parseHintCondition(raw json.RawMessage, depth int) *spec.ConditionSpec {
	if len(raw) == 0 || depth > 4 {
		return nil
	}
	obj := parseJSONObject(raw)
	if obj == nil {
		return nil
	}
	switch kind := rawString(obj["kind"]); kind {
	case "equals", "notEquals":
		path := rawString(obj["path"])
		if !strings.HasPrefix(path, "/") {
			return nil
		}
		if _, ok := obj["value"]; !ok {
			return nil
		}
		return &spec.ConditionSpec{Kind: kind, Path: path, Value: obj["value"]}
	case "exists":
		path := rawString(obj["path"])
		if !strings.HasPrefix(path, "/") {
			return nil
		}
		return &spec.ConditionSpec{Kind: kind, Path: path}
	case "all", "any":
		if len(obj["conditions"]) == 0 {
			return nil
		}
		var items []json.RawMessage
		if err := json.Unmarshal(obj["conditions"], &items); err != nil {
			return nil
		}
		conditions := make([]spec.ConditionSpec, 0, len(items))
		for _, item := range items {
			if child := parseHintCondition(item, depth+1); child != nil {
				conditions = append(conditions, *child)
			}
		}
		if len(conditions) == 0 {
			return nil
		}
		return &spec.ConditionSpec{Kind: kind, Conditions: conditions}
	}
	return nil
}

// hasEnumValues reports whether the schema node declares a non-empty enum array.
// Note: enum is an array, not an object, so it cannot be parsed with parseJSONObject.
func hasEnumValues(prop map[string]json.RawMessage) bool {
	raw := prop["enum"]
	if len(raw) == 0 {
		return false
	}
	var values []json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return false
	}
	return len(values) > 0
}

// defaultWidgetForSchema infers the default widget from the schema type (when x-widget is absent),
// covering date/time/array(enum) branches; returns empty when nothing matches (renderer default takes over).
func defaultWidgetForSchema(prop map[string]json.RawMessage) spec.FormWidget {
	switch schemaTypeFromObject(prop) {
	case "integer", "number":
		return spec.FormWidgetNumber
	case "boolean":
		return spec.FormWidgetSwitch
	case "string":
		format := rawString(prop["format"])
		switch format {
		case "date", "date-time":
			return spec.FormWidgetDatePicker
		case "time":
			return spec.FormWidgetTimePicker
		}
		if format == "textarea" || rawInt(prop["maxLength"]) > 120 {
			return spec.FormWidgetTextArea
		}
	case "array":
		items := objectProperty(prop, "items")
		if hasEnumValues(items) {
			return spec.FormWidgetMultiSelect
		}
	}
	if hasEnumValues(prop) {
		return spec.FormWidgetSelect
	}
	return ""
}

func rawBool(raw json.RawMessage) *bool {
	if len(raw) == 0 {
		return nil
	}
	var value bool
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil
	}
	return &value
}
