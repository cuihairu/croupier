package openapi

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
	dashboardservice "github.com/cuihairu/croupier/internal/service"
	"gorm.io/gorm"
)

// uploadPipelineTracker is the "upload becomes a page" pipeline summary tracker
// (second half of D4, T5): before contracts are persisted it takes a baseline
// snapshot of builtin templates (global table, key→digest) and in-scope
// proposals (set of keys); when the pipeline finishes it snapshots again and
// diffs out this upload's actual output. It must start before the transaction
// opens: T2's per-contract template chaining writes templates inside the
// transaction, so a snapshot taken afterwards would undercount.
type uploadPipelineTracker struct {
	operations      int
	diagnostics     []spec.Diagnostic
	templatesBefore map[string]string
	proposalsBefore map[string]struct{}
}

// startUploadPipelineTracker takes the summary baseline snapshot (call it
// before the contract transaction opens).
func (s *Service) startUploadPipelineTracker(ctx context.Context, gameID, env string, parsed *parsedOpenAPISource) (*uploadPipelineTracker, error) {
	tracker := &uploadPipelineTracker{
		operations:  len(parsed.Operations),
		diagnostics: parsed.Diagnostics,
	}
	var err error
	if tracker.templatesBefore, err = builtinTemplateDigests(ctx, s.svcCtx.DB); err != nil {
		return nil, fmt.Errorf("snapshot builtin component templates: %w", err)
	}
	if tracker.proposalsBefore, err = proposalKeysInScope(ctx, s.svcCtx.DB, gameID, env); err != nil {
		return nil, fmt.Errorf("snapshot page proposals: %w", err)
	}
	return tracker, nil
}

// finishUploadPipeline closes out the upload pipeline (T5/second half of D4);
// call it after the contract transaction commits:
//  1. Explicitly rebuild component templates once — unbound contracts do not
//     trigger T2's per-contract chaining inside the transaction (see the
//     rebuildContract tail note: chaining inside the transaction repeats N
//     times for large documents, and writing the global template table across
//     connections always deadlocks under sqlite), so this single full rebuild
//     closes it out; failures only warn without blocking (the manual
//     regenerate fallback semantics are unchanged).
//  2. Trigger the existing proposal rebuild for the unbound contracts newly
//     created by this upload.
//  3. Diff post-run snapshots into the summary (operations/contractsCreated/
//     templatesUpdated/proposalsCreated/diagnostics) — the snapshot also
//     covers template changes produced via T2 chaining by the bound rebuild
//     path (rebuildContractsForSourceBindings).
//
// Known boundary: very large documents risk timeouts in the synchronous
// pipeline (full-scope template rebuild + per-resource proposal generation);
// making it async is a separate discussion. Since M6, exceeding the threshold
// (openapi.pipelineOperationGuard, default 500, negative disables) appends a
// warn-level large_document_pipeline diagnostic suggesting batches/splits,
// without blocking.
func (s *Service) finishUploadPipeline(
	ctx context.Context,
	gameID, env, sourceID string,
	tracker *uploadPipelineTracker,
	created []dashboardservice.FunctionMetaInput,
) (*OpenAPISourcePipelineSummary, error) {
	if err := dashboardservice.RegenerateContractTemplates(ctx, gameID, env); err != nil {
		slog.WarnContext(ctx, "upload pipeline template regen failed (manual regenerate remains as fallback)",
			"game_id", gameID,
			"env", env,
			"source_id", sourceID,
			"err", err)
	}
	if err := s.rebuildProposalsForUnboundContracts(ctx, gameID, env, created); err != nil {
		return nil, err
	}
	templatesAfter, err := builtinTemplateDigests(ctx, s.svcCtx.DB)
	if err != nil {
		return nil, fmt.Errorf("snapshot builtin component templates: %w", err)
	}
	proposalsAfter, err := proposalKeysInScope(ctx, s.svcCtx.DB, gameID, env)
	if err != nil {
		return nil, fmt.Errorf("snapshot page proposals: %w", err)
	}
	summary := &OpenAPISourcePipelineSummary{
		Operations:       tracker.operations,
		ContractsCreated: len(created),
		Diagnostics:      tracker.diagnostics,
	}
	// M6 large-document guardrail: over the threshold, append a warn-level
	// diagnostic (suggesting batches/splits, not blocking — the upload itself
	// has already succeeded).
	if threshold, enabled := s.svcCtx.Config.OpenAPI.PipelineOperationGuardThreshold(); enabled && summary.Operations > threshold {
		summary.Diagnostics = append(summary.Diagnostics, spec.Diagnostic{
			Severity: spec.SeverityWarning,
			Code:     "large_document_pipeline",
			Message:  fmt.Sprintf("document has %d operations (threshold %d): synchronous pipeline is slow and may hit the write timeout; split the source or upload in batches", summary.Operations, threshold),
		})
	}
	for key, digest := range templatesAfter {
		if tracker.templatesBefore[key] != digest {
			summary.TemplatesUpdated++
		}
	}
	for key := range proposalsAfter {
		if _, ok := tracker.proposalsBefore[key]; !ok {
			summary.ProposalsCreated++
		}
	}
	return summary, nil
}

