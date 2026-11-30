package externalfunc

import "testing"

// Cover ParseProviderBinding's type/operations fallback branches: an invalid-key
// sanitizes to empty via SanitizeKey and falls back to defaults.
func TestParseProviderBindingSanitizeFallbacksV2(t *testing.T) {
	// All-invalid type -> SanitizeKey yields empty -> falls back to openapi.
	got, ok := ParseProviderBinding("p1", map[string]any{"type": "!!!"})
	if !ok {
		t.Fatal("expected binding to parse")
	}
	if got.Type != "openapi" {
		t.Fatalf("type = %q, want openapi fallback", got.Type)
	}

	// All operations sanitize to empty -> fallback to invoke.
	got, ok = ParseProviderBinding("p2", map[string]any{"operations": []any{"!!!", "@@@"}})
	if !ok {
		t.Fatal("expected binding to parse")
	}
	if len(got.Operations) != 1 || got.Operations[0] != "invoke" {
		t.Fatalf("operations = %v, want [invoke] fallback", got.Operations)
	}
}

// Cover addProviderOperations' empty-provider branch: a function binding's
// provider segment is discarded when it sanitizes to empty.
func TestDiscoverProviderOperationsSanitizedEmptyProviderV2(t *testing.T) {
	out := DiscoverProviderOperations([]Binding{
		{BindingType: "function", BindingKey: "external.!!!.method"},
	})
	if len(out) != 0 {
		t.Fatalf("expected no providers, got %v", out)
	}
}

// Cover the continue branch in addProviderOperations for sanitized-empty operations.
func TestDiscoverProviderOperationsSanitizedEmptyOperationV2(t *testing.T) {
	out := DiscoverProviderOperations([]Binding{
		{BindingType: "function", BindingKey: "external.provider.!!!"},
	})
	ops, ok := out["provider"]
	if !ok {
		t.Fatalf("expected provider bucket, got %v", out)
	}
	if len(ops) != 0 {
		t.Fatalf("expected empty ops, got %v", ops)
	}
}

// Cover the sanitized-empty operation branch in CapabilityOperationFromFunctionID.
func TestCapabilityOperationFromFunctionIDSanitizedEmptyMethodV2(t *testing.T) {
	capability, operation, ok := CapabilityOperationFromFunctionID("external.provider.!!!")
	if ok {
		t.Fatalf("expected ok=false, got capability=%q operation=%q", capability, operation)
	}
	if capability != "" || operation != "" {
		t.Fatalf("expected empty capability/operation, got %q/%q", capability, operation)
	}
}
