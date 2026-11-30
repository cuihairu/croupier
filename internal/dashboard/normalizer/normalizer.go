// Package normalizer converts raw function descriptors from SDK, OpenAPI,
// or DB templates into the canonical strong-typed spec models defined in
// internal/dashboard/spec.
//
// The normalizer is the single place where:
//   - missing fields produce diagnostics
//   - ResourceSpec and OperationSpec candidates are extracted from capability metadata
//
// The normalizer does NOT:
//   - persist anything to the database
//   - generate PageSpec (that is the generator's job)
//   - generate form or page presentation
//   - infer menu structure (that is the console API's job)
package normalizer

import (
	"encoding/json"
	"strings"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
)

type jsonObject map[string]json.RawMessage

// ---------------------------------------------------------------------------
// Public API
// ---------------------------------------------------------------------------

// DescriptorInput is the raw input to the normalizer. It can come from
// SDK registration, OpenAPI Source parsing, or DB descriptor templates.
type DescriptorInput struct {
	ID          string `json:"id"`
	Version     string `json:"version"`
	Summary     string `json:"summary"`
	Description string `json:"description"`

	// JSON Schema strings (may be empty)
	InputSchema  string `json:"inputSchema,omitempty"`
	OutputSchema string `json:"outputSchema,omitempty"`

	Resource          string `json:"resource,omitempty"`
	Operation         string `json:"operation,omitempty"`
	Capability        string `json:"capability,omitempty"`
	Execution         string `json:"execution,omitempty"`
	ApprovalRequired  bool   `json:"approvalRequired,omitempty"`
	ApprovalPolicyKey string `json:"approvalPolicyKey,omitempty"`
	Risk              string `json:"risk,omitempty"`
	Permission        string `json:"permission,omitempty"`
	Enabled           bool   `json:"enabled"`
	// TimeoutMs is the sync-call contract budget in milliseconds. 0 = not
	// declared; out-of-range values are clamped into [1000, 60000] with a diagnostic (sync channel hard cap is 60s; longer operations use async tasks).
	TimeoutMs int `json:"timeoutMs,omitempty"`

	SummaryMap     map[string]string `json:"summaryMap,omitempty"`
	DescriptionMap map[string]string `json:"descriptionMap,omitempty"`

	// Tags
	Tags []string `json:"tags,omitempty"`
}

// NormalizerResult holds the normalized specs and diagnostics.
type NormalizerResult struct {
	Function    spec.FunctionSpec   `json:"function"`
	Resource    *spec.ResourceSpec  `json:"resource,omitempty"`
	Operation   *spec.OperationSpec `json:"operation,omitempty"`
	Diagnostics []spec.Diagnostic   `json:"diagnostics,omitempty"`
}

