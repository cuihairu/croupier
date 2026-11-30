package spec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SUI-010 acceptance: readOnly/writeOnly field directionality. Request side drops readOnly fields,
// response side drops writeOnly fields, and both required sets shrink in sync; nested fields,
// inlined-ref fields and plain fields follow the same rules. Request and response fixtures are
// cross-checked against the driver layer (internal/drivers/openapi/schema_direction_test.go).
// Contract-level filtering (params + body + diagnostics) is handled in the new tree by the driver layer's RequestContract normalization, with tests colocated there.

// --- Plain fields (top-level properties) ---

func TestDirectionFilter_RequestDropsReadOnlyTopLevel(t *testing.T) {
	in := mustParse(t, `{"type":"object","properties":{"id":{"type":"string","readOnly":true},"name":{"type":"string"}},"required":["id","name"]}`)
	var notes []DirectionNote
	out := FilterSchemaDirection(in, SchemaDirectionRequest, &notes)
	require.NotNil(t, out)
	props := out["properties"].(map[string]interface{})
	assert.NotContains(t, props, "id")
	assert.Contains(t, props, "name")
	// required shrinks in sync: a required read-only field must not make the request unsendable.
	assert.Equal(t, `["name"]`, jsonOf(t, out["required"]))
	require.Len(t, notes, 1)
	assert.Equal(t, "/properties/id", notes[0].Path)
	assert.Equal(t, "readOnly", notes[0].Keyword)
	assert.Contains(t, notes[0].Message, "request")
}

func TestDirectionFilter_ResponseDropsWriteOnlyTopLevel(t *testing.T) {
	in := mustParse(t, `{"type":"object","properties":{"secret":{"type":"string","writeOnly":true},"id":{"type":"string"}},"required":["secret","id"]}`)
	var notes []DirectionNote
	out := FilterSchemaDirection(in, SchemaDirectionResponse, &notes)
	require.NotNil(t, out)
	props := out["properties"].(map[string]interface{})
	assert.NotContains(t, props, "secret")
	assert.Contains(t, props, "id")
	assert.Equal(t, `["id"]`, jsonOf(t, out["required"]))
	require.Len(t, notes, 1)
	assert.Equal(t, "/properties/secret", notes[0].Path)
	assert.Equal(t, "writeOnly", notes[0].Keyword)
	assert.Contains(t, notes[0].Message, "response")
}

// --- Nested fields ---

func TestDirectionFilter_RequestDropsNestedReadOnly(t *testing.T) {
	in := mustParse(t, `{"type":"object","properties":{"user":{"type":"object","properties":{"id":{"type":"string","readOnly":true},"email":{"type":"string"}},"required":["id","email"]},"note":{"type":"string"}},"required":["user"]}`)
	var notes []DirectionNote
	out := FilterSchemaDirection(in, SchemaDirectionRequest, &notes)
	props := out["properties"].(map[string]interface{})
	user := props["user"].(map[string]interface{})
	userProps := user["properties"].(map[string]interface{})
	assert.NotContains(t, userProps, "id")
	assert.Contains(t, userProps, "email")
	assert.Equal(t, `["email"]`, jsonOf(t, user["required"]), "nested required set shrinks")
	// The outer required set is unaffected by nested drops.
	assert.Equal(t, `["user"]`, jsonOf(t, out["required"]))
	require.Len(t, notes, 1)
	assert.Equal(t, "/properties/user/properties/id", notes[0].Path)
}

// --- Fields after ref inlining ($ref already expanded by SUI-008; the filter only sees standalone schemas) ---

func TestDirectionFilter_RequestDropsInlinedRefReadOnly(t *testing.T) {
	// Shape passed in by the kin/map frontend after inlining $ref: User.id (readOnly) already expanded into the body.
	in := mustParse(t, `{"type":"object","properties":{"user":{"type":"object","properties":{"id":{"type":"string","readOnly":true},"v":{"type":"integer"}},"required":["id","v"]}},"required":["user"]}`)
	var notes []DirectionNote
	out := FilterSchemaDirection(in, SchemaDirectionRequest, &notes)
	props := out["properties"].(map[string]interface{})
	user := props["user"].(map[string]interface{})
	userProps := user["properties"].(map[string]interface{})
	assert.NotContains(t, userProps, "id")
	assert.Contains(t, userProps, "v")
	require.Len(t, notes, 1)
	assert.Equal(t, "/properties/user/properties/id", notes[0].Path)
}

