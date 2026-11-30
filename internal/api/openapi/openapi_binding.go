package openapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/cuihairu/croupier/internal/common/errorx"
	versionutil "github.com/cuihairu/croupier/internal/common/version"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	driveropenapi "github.com/cuihairu/croupier/internal/drivers/openapi"
	funcopenapi "github.com/cuihairu/croupier/internal/function/openapi"
	"github.com/cuihairu/croupier/internal/model"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	dashboardservice "github.com/cuihairu/croupier/internal/service"
	"github.com/getkin/kin-openapi/openapi3"
	"gorm.io/gorm"
)

func (s *Service) rebuildContractsForSourceBindings(
	ctx context.Context,
	gameID string,
	env string,
	source *model.OpenAPISource,
	operations []OpenAPISourceOperation,
	bindings []model.OpenAPISourceBinding,
) error {
	for _, binding := range bindings {
		if strings.TrimSpace(binding.Kind) != "provider" {
			continue
		}
		operation, ok := findSourceOperation(operations, binding.OperationID)
		if !ok {
			continue
		}
		runtimeMeta, ok := registeredFunctionMetaInScope(ctx, s.svcCtx, gameID, env, binding.FunctionID)
		if !ok {
			return errorx.NewBadRequest("bound functionId is not registered in current game/env runtime: " + strings.TrimSpace(binding.FunctionID))
		}
		if err := s.rebuildContractForSourceBinding(ctx, gameID, env, source, operation, &binding, runtimeMeta); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) rebuildContractForSourceBinding(
	ctx context.Context,
	gameID string,
	env string,
	source *model.OpenAPISource,
	operation OpenAPISourceOperation,
	binding *model.OpenAPISourceBinding,
	runtimeMeta reg.FunctionMeta,
) error {
	if s == nil || s.svcCtx == nil || s.svcCtx.DB == nil || binding == nil {
		return errorx.NewBadRequest("OpenAPI contract rebuild is not initialized")
	}
	functionID := strings.TrimSpace(binding.FunctionID)
	if functionID == "" {
		return errorx.NewBadRequest("functionId is required for OpenAPI contract rebuild")
	}
	// Design-debt cleanup: functionMetaInputForBinding is a pure assembly function
	// (no error path); the error return was removed with the signature tightening.
	meta := s.functionMetaInputForBinding(source, operation, functionID, runtimeMeta)

	slog.Info("rebuilding contract for source binding",
		"game_id", gameID,
		"env", env,
		"function_id", functionID,
		"resource", meta.Resource,
		"capability", meta.Capability,
		"operation", meta.Operation)

	contractService := dashboardservice.NewContractService(s.svcCtx.DB)
	if err := contractService.RebuildContractFromFunctionMeta(ctx, gameID, env, "openapi", meta); err != nil {
		return fmt.Errorf("rebuild OpenAPI function contract %s: %w", functionID, err)
	}
	if resourceKey := strings.TrimSpace(meta.Resource); resourceKey != "" {
		if err := contractService.RebuildResourceCapability(ctx, gameID, env, resourceKey); err != nil {
			return fmt.Errorf("rebuild OpenAPI resource capability %s: %w", resourceKey, err)
		}
		if err := contractService.RebuildProposalsForResource(ctx, gameID, env, resourceKey); err != nil {
			return fmt.Errorf("rebuild OpenAPI page proposals %s: %w", resourceKey, err)
		}
		return nil
	}
	if err := contractService.RebuildProposalForFunction(ctx, gameID, env, functionID); err != nil {
		return fmt.Errorf("rebuild OpenAPI standalone page proposal %s: %w", functionID, err)
	}
	return nil
}

// functionMetaInputForBinding builds contract rebuild input from the OpenAPI
// operation, falling back to runtime metadata. Design-debt cleanup: pure assembly
// with no error path; the error return was removed with the signature tightening.
// sourceRequestDiagnostics classifies the operation's request contract
// (SUI-011) at the one point where the raw request shape is still on hand: the
// projected input schema has already flattened parameters and dropped the media
// types, so the findings have to be recorded here to reach the contract row and
// the default proposal quality gate.
func sourceRequestDiagnostics(source *model.OpenAPISource, operation OpenAPISourceOperation) []spec.Diagnostic {
	if source == nil || operation.Request == nil {
		return nil
	}
	compatibility := driveropenapi.AssessRequestCompatibility(
		operation.OperationID, operation.Request, sourceSchemaRoot(source.GetSpec()))
	return compatibility.Diagnostics
}

func (s *Service) functionMetaInputForBinding(
	source *model.OpenAPISource,
	operation OpenAPISourceOperation,
	functionID string,
	runtimeMeta reg.FunctionMeta,
) dashboardservice.FunctionMetaInput {
	openAPIOp := openAPIOperationFromSource(source, operation.OperationID)
	inputSchema := sourceBindingInput(source, operation, openAPIOp)
	if inputSchema == "" {
		inputSchema = strings.TrimSpace(runtimeMeta.InputSchema)
	}
	outputSchema := openAPIResponseSchema(openAPIOp)
	if outputSchema == "" {
		outputSchema = strings.TrimSpace(runtimeMeta.OutputSchema)
	}
	tags := append([]string(nil), operation.Tags...)
	if len(tags) == 0 {
		tags = append([]string(nil), runtimeMeta.Tags...)
	}
	return dashboardservice.FunctionMetaInput{
		ID:                 strings.TrimSpace(functionID),
		Version:            versionutil.ValidOrDefault(runtimeMeta.Version, sourceInfoVersion(source)),
		Enabled:            runtimeMeta.Enabled,
		Deprecated:         runtimeMeta.Deprecated,
		Summary:            firstNonEmpty(operation.Summary, runtimeMeta.Summary, operation.OperationID),
		Description:        firstNonEmpty(operation.Description, runtimeMeta.Description),
		InputSchema:        inputSchema,
		OutputSchema:       outputSchema,
		Resource:           firstNonEmpty(operation.Resource, runtimeMeta.Resource),
		Operation:          firstNonEmpty(operation.Operation, runtimeMeta.Operation),
		Capability:         firstNonEmpty(string(operation.Capability), runtimeMeta.Capability),
		Execution:          firstNonEmpty(string(operation.Execution), runtimeMeta.Execution),
		ApprovalRequired:   operation.Approval.Required,
		ApprovalPolicyKey:  operation.Approval.PolicyKey,
		Risk:               firstNonEmpty(string(operation.Risk), runtimeMeta.Risk),
		Permission:         firstNonEmpty(operation.Permission, runtimeMeta.Permission),
		Tags:               tags,
		TimeoutMs:          operation.TimeoutMs,
		RequestDiagnostics: sourceRequestDiagnostics(source, operation),
	}
}

func sourceBindingInput(source *model.OpenAPISource, operation OpenAPISourceOperation, op *openapi3.Operation) string {
	if operation.requestInput != "" {
		return operation.requestInput
	}
	if request := operation.Request; source != nil && request != nil && (len(request.Parameters) > 0 || request.Body != nil) {
		return driveropenapi.ProjectInput(operation.OperationID, request, sourceSchemaRoot(source.GetSpec())).Schema
	}
	return openAPIRequestSchema(op)
}

// createUnboundContractsForSource creates unbound contracts for operations with no
// runtime function (D1/D4, T4): the functionId uses the same deterministic mapping as
// deriveFunctionID (operationId first, otherwise path segments joined) so a function
// registered later at runtime can bind automatically (D3). Operations already bound to
// a provider go through the existing bound rebuild path and are skipped here; existing
// contracts (bound or unbound) are never overwritten or downgraded (idempotent).
// Returns metadata for the contracts created in this run (for T5 proposal linkage and
// summary counts).
func (s *Service) createUnboundContractsForSource(
	ctx context.Context,
	gameID string,
	env string,
	source *model.OpenAPISource,
	operations []OpenAPISourceOperation,
	bindings []model.OpenAPISourceBinding,
) ([]dashboardservice.FunctionMetaInput, error) {
	boundOperations := make(map[string]bool, len(bindings))
	for _, binding := range bindings {
		if strings.TrimSpace(binding.Kind) == "provider" {
			boundOperations[strings.TrimSpace(binding.OperationID)] = true
		}
	}
	operationsByID := openAPIOperationsByID(source.GetSpec())
	contractService := dashboardservice.NewContractService(s.svcCtx.DB)
	created := make([]dashboardservice.FunctionMetaInput, 0)
	for _, operation := range operations {
		operationID := strings.TrimSpace(operation.OperationID)
		if operationID == "" {
			continue
		}
		if boundOperations[operationID] {
			// This operation is explicitly bound to a runtime function (the bound
			// contract lives under the bound function's name): the unbound material
			// created by a previous upload under the operationId has been superseded
			// and is cleaned up on replay to avoid permanently unexecutable duplicate
			// material in the component panel.
			supersededID := unboundFunctionID(funcopenapi.DeriveFunctionID(operationsByID[operationID], operation.Path))
			if supersededID != "" {
				if err := s.removeSupersededUnboundContract(ctx, contractService, gameID, env, supersededID); err != nil {
					return created, err
				}
			}
			continue
		}
		openAPIOp := operationsByID[operationID]
		functionID := unboundFunctionID(funcopenapi.DeriveFunctionID(openAPIOp, operation.Path))
		if functionID == "" {
			continue
		}
		meta := s.functionMetaInputForOperation(source, operation, openAPIOp, functionID)
		createdNew, err := contractService.CreateUnboundContract(ctx, gameID, env, "openapi", meta)
		if err != nil {
			return created, fmt.Errorf("create unbound contract for operation %s: %w", operationID, err)
		}
		if createdNew {
			created = append(created, meta)
		}
	}
	if len(created) > 0 {
		slog.InfoContext(ctx, "created unbound contracts from OpenAPI source",
			"game_id", gameID,
			"env", env,
			"source_id", source.SourceID,
			"contracts_created", len(created),
			"operation_count", len(operations))
	}
	return created, nil
}

// unboundFunctionID normalizes a deterministic mapping result to the platform
// functionId charset (^[a-z0-9][a-z0-9._-]*$): lowercase folding, replace any
// character outside [a-z0-9._-] with "-", strip leading/trailing "."/"-"/"_",
// and prefix "fn-" if the first character is still not a lowercase letter or digit.
// OpenAPI documents commonly use camelCase operationIds (listPlayers → listplayers);
// runtime-registered functionIds are subject to the same charset (always lowercase),
// so normalization preserves D3's exact-match semantics. When two operationIds in the
// same document collide after normalization, the latter is idempotently skipped by the
// existence check (one material, one contract).
func unboundFunctionID(derived string) string {
	lowered := strings.ToLower(strings.TrimSpace(derived))
	var b strings.Builder
	for _, r := range lowered {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
			continue
		}
		b.WriteRune('-')
	}
	out := strings.Trim(b.String(), ".-_")
	if out == "" {
		return ""
	}
	if (out[0] >= 'a' && out[0] <= 'z') || (out[0] >= '0' && out[0] <= '9') {
		return out
	}
	return "fn-" + out
}

