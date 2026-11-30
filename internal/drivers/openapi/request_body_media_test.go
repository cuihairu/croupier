package openapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/platform/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SUI-007 acceptance: body media type is chosen deterministically by executor capability;
// if none executable, projection records the reason (never silently dropped); executor
// sends it as Content-Type, existing non-executable contracts fail with the same reason.

// swaggerMediaDoc declares three request body media type groups: executable application/json
// and application/vnd.api+json (+json suffix), non-executable form-urlencoded and xml.
const swaggerMediaDoc = `{
  "openapi": "3.0.3",
  "info": {"title": "media", "version": "1.0.0"},
  "paths": {
    "/things": {
      "post": {
        "operationId": "thing.create",
        "requestBody": {"required": true, "content": {
          "application/json": {"schema": {"type": "object", "properties": {"name": {"type": "string"}}, "required": ["name"]}},
          "application/x-www-form-urlencoded": {"schema": {"type": "object", "properties": {"legacy": {"type": "string"}}}},
          "application/xml": {"schema": {"type": "string"}}
        }},
        "responses": {"200": {"description": "ok", "content": {"application/json": {"schema": {"type": "object"}}}}}
      }
    },
    "/docs": {
      "post": {
        "operationId": "doc.create",
        "requestBody": {"content": {
          "application/vnd.api+json": {"schema": {"type": "object", "properties": {"sku": {"type": "string"}}}},
          "application/x-www-form-urlencoded": {"schema": {"type": "object"}}
        }},
        "responses": {"200": {"description": "ok", "content": {"application/json": {"schema": {"type": "object"}}}}}
      }
    },
    "/forms": {
      "post": {
        "operationId": "form.create",
        "requestBody": {"content": {
          "application/x-www-form-urlencoded": {"schema": {"type": "object", "properties": {"nickname": {"type": "string"}}}},
          "application/xml": {"schema": {"type": "string"}}
        }},
        "responses": {"200": {"description": "ok", "content": {"application/json": {"schema": {"type": "object"}}}}}
      }
    }
  }
}`

func TestIsJSONMediaType(t *testing.T) {
	assert.True(t, IsJSONMediaType("application/json"))
	assert.True(t, IsJSONMediaType("application/vnd.api+json"))
	assert.True(t, IsJSONMediaType("Application/JSON; charset=utf-8"))
	assert.False(t, IsJSONMediaType("application/x-www-form-urlencoded"))
	assert.False(t, IsJSONMediaType("application/xml"))
	assert.False(t, IsJSONMediaType("*/*"))
	assert.False(t, IsJSONMediaType(""))
}

func TestIsExecutableRequestBodyMediaType(t *testing.T) {
	// executor only serializes JSON payloads; capability set = application/json and +json suffix.
	assert.True(t, IsExecutableRequestBodyMediaType("application/json"))
	assert.True(t, IsExecutableRequestBodyMediaType("application/hal+json"))
	assert.False(t, IsExecutableRequestBodyMediaType("multipart/form-data"))
	assert.False(t, IsExecutableRequestBodyMediaType("text/plain"))
}

func TestSelectRequestBodyMediaType_PreferenceAndTieBreak(t *testing.T) {
	// application/json takes priority over +json suffixes.
	media, reason := SelectRequestBodyMediaType(map[string]RequestMedia{
		"application/json":         {},
		"application/vnd.api+json": {},
	})
	assert.Equal(t, "application/json", media)
	assert.Empty(t, reason)

	// without application/json, +json suffixes are executable; ties broken lexicographically.
	media, reason = SelectRequestBodyMediaType(map[string]RequestMedia{
		"application/hal+json":     {},
		"application/vnd.api+json": {},
	})
	assert.Equal(t, "application/hal+json", media)
	assert.Empty(t, reason)

	// parameters and casing do not affect executability.
	media, reason = SelectRequestBodyMediaType(map[string]RequestMedia{
		"application/json; charset=utf-8": {},
	})
	assert.Equal(t, "application/json; charset=utf-8", media)
	assert.Empty(t, reason)

	// all non-executable: return a reason naming both declared and executable sets.
	media, reason = SelectRequestBodyMediaType(map[string]RequestMedia{
		"application/xml": {},
		"text/plain":      {},
	})
	assert.Empty(t, media)
	assert.Contains(t, reason, "application/xml")
	assert.Contains(t, reason, executableMediaTypeSet)

	// no declaration at all: also return a reason (callers decide whether to record it).
	media, reason = SelectRequestBodyMediaType(map[string]RequestMedia{})
	assert.Empty(t, media)
	assert.NotEmpty(t, reason)
}

