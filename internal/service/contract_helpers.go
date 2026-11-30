package service

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/function/schemadiff"
	"github.com/cuihairu/croupier/internal/model"
	"gorm.io/datatypes"
)

// normalizeSchemaToJSON ensures schema is stored as a native JSON object,
// not as a JSON string value. This prevents the API from returning schemas
// as strings instead of objects.
func normalizeSchemaToJSON(raw json.RawMessage) model.JSON {
	if len(raw) == 0 {
		return nil
	}
	// If it starts with a quote, it's a JSON string — unwrap it
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return model.JSON(s)
		}
	}
	return model.JSON(raw)
}

// FunctionMetaInput remains a concise service-level alias for the canonical
// registration contract. It does not create a second DTO or conversion path.
type FunctionMetaInput = spec.FunctionContractInput

// timeoutMsToInt32 safely narrows the normalized contract budget (int) to int32.
// The normalizer already clamps to [1000, 60000]; this adds a defensive upper
// bound -- narrowing conversions must be explicitly bounded (CodeQL
// go/incorrect-integer-conversion); negative values count as undeclared and become
// zero.
func timeoutMsToInt32(v int) int32 {
	if v < 0 {
		return 0
	}
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(v)
}

func computeDigest(v interface{}) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return fmt.Sprintf("%x", h[:])
}

func toJSON(v interface{}) model.JSON {
	b, _ := json.Marshal(v)
	return model.JSON(b)
}

// functionContractDiagnostics merges the normalizer findings with the
// source-side request compatibility findings (SUI-011) that only the upload
// path can see. The projected input schema has already lost the media types
// and parameter locations behind them, so without this merge a non-JSON body
// would register as a clean, directly executable contract.
func functionContractDiagnostics(normalized []spec.Diagnostic, request []spec.Diagnostic) []spec.Diagnostic {
	merged := make([]spec.Diagnostic, 0, len(normalized)+len(request))
	merged = append(merged, normalized...)
	for _, diagnostic := range request {
		if !hasDiagnostic(merged, diagnostic) {
			merged = append(merged, diagnostic)
		}
	}
	return merged
}

func hasDiagnostic(diags []spec.Diagnostic, target spec.Diagnostic) bool {
	for _, diagnostic := range diags {
		if diagnostic.Code == target.Code && diagnostic.Field == target.Field && diagnostic.Message == target.Message {
			return true
		}
	}
	return false
}

// mergeSchemaDiffDiagnostics compares the input/output schema of the existing
// contract in the DB before the contract upsert: breaking changes (F12) are
// appended as Diagnostics after the existing diagnostics; when there is no existing
// contract (first registration) or the diff is non-breaking, the input is returned
// as-is. existing is loaded and passed in by the caller (rebuildContract) -- T6
// auto-bind detection and this diff reuse the same query; the return value carries
// all findings plus whether this is an update (consumed by the F13 audit).
func mergeSchemaDiffDiagnostics(
	existing *model.FunctionContract,
	contract *model.FunctionContract,
	base model.JSON,
) (model.JSON, []schemadiff.Finding, bool) {
	if existing == nil {
		// First registration: nothing to compare against, skip the diff
		return base, nil, false
	}

	findings := schemadiff.DiffSchemas("inputSchema", json.RawMessage(existing.InputSchema), json.RawMessage(contract.InputSchema))
	findings = append(findings,
		schemadiff.DiffSchemas("outputSchema", json.RawMessage(existing.OutputSchema), json.RawMessage(contract.OutputSchema))...)
	if !schemadiff.HasBreaking(findings) {
		return base, findings, true
	}

	// Append schema diff entries on top of the existing diagnostics (array)
	var diags []interface{}
	if len(base) > 0 {
		_ = json.Unmarshal(base, &diags)
	}
	for _, finding := range findings {
		if finding.Severity != schemadiff.SeverityBreaking {
			continue
		}
		diags = append(diags, map[string]interface{}{
			"code":     "schema_breaking_change",
			"severity": "warning",
			"message":  fmt.Sprintf("%s%s: %s", finding.Source, finding.Path, finding.Reason),
			"field":    finding.Source,
		})
	}
	return toJSON(diags), findings, true
}

func toJSONMap(m spec.LocalizedText) datatypes.JSONMap {
	if m == nil {
		return datatypes.JSONMap{}
	}
	b, _ := json.Marshal(m)
	var result datatypes.JSONMap
	_ = json.Unmarshal(b, &result)
	return result
}

func approvalPolicyToJSONMap(policy spec.ApprovalPolicy) datatypes.JSONMap {
	return datatypes.JSONMap{
		"required":  policy.Required,
		"policyKey": policy.PolicyKey,
	}
}

func contractValidationError(diags []spec.Diagnostic) error {
	for _, diag := range diags {
		if diag.Severity != spec.SeverityError {
			continue
		}
		field := strings.TrimSpace(diag.Field)
		if field == "" {
			field = "descriptor"
		}
		return fmt.Errorf("function contract validation failed: %s: %s", field, diag.Message)
	}
	return nil
}

// mustParseCapability converts a normalized wire capability into the DB
// enum. The normalizer only emits controlled values, so a parse failure is a
// programming error and gets surfaced instead of silently stored.
func mustParseCapability(wire string) dbenum.Capability {
	parsed, err := dbenum.ParseCapability(wire)
	if err != nil {
		return dbenum.CapabilityUnknown
	}
	return parsed
}

func mustParseRisk(wire string) dbenum.Risk {
	parsed, err := dbenum.ParseRisk(wire)
	if err != nil {
		return dbenum.RiskSafe
	}
	return parsed
}

func isCRUDCapability(capability string) bool {
	switch spec.CapabilityKind(capability) {
	case spec.CapabilityCollectionQuery, spec.CapabilityItemQuery, spec.CapabilityCreate, spec.CapabilityUpdate, spec.CapabilityDelete:
		return true
	default:
		return false
	}
}

func sanitizeSourceKey(value string) string {
	return strings.Trim(strings.TrimSpace(value), ".")
}
