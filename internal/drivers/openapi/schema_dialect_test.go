package openapi

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/platform/provider"
	"github.com/cuihairu/croupier/internal/validation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SUI-009 acceptance (driver layer): 3.0 `nullable` and 3.1 `type: [T, "null"]`
// fold to the same `type: [T, "null"]` after contract normalization ("null" last);
// conditional schemas / tuples / multi-type unions record capability diagnostics;
// the frontend (web/src/utils/schemaDialect.ts) matches spec.ClassifySchemaSupport.

const dialect30Doc = `{
  "openapi": "3.0.3",
  "info": {"title": "dialect", "version": "1.0.0"},
  "paths": {
    "/items": {"post": {"operationId": "item.create",
      "parameters": [
        {"name": "note", "in": "query", "schema": {"type": "string", "nullable": true}}
      ],
      "requestBody": {"required": true, "content": {"application/json": {"schema": {
        "type": "object",
        "properties": {
          "label": {"type": "string", "nullable": true},
          "count": {"type": "integer", "nullable": true},
          "tags": {"type": "array", "items": {"type": "string", "nullable": true}, "nullable": true}
        },
        "required": ["label"]
      }}}},
      "responses": {"200": {"description": "ok"}}
    }}
  }
}`

const dialect31Doc = `{
  "openapi": "3.1.0",
  "info": {"title": "dialect", "version": "1.0.0"},
  "paths": {
    "/items": {"post": {"operationId": "item.create",
      "parameters": [
        {"name": "note", "in": "query", "schema": {"type": ["string", "null"]}}
      ],
      "requestBody": {"required": true, "content": {"application/json": {"schema": {
        "type": "object",
        "properties": {
          "label": {"type": ["string", "null"]},
          "count": {"type": ["null", "integer"]},
          "tags": {"type": ["array", "null"], "items": {"type": ["string", "null"]}}
        },
        "required": ["label"]
      }}}},
      "responses": {"200": {"description": "ok"}}
    }}
  }
}`

// dialectDegradedDoc: conditional schema + 3.1 tuple (prefixItems) + multi-type union.
const dialectDegradedDoc = `{
  "openapi": "3.1.0",
  "info": {"title": "dialect", "version": "1.0.0"},
  "paths": {
    "/items": {"post": {"operationId": "item.create",
      "requestBody": {"content": {"application/json": {"schema": {
        "type": "object",
        "properties": {
          "mode": {"type": ["string", "integer"]},
          "pair": {"type": "array", "prefixItems": [{"type": "string"}, {"type": "integer"}]},
          "choice": {"type": "object", "properties": {"x": {"type": "string"}},
            "if": {"properties": {"x": {"const": "a"}}}, "then": {"required": ["x"]}}
        }
      }}}},
      "responses": {"200": {"description": "ok"}}
    }}
  }
}`

// dialectTupleDoc: draft-07 tuple (items is an array) - kin rejects it, production falls back to map.
const dialectTupleDoc = `{
  "openapi": "3.0.3",
  "info": {"title": "dialect", "version": "1.0.0"},
  "paths": {
    "/items": {"post": {"operationId": "item.create",
      "requestBody": {"content": {"application/json": {"schema": {
        "type": "object",
        "properties": {
          "pair": {"type": "array", "items": [{"type": "string"}, {"type": "integer"}]},
          "note": {"type": "string", "nullable": true}
        }
      }}}},
      "responses": {"200": {"description": "ok"}}
    }}
  }
}`

// dialectOutputDoc: 3.0 response nullable fields - output schema must be normalized by the same machine as input.
const dialectOutputDoc = `{
  "openapi": "3.0.3",
  "info": {"title": "dialect", "version": "1.0.0"},
  "paths": {
    "/items": {"get": {"operationId": "item.read",
      "responses": {"200": {"description": "ok", "content": {"application/json": {"schema": {
        "type": "object",
        "properties": {
          "label": {"type": "string", "nullable": true},
          "tags": {"type": "array", "items": {"type": "string", "nullable": true}}
        },
        "required": ["label"]
      }}}}}
    }}
  }
}`

