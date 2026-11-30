package generator

import (
	"encoding/json"
	"strings"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
)

func buildFormFromContract(contract *model.FunctionContract) *spec.FormPresentationSpec {
	if contract == nil || len(contract.InputSchema) == 0 {
		return nil
	}
	schema := spec.JSONSchema(contract.InputSchema)
	// Same default derivation as the operation/task/report pages (SUI-025, deriveFormPresentation):
	// hints (x-ui-*) + type-defaulted controls + group/layout hints, so the same
	// function behaves consistently across page forms and debug pages.
	derived := deriveFormPresentation(schema)
	form := spec.DefaultFormPresentation(schema)
	form.Layout = derived.layout
	if derived.hasHints {
		form.Fields = derived.fields
		form.Groups = derived.groups
	}
	return form
}

func buildUpdateFormFromContract(contract *model.FunctionContract, semantics *model.CapabilitySemantics) *spec.FormPresentationSpec {
	form := buildFormFromContract(contract)
	if form == nil || semantics == nil {
		return form
	}
	identityField := strings.TrimSpace(semantics.IdentityField)
	if identityField == "" {
		return form
	}
	form.JSONSchema = removeTopLevelSchemaField(form.JSONSchema, identityField)
	return form
}

// schemaCanBindIdentityPlusFields checks whether the action input is shaped as
// "required identity field + arbitrary extra fields": identity can be injected from the row, extra
// fields are left to the user form. Fully optional extra fields are not a security risk; extra required fields are allowed (the form collects them).
func schemaCanBindIdentityPlusFields(schema spec.JSONSchema, identityField string) bool {
	identityField = strings.TrimSpace(identityField)
	if identityField == "" {
		return false
	}
	root := parseJSONObject(json.RawMessage(schema))
	if len(root) == 0 {
		return false
	}
	properties := objectProperty(root, "properties")
	if len(properties) == 0 {
		return false
	}
	if _, ok := properties[identityField]; !ok {
		return false
	}
	// identity must be required (otherwise it cannot be safely injected from the row)
	for _, required := range requiredFieldNames(root) {
		if required == identityField {
			return true
		}
	}
	return false
}

// buildActionFormPresentation produces the Form for table row actions: it strips
// the identity field (row injected) and hands the remaining fields to SchemaFormRenderer.
func buildActionFormPresentation(contract *model.FunctionContract, semantics *model.CapabilitySemantics, action resourceActionSemantic) *spec.FormPresentationSpec {
	form := buildFormFromContract(contract)
	if form == nil {
		return nil
	}
	if semantics != nil && strings.TrimSpace(semantics.IdentityField) != "" {
		// form strips the row-injected identity (same semantics as update form)
		form = buildUpdateFormFromContract(contract, semantics)
	}
	// action.IdentityInput is the field the selector actually maps; if it differs
	// from the semantics identity, strip it as well
	target := strings.TrimSpace(action.IdentityInput)
	targetKey := topLevelPointerToken(target)
	if targetKey != "" && (semantics == nil || targetKey != strings.TrimSpace(semantics.IdentityField)) {
		form.JSONSchema = removeTopLevelSchemaField(form.JSONSchema, targetKey)
	}
	if form.Fields != nil {
		remaining := make([]spec.FormFieldSpec, 0, len(form.Fields))
		for _, f := range form.Fields {
			if f.Key == target || f.Key == targetKey {
				continue
			}
			if semantics != nil && f.Key == strings.TrimSpace(semantics.IdentityField) {
				continue
			}
			remaining = append(remaining, f)
		}
		form.Fields = remaining
	}
	return form
}

func removeTopLevelSchemaField(schema spec.JSONSchema, field string) spec.JSONSchema {
	field = strings.TrimSpace(field)
	if len(schema) == 0 || field == "" {
		return schema
	}
	root := parseJSONObject(json.RawMessage(schema))
	if len(root) == 0 {
		return schema
	}
	properties := objectProperty(root, "properties")
	if len(properties) > 0 {
		delete(properties, field)
		root["properties"] = rawObject(properties)
	}
	if rawRequired := root["required"]; len(rawRequired) > 0 {
		var required []string
		if err := json.Unmarshal(rawRequired, &required); err == nil {
			next := make([]string, 0, len(required))
			for _, item := range required {
				if item != field {
					next = append(next, item)
				}
			}
			if len(next) > 0 {
				raw, err := json.Marshal(next)
				if err == nil {
					root["required"] = raw
				}
			} else {
				delete(root, "required")
			}
		}
	}
	return spec.JSONSchema(rawObject(root))
}
