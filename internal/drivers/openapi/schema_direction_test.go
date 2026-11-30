package openapi

import (
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SUI-010 acceptance (driver layer): readOnly/writeOnly field direction. Drop readOnly on requests and writeOnly
// on responses, shrinking required sets on both sides; the same rule covers plain, nested, and $ref-inlined fields
// (a standalone schema since SUI-008). Requests are cross-checked across kin and map front-ends (same schema),
// and responses via extractOutputSchema to confirm filtering -- consistent with the upload pipeline's
// openAPIResponseSchema.

// directionRequestDoc: readOnly fields sit in plain (internalId), nested
// (profile.ssn) and $ref-inlined (whole body is a UserUpdate reference) positions.
const directionRequestDoc = `{
  "openapi": "3.0.3",
  "info": {"title": "direction", "version": "1.0.0"},
  "paths": {
    "/users/{id}": {"post": {"operationId": "user.update",
      "parameters": [
        {"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}
      ],
      "requestBody": {"required": true, "content": {"application/json": {"schema": {
        "$ref": "#/components/schemas/UserUpdate"
      }}}},
      "responses": {"200": {"description": "ok"}}
    }}
  },
  "components": {"schemas": {"UserUpdate": {
    "type": "object",
    "required": ["name", "internalId", "profile"],
    "properties": {
      "name": {"type": "string"},
      "internalId": {"type": "string", "readOnly": true},
      "profile": {
        "type": "object",
        "required": ["displayName", "ssn"],
        "properties": {
          "displayName": {"type": "string"},
          "ssn": {"type": "string", "readOnly": true}
        }
      }
    }
  }}}
}`

func directionProjection(t *testing.T, doc string, apiPath, method, operationID string) InputProjection {
	t.Helper()
	var root map[string]any
	require.NoError(t, json.Unmarshal([]byte(doc), &root))
	requests := kinRequestContracts([]byte(doc))
	require.NotNil(t, requests, "the kin front-end must accept this document")
	request, ok := requests[requestOperation{path: apiPath, method: method}]
	require.True(t, ok, "the operation must carry an extracted contract")
	return ProjectInput(operationID, request, root)
}

func directionFlatProps(t *testing.T, projection InputProjection) (map[string]any, map[string]any) {
	t.Helper()
	var schema map[string]any
	require.NoError(t, json.Unmarshal([]byte(projection.Schema), &schema))
	props := schema["properties"].(map[string]any)
	required, _ := schema["required"].([]any)
	names := make(map[string]any, len(required))
	for _, name := range required {
		names[name.(string)] = true
	}
	return props, names
}

// TestDirection_RequestDropsReadOnlyAndShrinksRequired: readOnly fields are dropped at
// plain/nested/$ref-inlined positions, required sets shrink layer by layer, and drops are recorded as diagnostics.
func TestDirection_RequestDropsReadOnlyAndShrinksRequired(t *testing.T) {
	projection := directionProjection(t, directionRequestDoc, "/users/{id}", "POST", "user.update")
	props, required := directionFlatProps(t, projection)
	// Plain field: internalId (readOnly) dropped, name kept; required shrinks.
	assert.NotContains(t, props, "internalId")
	assert.Contains(t, props, "name")
	assert.Contains(t, props, "profile")
	assert.NotContains(t, required, "internalId")
	assert.Contains(t, required, "name")
	assert.Contains(t, required, "profile")
	// Nested field: profile.ssn (readOnly) dropped; profile itself stays and shrinks independently.
	profile := props["profile"].(map[string]any)
	profileProps := profile["properties"].(map[string]any)
	assert.NotContains(t, profileProps, "ssn")
	assert.Contains(t, profileProps, "displayName")
	assert.Equal(t, `["displayName"]`, mustJSON(t, profile["required"]))

	fields := map[string]bool{}
	for _, diagnostic := range projection.Diagnostics {
		if diagnostic.Code == spec.DiagSchemaReadonlyDropped {
			fields[diagnostic.Field] = true
			assert.Equal(t, spec.SeverityWarning, diagnostic.Severity)
			assert.Equal(t, "user.update", diagnostic.FunctionID)
		}
	}
	assert.True(t, fields["/properties/internalId"], "plain readOnly drop is diagnosed")
	assert.True(t, fields["/properties/profile/properties/ssn"], "nested readOnly drop is diagnosed")
}

// TestDirection_KinAndMapFrontendsDropTheSame: the kin front-end (ProjectInput) and map
// fallback (extractInputSchemaWithIssues) produce the same request schema for the same document.
func TestDirection_KinAndMapFrontendsDropTheSame(t *testing.T) {
	projection := directionProjection(t, directionRequestDoc, "/users/{id}", "POST", "user.update")
	root := dialectRoot(t, directionRequestDoc)
	var methodObj map[string]any
	paths := root["paths"].(map[string]any)
	pathItem := paths["/users/{id}"].(map[string]any)
	methodObj = pathItem["post"].(map[string]any)
	fallback, fallbackDiagnostics := extractInputSchemaWithIssues(methodObj, root)
	require.JSONEq(t, fallback, projection.Schema, "kin and map front-ends must drop the same readOnly fields")
	// The fallback side carries the direction diagnostics too.
	found := false
	for _, diagnostic := range fallbackDiagnostics {
		if diagnostic.Code == spec.DiagSchemaReadonlyDropped && diagnostic.Field == "/properties/internalId" {
			found = true
		}
	}
	assert.True(t, found, "the map fallback must record the readOnly drop")
}

// TestDirection_ResponseDropsWriteOnly: extractOutputSchema drops writeOnly fields from the
// response schema (plain + nested + $ref-inlined) and shrinks required sets.
func TestDirection_ResponseDropsWriteOnly(t *testing.T) {
	root := map[string]interface{}{
		"components": map[string]interface{}{
			"schemas": map[string]interface{}{
				"UserView": map[string]interface{}{
					"type":     "object",
					"required": []interface{}{"id", "secret", "profile"},
					"properties": map[string]interface{}{
						"id":     map[string]interface{}{"type": "integer"},
						"secret": map[string]interface{}{"type": "string", "writeOnly": true},
						"profile": map[string]interface{}{
							"type":     "object",
							"required": []interface{}{"displayName", "token"},
							"properties": map[string]interface{}{
								"displayName": map[string]interface{}{"type": "string"},
								"token":       map[string]interface{}{"type": "string", "writeOnly": true},
							},
						},
					},
				},
			},
		},
	}
	methodObj := map[string]interface{}{
		"responses": map[string]interface{}{
			"200": map[string]interface{}{
				"content": map[string]interface{}{
					"application/json": map[string]interface{}{
						"schema": map[string]interface{}{"$ref": "#/components/schemas/UserView"},
					},
				},
			},
		},
	}
	out := extractOutputSchema(methodObj, root)
	require.JSONEq(t,
		`{"type":"object","required":["id","profile"],"properties":{"id":{"type":"integer"},"profile":{"type":"object","required":["displayName"],"properties":{"displayName":{"type":"string"}}}}}`,
		out)
}

// TestDirection_ResponseWholeSchemaWriteOnlyDropped: the whole response schema is
// request-side (root writeOnly) -> no output schema to validate, extraction falls through to the next 2xx candidate.
func TestDirection_ResponseWholeSchemaWriteOnlyDropped(t *testing.T) {
	root := map[string]interface{}{
		"components": map[string]interface{}{
			"schemas": map[string]interface{}{
				"SecretOnly": map[string]interface{}{
					"type":       "object",
					"writeOnly":  true,
					"properties": map[string]interface{}{"secret": map[string]interface{}{"type": "string"}},
				},
			},
		},
	}
	methodObj := map[string]interface{}{
		"responses": map[string]interface{}{
			"200": map[string]interface{}{
				"content": map[string]interface{}{
					"application/json": map[string]interface{}{
						"schema": map[string]interface{}{"$ref": "#/components/schemas/SecretOnly"},
					},
				},
			},
			"204": map[string]interface{}{"description": "no content"},
		},
	}
	// The whole 200 schema is dropped -> try 204 (no schema) -> empty string (skip validation).
	assert.Empty(t, extractOutputSchema(methodObj, root))
}

// TestDirection_RequestNoReadOnlyNoDiagnostics: a request contract with no readOnly fields
// produces no direction diagnostics (silent fidelity; direction filtering only takes effect on an actual drop).
func TestDirection_RequestNoReadOnlyNoDiagnostics(t *testing.T) {
	doc := `{"openapi":"3.0.3","info":{"title":"t","version":"1.0.0"},"paths":{"/x":{"post":{"operationId":"x.create","requestBody":{"content":{"application/json":{"schema":{"type":"object","properties":{"a":{"type":"string"},"b":{"type":"integer"}},"required":["a"]}}}},"responses":{"200":{"description":"ok"}}}}}}`
	projection := directionProjection(t, doc, "/x", "POST", "x.create")
	for _, diagnostic := range projection.Diagnostics {
		assert.NotEqual(t, spec.DiagSchemaReadonlyDropped, diagnostic.Code, "no readOnly field → no drop diagnostic")
		assert.NotEqual(t, spec.DiagSchemaWriteonlyDropped, diagnostic.Code)
	}
	props, required := directionFlatProps(t, projection)
	assert.Contains(t, props, "a")
	assert.Contains(t, props, "b")
	assert.Contains(t, required, "a")
}

// TestDirection_DroppedPropertyNoLongerCollides: a body property with the same name as a
// parameter normally triggers a collision diagnostic; when the property is readOnly (dropped by direction filtering) it no longer collides --
// flat diagnostics must be computed after filtering, otherwise false-positive collisions are reported.
func TestDirection_DroppedPropertyNoLongerCollides(t *testing.T) {
	doc := `{"openapi":"3.0.3","info":{"title":"t","version":"1.0.0"},"paths":{"/u":{"post":{"operationId":"u.update","parameters":[{"name":"id","in":"query","required":true,"schema":{"type":"string"}}],"requestBody":{"required":true,"content":{"application/json":{"schema":{"type":"object","properties":{"id":{"type":"string","readOnly":true},"a":{"type":"string"}}}}}},"responses":{"200":{"description":"ok"}}}}}}`
	projection := directionProjection(t, doc, "/u", "POST", "u.update")
	for _, diagnostic := range projection.Diagnostics {
		assert.NotEqual(t, FlatInputCollision, diagnostic.Code,
			"the colliding readOnly property is dropped, so no collision diagnostic")
	}
	assert.False(t, projection.Grouped, "filtered body stays flat")
	props, _ := directionFlatProps(t, projection)
	assert.Contains(t, props, "a")
	// After flattening, the id slot is taken by the parameter (the readOnly body copy was dropped).
	assert.JSONEq(t, `{"type":"string"}`, mustJSON(t, props["id"]), "the flat id slot is the parameter schema")
}

// TestDirection_FlaggedRootRequestBodyDropped: root-level readOnly on the body -> the whole
// body slot disappears (the operation has no body to send) and no "no JSON body" constraint diagnostic is emitted.
func TestDirection_FlaggedRootRequestBodyDropped(t *testing.T) {
	doc := `{"openapi":"3.0.3","info":{"title":"t","version":"1.0.0"},"paths":{"/x":{"post":{"operationId":"x.create","requestBody":{"content":{"application/json":{"schema":{"type":"object","readOnly":true,"properties":{"a":{"type":"string"}}}}}},"responses":{"200":{"description":"ok"}}}}}}`
	projection := directionProjection(t, doc, "/x", "POST", "x.create")
	require.NotEmpty(t, projection.Diagnostics)
	assert.Equal(t, spec.DiagSchemaReadonlyDropped, projection.Diagnostics[0].Code)
	assert.Equal(t, "", projection.Diagnostics[0].Field, "the flagged root is recorded at the schema root")
	require.JSONEq(t, `{"type":"object","properties":{}}`, projection.Schema)
}

// TestDirection_ParameterRootReadOnlyKept: root-level readOnly on a parameter schema ->
// the parameter is kept (addressing is never broken), projected with the default string type, and the drop is diagnosed.
func TestDirection_ParameterRootReadOnlyKept(t *testing.T) {
	doc := `{"openapi":"3.0.3","info":{"title":"t","version":"1.0.0"},"paths":{"/u/{id}":{"post":{"operationId":"u.update","parameters":[{"name":"id","in":"path","required":true,"schema":{"type":"string","readOnly":true}}],"responses":{"200":{"description":"ok"}}}}}}`
	projection := directionProjection(t, doc, "/u/{id}", "POST", "u.update")
	found := false
	for _, diagnostic := range projection.Diagnostics {
		if diagnostic.Code == spec.DiagSchemaReadonlyDropped {
			assert.Equal(t, "", diagnostic.Field)
			found = true
		}
	}
	require.True(t, found, "the flagged parameter root is diagnosed")
	props, required := directionFlatProps(t, projection)
	assert.Contains(t, props, "id", "the parameter survives with a usable type")
	assert.Contains(t, required, "id", "addressing stays required")
}