// removeSupersededUnboundContract deletes the operationId unbound contract that was
// superseded by a provider binding (only openapi-sourced unbound rows — bound rows and
// sdk-sourced rows are untouched; when the bound function has the same name as the
// operationId, the bound contract lives under that name and is likewise preserved).
func (s *Service) removeSupersededUnboundContract(
	ctx context.Context,
	contractService *dashboardservice.ContractService,
	gameID, env, functionID string,
) error {
	existing, err := contractService.GetContract(ctx, gameID, env, functionID)
	if err != nil || existing == nil {
		return nil // nothing to do when absent; query failures do not block (cleaned up on next replay)
	}
	if existing.ExecutionState != string(spec.ExecutionStateUnbound) || strings.TrimSpace(existing.Source) != "openapi" {
		return nil
	}
	if _, err := contractService.RemoveFunctionContract(ctx, gameID, env, functionID); err != nil {
		return fmt.Errorf("remove superseded unbound contract %s: %w", functionID, err)
	}
	return nil
}

// functionMetaInputForOperation builds unbound contract input from OpenAPI operation
// metadata (the no-runtime version of functionMetaInputForBinding: no runtimeMeta
// fallback, pure material).
func (s *Service) functionMetaInputForOperation(
	source *model.OpenAPISource,
	operation OpenAPISourceOperation,
	openAPIOp *openapi3.Operation,
	functionID string,
) dashboardservice.FunctionMetaInput {
	return dashboardservice.FunctionMetaInput{
		ID:                 strings.TrimSpace(functionID),
		Version:            versionutil.ValidOrDefault(sourceInfoVersion(source)),
		Enabled:            true,
		Summary:            firstNonEmpty(operation.Summary, operation.OperationID),
		Description:        operation.Description,
		InputSchema:        sourceBindingInput(source, operation, openAPIOp),
		OutputSchema:       openAPIResponseSchema(openAPIOp),
		Resource:           strings.TrimSpace(operation.Resource),
		Operation:          strings.TrimSpace(operation.Operation),
		Capability:         strings.TrimSpace(string(operation.Capability)),
		Execution:          firstNonEmpty(string(operation.Execution), "sync"),
		ApprovalRequired:   operation.Approval.Required,
		ApprovalPolicyKey:  operation.Approval.PolicyKey,
		Risk:               strings.TrimSpace(string(operation.Risk)),
		Permission:         strings.TrimSpace(operation.Permission),
		Tags:               append([]string(nil), operation.Tags...),
		TimeoutMs:          operation.TimeoutMs,
		RequestDiagnostics: sourceRequestDiagnostics(source, operation),
	}
}

