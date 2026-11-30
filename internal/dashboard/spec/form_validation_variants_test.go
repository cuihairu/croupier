package spec

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// variantValidationForm returns a minimal valid form with the base presentation
// plus two named variants: standard (inherits base) / compact (grid layout + field overrides).
func variantValidationForm() *FormPresentationSpec {
	return &FormPresentationSpec{
		JSONSchema: JSONSchema(formValidationSchema),
		Layout:     FormLayoutVertical,
		Fields: []FormFieldSpec{
			{Key: "name", Widget: FormWidgetInput},
			{Key: "count", Widget: FormWidgetNumber},
		},
		Variants: []FormVariantSpec{
			{Key: "standard", Title: LocalizedText{"zh-CN": "标准"}},
			{
				Key:    "compact",
				Title:  LocalizedText{"zh-CN": "紧凑"},
				Layout: FormLayoutGrid,
				Fields: []FormVariantFieldSpec{
					{Key: "name", Widget: FormWidgetInput, Width: 6},
					{Key: "count", Widget: FormWidgetNumber, Width: 6},
				},
			},
		},
	}
}

func variantCodes(t *testing.T, form *FormPresentationSpec) []string {
	t.Helper()
	codes := make([]string, 0, 4)
	for _, diag := range ValidateFormPresentations(formValidationPage(form)) {
		codes = append(codes, diag.Code)
	}
	return codes
}

func TestValidateFormVariantsValidFixture(t *testing.T) {
	assert.Empty(t, variantCodes(t, variantValidationForm()))
}

func TestValidateFormVariantsKeyRules(t *testing.T) {
	form := variantValidationForm()
	form.Variants[1].Key = "standard" // duplicate of variants[0]
	codes := variantCodes(t, form)
	assert.Contains(t, codes, "form_variant_key_conflict")
	for _, diag := range ValidateFormPresentations(formValidationPage(form)) {
		if diag.Code == "form_variant_key_conflict" {
			assert.Equal(t, "operation.form.variants[1].key", diag.Field)
		}
	}

	empty := variantValidationForm()
	empty.Variants[0].Key = "  "
	codes = variantCodes(t, empty)
	assert.Contains(t, codes, "form_variant_key_missing")
}

func TestValidateFormVariantsDefaultUnknown(t *testing.T) {
	form := variantValidationForm()
	form.DefaultVariant = "dense" // undeclared variant key
	codes := variantCodes(t, form)
	assert.Contains(t, codes, "form_variant_default_unknown")
	for _, diag := range ValidateFormPresentations(formValidationPage(form)) {
		if diag.Code == "form_variant_default_unknown" {
			assert.Equal(t, "operation.form.defaultVariant", diag.Field)
		}
	}

	noVariants := &FormPresentationSpec{
		JSONSchema:     JSONSchema(formValidationSchema),
		DefaultVariant: "compact", // no variants at all
	}
	assert.Contains(t, variantCodes(t, noVariants), "form_variant_default_unknown")

	// valid default: no diagnostics produced
	valid := variantValidationForm()
	valid.DefaultVariant = "compact"
	assert.Empty(t, variantCodes(t, valid))
}

func TestValidateFormVariantsFieldRules(t *testing.T) {
	// field key not resolvable in the jsonSchema (variant not synced after a contract field was removed/renamed)
	stale := variantValidationForm()
	stale.Variants[1].Fields = []FormVariantFieldSpec{{Key: "removed", Widget: FormWidgetInput}}
	codes := variantCodes(t, stale)
	assert.Contains(t, codes, "form_variant_field_unknown")
	for _, diag := range ValidateFormPresentations(formValidationPage(stale)) {
		if diag.Code == "form_variant_field_unknown" {
			assert.Equal(t, "operation.form.variants[1].fields[0].key", diag.Field)
		}
	}

	missing := variantValidationForm()
	missing.Variants[1].Fields = []FormVariantFieldSpec{{Key: " ", Widget: FormWidgetInput}}
	assert.Contains(t, variantCodes(t, missing), "form_variant_field_key_missing")

	dup := variantValidationForm()
	dup.Variants[1].Fields = []FormVariantFieldSpec{
		{Key: "name", Widget: FormWidgetInput},
		{Key: "name", Widget: FormWidgetInput},
	}
	assert.Contains(t, variantCodes(t, dup), "form_variant_field_duplicate")
}

