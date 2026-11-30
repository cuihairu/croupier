package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/dashboard/normalizer"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/function/registrationguard"
	"github.com/cuihairu/croupier/internal/model"
	"gorm.io/gorm"
)

// PageProposalGeneratorVersion identifies the page proposal generator
// revision. It participates in proposalComparableDigest, so bumping it makes
// every stored proposal compare as changed on the next rebuild pass and get
// regenerated from the current generator (e.g. after label-fallback changes).
// page-generator:3: humanize fallback shipped (bare key -> readable title); existing
// proposals are regenerated automatically on the next RebuildAllProposals when versions differ.
const PageProposalGeneratorVersion = "page-generator:3"

// ContractService manages FunctionContract persistence and semantic rebuilding.
//
// Contract-state boundary: this service owns persisted contract versions,
// conversion and lifecycle (the DB models wired in NewContractService). The
// runtime snapshot of what agents currently serve lives in
// internal/platform/registry/store.Store -- the registry never owns
// versioning, this service never owns live sessions.
type ContractService struct {
	db               *gorm.DB
	contractModel    *model.FunctionContractModel
	capabilityModel  *model.ResourceCapabilityModel
	semanticsModel   *model.CapabilitySemanticsModel
	versionModel     *model.CapabilitySemanticVersionModel
	contractVersions *model.FunctionContractVersionModel
	proposalModel    *model.PageProposalModel
	proposalVersions *model.PageProposalVersionModel
	blockedIssues    *model.BlockedProposalIssueModel
	auditSvc         *audit.AuditService
	alertModel       *model.AlertModel
}

// WithAlertModel injects the alert model (optional): breaking schema changes write to the alert center.
func (s *ContractService) WithAlertModel(m *model.AlertModel) *ContractService {
	s.alertModel = m
	return s
}

// WithAuditService injects the audit service (optional): on contract updates it writes the
// function.contract_updated audit event (including a schema compatibility diff summary).
func (s *ContractService) WithAuditService(auditSvc *audit.AuditService) *ContractService {
	s.auditSvc = auditSvc
	return s
}

// NewContractService creates the service.
func NewContractService(db *gorm.DB) *ContractService {
	return &ContractService{
		db:               db,
		contractModel:    model.NewFunctionContractModel(db),
		capabilityModel:  model.NewResourceCapabilityModel(db),
		semanticsModel:   model.NewCapabilitySemanticsModel(db),
		versionModel:     model.NewCapabilitySemanticVersionModel(db),
		contractVersions: model.NewFunctionContractVersionModel(db),
		proposalModel:    model.NewPageProposalModel(db),
		proposalVersions: model.NewPageProposalVersionModel(db),
		blockedIssues:    model.NewBlockedProposalIssueModel(db),
		alertModel:       model.NewAlertModel(db),
	}
}

// RebuildContractFromFunctionMeta rebuilds a FunctionContract from the
// explicit registration contract. This is called when a function is
// registered or updated.
func (s *ContractService) RebuildContractFromFunctionMeta(ctx context.Context, gameID, env, source string, input spec.FunctionContractInput) error {
	return s.rebuildContract(ctx, gameID, env, source, input, spec.ExecutionStateBound)
}

// CreateUnboundContract generates an unbound contract for the upload pipeline (D1/D4, T4):
// it creates one only when no contract exists for the same (game_id, env, function_id) --
// an operation whose bound contract exists is not degraded; duplicate uploads are idempotent (created only when absent). Persistence and the registration path share rebuildContract
// (identical normalization/digest/diagnostics); the execution state is unbound; the template
// linkage is closed out once by the upload pipeline after the transaction commits (T5 RegenerateContractTemplates).
func (s *ContractService) CreateUnboundContract(ctx context.Context, gameID, env, source string, input spec.FunctionContractInput) (bool, error) {
	gameID = strings.TrimSpace(gameID)
	env = strings.TrimSpace(env)
	input.ID = strings.TrimSpace(input.ID)
	if input.ID == "" {
		return false, fmt.Errorf("functionId is required for unbound contract")
	}
	existing, err := s.contractModel.FindByScopeAndFunctionID(ctx, gameID, env, input.ID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, fmt.Errorf("find existing contract %s: %w", input.ID, err)
	}
	if existing != nil {
		return false, nil
	}
	if err := s.rebuildContract(ctx, gameID, env, source, input, spec.ExecutionStateUnbound); err != nil {
		return false, err
	}
	return true, nil
}