func dialectRoot(t *testing.T, doc string) map[string]any {
	t.Helper()
	var root map[string]any
	require.NoError(t, json.Unmarshal([]byte(doc), &root))
	return root
}

func dialectMethodObj(t *testing.T, doc string, method string) map[string]any {
	t.Helper()
	root := dialectRoot(t, doc)
	paths := root["paths"].(map[string]any)
	pathItem := paths["/items"].(map[string]any)
	return pathItem[method].(map[string]any)
}

func dialectProjection(t *testing.T, doc string) InputProjection {
	t.Helper()
	root := dialectRoot(t, doc)
	requests := kinRequestContracts([]byte(doc))
	require.NotNil(t, requests, "the kin front-end must accept this document")
	request, ok := requests[requestOperation{path: "/items", method: "POST"}]
	require.True(t, ok, "the operation must carry an extracted contract")
	return ProjectInput("item.create", request, root)
}

func dialectProjectedProps(t *testing.T, projection InputProjection) map[string]any {
	t.Helper()
	var schema map[string]any
	require.NoError(t, json.Unmarshal([]byte(projection.Schema), &schema))
	return schema["properties"].(map[string]any)
}

func TestDialect30_NullableFolded(t *testing.T) {
	projection := dialectProjection(t, dialect30Doc)
	assert.Empty(t, projection.Diagnostics, "nullable single types are form-ready")
	props := dialectProjectedProps(t, projection)
	assert.Equal(t, `{"type":["string","null"]}`, mustJSON(t, props["note"]))
	assert.Equal(t, `{"type":["string","null"]}`, mustJSON(t, props["label"]))
	assert.Equal(t, `{"type":["integer","null"]}`, mustJSON(t, props["count"]))
	assert.Equal(t, `{"items":{"type":["string","null"]},"type":["array","null"]}`, mustJSON(t, props["tags"]))
	assert.False(t, projection.Grouped)
}

func TestDialect31_UnionNormalized(t *testing.T) {
	projection := dialectProjection(t, dialect31Doc)
	assert.Empty(t, projection.Diagnostics)
	props := dialectProjectedProps(t, projection)
	assert.Equal(t, `{"type":["string","null"]}`, mustJSON(t, props["note"]))
	// "null" moved to the last position
	assert.Equal(t, `{"type":["integer","null"]}`, mustJSON(t, props["count"]))
	assert.Equal(t, `{"items":{"type":["string","null"]},"type":["array","null"]}`, mustJSON(t, props["tags"]))
}

func TestDialect30And31_SameCanonicalForm(t *testing.T) {
	// 3.0 nullable and 3.1 union types describe the same semantics -> byte-identical after normalization.
	assert.Equal(t, dialectProjection(t, dialect30Doc).Schema, dialectProjection(t, dialect31Doc).Schema)
}

func TestDialect_ProductionByteStable(t *testing.T) {
	// Repeated projections of the same document must produce a byte-stable schema (re-import idempotent).
	first := dialectProjection(t, dialect31Doc).Schema
	for i := 0; i < 5; i++ {
		assert.Equal(t, first, dialectProjection(t, dialect31Doc).Schema)
	}
}

func TestDialect_DegradedKeywordsDiagnosed(t *testing.T) {
	projection := dialectProjection(t, dialectDegradedDoc)
	require.NotEmpty(t, projection.Diagnostics)
	paths := map[string]bool{}
	for _, diagnostic := range projection.Diagnostics {
		assert.Equal(t, spec.DiagSchemaDialectKeyword, diagnostic.Code, diagnostic.Field)
		assert.Equal(t, spec.SeverityWarning, diagnostic.Severity)
		assert.Equal(t, "item.create", diagnostic.FunctionID)
		paths[diagnostic.Field] = true
	}
	assert.True(t, paths["/properties/mode"], "multi-type union must be noted")
	assert.True(t, paths["/properties/pair"], "3.1 tuple must be noted")
	assert.True(t, paths["/properties/choice"], "conditional schema must be noted")
	// capability diagnostics do not drop the slot: schema remains usable
	require.NotEmpty(t, projection.Schema)
}

