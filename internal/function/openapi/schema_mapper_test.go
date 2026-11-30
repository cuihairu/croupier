package openapi

import "testing"

func TestSchemaMapper_EdgeBranches(t *testing.T) {
	mapper := NewSchemaMapper()

	// OpenAPIToJSONSchema(nil) -> "{}"
	out, err := mapper.OpenAPIToJSONSchema(nil)
	if err != nil || out != "{}" {
		t.Fatalf("nil schema = %q, %v", out, err)
	}

	// JSONSchemaToOpenAPI("") -> nil
	if ref := mapper.JSONSchemaToOpenAPI(""); ref != nil {
		t.Fatalf("empty schema should be nil, got %+v", ref)
	}

	// Invalid JSON -> falls back to an object schema
	ref := mapper.JSONSchemaToOpenAPI("{bad json")
	if ref == nil || ref.Value == nil || ref.Value.Type == nil || (*ref.Value.Type)[0] != "object" {
		t.Fatalf("malformed schema should fall back to object, got %+v", ref)
	}

	// Array root schema (buildSchemaFromData []interface{} branch)
	ref = mapper.JSONSchemaToOpenAPI(`[{"type":"string"}]`)
	if ref == nil || ref.Value.Type == nil || (*ref.Value.Type)[0] != "array" {
		t.Fatalf("array root schema, got %+v", ref)
	}
	if ref.Value.Items == nil || ref.Value.Items.Value == nil {
		t.Fatal("array schema must carry items")
	}

	// Empty array root -> no type
	ref = mapper.JSONSchemaToOpenAPI(`[]`)
	if ref == nil || ref.Value.Type != nil {
		t.Fatalf("empty array root should have no type, got %+v", ref)
	}

	// Primitive scalar root (buildSchemaFromData default branch -> inferType)
	ref = mapper.JSONSchemaToOpenAPI(`42`)
	if ref == nil || ref.Value.Type == nil {
		t.Fatalf("primitive root schema, got %+v", ref)
	}
}