// Normalize converts a single DescriptorInput into normalized specs.
// It returns diagnostics for missing or invalid fields.
func Normalize(input DescriptorInput) NormalizerResult {
	var diags []spec.Diagnostic

	// 1. Validate required fields
	functionID := strings.TrimSpace(input.ID)
	if functionID == "" {
		diags = append(diags, spec.Diagnostic{
			Code:     "id_missing",
			Severity: spec.SeverityError,
			Message:  "Function ID is required",
		})
		return NormalizerResult{Diagnostics: diags}
	}
	diags = append(diags, stableKeyDiagnostics("function_id_invalid", functionID, functionID, "id")...)

	// 2. Normalize catalog text keys. These are not runtime menu labels.
	summaryMap := normalizeLocaleKeys(input.SummaryMap)
	descriptionMap := normalizeLocaleKeys(input.DescriptionMap)
	if summaryMap == nil {
		summaryMap = localizedFallback(input.Summary)
	}
	if descriptionMap == nil {
		descriptionMap = localizedFallback(input.Description)
	}

	// 3. Parse and validate JSON Schema
	var inputSchema spec.JSONSchema
	if input.InputSchema != "" {
		var parsed jsonObject
		if err := json.Unmarshal([]byte(input.InputSchema), &parsed); err != nil {
			diags = append(diags, spec.Diagnostic{
				Code:     "input_schema_invalid",
				Severity: spec.SeverityError,
				Message:  "input_schema is not valid JSON: " + err.Error(),
			})
		} else {
			inputSchema = spec.JSONSchema([]byte(input.InputSchema))
		}
	} else {
		diags = append(diags, spec.Diagnostic{
			Code:     "input_schema_missing",
			Severity: spec.SeverityWarning,
			Message:  "No input_schema defined; function form will be a single payload field",
		})
	}

	var outputSchema spec.JSONSchema
	if input.OutputSchema != "" {
		var parsed jsonObject
		if err := json.Unmarshal([]byte(input.OutputSchema), &parsed); err != nil {
			diags = append(diags, spec.Diagnostic{
				Code:     "output_schema_invalid",
				Severity: spec.SeverityError,
				Message:  "output_schema is not valid JSON: " + err.Error(),
			})
		} else {
			outputSchema = spec.JSONSchema([]byte(input.OutputSchema))
		}
	}

	resourceKey := strings.TrimSpace(input.Resource)
	operationKey := strings.TrimSpace(input.Operation)
	diags = append(diags, stableKeyDiagnostics("resource_key_invalid", resourceKey, functionID, "resource")...)
	diags = append(diags, stableKeyDiagnostics("operation_key_invalid", operationKey, functionID, "operation")...)
	capability, capabilityDiagnostics := normalizeCapability(input.Capability, functionID)
	diags = append(diags, capabilityDiagnostics...)
	execution, executionDiagnostics := normalizeExecution(input.Execution, capability, functionID)
	diags = append(diags, executionDiagnostics...)
	timeoutMs, timeoutDiagnostics := normalizeTimeoutMs(input.TimeoutMs, functionID)
	diags = append(diags, timeoutDiagnostics...)
	approval := spec.ApprovalPolicy{
		Required:  input.ApprovalRequired,
		PolicyKey: strings.TrimSpace(input.ApprovalPolicyKey),
	}
	if resourceKey == "" {
		diags = append(diags, spec.Diagnostic{
			Code:       "resource_missing",
			Severity:   spec.SeverityWarning,
			Message:    "resource is missing; the function remains executable but cannot be grouped into a resource candidate",
			FunctionID: functionID,
			Field:      "resource",
		})
	}
	if operationKey == "" {
		diags = append(diags, spec.Diagnostic{
			Code:       "operation_missing",
			Severity:   spec.SeverityWarning,
			Message:    "operation is missing; Page Studio must name how this capability is used",
			FunctionID: functionID,
			Field:      "operation",
		})
	}

	// 5. Build FunctionSpec
	fn := spec.FunctionSpec{
		ID:           input.ID,
		Version:      input.Version,
		Enabled:      input.Enabled,
		InputSchema:  inputSchema,
		OutputSchema: outputSchema,
		Summary:      summaryMap,
		Description:  descriptionMap,
		Resource:     resourceKey,
		Operation:    operationKey,
		Capability:   capability,
		Execution:    execution,
		Approval:     approval,
		Risk:         normalizeRisk(input.Risk),
		Permission:   strings.TrimSpace(input.Permission),
		Tags:         input.Tags,
		TimeoutMs:    timeoutMs,
		Diagnostics:  diags,
	}

	// 6. Build ResourceSpec candidate if resource is present.
	var resource *spec.ResourceSpec
	if fn.Resource != "" {
		categoryKey := inferCategoryFromKey(fn.Resource)
		resource = &spec.ResourceSpec{
			Key:    fn.Resource,
			Labels: localizedFallback(fn.Resource),
			Category: spec.ResourceCategorySpec{
				Key:    categoryKey,
				Labels: localizedFallback(categoryKey),
			},
		}
	}

	// 7. Build OperationSpec candidate if we have resource or operation info.
	var operation *spec.OperationSpec
	if fn.Resource != "" || fn.Operation != "" {
		operation = &spec.OperationSpec{
			FunctionID:  fn.ID,
			ResourceKey: fn.Resource,
			Operation:   fn.Operation,
			Capability:  fn.Capability,
			Execution:   fn.Execution,
			Approval:    fn.Approval,
			Risk:        fn.Risk,
			Permission:  fn.Permission,
			Enabled:     fn.Enabled,
		}
		operation.Diagnostics = append(operation.Diagnostics, diags...)
	}

	return NormalizerResult{
		Function:    fn,
		Resource:    resource,
		Operation:   operation,
		Diagnostics: diags,
	}
}