// --- Array items and map value schemas ---

func TestDirectionFilter_RequestDropsArrayItemReadOnly(t *testing.T) {
	in := mustParse(t, `{"type":"array","items":{"type":"object","properties":{"id":{"type":"string","readOnly":true},"v":{"type":"integer"}},"required":["id","v"]}}`)
	var notes []DirectionNote
	out := FilterSchemaDirection(in, SchemaDirectionRequest, &notes)
	items := out["items"].(map[string]interface{})
	itemsProps := items["properties"].(map[string]interface{})
	assert.NotContains(t, itemsProps, "id")
	assert.Equal(t, `["v"]`, jsonOf(t, items["required"]))
	require.Len(t, notes, 1)
	assert.Equal(t, "/items/properties/id", notes[0].Path)
}

func TestDirectionFilter_FlaggedItemsAndAdditionalPropertiesRemoved(t *testing.T) {
	// items / additionalProperties flagged themselves -> the whole slot is dropped (elements
	// /added values belong to the other side; nothing array/map-shaped is sendable this way).
	in := mustParse(t, `{"type":"object","properties":{"list":{"type":"array","items":{"type":"string","readOnly":true}},"m":{"type":"object","additionalProperties":{"type":"string","readOnly":true}}}}`)
	var notes []DirectionNote
	out := FilterSchemaDirection(in, SchemaDirectionRequest, &notes)
	props := out["properties"].(map[string]interface{})
	list := props["list"].(map[string]interface{})
	assert.NotContains(t, list, "items")
	m := props["m"].(map[string]interface{})
	assert.NotContains(t, m, "additionalProperties")
	require.Len(t, notes, 2)
}

// --- Combinator members ---

func TestDirectionFilter_RequestDropsAllOfMemberField(t *testing.T) {
	in := mustParse(t, `{"allOf":[{"type":"object","properties":{"id":{"type":"string","readOnly":true}}},{"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}]}`)
	var notes []DirectionNote
	out := FilterSchemaDirection(in, SchemaDirectionRequest, &notes)
	allOf := out["allOf"].([]interface{})
	require.Len(t, allOf, 2)
	first := allOf[0].(map[string]interface{})
	firstProps := first["properties"].(map[string]interface{})
	assert.NotContains(t, firstProps, "id")
	second := allOf[1].(map[string]interface{})
	assert.Contains(t, second["properties"], "name")
	require.Len(t, notes, 1)
	assert.Equal(t, "/allOf/0/properties/id", notes[0].Path)
}

func TestDirectionFilter_FlaggedCombinatorMemberRemoved(t *testing.T) {
	// An anyOf member flagged as a whole -> removed from the array (remaining members keep their positions).
	in := mustParse(t, `{"anyOf":[{"type":"string"},{"type":"object","readOnly":true},{"type":"integer"}]}`)
	var notes []DirectionNote
	out := FilterSchemaDirection(in, SchemaDirectionRequest, &notes)
	anyOf := out["anyOf"].([]interface{})
	require.Len(t, anyOf, 2)
	assert.Equal(t, `{"type":"string"}`, jsonOf(t, anyOf[0]))
	assert.Equal(t, `{"type":"integer"}`, jsonOf(t, anyOf[1]))
	require.Len(t, notes, 1)
	assert.Equal(t, "/anyOf/1", notes[0].Path)
}

// --- Conditional schemas and tuples: recursed but members never removed (SUI-009 ruled degraded) ---