// rebuildProposalsForUnboundContracts triggers the existing proposal rebuild
// for the unbound contracts newly created by this upload (T5/D4): it mirrors
// the rebuildContractForSourceBinding tail — a non-empty resource aggregates by
// resource (capability + resource proposals; multiple operations on the same
// resource rebuild only once), while an empty resource goes through the single-
// function proposal. Triggered only for newly created contracts: re-uploads are
// idempotent (nothing new means zero cost, the same trade-off as T2's digest
// chaining). Sorting guarantees a deterministic execution order across multiple
// resources/functions.
func (s *Service) rebuildProposalsForUnboundContracts(ctx context.Context, gameID, env string, created []dashboardservice.FunctionMetaInput) error {
	if len(created) == 0 {
		return nil
	}
	contractService := dashboardservice.NewContractService(s.svcCtx.DB)
	resources := map[string]struct{}{}
	standalone := make([]string, 0, len(created))
	for _, meta := range created {
		if resourceKey := strings.TrimSpace(meta.Resource); resourceKey != "" {
			resources[resourceKey] = struct{}{}
			continue
		}
		if functionID := strings.TrimSpace(meta.ID); functionID != "" {
			standalone = append(standalone, functionID)
		}
	}
	resourceKeys := make([]string, 0, len(resources))
	for resourceKey := range resources {
		resourceKeys = append(resourceKeys, resourceKey)
	}
	sort.Strings(resourceKeys)
	sort.Strings(standalone)
	for _, resourceKey := range resourceKeys {
		if err := contractService.RebuildResourceCapability(ctx, gameID, env, resourceKey); err != nil {
			return fmt.Errorf("rebuild unbound resource capability %s: %w", resourceKey, err)
		}
		if err := contractService.RebuildProposalsForResource(ctx, gameID, env, resourceKey); err != nil {
			return fmt.Errorf("rebuild unbound page proposals %s: %w", resourceKey, err)
		}
	}
	for _, functionID := range standalone {
		if err := contractService.RebuildProposalForFunction(ctx, gameID, env, functionID); err != nil {
			return fmt.Errorf("rebuild unbound standalone proposal %s: %w", functionID, err)
		}
	}
	return nil
}

// builtinTemplateDigests pulls a key→digest snapshot of builtin component
// templates with full pagination. The template table is global (not split by
// game/env); List caps pages at 100, so loop until complete — a large document
// upload can produce hundreds of fn--*/query--* templates.
func builtinTemplateDigests(ctx context.Context, db *gorm.DB) (map[string]string, error) {
	templateModel := model.NewComponentTemplateModel(db)
	out := map[string]string{}
	for page := 1; ; page++ {
		items, total, err := templateModel.List(ctx, model.ComponentTemplateListOptions{
			PaginationOptions: model.PaginationOptions{Page: page, PageSize: 100},
			BuiltinOnly:       true,
		})
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			out[item.Key] = strings.TrimSpace(item.Digest)
		}
		if len(items) == 0 || int64(len(out)) >= total {
			return out, nil
		}
	}
}

// proposalKeysInScope snapshots the key set of every page proposal in the
// scope.
func proposalKeysInScope(ctx context.Context, db *gorm.DB, gameID, env string) (map[string]struct{}, error) {
	proposals, err := model.NewPageProposalModel(db).ListByScope(ctx, gameID, env)
	if err != nil {
		return nil, err
	}
	out := make(map[string]struct{}, len(proposals))
	for _, proposal := range proposals {
		out[strings.TrimSpace(proposal.ProposalKey)] = struct{}{}
	}
	return out, nil
}
