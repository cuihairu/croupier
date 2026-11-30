package spec

import (
	"encoding/json"
	"sort"
)

// FormPresentationSpec defines how to render a form from JSON Schema.
// It extends JSON Schema with presentation hints without modifying the schema itself.
type FormPresentationSpec struct {
	// JSONSchema is the raw JSON Schema for form validation
	JSONSchema JSONSchema `json:"jsonSchema"`

	// Layout defines form layout
	Layout FormLayout `json:"layout,omitempty"`

	// Groups organizes fields into sections
	Groups []FormGroupSpec `json:"groups,omitempty"`

	// Fields defines per-field presentation overrides
	Fields []FormFieldSpec `json:"fields,omitempty"`

	// SubmitButton configuration
	SubmitButton *FormButtonSpec `json:"submitButton,omitempty"`

	// CancelButton configuration
	CancelButton *FormButtonSpec `json:"cancelButton,omitempty"`

	// Variants: named presentation variants (SUI-031 protocol, docs/architecture/pagespec-protocol.md
	// "named presentation variants"): multiple named renderings of the same form; array order
	// is the admin list order. Additive optional field (page-spec:1 unchanged); old
	// renderers ignore it and render the base presentation. Stored with the form node in
	// the same draft/publish snapshot (SUI-032); publish validation, editor and parsing land in SUI-033/034/035.
	Variants []FormVariantSpec `json:"variants,omitempty"`

	// DefaultVariant is the key of the effective default variant (unique within Variants);
	// unset = base presentation. When set it must resolve to a declared variant (SUI-033 validation).
	DefaultVariant string `json:"defaultVariant,omitempty"`
}

// FormVariantSpec defines a named presentation variant: it carries only the SUI-045 pure presentation
// overrides (page-level layout/groups/buttons plus per-field presentation attributes); invocation-related items
// (required/defaultValue/visible/visibleWhen/disabled/validationRules) and jsonSchema are off the
// type surface — they belong to the invocation contract; no variant may change them (SUI-031).
type FormVariantSpec struct {
	// Key is the variant identifier: unique within this form (SUI-033 checks duplicates).
	Key string `json:"key"`

	// Title is the operator-visible name (style list / switch UI).
	Title LocalizedText `json:"title,omitempty"`

	// Layout overrides the page-level layout; unset inherits the base.
	Layout FormLayout `json:"layout,omitempty"`

	// Groups overrides groups; unset inherits the base (full replacement, not merged per group).
	Groups []FormGroupSpec `json:"groups,omitempty"`

	// Fields: per-field pure presentation overrides (keys like FormFieldSpec.Key, SUI-019;
	// same-key base entries merge by attribute; variant-only keys must resolve in jsonSchema).
	Fields []FormVariantFieldSpec `json:"fields,omitempty"`

	// SubmitButton override; unset inherits the base.
	SubmitButton *FormButtonSpec `json:"submitButton,omitempty"`

	// CancelButton override; unset inherits the base.
	CancelButton *FormButtonSpec `json:"cancelButton,omitempty"`
}

// FormVariantFieldSpec is the pure presentation subset of FormFieldSpec: variant per-field
// overrides only allow label/description/placeholder/role/unit/perTarget/widget/width/order/
// enumOptions/remoteOptions/widgetProps. Publish validation rejects invocation-related keys
// (form_variant_illegal_override, landed in SUI-033).
type FormVariantFieldSpec struct {
	// Key matches FormFieldSpec.Key: a bare top-level property name or a JSON Pointer.
	Key string `json:"key"`

	// Widget overrides the default widget
	Widget FormWidget `json:"widget,omitempty"`

	// Label overrides the schema title
	Label LocalizedText `json:"label,omitempty"`

	// Placeholder text
	Placeholder LocalizedText `json:"placeholder,omitempty"`

	// Description/help text
	Description LocalizedText `json:"description,omitempty"`

	// Role is the explicit field semantics (x-field-role hint, D5)
	Role string `json:"role,omitempty"`

	// Unit is the display unit suffix (x-field-unit hint, D5)
	Unit LocalizedText `json:"unit,omitempty"`

	// PerTarget marks a quantity/amount that applies per selected target (D2)
	PerTarget bool `json:"perTarget,omitempty"`

	// Width in grid layout (1-12)
	Width int `json:"width,omitempty"`

	// Order defines field order (lower = first)
	Order int `json:"order,omitempty"`

	// EnumOptions for select/radio widgets
	EnumOptions []EnumOption `json:"enumOptions,omitempty"`

	// RemoteOptions points to a registered collection_query function as the
	// option source; mutually exclusive with EnumOptions.
	RemoteOptions *RemoteOptionsSpec `json:"remoteOptions,omitempty"`

	// WidgetProps passes extra props to the widget
	WidgetProps map[string]json.RawMessage `json:"widgetProps,omitempty"`

	// UnknownKeys records keys seen during deserialization that are not in the
	// presentation-override whitelist (json:"-", not serialized). encoding/json
	// silently drops unrecognized keys, so invocation-related overrides
	// (required/defaultValue/visible/visibleWhen/disabled/validationRules/jsonSchema
	// etc.) would silently no-op; recorded here, ValidateFormPresentations can
	// locate them via form_variant_illegal_override (SUI-033).
	UnknownKeys []string `json:"-"`
}