func TestDirectionFilter_ConditionalMembersRecursedNeverDropped(t *testing.T) {
	in := mustParse(t, `{"type":"object","properties":{"x":{"type":"string","readOnly":true}},"if":{"type":"object","readOnly":true,"properties":{"y":{"type":"string"}}},"then":{"properties":{"z":{"type":"string","readOnly":true}}}}`)
	var notes []DirectionNote
	out := FilterSchemaDirection(in, SchemaDirectionRequest, &notes)
	// The if branch flagged itself -> kept (removal would change conditional semantics), but its inner fields are still filtered.
	cond := out["if"].(map[string]interface{})
	assert.Contains(t, cond, "readOnly", "flagged conditional branch is kept")
	assert.Contains(t, cond, "properties")
	thenProps := out["then"].(map[string]interface{})["properties"].(map[string]interface{})
	assert.NotContains(t, thenProps, "z", "fields inside branches are still filtered")
	// Only z inside then and top-level x produce notes; the if branch itself produces no note.
	paths := []string{}
	for _, note := range notes {
		paths = append(paths, note.Path)
	}
	assert.ElementsMatch(t, []string{"/properties/x", "/then/properties/z"}, paths)
}

func TestDirectionFilter_TupleMembersRecursedNeverDropped(t *testing.T) {
	// draft-07 tuple (items array): member schema positions unchanged, inner fields still filtered.
	in := mustParse(t, `{"type":"array","items":[{"type":"object","properties":{"id":{"type":"string","readOnly":true}}},{"type":"object","readOnly":true}]}`)
	var notes []DirectionNote
	out := FilterSchemaDirection(in, SchemaDirectionRequest, &notes)
	items := out["items"].([]interface{})
	require.Len(t, items, 2, "tuple members are never removed")
	firstProps := items[0].(map[string]interface{})["properties"].(map[string]interface{})
	assert.NotContains(t, firstProps, "id")
	second := items[1].(map[string]interface{})
	assert.Contains(t, second, "readOnly", "flagged tuple member is kept")
}

// --- Direction-matched flags survive ---

func TestDirectionFilter_MatchingFlagSurvives(t *testing.T) {
	// Request side keeps writeOnly flags (response side keeps readOnly), so direction info stays readable.
	in := mustParse(t, `{"type":"object","properties":{"secret":{"type":"string","writeOnly":true},"id":{"type":"string","readOnly":true}}}`)
	var notes []DirectionNote
	out := FilterSchemaDirection(in, SchemaDirectionRequest, &notes)
	props := out["properties"].(map[string]interface{})
	assert.Equal(t, true, props["secret"].(map[string]interface{})["writeOnly"])
	assert.NotContains(t, props, "id")
	require.Len(t, notes, 1)
}

// --- Root-level flag -> the whole schema belongs to the other side ---

func TestDirectionFilter_FlaggedRootDroppedEntirely(t *testing.T) {
	in := mustParse(t, `{"type":"object","readOnly":true,"properties":{"id":{"type":"string"}}}`)
	var notes []DirectionNote
	out := FilterSchemaDirection(in, SchemaDirectionRequest, &notes)
	assert.Nil(t, out)
	require.Len(t, notes, 1)
	assert.Equal(t, "", notes[0].Path)
}

// --- $defs untouched (unused material after SUI-008 inlining, not a rendered schema) ---

func TestDirectionFilter_DefsUntouched(t *testing.T) {
	in := mustParse(t, `{"type":"object","properties":{"id":{"type":"string"}},"$defs":{"Meta":{"type":"object","properties":{"id":{"type":"string","readOnly":true}}}}}`)
	var notes []DirectionNote
	out := FilterSchemaDirection(in, SchemaDirectionRequest, &notes)
	defs := out["$defs"].(map[string]interface{})
	metaProps := defs["Meta"].(map[string]interface{})["properties"].(map[string]interface{})
	assert.Contains(t, metaProps, "id", "$defs entries must not be filtered")
	assert.Empty(t, notes)
}

// --- required shrink edge cases ---

func TestDirectionFilter_EmptyRequiredRemoved(t *testing.T) {
	// required shrunk to empty -> key removed (an empty required is an invalid schema).
	in := mustParse(t, `{"type":"object","properties":{"id":{"type":"string","readOnly":true}},"required":["id"]}`)
	out := FilterSchemaDirection(in, SchemaDirectionRequest, nil)
	assert.NotContains(t, out, "required")
	assert.Contains(t, out, "properties")
}