func (s *Service) reconcileContractAfterBindingDelete(ctx context.Context, gameID, env string, removed *model.OpenAPISourceBinding) error {
	if removed == nil {
		return nil
	}
	functionID := strings.TrimSpace(removed.FunctionID)
	if functionID == "" {
		return nil
	}
	remaining, err := s.svcCtx.OpenAPISourceBindingModel.ListByScopeAndFunctionID(ctx, gameID, env, functionID)
	if err != nil {
		return fmt.Errorf("list remaining OpenAPI bindings for %s: %w", functionID, err)
	}
	if len(remaining) > 0 {
		return s.rebuildContractFromRemainingBinding(ctx, gameID, env, remaining[0])
	}
	contractService := dashboardservice.NewContractService(s.svcCtx.DB)
	if runtimeMeta, ok := registeredFunctionMetaInScope(ctx, s.svcCtx, gameID, env, functionID); ok {
		previous, err := contractService.GetContract(ctx, gameID, env, functionID)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("load SDK fallback contract %s: %w", functionID, err)
		}
		if err := contractService.RebuildContractFromFunctionMeta(ctx, gameID, env, "sdk", functionMetaInputFromRuntime(functionID, runtimeMeta)); err != nil {
			return fmt.Errorf("restore SDK function contract %s: %w", functionID, err)
		}
		return s.rebuildProposalsAfterContractReconcile(ctx, gameID, env, resourceKeyFromContract(previous, runtimeMeta.Resource), functionID, runtimeMeta.Resource)
	}
	resourceKey, err := contractService.RemoveFunctionContract(ctx, gameID, env, functionID)
	if err != nil {
		return fmt.Errorf("remove OpenAPI function contract %s: %w", functionID, err)
	}
	return s.rebuildProposalsAfterContractReconcile(ctx, gameID, env, resourceKey, functionID, "")
}