// rebuildContract is the contract persistence path shared by registration (bound) and the
// upload pipeline (unbound): normalize -> digest -> schema diff -> upsert -> audit/alert.
// Component template linkage (T2) is closed out once after commit at each transaction boundary via RegenerateContractTemplates (see the tail note in this function).
func (s *ContractService) rebuildContract(ctx context.Context, gameID, env, source string, input spec.FunctionContractInput, executionState spec.ExecutionState) error {
	// Normalize before persisting (scope fields): the projection layer (contract_projection)
	// TrimSpaces gameID/env/function_id on read; the write side normalizes here in sync so both
	// sides stay symmetric -- leading/trailing whitespace coming from upstream (or DB direct
	// writes/migration data) would otherwise make the publish chain's FindByScopeAndFunctionID
	// exact match miss. Normalize at function entry so all lookups/audit/persistence in this function use one set of scope values.
	gameID = strings.TrimSpace(gameID)
	env = strings.TrimSpace(env)
	input.ID = strings.TrimSpace(input.ID)

	if violation, ok := registrationguard.FindPresentationViolation(nil, input.InputSchema, input.OutputSchema); ok {
		return fmt.Errorf("function contract contains forbidden presentation field %q at %s", violation.Field, violation.Location)
	}

	// D3/T6 auto-binding: when the bound registration path (runtime/SDK/explicit provider
	// binding) hits an unbound contract for the same (game_id, env, function_id), first backfill
	// the missing classification fields from runtime metadata, then persist as bound (OpenAPI
	// upload is the richer classification source, SDK registration usually carries only a
	// schema -- the same tradeoff as functionMetaInputForBinding's "OpenAPI first, runtime
	// fallback"). Query failure does not block registration (skip auto-binding and the schema
	// diff, consistent with existing tolerance). Template/proposal freshness keeps the existing digest gate: backfill/runtime schema changes recompute it; recomputation is skipped when content is fully identical (heartbeat storm protection).
	existing, err := s.contractModel.FindByScopeAndFunctionID(ctx, gameID, env, input.ID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		slog.Warn("auto-bind: failed to load existing contract",
			"game_id", gameID, "env", env, "function_id", input.ID, "error", err)
		existing = nil
	}
	autoBound := existing != nil &&
		executionState == spec.ExecutionStateBound &&
		spec.NormalizeExecutionState(existing.ExecutionState) == spec.ExecutionStateUnbound
	if autoBound {
		backfillInputFromClassification(&input, existing)
	}

	// 1. Normalize the descriptor
	normInput := normalizer.DescriptorInput{
		ID:                input.ID,
		Version:           input.Version,
		Summary:           input.Summary,
		Description:       input.Description,
		InputSchema:       input.InputSchema,
		OutputSchema:      input.OutputSchema,
		Resource:          input.Resource,
		Operation:         input.Operation,
		Capability:        input.Capability,
		Execution:         input.Execution,
		ApprovalRequired:  input.ApprovalRequired,
		ApprovalPolicyKey: input.ApprovalPolicyKey,
		Risk:              input.Risk,
		Permission:        input.Permission,
		Enabled:           input.Enabled,
		Tags:              input.Tags,
		TimeoutMs:         input.TimeoutMs,
	}
	result := normalizer.Normalize(normInput)
	if validationErr := contractValidationError(result.Diagnostics); validationErr != nil {
		return validationErr
	}

	// Source-side request compatibility findings (SUI-011) join the normalizer
	// findings here, on the contract row, so the projection and the default
	// proposal quality gate see them.
	contractDiagnostics := functionContractDiagnostics(result.Diagnostics, input.RequestDiagnostics)

	// 2. Compute source digest from the canonical normalized contract.
	digest := computeDigest(result.Function)

	// 3. Build FunctionContract
	// Normalize before persisting to stay symmetric with the projection layer's TrimSpace (the
	// normalizer already trims most fields; this explicitly covers fields the normalizer does
	// not handle, such as Version, without relying on upstream implementation details).
	contract := &model.FunctionContract{
		GameID:       gameID,
		Env:          env,
		FunctionID:   strings.TrimSpace(result.Function.ID),
		Version:      strings.TrimSpace(result.Function.Version),
		Enabled:      result.Function.Enabled,
		Deprecated:   input.Deprecated,
		ResourceKey:  strings.TrimSpace(result.Function.Resource),
		OperationKey: strings.TrimSpace(result.Function.Operation),
		Capability:   mustParseCapability(string(result.Function.Capability)),
		Execution:    string(result.Function.Execution),
		// D2/T3: the execution state is decided by the call path -- runtime/SDK registration (bound)
		// or unbound material from the upload pipeline (T4); runtime hits on an unbound row of the
		// same function_id are flipped by auto-binding (T6).
		ExecutionState: string(executionState),
		TimeoutMs:      timeoutMsToInt32(result.Function.TimeoutMs),
		Approval:       approvalPolicyToJSONMap(result.Function.Approval),
		Risk:           mustParseRisk(string(result.Function.Risk)),
		Permission:     strings.TrimSpace(result.Function.Permission),
		InputSchema:    normalizeSchemaToJSON(json.RawMessage(result.Function.InputSchema)),
		OutputSchema:   normalizeSchemaToJSON(json.RawMessage(result.Function.OutputSchema)),
		Summary:        toJSONMap(result.Function.Summary),
		Description:    toJSONMap(result.Function.Description),
		Tags:           toJSON(result.Function.Tags),
		Source:         source,
		SourceDigest:   digest,
		Diagnostics:    toJSON(contractDiagnostics),
	}

	// 4. Schema compatibility diff (F12): compare against the existing contract in the DB;
	// breaking changes are written into Diagnostics as alerts (registration is not blocked; consumed by the alert/visualization layer).
	// existing is loaded uniformly at function entry (T6 auto-binding detection reuses the same query).
	diagnostics, diffFindings, isUpdate := mergeSchemaDiffDiagnostics(existing, contract, toJSON(contractDiagnostics))
	// ExecutionState empty-value normalization matches UpsertContract's internal one -- the B2
	// history criterion (contractContentChanged) must compare after normalization, otherwise
	// the "skip write" and "skip history" criteria drift apart.
	if strings.TrimSpace(contract.ExecutionState) == "" {
		contract.ExecutionState = string(spec.ExecutionStateBound)
	}
	// B2: the version history criterion is exactly the same as UpsertContract's skip-write.
	contractChanged := contractContentChanged(existing, contract)
	// On contract update, store the previous schema into the prev column -- sync-selectors'
	// precise rename inference depends on it; re-registration with an unchanged schema is
	// skipped inside UpsertContract, so prev is not refreshed pointlessly.
	if existing != nil {
		contract.PrevInputSchema = existing.InputSchema
		contract.PrevOutputSchema = existing.OutputSchema
	}

	// 5. Upsert contract
	contract.Diagnostics = diagnostics
	if err := s.contractModel.UpsertContract(ctx, contract); err != nil {
		return fmt.Errorf("upsert function contract: %w", err)
	}
	// Removal grace: re-registration within the grace window clears the pending marker --
	// transient removals (restart windows/misconfigured thresholds/brief outages) do not
	// produce removed+created version noise, and the contract row stays alive throughout. With
	// no pending marker this is a zero-cost no-op; a clear failure degrades to a warning (the next sweep // may wrongly delete once at most, and this round's registration restores it; registration is not blocked).
	if err := s.contractModel.ClearRemovalPending(ctx, gameID, env, input.ID); err != nil {
		slog.Warn("clear contract removal pending failed",
			"game_id", gameID, "env", env, "function_id", input.ID, "error", err)
	}

	// B2: only content changes land in version history. History is derived audit data (same
	// tier as proposals/templates rebuilds); a write failure degrades to a warning and does not
	// block registration -- migration 0029 plus MinimumRequiredVersion=29 at startup already
	// guarantee the table exists; soft failure here is concurrency/edge tolerance, never letting a soft-delete race crash the whole registration inside its transaction.
	if contractChanged {
		if err := s.appendContractVersion(ctx, existing, contract, diffFindings); err != nil {
			slog.Warn("append function contract version failed",
				"game_id", gameID, "env", env, "function_id", input.ID, "error", err)
		}
	}

	// F13: contract update audit (function.contract_updated, including a diff summary).
	s.logContractUpdateAudit(ctx, gameID, env, source, input.ID, isUpdate, diffFindings)

	// F: breaking schema changes write to the alert center (proactively reminding ops; deduplicated by content to avoid noise).
	s.warnBreakingSchemaChanges(ctx, gameID, env, source, input.ID, diffFindings)

	slog.Info("rebuilt function contract",
		"game_id", gameID,
		"env", env,
		"function_id", input.ID,
		"resource", input.Resource,
		"capability", input.Capability)

	// T2/D1 template linkage is not triggered inline here: the component template table goes
	// through a process-level injected closure on the global connection, while this function
	// often runs inside the caller's transaction (agent registration / OpenAPI binding); on
	// file-based sqlite, cross-connection template writes deadlock with the transaction write
	// lock until busy_timeout(60s) (root cause of the E2E probe register timeout). Close-out
	// moved uniformly to a single post-commit run at each transaction boundary (RegenerateContractTemplates): registration -> registry Store;

	// D3/T6: after the unbound->bound flip persists, write the auto-binding audit event (failure does not block).
	if autoBound {
		s.logAutoBindingAudit(ctx, gameID, env, source, input.ID, existing)
	}

	return nil
}