func TestSelectRequestBodyMediaType_Deterministic(t *testing.T) {
	content := map[string]RequestMedia{
		"application/xml":                   {},
		"application/vnd.api+json":          {},
		"application/x-www-form-urlencoded": {},
		"application/merge-patch+json":      {},
	}
	want, _ := SelectRequestBodyMediaType(content)
	require.Equal(t, "application/merge-patch+json", want)
	for i := 0; i < 20; i++ {
		got, reason := SelectRequestBodyMediaType(content)
		assert.Equal(t, want, got, "selection must not drift")
		assert.Empty(t, reason)
	}
}

func TestSelectExecutableMediaType_ConsumesOrder(t *testing.T) {
	// Swagger 2.0 consumes: declaration order matters, first executable entry wins.
	media, reason := SelectExecutableMediaType([]string{"application/xml", "application/json"})
	assert.Equal(t, "application/json", media)
	assert.Empty(t, reason)

	// empty declaration: no guidance, caller falls back to its default.
	media, reason = SelectExecutableMediaType(nil)
	assert.Empty(t, media)
	assert.Empty(t, reason)

	// all non-executable: return the reason.
	media, reason = SelectExecutableMediaType([]string{"application/xml"})
	assert.Empty(t, media)
	assert.Contains(t, reason, "application/xml")
}

func TestRequestBodyMediaDiagnostic(t *testing.T) {
	diag := RequestBodyMediaDiagnostic("no executable request body media type")
	assert.Equal(t, DiagRequestBodyNoExecutableMedia, diag.Code)
	assert.Equal(t, spec.SeverityWarning, diag.Severity)
	assert.Equal(t, "body", diag.Field)
}

// mediaContract builds a body-only contract (minimal form of kin's extracted output).
func mediaContract(content map[string]RequestMedia) *RequestContract {
	return &RequestContract{
		Body: &RequestBody{
			Required: true,
			Content:  content,
			Origin:   RequestOrigin{Pointer: "#/paths/~1things/post/requestBody"},
		},
	}
}