func (s *Service) rebuildProposalsAfterContractReconcile(ctx context.Context, gameID, env, previousResource, functionID, currentResource string) error {
	contractService := dashboardservice.NewContractService(s.svcCtx.DB)
	resources := map[string]struct{}{}
	for _, resourceKey := range []string{previousResource, currentResource} {
		if resourceKey = strings.TrimSpace(resourceKey); resourceKey != "" {
			resources[resourceKey] = struct{}{}
		}
	}
	for resourceKey := range resources {
		if err := contractService.RebuildResourceCapability(ctx, gameID, env, resourceKey); err != nil {
			return fmt.Errorf("rebuild resource capability after binding delete %s: %w", resourceKey, err)
		}
		if err := contractService.RebuildProposalsForResource(ctx, gameID, env, resourceKey); err != nil {
			return fmt.Errorf("rebuild page proposals after binding delete %s: %w", resourceKey, err)
		}
	}
	if strings.TrimSpace(currentResource) == "" && strings.TrimSpace(functionID) != "" {
		if err := contractService.RebuildProposalForFunction(ctx, gameID, env, functionID); err != nil {
			return fmt.Errorf("rebuild standalone proposal after binding delete %s: %w", functionID, err)
		}
	}
	return nil
}

func functionMetaInputFromRuntime(functionID string, meta reg.FunctionMeta) dashboardservice.FunctionMetaInput {
	return dashboardservice.FunctionMetaInput{
		ID:                strings.TrimSpace(functionID),
		Version:           meta.Version,
		Enabled:           meta.Enabled,
		Deprecated:        meta.Deprecated,
		Summary:           meta.Summary,
		Description:       meta.Description,
		InputSchema:       meta.InputSchema,
		OutputSchema:      meta.OutputSchema,
		Resource:          meta.Resource,
		Operation:         meta.Operation,
		Capability:        meta.Capability,
		Execution:         meta.Execution,
		ApprovalRequired:  meta.ApprovalRequired,
		ApprovalPolicyKey: meta.ApprovalPolicyKey,
		Risk:              meta.Risk,
		Permission:        meta.Permission,
		Tags:              meta.Tags,
	}
}