// ListContracts lists all contracts in a scope.
func (s *ContractService) ListContracts(ctx context.Context, gameID, env string) ([]*model.FunctionContract, error) {
	return s.contractModel.ListByScope(ctx, gameID, env)
}

// GetContract gets a contract by function ID.
func (s *ContractService) GetContract(ctx context.Context, gameID, env, functionID string) (*model.FunctionContract, error) {
	return s.contractModel.FindByScopeAndFunctionID(ctx, gameID, env, functionID)
}

// RemoveFunctionContract removes an executable registration contract and its
// standalone generated proposal. Published snapshots are intentionally kept:
// freshness then reports binding_function_missing and rejects execution.
func (s *ContractService) RemoveFunctionContract(ctx context.Context, gameID, env, functionID string) (string, error) {
	functionID = strings.TrimSpace(functionID)
	if functionID == "" {
		return "", nil
	}
	contract, err := s.contractModel.FindByScopeAndFunctionID(ctx, gameID, env, functionID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("find function contract %s: %w", functionID, err)
	}
	resourceKey := strings.TrimSpace(contract.ResourceKey)
	if err := s.contractModel.DeleteByScopeAndFunctionID(ctx, gameID, env, functionID); err != nil {
		return "", fmt.Errorf("delete function contract %s: %w", functionID, err)
	}
	// B2: deletion is also a queryable history event (the snapshot keeps the last version before deletion).
	// Same as rebuildContract: a history write failure degrades to a warning and does not roll back the already-successful deletion.
	if err := s.appendRemovedContractVersion(ctx, contract); err != nil {
		slog.Warn("append function contract version failed",
			"game_id", gameID, "env", env, "function_id", functionID, "error", err)
	}
	if err := s.removeStandaloneProposalsForFunction(ctx, gameID, env, functionID); err != nil {
		return "", err
	}
	if err := s.resolveBlockedIssue(ctx, gameID, env, resourceKey, functionID); err != nil {
		return "", err
	}
	return resourceKey, nil
}

