// Package freshness evaluates whether published page bindings still match
// the latest normalized FunctionSpec contracts.
package freshness

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
)

// EvaluatePublishedBindings returns diagnostics for every published binding
// whose frozen contract no longer matches the latest FunctionSpec.
func EvaluatePublishedBindings(
	bindings []spec.PageFunctionBinding,
	contracts []spec.BindingContractSnapshot,
	functions map[string]spec.FunctionSpec,
) []spec.BindingFreshnessDiagnostic {
	contractsByBinding := make(map[string]spec.BindingContractSnapshot, len(contracts))
	for _, contract := range contracts {
		id := strings.TrimSpace(contract.BindingID)
		if id != "" {
			contractsByBinding[id] = contract
		}
	}

	var out []spec.BindingFreshnessDiagnostic
	for _, binding := range bindings {
		bindingID := strings.TrimSpace(binding.ID)
		functionID := strings.TrimSpace(binding.FunctionID)
		contract, ok := contractsByBinding[bindingID]
		if !ok {
			out = append(out, bindingFreshnessDiagnostic(
				bindingID,
				functionID,
				spec.BindingFreshnessContractMissing,
				"binding_contract_missing",
				"published binding contract snapshot is missing; re-publish the page before execution",
				"bindingContracts",
			))
			continue
		}
		out = append(out, EvaluateBinding(binding, contract, functions)...)
	}
	return out
}

// EvaluateBinding compares a single published binding contract against the
// latest FunctionSpec and returns the explicit stale reasons.
func EvaluateBinding(
	binding spec.PageFunctionBinding,
	contract spec.BindingContractSnapshot,
	functions map[string]spec.FunctionSpec,
) []spec.BindingFreshnessDiagnostic {
	bindingID := strings.TrimSpace(binding.ID)
	functionID := strings.TrimSpace(firstNonEmpty(binding.FunctionID, contract.FunctionID))
	fn, ok := functions[functionID]
	if !ok {
		return []spec.BindingFreshnessDiagnostic{bindingFreshnessDiagnostic(
			bindingID,
			functionID,
			spec.BindingFreshnessFunctionMissing,
			"binding_function_missing",
			"bound function no longer exists; synchronize the page binding and publish again",
			"bindings."+bindingID,
		)}
	}

	var out []spec.BindingFreshnessDiagnostic
	selectorChecked := false
	if strings.TrimSpace(fn.Version) != strings.TrimSpace(contract.FunctionVersion) {
		out = append(out, bindingFreshnessDiagnostic(
			bindingID,
			functionID,
			spec.BindingFreshnessFunctionVersionStale,
			"binding_function_version_stale",
			"bound function version changed; revalidate generated page bindings and publish a new page snapshot",
			"bindingContracts."+bindingID+".functionVersion",
		))
	}
	// Empty digest = an old snapshot published before the digest mechanism
	// existed, so nothing can be compared; skip as compatible (otherwise old pages would always be stale and wrongly blocked on new code).
	if c := strings.TrimSpace(contract.InputSchemaDigest); c != "" && !digestMatch(fn.InputSchema, c) {
		out = append(out, bindingFreshnessDiagnostic(
			bindingID,
			functionID,
			spec.BindingFreshnessInputSchemaStale,
			"binding_input_schema_stale",
			"bound function input schema changed; synchronize the page input selector before publishing",
			"bindingContracts."+bindingID+".inputSchemaDigest",
		))
		out = append(out, selectorFreshnessDiagnostics(bindingID, functionID, binding, fn)...)
		selectorChecked = true
	}
	if c := strings.TrimSpace(contract.OutputSchemaDigest); c != "" && !digestMatch(fn.OutputSchema, c) {
		out = append(out, bindingFreshnessDiagnostic(
			bindingID,
			functionID,
			spec.BindingFreshnessOutputSchemaStale,
			"binding_output_schema_stale",
			"bound function output schema changed; revalidate page output selectors before publishing",
			"bindingContracts."+bindingID+".outputSchemaDigest",
		))
		if !selectorChecked {
			out = append(out, selectorFreshnessDiagnostics(bindingID, functionID, binding, fn)...)
		}
	}
	if fn.Risk != contract.Risk || strings.TrimSpace(fn.Permission) != strings.TrimSpace(contract.Permission) {
		out = append(out, bindingFreshnessDiagnostic(
			bindingID,
			functionID,
			spec.BindingFreshnessGovernanceStale,
			"binding_governance_stale",
			"bound function risk or permission changed; review governance and publish a new page snapshot",
			"bindingContracts."+bindingID+".governance",
		))
	}
	if fn.Approval.Required != contract.Approval.Required || strings.TrimSpace(fn.Approval.PolicyKey) != strings.TrimSpace(contract.Approval.PolicyKey) {
		out = append(out, bindingFreshnessDiagnostic(
			bindingID,
			functionID,
			spec.BindingFreshnessGovernanceStale,
			"binding_approval_stale",
			"bound function approval policy changed; review governance and publish a new page snapshot",
			"bindingContracts."+bindingID+".approval",
		))
	}
	if executionModeForFunction(fn) != contract.ExecutionMode || binding.Execution.Mode != contract.ExecutionMode {
		out = append(out, bindingFreshnessDiagnostic(
			bindingID,
			functionID,
			spec.BindingFreshnessExecutionModeStale,
			"binding_execution_mode_stale",
			"page binding execution mode no longer matches the published contract; save and publish the page again",
			"bindingContracts."+bindingID+".executionMode",
		))
	}
	return out
}

