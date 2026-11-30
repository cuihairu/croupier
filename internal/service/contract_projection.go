package service

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
)

// FunctionSpecsByScope projects persisted FunctionContract rows into the
// canonical FunctionSpec map consumed by PageSpec validation and runtime.
func FunctionSpecsByScope(ctx context.Context, contractModel *model.FunctionContractModel, gameID, env string) (map[string]spec.FunctionSpec, error) {
	contracts, err := contractModel.ListByScope(ctx, strings.TrimSpace(gameID), strings.TrimSpace(env))
	if err != nil {
		return nil, err
	}
	return FunctionSpecsFromContracts(contracts), nil
}

func FunctionSpecsFromContracts(contracts []*model.FunctionContract) map[string]spec.FunctionSpec {
	out := make(map[string]spec.FunctionSpec, len(contracts))
	for _, contract := range contracts {
		if contract == nil || strings.TrimSpace(contract.FunctionID) == "" {
			continue
		}
		out[strings.TrimSpace(contract.FunctionID)] = FunctionSpecFromContract(contract)
	}
	return out
}

// normalizeJSONSchema ensures raw is a native JSON object, not a JSON string.
// Some code paths store schema as a JSON string value (e.g. "{\"type\":\"object\"}")
// instead of native JSON ({\"type\":\"object\"}). This function unwraps such strings.
func normalizeJSONSchema(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	// If it starts with a quote, it's a JSON string — unwrap it
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return json.RawMessage(s)
		}
	}
	return raw
}

func FunctionSpecFromContract(contract *model.FunctionContract) spec.FunctionSpec {
	if contract == nil {
		return spec.FunctionSpec{}
	}
	return spec.FunctionSpec{
		ID:         strings.TrimSpace(contract.FunctionID),
		Version:    strings.TrimSpace(contract.Version),
		Enabled:    contract.Enabled,
		Deprecated: contract.Deprecated,
		// D2/T3: execution state passthrough (wire json executionState); legacy rows with
		// empty values normalize to bound (projection-layer counterpart of the migration DEFAULT).
		ExecutionState: spec.NormalizeExecutionState(contract.ExecutionState),
		InputSchema:    spec.JSONSchema(normalizeJSONSchema(json.RawMessage(contract.InputSchema))),
		OutputSchema:   spec.JSONSchema(normalizeJSONSchema(json.RawMessage(contract.OutputSchema))),
		// Schema from the previous registration (used for sync-selectors rename precise inference)
		PreviousInputSchema:  spec.JSONSchema(normalizeJSONSchema(json.RawMessage(contract.PrevInputSchema))),
		PreviousOutputSchema: spec.JSONSchema(normalizeJSONSchema(json.RawMessage(contract.PrevOutputSchema))),
		Summary:              LocalizedTextFromJSONMap(contract.Summary),
		Description:          LocalizedTextFromJSONMap(contract.Description),
		Resource:             strings.TrimSpace(contract.ResourceKey),
		Operation:            strings.TrimSpace(contract.OperationKey),
		Capability:           spec.CapabilityKind(contract.Capability.String()),
		Execution:            spec.FunctionExecution(contract.Execution),
		// TimeoutMs projection completion: the model column (0016 migration) existed long
		// ago, but the missing projection left descriptors API's timeoutMs always empty, hiding the declarative timeout budget from the UI.
		TimeoutMs:  int(contract.TimeoutMs),
		Approval:   ApprovalPolicyFromJSONMap(contract.Approval),
		Risk:       spec.RiskLevel(contract.Risk.String()),
		Permission: strings.TrimSpace(contract.Permission),
		// F13: contract diagnostics (including schema_breaking_change warnings) passed through to the descriptors API
		Diagnostics: DiagnosticsFromJSON(json.RawMessage(contract.Diagnostics)),
	}
}

// DiagnosticsFromJSON parses the contract Diagnostics column; invalid JSON returns nil.
func DiagnosticsFromJSON(raw json.RawMessage) []spec.Diagnostic {
	if len(raw) == 0 {
		return nil
	}
	var diags []spec.Diagnostic
	if err := json.Unmarshal(raw, &diags); err != nil {
		return nil
	}
	return diags
}

func OperationSpecFromContract(contract *model.FunctionContract) spec.OperationSpec {
	if contract == nil {
		return spec.OperationSpec{}
	}
	return spec.OperationSpec{
		FunctionID:  strings.TrimSpace(contract.FunctionID),
		ResourceKey: strings.TrimSpace(contract.ResourceKey),
		Operation:   strings.TrimSpace(contract.OperationKey),
		Capability:  spec.CapabilityKind(contract.Capability.String()),
		Execution:   spec.FunctionExecution(contract.Execution),
		Approval:    ApprovalPolicyFromJSONMap(contract.Approval),
		Risk:        spec.RiskLevel(contract.Risk.String()),
		Permission:  strings.TrimSpace(contract.Permission),
		Enabled:     contract.Enabled,
		// SUI-008/SUI-011: the contract findings (unresolved references, request
		// compatibility) must reach the generator. Without them a request the
		// executor cannot send still produced a directly executable proposal,
		// because the projected input schema no longer carries the media types
		// and parameter locations those findings name.
		Diagnostics: DiagnosticsFromJSON(json.RawMessage(contract.Diagnostics)),
	}
}

func ApprovalPolicyFromJSONMap(values map[string]interface{}) spec.ApprovalPolicy {
	if len(values) == 0 {
		return spec.ApprovalPolicy{}
	}
	required, _ := values["required"].(bool)
	policyKey, _ := values["policyKey"].(string)
	if policyKey == "" {
		policyKey, _ = values["policy_key"].(string)
	}
	return spec.ApprovalPolicy{
		Required:  required,
		PolicyKey: strings.TrimSpace(policyKey),
	}
}

func LocalizedTextFromJSONMap(values map[string]interface{}) spec.LocalizedText {
	if len(values) == 0 {
		return nil
	}
	out := make(spec.LocalizedText, len(values))
	for key, value := range values {
		text, ok := value.(string)
		if !ok || strings.TrimSpace(text) == "" {
			continue
		}
		out[strings.TrimSpace(key)] = strings.TrimSpace(text)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