// variantFieldKnownKeys is the legal wire key set of FormVariantFieldSpec (the SUI-045
// pure presentation override set). Keys present but not in this set are recorded into
// UnknownKeys by UnmarshalJSON. Sync both places when adding presentation override fields.
var variantFieldKnownKeys = map[string]bool{
	"key":           true,
	"widget":        true,
	"label":         true,
	"placeholder":   true,
	"description":   true,
	"role":          true,
	"unit":          true,
	"perTarget":     true,
	"width":         true,
	"order":         true,
	"enumOptions":   true,
	"remoteOptions": true,
	"widgetProps":   true,
}

// UnmarshalJSON audits unknown keys in addition to standard decoding: keys outside
// the whitelist go into UnknownKeys (sorted for stable diagnostics) so publish
// validation can locate and reject invocation-related overrides, not lose them silently (SUI-033).
func (f *FormVariantFieldSpec) UnmarshalJSON(data []byte) error {
	type variantFieldAlias FormVariantFieldSpec
	var decoded variantFieldAlias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*f = FormVariantFieldSpec(decoded)
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	var unknown []string
	for k := range keys {
		if !variantFieldKnownKeys[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		f.UnknownKeys = unknown
	}
	return nil
}

// FormLayout defines form layout type.
type FormLayout string

const (
	FormLayoutVertical   FormLayout = "vertical"
	FormLayoutHorizontal FormLayout = "horizontal"
	FormLayoutInline     FormLayout = "inline"
	FormLayoutGrid       FormLayout = "grid"
)

// FormGroupSpec defines a group of fields.
type FormGroupSpec struct {
	Key         string        `json:"key"`
	Title       LocalizedText `json:"title,omitempty"`
	Fields      []string      `json:"fields"` // field keys
	Collapsible bool          `json:"collapsible,omitempty"`
	Collapsed   bool          `json:"collapsed,omitempty"`
}

// FormFieldSpec defines presentation hints for a single field.
type FormFieldSpec struct {
	// Key identifies the field: a bare top-level property name (e.g. "name")
	// or a JSON Pointer RFC 6901 into the schema (e.g. "/address/city",
	// "/tags/-/label"). A dotted name is a literal property name, not a path.
	Key string `json:"key"`

	// Widget overrides the default widget
	Widget FormWidget `json:"widget,omitempty"`

	// Label overrides the schema title
	Label LocalizedText `json:"label,omitempty"`

	// Placeholder text
	Placeholder LocalizedText `json:"placeholder,omitempty"`

	// Description/help text
	Description LocalizedText `json:"description,omitempty"`

	// Role is the explicit field semantics (x-field-role hint, D5):
	// identity|status|reason|expiry|amount|quantity. Drives confirm-dialog
	// semantic emphasis and default presentation.
	Role string `json:"role,omitempty"`

	// Unit is the display unit suffix (x-field-unit hint, D5), e.g. gold/item.
	Unit LocalizedText `json:"unit,omitempty"`

	// PerTarget marks a quantity/amount that applies per selected target
	// (x-field-per-target hint, D2): a batch confirm with more than one
	// selected target additionally shows the total (value × targetCount).
	PerTarget bool `json:"perTarget,omitempty"`

	// Width in grid layout (1-12)
	Width int `json:"width,omitempty"`

	// Order defines field order (lower = first)
	Order int `json:"order,omitempty"`

	// Visible controls field visibility
	Visible *bool `json:"visible,omitempty"`

	// VisibleWhen controls field visibility from form/page state only.
	VisibleWhen *ConditionSpec `json:"visibleWhen,omitempty"`

	// Disabled controls if field is disabled
	Disabled *bool `json:"disabled,omitempty"`

	// Required overrides schema required
	Required *bool `json:"required,omitempty"`

	// DefaultValue overrides schema default
	DefaultValue json.RawMessage `json:"defaultValue,omitempty"`

	// EnumOptions for select/radio widgets
	EnumOptions []EnumOption `json:"enumOptions,omitempty"`

	// RemoteOptions points to a registered collection_query function as the
	// option source (x-options-source hint, F9). Mutually exclusive with
	// EnumOptions — remoteOptions wins on the renderer side.
	RemoteOptions *RemoteOptionsSpec `json:"remoteOptions,omitempty"`

	// WidgetProps passes extra props to the widget
	WidgetProps map[string]json.RawMessage `json:"widgetProps,omitempty"`

	// ValidationRules adds custom validation
	ValidationRules []ValidationRule `json:"validationRules,omitempty"`
}

// FormWidget defines available form widgets.
type FormWidget string

const (
	// Basic inputs
	FormWidgetInput    FormWidget = "Input"
	FormWidgetTextArea FormWidget = "TextArea"
	FormWidgetNumber   FormWidget = "InputNumber"
	FormWidgetPassword FormWidget = "Password"

	// Selection
	FormWidgetSelect      FormWidget = "Select"
	FormWidgetMultiSelect FormWidget = "MultiSelect"
	FormWidgetRadio       FormWidget = "Radio"
	FormWidgetCheckbox    FormWidget = "Checkbox"
	FormWidgetSwitch      FormWidget = "Switch"

	// Date/Time
	FormWidgetDatePicker FormWidget = "DatePicker"
	FormWidgetTimePicker FormWidget = "TimePicker"
	FormWidgetDateRange  FormWidget = "DateRange"

	// Upload
	FormWidgetUpload      FormWidget = "Upload"
	FormWidgetImageUpload FormWidget = "ImageUpload"
	FormWidgetFileUpload  FormWidget = "FileUpload"

	// Rich text
	FormWidgetRichText FormWidget = "RichText"
	FormWidgetCode     FormWidget = "Code"

	// Structured
	FormWidgetCascader   FormWidget = "Cascader"
	FormWidgetTreeSelect FormWidget = "TreeSelect"
	FormWidgetColor      FormWidget = "Color"
	FormWidgetSlider     FormWidget = "Slider"
	FormWidgetRate       FormWidget = "Rate"

	// Special
	FormWidgetJSON     FormWidget = "JSON"     // raw JSON editor
	FormWidgetKeyValue FormWidget = "KeyValue" // key-value pairs
	FormWidgetArray    FormWidget = "Array"    // array items
	FormWidgetObject   FormWidget = "Object"   // nested object
)

// ValidationRule defines custom validation.
type ValidationRule struct {
	Type    string          `json:"type"` // required|min|max|pattern|custom
	Value   json.RawMessage `json:"value,omitempty"`
	Message LocalizedText   `json:"message"`
}

// RemoteOptionsSpec defines a remote option source (F9): points to a
// collection_query function registered in the same scope. Invocation goes
// through the existing RBAC pipeline.
type RemoteOptionsSpec struct {
	// FunctionID is the data source function id (e.g. "player.list").
	FunctionID string `json:"functionId"`

	// LabelPath selects option labels from the invocation result as a JSON
	// Pointer with `*` wildcard array segments (e.g. "/items/*/name").
	LabelPath string `json:"labelPath,omitempty"`

	// ValuePath selects option values (e.g. "/items/*/id"); empty = reuse
	// LabelPath (renderer-side default).
	ValuePath string `json:"valuePath,omitempty"`

	// SearchParam is the search keyword parameter name; when set, dropdown
	// search re-invokes the function with it.
	SearchParam string `json:"searchParam,omitempty"`
}

// ConditionSpec is a restricted expression for presentation visibility. It
// cannot read row/detail data or invoke functions.
type ConditionSpec struct {
	Kind string `json:"kind"` // equals|notEquals|exists|all|any
	// Path is the evaluation path: form field-level conditions (Form.Hints) use a
	// form-relative path; section-level conditions (CompositeSection.VisibleWhen) must be used with Key.
	Path string `json:"path,omitempty"`
	// Key is the source section id (section-level conditions only): when non-empty the value
	// is read from page state results[key] via Path (key = section key, same addressing as
	// page_state); empty = form-relative path (original field-level visibleWhen semantics; additive).
	Key        string          `json:"key,omitempty"`
	Value      json.RawMessage `json:"value,omitempty"`
	Conditions []ConditionSpec `json:"conditions,omitempty"`
}

// FormButtonSpec defines a form button.
type FormButtonSpec struct {
	Text    LocalizedText `json:"text"`
	Type    string        `json:"type,omitempty"` // primary|default|danger|link
	Icon    string        `json:"icon,omitempty"`
	Loading bool          `json:"loading,omitempty"`
}

// DefaultFormPresentation creates a default FormPresentationSpec from JSON Schema.
func DefaultFormPresentation(schema JSONSchema) *FormPresentationSpec {
	return &FormPresentationSpec{
		JSONSchema: schema,
		Layout:     FormLayoutVertical,
		SubmitButton: &FormButtonSpec{
			Text: LocalizedText{"zh-CN": "提交", "en-US": "Submit"},
			Type: "primary",
		},
		CancelButton: &FormButtonSpec{
			Text: LocalizedText{"zh-CN": "取消", "en-US": "Cancel"},
		},
	}
}