// MarkContractRemovalPending marks the removal grace window when a function disappears from
// the registration chain (no immediate real delete). Returns silently when the contract row does not exist (nothing to mark; semantically already deleted).
func (s *ContractService) MarkContractRemovalPending(ctx context.Context, gameID, env, functionID string) error {
	if s.contractModel == nil {
		return nil
	}
	marked, err := s.contractModel.MarkRemovalPending(ctx, gameID, env, functionID)
	if err != nil {
		return fmt.Errorf("mark function contract %s removal pending: %w", functionID, err)
	}
	if marked {
		slog.Info("function contract removal pending",
			"game_id", gameID, "env", env, "function_id", functionID)
	}
	return nil
}

// removalSweepBatchSize is the maximum number of candidate rows claimed per sweep round:
// the candidate query is truncated with LIMIT, oldest removal_pending_at first, and the
// remaining candidates continue in the next round 30s later -- however large the backlog,
// a single round's budget is not blown (index idx_function_contracts_removal_pending supports filter+sort).
const removalSweepBatchSize = 200

// FinalizeExpiredContractRemovals sweeps removal-pending rows whose grace has expired:
// conditional delete claims atomically (only one HA sweeper instance hits, so removed
// history is never double-written; re-registration within the grace window already cleared
// pending, so the conditional delete cannot hit and the function is never wrongly deleted).
// After the real delete: backfill the removed version history + proposal cleanup +
// resource capability/page proposal rebuild + component template close-out (same net effect as the RemoveFunctionContract immediate path). Derived-action failures do not abort the round (remaining candidates continue) but aggregate into the returned error -- otherwise a contract already really deleted with incomplete derived state stays invisible to ops and is never processed again.
// FinalizeExpiredContractRemovals continues.
func (s *ContractService) FinalizeExpiredContractRemovals(ctx context.Context, grace time.Duration) (int, error) {
	if s.contractModel == nil {
		return 0, nil
	}
	candidates, err := s.contractModel.ListExpiredPendingRemovals(ctx, time.Now().Add(-grace), removalSweepBatchSize)
	if err != nil {
		return 0, fmt.Errorf("list expired pending removals: %w", err)
	}
	finalized := 0
	var errs []error
	templatesToRegen := [][2]string{} // the deduplicated (gameID, env) close-out list
	for _, contract := range candidates {
		deleted, err := s.contractModel.DeleteIfRemovalPending(ctx, contract.GameID, contract.Env, contract.FunctionID)
		if err != nil {
			// A claim failure does not close out the round early: remaining candidates keep being swept and the failure aggregates into the return
			// (same policy as derived-action failures, R6/R7).
			errs = append(errs, fmt.Errorf("claim pending removal %s: %w", contract.FunctionID, err))
			continue
		}
		if !deleted {
			continue // claimed by another instance, or re-registered within the grace window
		}
		if err := s.appendRemovedContractVersion(ctx, contract); err != nil {
			slog.Warn("append function contract version failed",
				"game_id", contract.GameID, "env", contract.Env, "function_id", contract.FunctionID, "error", err)
			errs = append(errs, fmt.Errorf("function %s removed history: %w", contract.FunctionID, err))
		}
		if err := s.removeStandaloneProposalsForFunction(ctx, contract.GameID, contract.Env, contract.FunctionID); err != nil {
			slog.Warn("remove standalone proposals failed",
				"game_id", contract.GameID, "env", contract.Env, "function_id", contract.FunctionID, "error", err)
			errs = append(errs, fmt.Errorf("function %s standalone proposals: %w", contract.FunctionID, err))
		}
		if err := s.resolveBlockedIssue(ctx, contract.GameID, contract.Env, strings.TrimSpace(contract.ResourceKey), contract.FunctionID); err != nil {
			slog.Warn("resolve blocked issue failed",
				"game_id", contract.GameID, "env", contract.Env, "function_id", contract.FunctionID, "error", err)
			errs = append(errs, fmt.Errorf("function %s blocked issue: %w", contract.FunctionID, err))
		}
		if resourceKey := strings.TrimSpace(contract.ResourceKey); resourceKey != "" {
			if err := s.RebuildResourceCapability(ctx, contract.GameID, contract.Env, resourceKey); err != nil {
				slog.Warn("rebuild resource capability after pending removal failed",
					"game_id", contract.GameID, "env", contract.Env, "resource", resourceKey, "error", err)
				errs = append(errs, fmt.Errorf("resource %s capability: %w", resourceKey, err))
			}
			// Same net effect as the immediate removal path: when the resource still has other surviving
			// contracts, regenerate the resource page proposal (removing the deleted function's binding;
			// publishing the stale proposal directly would produce a binding_function_missing binding
			// that always fails); when the resource has no surviving contracts (capability aggregation cleared), the resource page proposal is removed along with it.
			_, capErr := s.capabilityModel.FindByScopeAndResourceKey(ctx, contract.GameID, contract.Env, resourceKey)
			switch {
			case errors.Is(capErr, gorm.ErrRecordNotFound):
				if err := s.removeResourceProposal(ctx, contract.GameID, contract.Env, resourceKey); err != nil {
					slog.Warn("remove resource proposal after pending removal failed",
						"game_id", contract.GameID, "env", contract.Env, "resource", resourceKey, "error", err)
					errs = append(errs, fmt.Errorf("resource %s proposal removal: %w", resourceKey, err))
				}
			case capErr != nil:
				slog.Warn("find resource capability after pending removal failed",
					"game_id", contract.GameID, "env", contract.Env, "resource", resourceKey, "error", capErr)
				errs = append(errs, fmt.Errorf("resource %s capability lookup: %w", resourceKey, capErr))
			default:
				if err := s.RebuildProposalsForResource(ctx, contract.GameID, contract.Env, resourceKey); err != nil {
					slog.Warn("rebuild resource proposals after pending removal failed",
						"game_id", contract.GameID, "env", contract.Env, "resource", resourceKey, "error", err)
					errs = append(errs, fmt.Errorf("resource %s proposal rebuild: %w", resourceKey, err))
				}
			}
		}
		finalized++
		scopeSeen := false
		for _, scope := range templatesToRegen {
			if scope[0] == contract.GameID && scope[1] == contract.Env {
				scopeSeen = true
				break
			}
		}
		if !scopeSeen {
			templatesToRegen = append(templatesToRegen, [2]string{contract.GameID, contract.Env})
		}
	}
	// Component template close-out: rebuild only once per scope that had a real deletion (template
	// content embeds contract shapes; stale dead-function templates mislead operators just like proposals).
	for _, scope := range templatesToRegen {
		if err := s.RegenerateContractTemplates(ctx, scope[0], scope[1]); err != nil {
			slog.Warn("regenerate contract templates after pending removal failed",
				"game_id", scope[0], "env", scope[1], "error", err)
			errs = append(errs, fmt.Errorf("templates %s/%s: %w", scope[0], scope[1], err))
		}
	}
	return finalized, errors.Join(errs...)
}

// ListResourceCapabilities lists all resource capabilities in a scope.
func (s *ContractService) ListResourceCapabilities(ctx context.Context, gameID, env string) ([]*model.ResourceCapability, error) {
	return s.capabilityModel.ListByScope(ctx, gameID, env)
}
