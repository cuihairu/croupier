package freshness

import (
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
)

// Old published snapshots (before the digest mechanism) have no digest field - they
// must be treated as compatible and must not be misjudged as stale blocking execution
// (user-reported: an old page ran the first time, then got blocked by binding_stale).
func TestEmptyContractDigestIsCompatible(t *testing.T) {
	fn := spec.FunctionSpec{
		ID:           "player.list",
		InputSchema:  spec.JSONSchema(`{"type":"object","properties":{"page":{"type":"integer"}}}`),
		OutputSchema: spec.JSONSchema(`{"type":"object","properties":{"items":{"type":"array"}}}`),
	}
	contract := spec.BindingContractSnapshot{
		FunctionID: "player.list",
		// InputSchemaDigest / OutputSchemaDigest are both empty (old snapshot)
	}
	binding := spec.PageFunctionBinding{ID: "list", FunctionID: "player.list"}
	diags := EvaluateBinding(binding, contract, map[string]spec.FunctionSpec{"player.list": fn})
	for _, d := range diags {
		if d.Status == spec.BindingFreshnessInputSchemaStale || d.Status == spec.BindingFreshnessOutputSchemaStale {
			t.Fatalf("empty digest must be compatible, got %s", d.Status)
		}
	}
}

// Different JSON byte forms of the same schema (key order/whitespace differences -
// each of the six SDKs serializes on its own) must yield the same digest: canonical
// matching, and the raw-byte digest stored by old snapshots must also match (dual match).
func TestDigestMatchAcrossByteForms(t *testing.T) {
	a := []byte(`{"type":"object","properties":{"page":{"type":"integer"},"items":{"type":"array"}}}`)
	b := []byte(`{ "properties" : { "items" : { "type" : "array" } , "page" : { "type" : "integer" } } , "type" : "object" }`)
	if digestRaw(a) != digestRaw(b) {
		t.Fatal("canonical digest must be byte-form independent")
	}
	if !digestMatch(a, digestRaw(a)) || !digestMatch(b, digestRaw(a)) {
		t.Fatal("canonical match failed")
	}
	// Old-snapshot raw-byte digest compatibility
	if !digestMatch(a, digestRawBytes(a)) {
		t.Fatal("legacy raw digest must still match")
	}
	// A schema with a real change must not match
	c := []byte(`{"type":"object","properties":{"total":{"type":"integer"}}}`)
	if digestMatch(a, digestRaw(c)) {
		t.Fatal("different schema must not match")
	}
}
