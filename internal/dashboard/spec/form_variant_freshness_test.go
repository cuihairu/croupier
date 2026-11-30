package spec

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// freshnessFunctions returns the current contract function set: the input schema of player.action
// contains only name/count (simulating a contract where "keyword" has been deleted/renamed).
func freshnessFunctions() map[string]FunctionSpec {
	return map[string]FunctionSpec{
		"player.action": {
			ID:          "player.action",
			InputSchema: JSONSchema(`{"type":"object","properties":{"name":{"type":"string"},"count":{"type":"integer"}}}`),
		},
	}
}

// freshnessOperationPage returns an operation page with a single action binding: the form variant references
// name (a current contract field) and keyword (a field removed from the contract).
func freshnessOperationPage() PageSpec {
	return PageSpec{
		Type: PageTypeOperation,
		Operation: &OperationPageSpec{
			Form: &FormPresentationSpec{
				JSONSchema: JSONSchema(`{"type":"object","properties":{"name":{"type":"string"},"keyword":{"type":"string"}}}`),
				Fields:     []FormFieldSpec{{Key: "name", Widget: FormWidgetInput}},
				Variants: []FormVariantSpec{
					{
						Key:    "compact",
						Fields: []FormVariantFieldSpec{{Key: "keyword", Widget: FormWidgetInput}},
					},
				},
			},
		},
		Bindings: []PageFunctionBinding{
			{ID: "b1", FunctionID: "player.action", Usage: BindingUsageAction},
		},
	}
}

func TestValidateVariantContractFreshnessLocatesAffectedVariant(t *testing.T) {
	diags := ValidateVariantContractFreshness(freshnessOperationPage(), freshnessFunctions())
	a := assert.New(t)
	a.Len(diags, 1)
	a.Equal("form_variant_contract_stale", diags[0].Code)
	a.Equal("operation.form.variants[0].fields[0].key", diags[0].Field)
	a.Contains(diags[0].Message, `variant "compact"`)
	a.Contains(diags[0].Message, "keyword")
	a.Contains(diags[0].Message, "player.action")
	a.Equal("player.action", diags[0].FunctionID)
}

func TestValidateVariantContractFreshnessGroupField(t *testing.T) {
	page := freshnessOperationPage()
	page.Operation.Form.Variants[0].Fields = nil
	page.Operation.Form.Variants[0].Groups = []FormGroupSpec{{Key: "g", Fields: []string{"keyword"}}}
	diags := ValidateVariantContractFreshness(page, freshnessFunctions())
	assert.Len(t, diags, 1)
	assert.Equal(t, "operation.form.variants[0].groups[0].fields[0].key", diags[0].Field)
}

func TestValidateVariantContractFreshnessCleanWhenContractMatches(t *testing.T) {
	page := freshnessOperationPage()
	page.Operation.Form.Variants[0].Fields = []FormVariantFieldSpec{{Key: "name", Widget: FormWidgetInput}}
	assert.Empty(t, ValidateVariantContractFreshness(page, freshnessFunctions()))
}

func TestValidateVariantContractFreshnessAmbiguousUsageSkipped(t *testing.T) {
	page := freshnessOperationPage()
	// Two action bindings -> the structural mapping is not unique, so skip (no false positives)
	page.Bindings = append(page.Bindings, PageFunctionBinding{ID: "b2", FunctionID: "player.action", Usage: BindingUsageAction})
	assert.Empty(t, ValidateVariantContractFreshness(page, freshnessFunctions()))
}

func TestValidateVariantContractFreshnessMissingFunctionOrSchemaSkipped(t *testing.T) {
	page := freshnessOperationPage()
	page.Bindings[0].FunctionID = "ghost.action"
	assert.Empty(t, ValidateVariantContractFreshness(page, freshnessFunctions()))

	noSchema := freshnessFunctions()
	fn := noSchema["player.action"]
	fn.InputSchema = nil
	noSchema["player.action"] = fn
	assert.Empty(t, ValidateVariantContractFreshness(freshnessOperationPage(), noSchema))
}

func TestValidateVariantContractFreshnessCompositeSection(t *testing.T) {
	page := PageSpec{
		Type: PageTypeComposite,
		Composite: &CompositePageSpec{
			Sections: []CompositeSection{
				{Key: "ban", BindingID: "b1", View: "form", Form: freshnessOperationPage().Operation.Form},
				{Key: "static", Static: true, View: "form", Form: freshnessOperationPage().Operation.Form},
			},
		},
		Bindings: []PageFunctionBinding{
			{ID: "b1", FunctionID: "player.action", Usage: BindingUsageAction},
		},
	}
	diags := ValidateVariantContractFreshness(page, freshnessFunctions())
	// Static sections (no BindingID) are skipped; only variants of bound sections are located
	assert.Len(t, diags, 1)
	assert.Equal(t, "composite.sections[0].form.variants[0].fields[0].key", diags[0].Field)
}

func TestValidateVariantContractFreshnessResourceActionForm(t *testing.T) {
	page := PageSpec{
		Type: PageTypeResource,
		Resource: &ResourcePageSpec{
			Actions: []ActionSpec{
				{Key: "ban", BindingID: "b1", Form: freshnessOperationPage().Operation.Form},
			},
		},
		Bindings: []PageFunctionBinding{
			{ID: "b1", FunctionID: "player.action", Usage: BindingUsageAction},
		},
	}
	diags := ValidateVariantContractFreshness(page, freshnessFunctions())
	assert.Len(t, diags, 1)
	assert.Equal(t, "resource.actions[0].form.variants[0].fields[0].key", diags[0].Field)
}