func executionModeForFunction(fn spec.FunctionSpec) spec.PageExecutionMode {
	if fn.Execution == spec.FunctionExecutionTask {
		return spec.PageExecutionModeTask
	}
	return spec.PageExecutionModeSync
}

func selectorFreshnessDiagnostics(
	bindingID string,
	functionID string,
	binding spec.PageFunctionBinding,
	fn spec.FunctionSpec,
) []spec.BindingFreshnessDiagnostic {
	if binding.Selectors == nil {
		return nil
	}
	// The old schema passes the prev columns (the previously registered
	// schema): SelectorStaleDiagnostics derives field rename candidate
	// diagnostics (FieldRenameCandidate) from them; empty prev (first registration / pre-launch legacy rows) yields an empty diff, matching nil behavior.
	rawDiags := spec.SelectorStaleDiagnostics(
		binding.Selectors.Input,
		binding.Selectors.Output,
		fn.PreviousInputSchema,
		fn.InputSchema,
		fn.PreviousOutputSchema,
		fn.OutputSchema,
	)
	out := make([]spec.BindingFreshnessDiagnostic, 0, len(rawDiags))
	for _, diag := range rawDiags {
		diag.FunctionID = functionID
		out = append(out, spec.BindingFreshnessDiagnostic{
			BindingID:  bindingID,
			FunctionID: functionID,
			Status:     selectorFreshnessStatus(diag.Field),
			Diagnostic: diag,
		})
	}
	return out
}

func selectorFreshnessStatus(field string) spec.BindingFreshnessStatus {
	if strings.HasPrefix(field, "output.") {
		return spec.BindingFreshnessOutputSchemaStale
	}
	return spec.BindingFreshnessInputSchemaStale
}

func bindingFreshnessDiagnostic(
	bindingID string,
	functionID string,
	status spec.BindingFreshnessStatus,
	code string,
	message string,
	field string,
) spec.BindingFreshnessDiagnostic {
	return spec.BindingFreshnessDiagnostic{
		BindingID:  bindingID,
		FunctionID: functionID,
		Status:     status,
		Diagnostic: spec.Diagnostic{
			Code:       code,
			Severity:   spec.SeverityError,
			Message:    message,
			FunctionID: functionID,
			Field:      field,
		},
	}
}

// digestRawBytes computes the raw-byte digest (the algorithm old snapshots stored at publish time).
func digestRawBytes(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// digestMatch compares compatibly: a hit on either the canonical or the
// raw-byte digest counts as a match, so old snapshots (raw-byte digest at
// publish time) and new ones (canonical) both compare correctly; a semantically unchanged schema is never falsely stale.
func digestMatch(schema []byte, stored string) bool {
	stored = strings.TrimSpace(stored)
	if stored == "" {
		return true // old snapshot without a digest: treat as compatible
	}
	if digestRaw(schema) == stored {
		return true
	}
	return digestRawBytes(schema) == stored
}

// MatchesDigest is the exported wrapper of digestMatch: sync-selectors uses
// it to verify that a FunctionSpec's previous schema matches the snapshot
// from when the binding was published (only then are prev diff rename candidates marked confidence=high).
func MatchesDigest(schema []byte, stored string) bool { return digestMatch(schema, stored) }

// CanonicalDigest computes the semantic (canonical) JSON digest shared by
// publisher and validator: parse the JSON, re-sort keys lexicographically,
// then serialize and hash — the digest is constant across byte forms of the same schema (key order/whitespace; each of the six SDKs serializes its own way).
func CanonicalDigest(raw []byte) string { return digestRaw(raw) }

// marshalCanonical is the injectable seam for canonical JSON serialization
// (production uses json.Marshal). canonicalizeJSON output only contains
// map/slice/string/bool/float64/nil, for which json.Marshal has no failing input; the error branch is only reachable via test injection.
var marshalCanonical = func(v interface{}) ([]byte, error) { return json.Marshal(v) }

// digestRaw computes the semantic (canonical) digest: parse the JSON, sort
// keys lexicographically, then serialize and hash. Raw bytes are unusable —
// the six SDKs emit different byte orders (key order/whitespace) for the
// same schema, so byte comparison flags "same shape but stale"; non-JSON parse failures fall back to the raw-byte hash to stay deterministic.
func digestRaw(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		sum := sha256.Sum256(raw)
		return hex.EncodeToString(sum[:])
	}
	canonical, err := marshalCanonical(canonicalizeJSON(v))
	if err != nil {
		sum := sha256.Sum256(raw)
		return hex.EncodeToString(sum[:])
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

// canonicalizeJSON recursively sorts map keys (json.Marshal emits
// map[string]X in lexicographic order) and keeps json.Number as its original text to avoid numeric precision drift.
func canonicalizeJSON(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(t))
		for k, val := range t {
			out[k] = canonicalizeJSON(val)
		}
		return out
	case []interface{}:
		for i := range t {
			t[i] = canonicalizeJSON(t[i])
		}
		return t
	default:
		return v
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if v := strings.TrimSpace(value); v != "" {
			return v
		}
	}
	return ""
}
