package generator

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
)

// ---------------------------------------------------------------------------
// Group M supplemental tests: RecomputeDefaultOutputs exported wrapper,
// HumanizeKey empty inputs, replace failure branch of inline row action
// selector (asymmetric tilde escaping), rawObject Marshal failure.
// ---------------------------------------------------------------------------

// RecomputeDefaultOutputs shares the same default derivation as generation-time defaultOutputAssignments.
func TestRecomputeDefaultOutputsWrapper(t *testing.T) {
	// empty schema -> nil
	assert.Nil(t, RecomputeDefaultOutputs(spec.BindingUsageQuery, spec.JSONSchema(``)))

	// task auxiliary bindings (status/events/result) do not go through this function -> nil
	assert.Nil(t, RecomputeDefaultOutputs(spec.BindingUsageTaskStatus,
		spec.JSONSchema(`{"type":"object","properties":{"status":{"type":"string"}}}`)))

	// collection query: items array + total scalar
	assignments := RecomputeDefaultOutputs(spec.BindingUsageQuery, spec.JSONSchema(
		`{"type":"object","properties":{"items":{"type":"array","items":{"type":"object"}},"total":{"type":"integer"}}}`,
	))
	require.Len(t, assignments, 2)
	assert.Equal(t, spec.OutputAssignment{
		StateKey: "items",
		Source:   "/items",
		Shape:    spec.OutputShapeCollection,
	}, assignments[0])
	assert.Equal(t, spec.OutputAssignment{
		StateKey: "total",
		Source:   "/total",
		Shape:    spec.OutputShapeScalar,
	}, assignments[1])
}

// HumanizeKey must return an empty string for empty/separator-only inputs.
func TestHumanizeKeyEmptyInputs(t *testing.T) {
	for _, key := range []string{"", "   ", "._-", " . _ - ", "\t"} {
		assert.Empty(t, HumanizeKey(key), "key=%q", key)
	}
	assert.Equal(t, "Player Ban", HumanizeKey("player.ban"))
}

// replaceSelectorSource failure branch: topLevelPointerToken unescapes tokens
// with ~0/~1 while DefaultSelector's target stays escaped -- when a property
// name contains "~" the two sides disagree, CanBind passes but the replace misses, so it must return false instead of a false match.
func TestBuildInlineResourceActionSelectorReplaceFailsOnTildeField(t *testing.T) {
	semantics := &model.CapabilitySemantics{IdentityField: "a~b"}

	// pure identity action: schemaCanBindBySingleRequiredField passes, replace misses
	_, placement, ok := buildInlineResourceActionSelector(&model.FunctionContract{
		InputSchema: model.JSON(`{"type":"object","properties":{"a~b":{"type":"string"}},"required":["a~b"]}`),
	}, semantics, resourceActionSemantic{Subject: "resource_item", IdentityInput: "/a~b"})
	assert.False(t, ok)
	assert.Empty(t, placement)

	// identity + extra fields: schemaCanBindIdentityPlusFields passes, replace misses
	_, placement, ok = buildInlineResourceActionSelector(&model.FunctionContract{
		InputSchema: model.JSON(`{"type":"object","properties":{"a~b":{"type":"string"},"reason":{"type":"string"}},"required":["a~b","reason"]}`),
	}, semantics, resourceActionSemantic{Subject: "resource_item", IdentityInput: "/a~b"})
	assert.False(t, ok)
	assert.Empty(t, placement)

	// resource_selection: required-array validation passes, but the escaped form
	// of the identity input pointer differs from DefaultSelector's output -> replace misses
	_, placement, ok = buildInlineResourceActionSelector(&model.FunctionContract{
		InputSchema: model.JSON(`{"type":"object","properties":{"i~d":{"type":"array","items":{"type":"string"}}},"required":["i~d"]}`),
	}, &model.CapabilitySemantics{IdentityField: "i~d"}, resourceActionSemantic{Subject: "resource_selection", IdentityInput: "/i~d"})
	assert.False(t, ok)
	assert.Empty(t, placement)
}

// rawObject: Marshal failure on values containing invalid JSON RawMessage must return nil.
func TestRawObjectMarshalFailure(t *testing.T) {
	assert.Nil(t, rawObject(map[string]json.RawMessage{"a": json.RawMessage(`{invalid`)}))
	assert.Nil(t, rawObject(nil))
	assert.Equal(t, json.RawMessage(`{"a":1}`), rawObject(map[string]json.RawMessage{"a": json.RawMessage(`1`)}))
}
