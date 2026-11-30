package openapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// extractOutputSchema derives the JSON Schema (as JSON text) of one
// operation's success (2xx) application/json response, so the provider can
// validate what it is about to hand to the platform before it leaves the
// agent (capability matrix #4, batch C: InvokeResponse had no schema validation and passed through).
//
//   - candidate order: 200 first, then remaining 2xx codes ascending; the
//     first candidate carrying a JSON schema wins;
//   - OpenAPI 3.x shape (responses.<code>.content.application/json.schema)
//     and Swagger 2.0 shape (responses.<code>.schema) are both accepted;
//   - local $ref pointers are resolved against the full document via the
//     same machinery as the input schema; non-local refs are preserved;
//   - empty string when the operation declares no JSON success response --
//     callers skip validation for such methods (compatible with existing providers).
func extractOutputSchema(methodObj, root map[string]interface{}) string {
	responses, ok := methodObj["responses"].(map[string]interface{})
	if !ok {
		return ""
	}
	codes := make([]string, 0, len(responses))
	for code := range responses {
		if len(code) == 3 && code[0] == '2' {
			codes = append(codes, code)
		}
	}
	if len(codes) == 0 {
		return ""
	}
	sort.Strings(codes)
	for i, code := range codes { // move 200 ahead of other 2xx codes
		if code == "200" && i != 0 {
			codes[0], codes[i] = codes[i], codes[0]
			break
		}
	}

	for _, code := range codes {
		resp, ok := responses[code].(map[string]interface{})
		if !ok {
			continue
		}
		var schema interface{}
		if content, ok := resp["content"].(map[string]interface{}); ok {
			if jsonContent, ok := content["application/json"].(map[string]interface{}); ok {
				schema = jsonContent["schema"]
			}
		}
		if schema == nil {
			// Swagger 2.0: response carries the schema directly.
			schema = resp["schema"]
		}
		schemaMap, ok := schema.(map[string]interface{})
		if !ok {
			continue
		}
		resolved, ok := resolveSchemaRefs(schemaMap, root, 0, nil).(map[string]interface{})
		if !ok {
			continue
		}
		// SUI-009: normalize output schema like input (3.0 nullable / 3.1 union types),
		// otherwise the response validator (jsonschema Draft 7) rejects valid null for `nullable`.
		dialect := spec.DetectSchemaDialect(root)
		resolved = spec.NormalizeSchemaDialect(resolved, dialect, nil)
		// SUI-010: strip writeOnly fields from the response side (server should not return
		// them), mirroring readOnly stripping on the input side. No diagnostics channel here
		// (see docs/architecture/openapi-request-contract.md); a fully root-level writeOnly
		// schema falls through to another 2xx candidate.
		resolved = spec.FilterSchemaDirection(resolved, spec.SchemaDirectionResponse, nil)
		if resolved == nil {
			continue
		}
		// Input originates from json.Unmarshal output, so Marshal cannot
		// fail (same shape as the spec merge in parseOpenAPISpec).
		encoded, _ := json.Marshal(resolved)
		return string(encoded)
	}
	return ""
}

// validateOutput validates provider response data (already transformed per Transform).
// Schema compile failure is a spec defect: degrade to warning/skip (batch C rule);
// data failing the compiled schema is a hard failure -- the error flows through
// Provider.Call into the existing InvokeResponse error channel, never swallowed.
func (p *Provider) validateOutput(method, schemaText string, data []byte) error {
	compiled, err := p.outputValidator(method, schemaText)
	if err != nil {
		slog.Warn("output schema compile failed, skipping response validation", "method", method, "error", err)
		return nil
	}
	payload, err := decodeResponsePayload(data)
	if err != nil {
		return fmt.Errorf("response validation failed for %s: %w", method, err)
	}
	if err := compiled.Validate(payload); err != nil {
		return fmt.Errorf("response validation failed for %s: %w", method, err)
	}
	return nil
}

// outputValidator returns the compiled response schema for method; results
// (including failures) are cached per method so compilation cost stays off the hot path.
func (p *Provider) outputValidator(method, schemaText string) (*jsonschema.Schema, error) {
	if cached, ok := p.outputValidators.Load(method); ok {
		if entry, ok := cached.(cachedOutputSchema); ok {
			return entry.schema, entry.err
		}
	}
	compiled, err := compileOutputSchema(schemaText)
	p.outputValidators.Store(method, cachedOutputSchema{compiled, err})
	return compiled, err
}

type cachedOutputSchema struct {
	schema *jsonschema.Schema
	err    error
}

func compileOutputSchema(schemaText string) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(schemaText))
	if err != nil {
		return nil, fmt.Errorf("invalid output schema: %w", err)
	}
	compiler := jsonschema.NewCompiler()
	// fixed resource name + fresh compiler (no duplicates); AddResource does not
	// parse content, so all schema validity errors come from Compile (as in internal/validation).
	_ = compiler.AddResource("output.json", doc)
	return compiler.Compile("output.json")
}

// decodeResponsePayload matches internal/validation's decodeJSONPayload:
// UseNumber preserves number precision (jsonschema/v6 has a dedicated json.Number
// branch) and extra JSON values are rejected.
func decodeResponsePayload(data []byte) (any, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return map[string]any{}, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	var payload any
	if err := decoder.Decode(&payload); err != nil {
		return nil, fmt.Errorf("response is not valid JSON: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("response contains multiple JSON values")
	}
	return payload, nil
}