func TestDirectionFilter_RequiredUntouchedWhenNothingDropped(t *testing.T) {
	// Nothing dropped -> required as-is (even pre-existing dangling keys are untouched, byte-stable).
	in := mustParse(t, `{"type":"object","properties":{"a":{"type":"string"}},"required":["a","ghost"]}`)
	var notes []DirectionNote
	out := FilterSchemaDirection(in, SchemaDirectionRequest, &notes)
	assert.Equal(t, `["a","ghost"]`, jsonOf(t, out["required"]))
	assert.Empty(t, notes)
}

// --- Byte-stable without direction keywords (SUI-004 fidelity extension) ---

func TestDirectionFilter_NoFlagsByteStable(t *testing.T) {
	text := `{"type":"object","properties":{"id":{"type":"string"},"count":{"type":"integer","minimum":0}},"required":["id"]}`
	in := mustParse(t, text)
	out := FilterSchemaDirection(in, SchemaDirectionRequest, nil)
	assert.Equal(t, jsonOf(t, in), jsonOf(t, out))
}

func TestDirectionFilter_NilSchema(t *testing.T) {
	assert.Nil(t, FilterSchemaDirection(nil, SchemaDirectionRequest, nil))
}

// --- Input is not mutated ---

func TestDirectionFilter_DoesNotMutateInput(t *testing.T) {
	in := mustParse(t, `{"type":"object","properties":{"user":{"type":"object","properties":{"id":{"type":"string","readOnly":true}},"required":["id"]}},"required":["user"]}`)
	before := jsonOf(t, in)
	FilterSchemaDirection(in, SchemaDirectionRequest, nil)
	assert.Equal(t, before, jsonOf(t, in), "input schema must not be mutated")
}

// --- Diagnostic mapping and determinism ---

func TestDirectionNoteDiagnosticCode_Mapping(t *testing.T) {
	assert.Equal(t, DiagSchemaReadonlyDropped, DirectionNoteDiagnosticCode("readOnly"))
	assert.Equal(t, DiagSchemaWriteonlyDropped, DirectionNoteDiagnosticCode("writeOnly"))
}

func TestDirectionNotesToDiagnostics_SortedAndShaped(t *testing.T) {
	notes := []DirectionNote{
		{Path: "/properties/z", Keyword: "readOnly", Message: "m2"},
		{Path: "/properties/a", Keyword: "writeOnly", Message: "m1"},
		{Path: "/properties/a", Keyword: "readOnly", Message: "m3"},
	}
	diags := DirectionNotesToDiagnostics(notes)
	require.Len(t, diags, 3)
	// Sort order: (path, keyword) — a/readOnly, a/writeOnly, z/readOnly.
	assert.Equal(t, DiagSchemaReadonlyDropped, diags[0].Code)
	assert.Equal(t, "/properties/a", diags[0].Field)
	assert.Equal(t, DiagSchemaWriteonlyDropped, diags[1].Code)
	assert.Equal(t, "/properties/a", diags[1].Field)
	assert.Equal(t, DiagSchemaReadonlyDropped, diags[2].Code)
	assert.Equal(t, "/properties/z", diags[2].Field)
	for _, diag := range diags {
		assert.Equal(t, SeverityWarning, diag.Severity)
	}
}

func TestDirectionFilter_NotesDeterministicAcrossIterations(t *testing.T) {
	// properties iteration order is nondeterministic; filtering the same document 30 times must
	// yield an identical diagnostic sequence every time (SUI-007 determinism extended to direction diagnostics).
	text := `{"type":"object","properties":{"b":{"type":"string","readOnly":true},"a":{"type":"object","properties":{"x":{"type":"string","readOnly":true},"y":{"type":"string","readOnly":true}},"required":["x","y"]},"c":{"type":"string","writeOnly":true}},"required":["a","b"]}`
	first := ""
	for i := 0; i < 30; i++ {
		var notes []DirectionNote
		FilterSchemaDirection(mustParse(t, text), SchemaDirectionRequest, &notes)
		diags := DirectionNotesToDiagnostics(notes)
		encoded := jsonOf(t, diags)
		if first == "" {
			first = encoded
		}
		assert.Equal(t, first, encoded, "iteration %d must produce identical diagnostics", i)
	}
}