func resourceKeyFromContract(contract *model.FunctionContract, fallback string) string {
	if contract != nil && strings.TrimSpace(contract.ResourceKey) != "" {
		return strings.TrimSpace(contract.ResourceKey)
	}
	return strings.TrimSpace(fallback)
}

func (s *Service) rebuildContractFromRemainingBinding(ctx context.Context, gameID, env string, binding model.OpenAPISourceBinding) error {
	source, err := s.svcCtx.OpenAPISourceModel.FindByScopeAndSourceID(ctx, gameID, env, binding.SourceID)
	if err != nil {
		return fmt.Errorf("find remaining binding source %s: %w", binding.SourceID, err)
	}
	var operations []OpenAPISourceOperation
	if err := source.GetOperations(&operations); err != nil {
		return fmt.Errorf("read remaining binding operations: %w", err)
	}
	operation, ok := findSourceOperation(operations, binding.OperationID)
	if !ok {
		return fmt.Errorf("remaining binding operation %s is missing from source %s", binding.OperationID, binding.SourceID)
	}
	runtimeMeta, ok := registeredFunctionMetaInScope(ctx, s.svcCtx, gameID, env, binding.FunctionID)
	if !ok {
		return fmt.Errorf("remaining binding function %s is not registered in current runtime", binding.FunctionID)
	}
	return s.rebuildContractForSourceBinding(ctx, gameID, env, source, operation, &binding, runtimeMeta)
}