// NormalizeBatch normalizes multiple inputs and groups them by resource.
func NormalizeBatch(inputs []DescriptorInput) ([]NormalizerResult, map[string]*spec.ResourceSpec) {
	results := make([]NormalizerResult, 0, len(inputs))
	resources := map[string]*spec.ResourceSpec{}

	for _, input := range inputs {
		result := Normalize(input)
		results = append(results, result)

		// Merge into resource map
		if result.Resource != nil {
			key := result.Resource.Key
			if existing, ok := resources[key]; ok {
				// Merge operations
				if result.Operation != nil {
					existing.Operations = append(existing.Operations, *result.Operation)
				}
				// Merge diagnostics
				existing.Diagnostics = append(existing.Diagnostics, result.Diagnostics...)
			} else {
				// Create new resource copy
				r := *result.Resource
				if result.Operation != nil {
					r.Operations = []spec.OperationSpec{*result.Operation}
				}
				r.Diagnostics = result.Diagnostics
				resources[key] = &r
			}
		}
	}

	return results, resources
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

// normalizeLocaleKeys converts short locale keys to full keys.
// "zh" -> "zh-CN", "en" -> "en-US". Keys already in full form are kept.
func normalizeLocaleKeys(input map[string]string) map[string]string {
	if len(input) == 0 {
		return nil
	}
	out := make(map[string]string, len(input))
	for k, v := range input {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		switch strings.ToLower(k) {
		case "zh", "zh-cn", "zh_cn":
			out["zh-CN"] = v
		case "en", "en-us", "en_us":
			out["en-US"] = v
		default:
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func localizedFallback(value string) map[string]string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return map[string]string{
		"zh-CN": value,
		"en-US": value,
	}
}

// normalizeRisk validates and normalizes the risk level.
// The legacy aliases low/medium are accepted to match dbenum.ParseRisk;
// anything else normalizes to empty (persisted as safe).
func normalizeRisk(r string) spec.RiskLevel {
	r = strings.TrimSpace(strings.ToLower(r))
	// Legacy alias mapping (keep in sync with dbenum.ParseRisk).
	switch r {
	case "low":
		r = "safe"
	case "medium":
		r = "warning"
	case "critical":
		r = "danger"
	}
	switch spec.RiskLevel(r) {
	case spec.RiskSafe, spec.RiskWarning, spec.RiskHigh, spec.RiskDanger:
		return spec.RiskLevel(r)
	default:
		return ""
	}
}

func normalizeCapability(value string, functionID string) (spec.CapabilityKind, []spec.Diagnostic) {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		// Missing capability cannot be inferred reliably from the operation
		// verb, so surface a warning instead of failing silently: functions
		// without capability never contribute to resource semantics and their
		// resource pages will not generate.
		return "", []spec.Diagnostic{{
			Code:       "capability_missing",
			Severity:   spec.SeverityWarning,
			Message:    "capability is not declared; the function will not contribute to resource semantics or resource page generation",
			FunctionID: functionID,
			Field:      "capability",
		}}
	}
	capability := spec.CapabilityKind(value)
	if spec.IsValidCapabilityKind(capability) {
		return capability, nil
	}
	return "", []spec.Diagnostic{{
		Code:       "capability_invalid",
		Severity:   spec.SeverityError,
		Message:    "capability must be one of collection_query, item_query, create, update, delete, action, task, report",
		FunctionID: functionID,
		Field:      "capability",
	}}
}

// normalizeTimeoutMs normalizes the contract budget: 0 = not declared
// (returned as-is); out-of-range values are clamped into [1000, 60000] and
// produce a warning diagnostic (sync channel hard cap is 60s — longer operations should use async task event-stream semantics).
func normalizeTimeoutMs(value int, functionID string) (int, []spec.Diagnostic) {
	if value == 0 {
		return 0, nil
	}
	clamped := value
	var diag *spec.Diagnostic
	if value < 1000 {
		clamped = 1000
		diag = &spec.Diagnostic{
			Code:       "timeout_ms_below_floor",
			Severity:   spec.SeverityWarning,
			Message:    "timeoutMs below 1000 was clamped up to 1000",
			FunctionID: functionID,
			Field:      "timeoutMs",
		}
	} else if value > 60000 {
		clamped = 60000
		diag = &spec.Diagnostic{
			Code:       "timeout_ms_above_ceiling",
			Severity:   spec.SeverityWarning,
			Message:    "timeoutMs above 60000 was clamped down to 60000 (longer work should use async tasks)",
			FunctionID: functionID,
			Field:      "timeoutMs",
		}
	}
	if diag != nil {
		return clamped, []spec.Diagnostic{*diag}
	}
	return clamped, nil
}

func normalizeExecution(value string, capability spec.CapabilityKind, functionID string) (spec.FunctionExecution, []spec.Diagnostic) {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		if capability == spec.CapabilityTask {
			return spec.FunctionExecutionTask, nil
		}
		return spec.FunctionExecutionSync, nil
	}
	execution := spec.FunctionExecution(value)
	if spec.IsValidFunctionExecution(execution) {
		return execution, nil
	}
	return "", []spec.Diagnostic{{
		Code:       "execution_invalid",
		Severity:   spec.SeverityError,
		Message:    "execution must be one of sync, task",
		FunctionID: functionID,
		Field:      "execution",
	}}
}

func stableKeyDiagnostics(code string, value string, functionID string, field string) []spec.Diagnostic {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	if isStableKey(value) {
		return nil
	}
	return []spec.Diagnostic{{
		Code:       code,
		Severity:   spec.SeverityError,
		Message:    field + " must match [a-z0-9][a-z0-9._-]*",
		FunctionID: functionID,
		Field:      field,
	}}
}

func isStableKey(value string) bool {
	if value == "" {
		return false
	}
	for i, r := range value {
		valid := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-'
		if !valid {
			return false
		}
		if i == 0 && (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// inferCategoryFromKey extracts the category from a key like "player.ban" -> "player".
func inferCategoryFromKey(key string) string {
	key = strings.TrimSpace(key)
	if idx := strings.Index(key, "."); idx > 0 {
		return key[:idx]
	}
	return key
}
