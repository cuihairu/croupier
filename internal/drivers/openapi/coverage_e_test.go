package openapi

// Coverage targets (group E): shape branches in input_schema.go - parameter projection (unnamed/non-object/
// no schema/deprecated flag), missing requestBody shape chain, $ref pointers crossing into non-object
// nodes mid-path, and required deduplication. Pure table-driven functions: all inputs come from
// json.Unmarshal's map[string]interface{} shape (same as real parseOpenAPISpec data).

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Four parameter projection shapes through extractInputSchema (which calls extractParameterSchemas):
// unnamed parameters skipped entirely (no empty-key property); non-object parameters skipped; parameters
// without schema default to string; deprecated flag passed through into the property.
func TestCoverageE_ExtractInputSchemaParameterShapes(t *testing.T) {
	methodObj := map[string]interface{}{
		"parameters": []interface{}{
			// No name: skipped entirely even with a schema (getParamValue cannot read unnamed parameters).
			map[string]interface{}{"schema": map[string]interface{}{"type": "integer"}},
			// Non-object entry: skipped so the whole extraction chain does not fail.
			"not-a-map",
			// No schema: property defaults to string.
			map[string]interface{}{"name": "limit"},
			// Deprecated flag passed through.
			map[string]interface{}{
				"name":       "legacyOp",
				"deprecated": true,
				"schema":     map[string]interface{}{"type": "string"},
			},
		},
	}
	out := extractInputSchema(methodObj, map[string]interface{}{})
	assert.JSONEq(t, `{
		"type": "object",
		"properties": {
			"limit": {"type": "string"},
			"legacyOp": {"type": "string", "deprecated": true}
		}
	}`, out)
}

// Directly assert the non-object parameter branch of extractParameterSchemas (also checks required passthrough).
func TestCoverageE_ExtractParameterSchemasSkipsNonObjectEntries(t *testing.T) {
	methodObj := map[string]interface{}{
		"parameters": []interface{}{
			"bogus",
			map[string]interface{}{"name": "page", "required": true},
		},
	}
	params := extractParameterSchemas(methodObj, map[string]interface{}{}, nil)
	assert.Len(t, params, 1)
	assert.Equal(t, "page", params[0].name)
	assert.True(t, params[0].required)
	assert.Equal(t, map[string]interface{}{"type": "string"}, params[0].schema)
}

// Missing requestBody shape chain: non-object requestBody / non-object content /
// non-object application/json / non-object schema / only other content-type --
// all return (nil, false, ""), degrading the operation to parameter-only input.
func TestCoverageE_ExtractJSONBodySchemaNegativeShapes(t *testing.T) {
	root := map[string]interface{}{}
	cases := []map[string]interface{}{
		{"requestBody": "not-a-map"},
		{"requestBody": map[string]interface{}{"content": "not-a-map"}},
		{"requestBody": map[string]interface{}{"content": map[string]interface{}{"application/json": "not-a-map"}}},
		{"requestBody": map[string]interface{}{"content": map[string]interface{}{"application/json": map[string]interface{}{"schema": "not-a-map"}}}},
		{"requestBody": map[string]interface{}{"content": map[string]interface{}{"text/plain": map[string]interface{}{}}}},
	}
	for i, methodObj := range cases {
		res, ok, _ := extractJSONBodySchema(methodObj, root, nil)
		assert.False(t, ok, "case %d", i)
		assert.Nil(t, res, "case %d", i)
	}
}

// resolveRefPointer: a pointer crossing into a non-object node mid-path (#/a/b/c where b is a string scalar)
// collapses to an empty object schema -- a dangling ref does not break the extraction chain.
func TestCoverageE_ResolveRefPointerThroughNonMapNode(t *testing.T) {
	root := map[string]interface{}{
		"a": map[string]interface{}{"b": "scalar"},
	}
	var issues []refIssue
	res := resolveRefPointer("#/a/b/c", root, 0, &issues)
	assert.Equal(t, map[string]interface{}{"type": "object"}, res)
}

// Post-resolution non-object branch of extractJSONBodySchema: the schema itself is an object, but $ref
// points to a scalar node in the document -- resolveRefPointer keeps deep-parsing the resolved result and
// returns the scalar as-is, so the type assertion fails -> (nil, false, "").
func TestCoverageE_ExtractJSONBodySchemaRefToScalarNode(t *testing.T) {
	root := map[string]interface{}{
		"info": map[string]interface{}{"title": "scalar"},
	}
	methodObj := map[string]interface{}{
		"requestBody": map[string]interface{}{
			"content": map[string]interface{}{
				"application/json": map[string]interface{}{
					"schema": map[string]interface{}{"$ref": "#/info/title"},
				},
			},
		},
	}
	res, ok, _ := extractJSONBodySchema(methodObj, root, nil)
	assert.False(t, ok)
	assert.Nil(t, res)
}

// appendUniqueString: duplicate values are not appended -- dedup semantics when merging parameter and body required lists.
func TestCoverageE_AppendUniqueStringDeduplicates(t *testing.T) {
	assert.Equal(t, []string{"id"}, appendUniqueString([]string{"id"}, "id"))
	assert.Equal(t, []string{"id", "name"}, appendUniqueString([]string{"id"}, "name"))
	assert.Equal(t, []string{"id"}, appendUniqueString([]string{}, "id"))
}