func TestValidateFormVariantsIllegalOverride(t *testing.T) {
	// UnknownKeys is populated by FormVariantFieldSpec.UnmarshalJSON; here it is
	// constructed directly to verify the diagnostic rule itself.
	form := variantValidationForm()
	form.Variants[1].Fields[0].UnknownKeys = []string{"required", "visible"}
	codes := variantCodes(t, form)
	assert.Contains(t, codes, "form_variant_illegal_override")
	for _, diag := range ValidateFormPresentations(formValidationPage(form)) {
		if diag.Code == "form_variant_illegal_override" {
			assert.Equal(t, "operation.form.variants[1].fields[0].key", diag.Field)
			assert.Contains(t, diag.Message, "required")
			assert.Contains(t, diag.Message, "visible")
		}
	}
}

func TestValidateFormVariantsWidgetAndWidth(t *testing.T) {
	badWidget := variantValidationForm()
	badWidget.Variants[1].Fields[0].Widget = "nonsense"
	assert.Contains(t, variantCodes(t, badWidget), "form_widget_invalid")

	badType := variantValidationForm()
	badType.Variants[1].Fields[0].Widget = FormWidgetNumber // name is a string
	assert.Contains(t, variantCodes(t, badType), "form_widget_incompatible")

	badWidth := variantValidationForm()
	badWidth.Variants[1].Fields[0].Width = 13
	assert.Contains(t, variantCodes(t, badWidth), "form_width_invalid")
}

func TestValidateFormVariantsGroupRules(t *testing.T) {
	dupGroup := variantValidationForm()
	dupGroup.Variants[1].Groups = []FormGroupSpec{
		{Key: "base", Fields: []string{"name"}},
		{Key: "base", Fields: []string{"count"}}, // duplicate group key
	}
	assert.Contains(t, variantCodes(t, dupGroup), "form_group_key_duplicate")

	dupField := variantValidationForm()
	dupField.Variants[1].Groups = []FormGroupSpec{
		{Key: "base", Fields: []string{"name", "name"}}, // duplicate field declaration within the group
	}
	assert.Contains(t, variantCodes(t, dupField), "form_group_field_duplicate")

	conflict := variantValidationForm()
	conflict.Variants[1].Groups = []FormGroupSpec{
		{Key: "g1", Fields: []string{"name"}},
		{Key: "g2", Fields: []string{"name"}}, // same field across groups
	}
	assert.Contains(t, variantCodes(t, conflict), "form_group_field_conflict")

	undeclared := variantValidationForm()
	undeclared.Variants[1].Groups = []FormGroupSpec{
		{Key: "g", Fields: []string{"flag"}}, // in neither the base fields nor this variant's fields
	}
	for _, diag := range ValidateFormPresentations(formValidationPage(undeclared)) {
		if diag.Code == "form_group_field_unknown" {
			assert.Contains(t, diag.Message, "not declared in form.fields or variant fields")
		}
	}
	assert.Contains(t, variantCodes(t, undeclared), "form_group_field_unknown")

	// keys declared in the variant's fields may join variant groups
	variantDeclared := variantValidationForm()
	variantDeclared.Variants[1].Fields = append(variantDeclared.Variants[1].Fields, FormVariantFieldSpec{Key: "flag", Widget: FormWidgetSwitch})
	variantDeclared.Variants[1].Groups = []FormGroupSpec{{Key: "g", Fields: []string{"name", "flag"}}}
	assert.Empty(t, variantCodes(t, variantDeclared))
}
