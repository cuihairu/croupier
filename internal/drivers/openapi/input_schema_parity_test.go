package openapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Batch D parity set (capability matrix #3 acceptance): derive inputSchema from the same spec with both implementations,
// aligned per operation with JSONEq. Every difference must be adjudicated manually: old right/new wrong -> fix the new implementation,
// old wrong/new right -> record as a fix and move into expectedDiffs (with rationale). Risk gate: if the parity diff
// rate >5% or any item cannot be adjudicated, stop the batch (decision rule, see matrix doc).
//
// Old implementation = extractInputSchema (map traversal, compatibility fallback); new implementation =
// kinRequestContracts (kin-openapi parsing layer, primary path).

func deriveInputSchemasOld(doc string) map[string]string {
	var root map[string]interface{}
	_ = json.Unmarshal([]byte(doc), &root)
	paths, _ := root["paths"].(map[string]interface{})
	out := map[string]string{}
	for path, pathItem := range paths {
		pathObj, ok := pathItem.(map[string]interface{})
		if !ok {
			continue
		}
		for httpMethod, methodItem := range pathObj {
			httpMethod = strings.ToUpper(httpMethod)
			if httpMethod == "PARAMETERS" || httpMethod == "$REF" {
				continue
			}
			methodObj, ok := methodItem.(map[string]interface{})
			if !ok {
				continue
			}
			name, _ := methodObj["operationId"].(string)
			if name == "" {
				name = pathToMethodName(path, httpMethod)
			}
			out[name] = extractInputSchema(methodObj, root)
		}
	}
	return out
}

func deriveInputSchemasKin(doc string) map[string]string {
	p := NewProvider()
	if err := p.parseOpenAPISpec([]byte(doc)); err != nil || kinRequestContracts([]byte(doc)) == nil {
		return nil
	}
	out := make(map[string]string)
	for name, method := range p.methodMap {
		out[name] = method.InputSchema
	}
	return out
}

type parityDoc struct {
	name string
	doc  string
	// kinNil expects kinRequestContracts to return nil (covered by old-path fallback, no per-op parity)
	kinNil bool
}

func parityCorpus() []parityDoc {
	return []parityDoc{
		// ---- existing fixtures (from input_schema_test.go) ----
		{"params+inline-body-merge", `{
		  "openapi": "3.0.3",
		  "paths": {"/players/{id}": {"put": {
		    "operationId": "player.update",
		    "parameters": [
		      {"name": "id", "in": "path", "required": true,
		       "schema": {"type": "string"}, "description": "player id"},
		      {"name": "dry_run", "in": "query", "schema": {"type": "boolean"}}
		    ],
		    "requestBody": {"required": true, "content": {"application/json": {"schema": {"type": "object",
		      "properties": {"name": {"type": "string"}, "level": {"type": "integer"}},
		      "required": ["name"]}}}}
		  }}}
		}`, false},
		{"ref-body-merge", `{
		  "openapi": "3.0.3",
		  "components": {
		    "schemas": {"PlayerInput": {
		      "type": "object",
		      "properties": {"name": {"type": "string"}},
		      "required": ["name"]
		    }}
		  },
		  "paths": {"/players": {"post": {
		    "operationId": "player.create",
		    "requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/PlayerInput"}}}}
		  }}}}
		`, false},
		{"cyclic-ref", `{
		  "openapi": "3.0.3",
		  "components": {"schemas": {"Node": {
		    "type": "object",
		    "properties": {"child": {"$ref": "#/components/schemas/Node"}}
		  }}},
		  "paths": {"/nodes": {"post": {
		    "operationId": "node.create",
		    "requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Node"}}}}
		  }}}}
		`, false},
		{"non-object-body", `{
		  "openapi": "3.0.3",
		  "paths": {"/batch": {"post": {
		    "operationId": "batch.import",
		    "requestBody": {"content": {"application/json": {"schema": {
		      "type": "array", "items": {"type": "string"}
		    }}}}
		  }}}}
		`, false},
		{"no-input", `{
		  "openapi": "3.0.3",
		  "paths": {"/players": {"get": {"operationId": "player.list"}}}
		}`, false},
		// Dangling/external $ref: kin loader refuses -> kinNil, falls back to old path (behavior preserved means parity passes).
		{"dangling-and-external-refs", `{
		  "openapi": "3.0.3",
		  "paths": {"/x": {"post": {
		    "operationId": "x.create",
		    "parameters": [
		      {"name": "a", "in": "query", "schema": {"$ref": "#/components/schemas/Missing"}},
		      {"name": "b", "in": "query", "schema": {"$ref": "https://example.com/other.json#/schemas/B"}}
		    ]
		  }}}}
		`, true},
		// ---- corner cases (OpenAPI edges named in the matrix) ----
		{"allof-body", `{
		  "openapi": "3.0.3",
		  "paths": {"/compose": {"post": {
		    "operationId": "compose.create",
		    "requestBody": {"content": {"application/json": {"schema": {"allOf": [
		      {"type": "object", "properties": {"a": {"type": "string"}}, "required": ["a"]},
		      {"type": "object", "properties": {"b": {"type": "integer"}}}
		    ]}}}}
		  }}}}
		`, false},
		{"nullable-and-vendor-ext", `{
		  "openapi": "3.0.3",
		  "components": {"schemas": {"Name": {
		    "type": "string", "nullable": true, "x-vendor-note": "kept"
		  }}},
		  "paths": {"/n": {"post": {
		    "operationId": "n.create",
		    "parameters": [{"name": "name", "in": "query", "schema": {"$ref": "#/components/schemas/Name"}}]
		  }}}}
		`, false},
		{"param-without-schema-defaults-string", `{
		  "openapi": "3.0.3",
		  "paths": {"/s": {"get": {
		    "operationId": "s.list",
		    "parameters": [
		      {"name": "q", "in": "query"},
		      {"name": "limit", "in": "query", "required": true}
		    ]
		  }}}}
		`, false},
		{"header-cookie-params-required", `{
		  "openapi": "3.0.3",
		  "paths": {"/h": {"get": {
		    "operationId": "h.call",
		    "parameters": [
		      {"name": "X-Trace", "in": "header", "schema": {"type": "string"}},
		      {"name": "session", "in": "cookie", "required": true, "schema": {"type": "string", "format": "uuid"}},
		      {"name": "ver", "in": "path", "required": true, "schema": {"type": "integer", "enum": [1, 2]}}
		    ]
		  }}}}
		`, false},
		{"body-props-enum-format-default-desc", `{
		  "openapi": "3.0.3",
		  "paths": {"/e": {"post": {
		    "operationId": "e.create",
		    "requestBody": {"content": {"application/json": {"schema": {"type": "object",
		      "properties": {
		        "kind": {"type": "string", "enum": ["pvp", "pve"], "default": "pve", "description": "battle kind"},
		        "ratio": {"type": "number", "format": "double", "minimum": 0, "maximum": 1}
		      },
		      "required": ["kind"]}}}}
		  }}}}
		`, false},
		{"no-operationid-name-derived", `{
		  "openapi": "3.0.3",
		  "paths": {"/things/{tid}": {"delete": {
		    "parameters": [{"name": "tid", "in": "path", "required": true, "schema": {"type": "string"}}]
		  }}}}
		`, false},
		{"nested-property-ref", `{
		  "openapi": "3.0.3",
		  "components": {"schemas": {"Item": {"type": "object", "properties": {"sku": {"type": "string"}}}}},
		  "paths": {"/cart": {"post": {
		    "operationId": "cart.add",
		    "requestBody": {"content": {"application/json": {"schema": {"type": "object",
		      "properties": {"item": {"$ref": "#/components/schemas/Item"}}, "required": ["item"]}}}}
		  }}}}
		`, false},
		{"openapi31-type-array", `{
		  "openapi": "3.1.0",
		  "paths": {"/t": {"post": {
		    "operationId": "t.create",
		    "requestBody": {"content": {"application/json": {"schema": {"type": "object",
		      "properties": {"maybe": {"type": ["string", "null"]}}}}}}
		  }}}}
		`, false},
		// Swagger 2.0: kin refuses -> old map traversal path (openapiSpec shape compatibility boundary).
		{"swagger20-falls-back", `{
		  "swagger": "2.0",
		  "info": {"version": "1.0.0"},
		  "paths": {"/legacy": {"get": {
		    "operationId": "legacy.list",
		    "parameters": [{"name": "q", "in": "query", "type": "string"}],
		    "responses": {"200": {"description": "ok"}}
		  }}}
		}`, true},
	}
}

func TestInputSchemaParity_KinMatchesLegacy(t *testing.T) {
	var diffs []string
	for _, tc := range parityCorpus() {
		newSchemas := deriveInputSchemasKin(tc.doc)
		if tc.kinNil {
			require.Nil(t, newSchemas, "%s: expected kin loader rejection (fallback covers)", tc.name)
			continue
		}
		require.NotNil(t, newSchemas, "%s: kin must parse this corpus doc", tc.name)
		oldSchemas := deriveInputSchemasOld(tc.doc)
		require.Len(t, newSchemas, len(oldSchemas),
			"%s: operation count mismatch old=%d new=%d", tc.name, len(oldSchemas), len(newSchemas))
		for name, oldSchema := range oldSchemas {
			newSchema, ok := newSchemas[name]
			if !ok {
				diffs = append(diffs, fmt.Sprintf("%s/%s: operation missing in kin result", tc.name, name))
				continue
			}
			switch tc.name {
			case "non-object-body", "allof-body":
				// These already used a body wrapper. A grouped envelope now rejects
				// undeclared top-level fields to prevent ambiguous placement.
				oldSchema = strings.Replace(oldSchema, "{", `{"additionalProperties":false,`, 1)
			}
			if !jsonEqual(oldSchema, newSchema) {
				diffs = append(diffs, fmt.Sprintf("%s/%s:\n  old: %s\n  new: %s", tc.name, name, oldSchema, newSchema))
			}
		}
	}
	// Decision gate: this must be empty. Any remaining diff means parity has not converged; diff rate >5% stops the batch.
	require.Empty(t, diffs, "对拍未收敛（逐条裁定后修新实现或记录为修复）:\n%s", strings.Join(diffs, "\n---\n"))
}

// jsonEqual compares semantic equivalence (both sides map-encoded, key order irrelevant; numeric string forms after json.Number
// decoding must match, so 5 and 5.0 are not treated as equivalent).
func jsonEqual(a, b string) bool {
	var av, bv interface{}
	decA := json.NewDecoder(strings.NewReader(a))
	decA.UseNumber()
	decB := json.NewDecoder(strings.NewReader(b))
	decB.UseNumber()
	if err := decA.Decode(&av); err != nil {
		return false
	}
	if err := decB.Decode(&bv); err != nil {
		return false
	}
	return jsonNumbersEqual(av, bv)
}

func jsonNumbersEqual(a, b interface{}) bool {
	switch at := a.(type) {
	case map[string]interface{}:
		bt, ok := b.(map[string]interface{})
		if !ok || len(at) != len(bt) {
			return false
		}
		for k, av := range at {
			bv, ok := bt[k]
			if !ok || !jsonNumbersEqual(av, bv) {
				return false
			}
		}
		return true
	case []interface{}:
		bt, ok := b.([]interface{})
		if !ok || len(at) != len(bt) {
			return false
		}
		for i := range at {
			if !jsonNumbersEqual(at[i], bt[i]) {
				return false
			}
		}
		return true
	case json.Number:
		bn, ok := b.(json.Number)
		return ok && bn.String() == at.String()
	default:
		return a == b
	}
}

// FallbackGuard: kinNil corpus must still yield InputSchema through the full parseOpenAPISpec chain
// (old-path fallback must not drop functions).
func TestInputSchemaParity_FallbackStillDerives(t *testing.T) {
	for _, tc := range parityCorpus() {
		if !tc.kinNil {
			continue
		}
		p := NewProvider()
		require.NoError(t, p.parseOpenAPISpec([]byte(tc.doc)), tc.name)
		methods := p.methodMap
		require.NotEmpty(t, methods, "%s: fallback must keep methods registered", tc.name)
		for name, m := range methods {
			require.NotEmpty(t, m.InputSchema, "%s/%s: fallback InputSchema must be non-empty", tc.name, name)
		}
	}
}