func TestProjectInput_ExecutableMediaTypeSelected(t *testing.T) {
	projection := ProjectInput("thing.create", mediaContract(map[string]RequestMedia{
		"application/json":                  {Schema: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}`)},
		"application/x-www-form-urlencoded": {Schema: json.RawMessage(`{"type":"object"}`)},
		"application/xml":                   {Schema: json.RawMessage(`{"type":"string"}`)},
	}), map[string]any{})
	assert.False(t, projection.Grouped)
	assert.Empty(t, projection.Diagnostics)
	assert.Contains(t, projection.Schema, `"name"`)
	assert.NotContains(t, projection.Schema, "legacy", "form entry must not leak into the projection")
}

func TestProjectInput_SuffixMediaTypeSelected(t *testing.T) {
	// no application/json: +json suffix entry is executable and wins.
	projection := ProjectInput("doc.create", mediaContract(map[string]RequestMedia{
		"application/vnd.api+json":          {Schema: json.RawMessage(`{"type":"object","properties":{"sku":{"type":"string"}}}`)},
		"application/x-www-form-urlencoded": {Schema: json.RawMessage(`{"type":"object"}`)},
	}), map[string]any{})
	assert.False(t, projection.Grouped)
	assert.Empty(t, projection.Diagnostics)
	assert.Contains(t, projection.Schema, `"sku"`)
}

func TestProjectInput_NoExecutableMediaTypeRecordsReason(t *testing.T) {
	projection := ProjectInput("form.create", mediaContract(map[string]RequestMedia{
		"application/x-www-form-urlencoded": {Schema: json.RawMessage(`{"type":"object"}`)},
		"application/xml":                   {Schema: json.RawMessage(`{"type":"string"}`)},
	}), map[string]any{})
	var diag *spec.Diagnostic
	for _, item := range projection.Diagnostics {
		if item.Code == DiagRequestBodyNoExecutableMedia {
			copy := item
			diag = &copy
			break
		}
	}
	require.NotNil(t, diag, "non-executable-only body must record the reason")
	assert.Equal(t, "body", diag.Field)
	assert.Equal(t, spec.SeverityWarning, diag.Severity)
	assert.Contains(t, diag.Message, "application/x-www-form-urlencoded")
	assert.Contains(t, diag.Message, "executable")
	assert.True(t, projection.Grouped, "diagnostics force the grouped input")
}

// swagger20Doc builds a minimal Swagger 2.0 document (kin refuses it, falls back to map).
func extractSwagger20Input(t *testing.T, doc string) (string, []spec.Diagnostic) {
	t.Helper()
	var root map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(doc), &root))
	paths, _ := root["paths"].(map[string]interface{})
	pathItem, _ := paths["/x"].(map[string]interface{})
	methodObj, _ := pathItem["post"].(map[string]interface{})
	return extractInputSchemaWithIssues(methodObj, root)
}

func TestExtractInputSchema_Swagger20ConsumesCapability(t *testing.T) {
	t.Run("non-executable consumes records reason", func(t *testing.T) {
		schema, diagnostics := extractSwagger20Input(t,
			`{"swagger":"2.0","consumes":["application/xml"],"paths":{"/x":{"post":{"operationId":"x.create","parameters":[{"name":"payload","in":"body","required":true,"schema":{"type":"object","properties":{"a":{"type":"string"}}}}]}}}}`)
		require.Len(t, diagnostics, 1)
		assert.Equal(t, DiagRequestBodyNoExecutableMedia, diagnostics[0].Code)
		assert.Contains(t, diagnostics[0].Message, "application/xml")
		// body slot must not land: in:body param must not masquerade as a flat field or body property.
		assert.NotContains(t, schema, `"a"`)
		assert.NotContains(t, schema, `"body"`)
	})

	t.Run("first executable consumes wins", func(t *testing.T) {
		schema, diagnostics := extractSwagger20Input(t,
			`{"swagger":"2.0","consumes":["application/xml","application/json"],"paths":{"/x":{"post":{"operationId":"x.create","parameters":[{"name":"payload","in":"body","schema":{"type":"object","properties":{"b":{"type":"integer"}}}}]}}}}`)
		assert.Empty(t, diagnostics)
		assert.Contains(t, schema, `"b"`, "object body flattens into the flat properties")
	})

	t.Run("body parameter never joins flat fields", func(t *testing.T) {
		schema, diagnostics := extractSwagger20Input(t,
			`{"swagger":"2.0","paths":{"/x":{"post":{"operationId":"x.create","parameters":[{"name":"game_id","in":"query","type":"string"},{"name":"payload","in":"body","schema":{"type":"object","properties":{"b":{"type":"integer"}}}}]}}}}`)
		assert.Empty(t, diagnostics)
		assert.Contains(t, schema, `"b"`)
		assert.NotContains(t, schema, `"payload"`, "the in:body slot is the body, not a flat field")
	})
}

func TestProviderCall_BodyMediaTypeSentAsContentType(t *testing.T) {
	var gotContentType string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotContentType = r.Header.Get("Content-Type")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	p := NewProvider()
	p.config = provider.ProviderConfig{Enabled: true}
	p.openapiConfig = &Config{BaseURL: server.URL}
	p.httpClient = &http.Client{}
	require.NoError(t, p.parseOpenAPISpec([]byte(swaggerMediaDoc)))

	// a +json suffix entry's selected media type is sent verbatim, not rewritten to application/json.
	_, err := p.Call(context.Background(), "doc.create", []byte(`{"sku":"sku-1"}`))
	require.NoError(t, err)
	assert.Equal(t, "application/vnd.api+json", gotContentType)

	_, err = p.Call(context.Background(), "thing.create", []byte(`{"name":"n"}`))
	require.NoError(t, err)
	assert.Equal(t, "application/json", gotContentType)
}

func TestProviderCall_StaleNonExecutableBodyMediaTypeRefused(t *testing.T) {
	// existing contract records a non-executable media type (old selector output):
	// executor refuses with the same reason, never sending JSON payload with a wrong Content-Type.
	p := NewProvider()
	p.config = provider.ProviderConfig{Enabled: true}
	p.openapiConfig = &Config{BaseURL: "http://127.0.0.1:1"}
	p.methodMap["stale.create"] = &APIMethod{
		Name:   "stale.create",
		Path:   "/forms",
		Method: "POST",
		Request: &RequestContract{
			Body: &RequestBody{
				Content: map[string]RequestMedia{
					"application/x-www-form-urlencoded": {},
				},
			},
		},
	}
	_, err := p.Call(context.Background(), "stale.create", []byte(`{"nickname":"n"}`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no executable request body media type")
}