// TestDialect_Draft07TupleUsesFallbackPath: draft-07 tuple - kin refuses it,
// production falls back to map; the fallback also normalizes dialects and records the tuple diagnostic.
func TestDialect_Draft07TupleUsesFallbackPath(t *testing.T) {
	require.Nil(t, kinRequestContracts([]byte(dialectTupleDoc)), "kin must refuse the tuple document")
	schema, diagnostics := extractInputSchemaWithIssues(dialectMethodObj(t, dialectTupleDoc, "post"), dialectRoot(t, dialectTupleDoc))
	var parsed map[string]any
	require.NoError(t, json.Unmarshal([]byte(schema), &parsed))
	props := parsed["properties"].(map[string]any)
	// tuple is kept as-is (only child schema types normalized), nullable fields fold into a type array
	assert.Contains(t, mustJSON(t, props["pair"]), `"items":[`)
	assert.Equal(t, `{"type":["string","null"]}`, mustJSON(t, props["note"]))
	require.Len(t, diagnostics, 1)
	assert.Equal(t, spec.DiagSchemaDialectKeyword, diagnostics[0].Code)
	assert.Equal(t, "/properties/pair", diagnostics[0].Field)
	assert.Contains(t, diagnostics[0].Message, "tuple")
}

// TestDialect_OutputSchemaNormalized: response schema normalized by the same
// machine as input; the Draft 7 validator accepts explicit null, rejects missing.
func TestDialect_OutputSchemaNormalized(t *testing.T) {
	schema := extractOutputSchema(dialectMethodObj(t, dialectOutputDoc, "get"), dialectRoot(t, dialectOutputDoc))
	require.NotEmpty(t, schema)
	var parsed map[string]any
	require.NoError(t, json.Unmarshal([]byte(schema), &parsed))
	props := parsed["properties"].(map[string]any)
	assert.Equal(t, `{"type":["string","null"]}`, mustJSON(t, props["label"]))
	assert.Contains(t, mustJSON(t, props["tags"]), `"items":{"type":["string","null"]}`)
	assert.NotContains(t, schema, "nullable", "the raw 3.0 keyword must not survive")
	require.Error(t, validation.ValidateJSONRaw(json.RawMessage(schema), []byte(`{"q":"x"}`)),
		"missing required label must be rejected")
	require.NoError(t, validation.ValidateJSONRaw(json.RawMessage(schema), []byte(`{"label":null}`)),
		"explicit null must be accepted by the normalized schema")
	require.Error(t, validation.ValidateJSONRaw(json.RawMessage(schema), []byte(`{"label":"ok","tags":null}`)),
		"a non-nullable array must still reject null")
}

// TestDialect_FallbackDiscoveryRecordsDialectDiagnostic: map fallback carries
// dialect diagnostics into method details via the provider discovery chain.
func TestDialect_FallbackDiscoveryRecordsDialectDiagnostic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tuple.json")
	require.NoError(t, os.WriteFile(path, []byte(dialectTupleDoc), 0o644))
	p := NewProvider()
	require.NoError(t, p.Init(context.Background(), provider.ProviderConfig{
		Enabled: true,
		Type:    "openapi",
		Config:  map[string]any{"openapiSpec": path},
	}))
	method, ok := p.GetMethodDetails()["item.create"]
	require.True(t, ok)
	found := false
	for _, diagnostic := range method.Diagnostics {
		if diagnostic.Code == spec.DiagSchemaDialectKeyword {
			assert.Equal(t, "item.create", diagnostic.FunctionID)
			found = true
		}
	}
	assert.True(t, found, "fallback discovery must record the dialect diagnostic")
}
