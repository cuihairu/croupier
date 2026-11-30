package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/cuihairu/croupier/internal/dashboard/generator"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// RebuildProposalsForResource triggers incremental proposal recalculation
// for all proposals affected by changes to a resource.
// This should be called after:
// - Function registration/update
// - OpenAPI Source update
// - Catalog semantic update
func (s *ContractService) RebuildProposalsForResource(ctx context.Context, gameID, env, resourceKey string) error {
	// Get current semantics
	semantics, err := s.semanticsModel.FindByScopeAndResourceKey(ctx, gameID, env, resourceKey)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return s.removeResourceProposal(ctx, gameID, env, resourceKey)
		}
		return fmt.Errorf("find capability semantics: %w", err)
	}

	// Get contracts for this resource
	contracts, err := s.contractModel.ListByResourceKey(ctx, gameID, env, resourceKey)
	if err != nil {
		return fmt.Errorf("list contracts: %w", err)
	}
	if len(contracts) == 0 {
		return s.removeResourceProposal(ctx, gameID, env, resourceKey)
	}

	// Compute new source digest
	newDigest := computeDigest(contracts)

	slog.Info("rebuilding page proposals",
		"game_id", gameID,
		"env", env,
		"resource_key", resourceKey,
		"old_digest", semantics.SourceDigest,
		"new_digest", newDigest)

	if semantics.SourceDigest != newDigest {
		semantics.SourceDigest = newDigest
		// The source contract digest changed (the real content-change path); the changed result needs no further handling.
		if _, err := s.semanticsModel.UpsertSemantics(ctx, semantics); err != nil {
			return fmt.Errorf("update semantics digest: %w", err)
		}
	}

	consumedBindings, err := s.upsertResourceProposal(ctx, gameID, env, semantics, contracts)
	if err != nil {
		return err
	}
	if err := s.upsertStandaloneProposals(ctx, gameID, env, contracts, semantics, consumedBindings); err != nil {
		return err
	}
	return nil
}

func (s *ContractService) removeResourceProposal(ctx context.Context, gameID, env, resourceKey string) error {
	resourceKey = strings.TrimSpace(resourceKey)
	if resourceKey == "" {
		return nil
	}
	if err := s.proposalModel.DeleteByScopeAndKey(ctx, gameID, env, resourceProposalKey(resourceKey)); err != nil {
		return fmt.Errorf("delete resource proposal %s: %w", resourceKey, err)
	}
	return s.resolveBlockedIssue(ctx, gameID, env, resourceKey, "")
}

// RebuildProposalForFunction creates or refreshes the standalone page proposal
// for a function that cannot be safely grouped into a ResourcePage.
// loadTermDictionary loads the platform term dictionary for generated title
// fallbacks (category display names are owned by the menu system since T-M8).
// A nil/empty result keeps generation on the humanize fallback path.
func (s *ContractService) loadTermDictionary(ctx context.Context) generator.TermDictionary {
	if s == nil || s.db == nil {
		return nil
	}
	items, err := model.NewTermDictionaryModel(s.db).List(ctx, "")
	if err != nil {
		return nil
	}
	out := make(generator.TermDictionary, len(items))
	for _, item := range items {
		text := spec.LocalizedText(model.NormalizeTermDisplay(item.Display))
		if len(text) == 0 {
			continue
		}
		out[strings.ToLower(strings.TrimSpace(item.Domain))+"/"+strings.ToLower(strings.TrimSpace(item.Alias))] = text
	}
	return out
}

func (s *ContractService) RebuildProposalForFunction(ctx context.Context, gameID, env, functionID string) error {
	functionID = strings.TrimSpace(functionID)
	if functionID == "" {
		return nil
	}
	contract, err := s.contractModel.FindByScopeAndFunctionID(ctx, gameID, env, functionID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return fmt.Errorf("find function contract %s: %w", functionID, err)
	}
	// FindByScopeAndFunctionID is implemented with gorm First: whenever err==nil it always returns a non-nil
	// pointer (a miss takes the ErrRecordNotFound branch above), so the old contract==nil defensive
	// branch was dead code and has been removed.
	if isCRUDCapability(contract.Capability.String()) && strings.TrimSpace(contract.ResourceKey) != "" {
		return nil
	}
	functions := map[string]spec.FunctionSpec{
		functionID: FunctionSpecFromContract(contract),
	}
	var taskSemantics map[string]spec.TaskSemantic
	var reportSemantics map[string]spec.ReportSemantic
	if resourceKey := strings.TrimSpace(contract.ResourceKey); resourceKey != "" {
		if semantics, err := s.semanticsModel.FindByScopeAndResourceKey(ctx, gameID, env, resourceKey); err == nil {
			taskSemantics = taskSemanticsByStartFunction(semantics)
			reportSemantics = reportSemanticsByQueryFunction(semantics)
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("find capability semantics for %s: %w", resourceKey, err)
		}
	}
	generated := generator.GenerateForOperation(OperationSpecFromContract(contract), generator.GenerateOptions{
		DefaultLocale:   "zh-CN",
		Functions:       functions,
		TaskSemantics:   taskSemantics,
		ReportSemantics: reportSemantics,
		Terms:           s.loadTermDictionary(ctx),
	})
	if generator.ShouldBlockProposal(generated.Diagnostics) {
		return s.upsertBlockedIssue(ctx, gameID, env, contract.ResourceKey, contract.FunctionID, generated.Diagnostics, contractsForIssue(contract))
	}
	proposalKey := standaloneProposalKey(generated.Type, contract.FunctionID)
	if err := s.upsertGeneratedProposal(ctx, gameID, env, proposalKey, nil, []*model.FunctionContract{contract}, generated); err != nil {
		return err
	}
	return s.resolveBlockedIssue(ctx, gameID, env, contract.ResourceKey, contract.FunctionID)
}

// shouldBlockResourceProposal is the package-level seam for generator.ShouldBlockProposal:
// production always uses the real implementation; tests inject true to drive upsertResourceProposal's
// blocking branch (for the unreachability argument of that branch see the note at the call site --
// the resource generator's diagnostic codes are disjoint from the block list; the main generator's two call sites are reachable and need no seam).
var shouldBlockResourceProposal = generator.ShouldBlockProposal

func (s *ContractService) upsertResourceProposal(
	ctx context.Context,
	gameID string,
	env string,
	semantics *model.CapabilitySemantics,
	contracts []*model.FunctionContract,
) (map[string]struct{}, error) {
	resourceOptions := generator.DefaultGenerateOptions()
	resourceOptions.Terms = s.loadTermDictionary(ctx)
	generated, ok := generator.GenerateResourcePageProposal(semantics, contracts, resourceOptions)
	if !ok {
		if err := s.removeResourceProposal(ctx, gameID, env, semantics.ResourceKey); err != nil {
			return nil, err
		}
		return map[string]struct{}{}, nil
	}
	// Unreachability argument (class C): ShouldBlockProposal returns true only for Error diagnostics
	// with code in {function_id_missing, function_disabled}, and these two codes are produced only
	// by the main generator's assessBaseCandidate (generator.go); the diagnostic sources of
	// GenerateResourcePageProposal (assessResourceSemantics / schemaSubsetDiagnostics /
	// buildInlineResourceActions / validateGeneratedResourceViews) have code sets disjoint from
	// the block list, so this branch is always false in production and is exercised through the
	// shouldBlockResourceProposal seam in tests. Reason to keep it: the blocking mechanism is a publish
	// safety line; if the resource generator gains new Error diagnostics this path activates, and
	// deleting it would silently let through proposals that should be blocked; the generator's code constants are a cross-package implicit contract with no compile-time protection, so it should not be deleted as a dead branch.
	if shouldBlockResourceProposal(generated.Diagnostics) {
		if err := s.removeResourceProposal(ctx, gameID, env, semantics.ResourceKey); err != nil {
			return nil, err
		}
		if err := s.upsertBlockedIssue(ctx, gameID, env, semantics.ResourceKey, "", generated.Diagnostics, contracts); err != nil {
			return nil, err
		}
		return map[string]struct{}{}, nil
	}
	consumed := consumedPageBindings(generated.Bindings, contracts)
	if err := s.upsertGeneratedProposal(ctx, gameID, env, resourceProposalKey(semantics.ResourceKey), semantics, contracts, generated); err != nil {
		return nil, err
	}
	if err := s.resolveBlockedIssue(ctx, gameID, env, semantics.ResourceKey, ""); err != nil {
		return nil, err
	}
	return consumed, nil
}

func (s *ContractService) upsertStandaloneProposals(
	ctx context.Context,
	gameID string,
	env string,
	contracts []*model.FunctionContract,
	semantics *model.CapabilitySemantics,
	consumed map[string]struct{},
) error {
	taskSemantics := taskSemanticsByStartFunction(semantics)
	reportSemantics := reportSemanticsByQueryFunction(semantics)
	functions := make(map[string]spec.FunctionSpec, len(contracts))
	for _, contract := range contracts {
		if contract == nil || strings.TrimSpace(contract.FunctionID) == "" {
			continue
		}
		functions[strings.TrimSpace(contract.FunctionID)] = FunctionSpecFromContract(contract)
	}
	for _, contract := range contracts {
		if contract == nil || strings.TrimSpace(contract.FunctionID) == "" {
			continue
		}
		functionID := strings.TrimSpace(contract.FunctionID)
		if _, ok := consumed[functionID]; ok {
			if err := s.removeStandaloneProposalsForFunction(ctx, gameID, env, functionID); err != nil {
				return err
			}
			continue
		}
		generated := generator.GenerateForOperation(OperationSpecFromContract(contract), generator.GenerateOptions{
			DefaultLocale:   "zh-CN",
			Functions:       functions,
			TaskSemantics:   taskSemantics,
			ReportSemantics: reportSemantics,
			Terms:           s.loadTermDictionary(ctx),
		})
		if generator.ShouldBlockProposal(generated.Diagnostics) {
			if err := s.upsertBlockedIssue(ctx, gameID, env, contract.ResourceKey, functionID, generated.Diagnostics, contractsForIssue(contract)); err != nil {
				return err
			}
			continue
		}
		proposalKey := standaloneProposalKey(generated.Type, contract.FunctionID)
		if err := s.upsertGeneratedProposal(ctx, gameID, env, proposalKey, nil, []*model.FunctionContract{contract}, generated); err != nil {
			return err
		}
	}
	return nil
}

func (s *ContractService) removeStandaloneProposalsForFunction(ctx context.Context, gameID, env, functionID string) error {
	for _, pageType := range []spec.PageType{spec.PageTypeOperation, spec.PageTypeTask, spec.PageTypeReport} {
		if err := s.proposalModel.DeleteByScopeAndKey(ctx, gameID, env, standaloneProposalKey(pageType, functionID)); err != nil {
			return fmt.Errorf("delete standalone proposal for %s: %w", functionID, err)
		}
	}
	return nil
}

func contractsForIssue(contract *model.FunctionContract) []*model.FunctionContract {
	if contract == nil {
		return nil
	}
	return []*model.FunctionContract{contract}
}

func (s *ContractService) upsertBlockedIssue(ctx context.Context, gameID, env, resourceKey, functionID string, diagnostics []spec.Diagnostic, contracts []*model.FunctionContract) error {
	issue := generator.CreateBlockedProposalIssue(gameID, env, resourceKey, functionID, diagnostics)
	if err := s.blockedIssues.Upsert(ctx, &model.BlockedProposalIssue{
		GameID:        issue.GameID,
		Env:           issue.Env,
		ResourceKey:   issue.ResourceKey,
		FunctionID:    issue.FunctionID,
		SourceDigests: toJSON([]string{computeDigest(contracts)}),
		Diagnostics:   toJSON(issue.Diagnostics),
		RepairHint:    toJSONMap(issue.RepairHint),
		Status:        issue.Status,
		UpdatedBy:     "system",
	}); err != nil {
		return fmt.Errorf("upsert blocked proposal issue: %w", err)
	}
	return nil
}

func (s *ContractService) resolveBlockedIssue(ctx context.Context, gameID, env, resourceKey, functionID string) error {
	if err := s.blockedIssues.Resolve(ctx, gameID, env, resourceKey, functionID, "system"); err != nil {
		return fmt.Errorf("resolve blocked proposal issue: %w", err)
	}
	return nil
}

func consumedPageBindings(bindings []spec.PageFunctionBinding, contracts []*model.FunctionContract) map[string]struct{} {
	consumed := map[string]struct{}{}
	for _, binding := range bindings {
		contract := findContractByFunctionID(contracts, binding.FunctionID)
		if contract == nil {
			continue
		}
		functionID := strings.TrimSpace(contract.FunctionID)
		if functionID != "" {
			consumed[functionID] = struct{}{}
		}
	}
	return consumed
}

func findContractByFunctionID(contracts []*model.FunctionContract, functionID string) *model.FunctionContract {
	functionID = strings.TrimSpace(functionID)
	for _, contract := range contracts {
		if contract != nil && strings.TrimSpace(contract.FunctionID) == functionID {
			return contract
		}
	}
	return nil
}

func taskSemanticsByStartFunction(semantics *model.CapabilitySemantics) map[string]spec.TaskSemantic {
	out := map[string]spec.TaskSemantic{}
	if semantics == nil || len(semantics.Tasks) == 0 {
		return out
	}
	var items []spec.TaskSemantic
	if err := json.Unmarshal(semantics.Tasks, &items); err != nil {
		return out
	}
	for _, item := range items {
		functionID := strings.TrimSpace(item.Start.FunctionID)
		if functionID == "" {
			continue
		}
		out[functionID] = item
	}
	return out
}

func reportSemanticsByQueryFunction(semantics *model.CapabilitySemantics) map[string]spec.ReportSemantic {
	out := map[string]spec.ReportSemantic{}
	if semantics == nil || len(semantics.Reports) == 0 {
		return out
	}
	var items []spec.ReportSemantic
	if err := json.Unmarshal(semantics.Reports, &items); err != nil {
		return out
	}
	for _, item := range items {
		functionID := strings.TrimSpace(item.Query.FunctionID)
		if functionID == "" {
			continue
		}
		out[functionID] = item
	}
	return out
}

func (s *ContractService) upsertGeneratedProposal(
	ctx context.Context,
	gameID string,
	env string,
	proposalKey string,
	semantics *model.CapabilitySemantics,
	contracts []*model.FunctionContract,
	generated spec.GeneratedPageSpec,
) error {
	if strings.TrimSpace(proposalKey) == "" || strings.TrimSpace(generated.PageKey) == "" {
		return nil
	}
	pageJSON, err := json.Marshal(generated.PageSpec)
	if err != nil {
		return fmt.Errorf("marshal generated page spec: %w", err)
	}
	proposal := &model.PageProposal{
		GameID:           gameID,
		Env:              env,
		ProposalKey:      proposalKey,
		PageKey:          generated.PageKey,
		PageType:         string(generated.Type),
		ResourceKey:      generated.ResourceKey,
		Quality:          string(generated.Quality),
		GeneratorVersion: PageProposalGeneratorVersion,
		FunctionDigest:   computeDigest(contracts),
		SemanticsDigest:  semanticsComparableDigest(semantics),
		Title:            toJSONMap(generated.Title),
		Description:      toJSONMap(generated.Description),
		CategoryKey:      generated.Category.Key,
		PageSpec:         model.JSON(pageJSON),
		Diagnostics:      toJSON(generated.Diagnostics),
		Status:           dbenum.ProposalStatusPending,
		UpdatedBy:        "system",
	}
	changed := true
	if existing, err := s.proposalModel.FindByScopeAndKey(ctx, gameID, env, proposalKey); err == nil {
		changed = generatedProposalChanged(existing, proposal)
		if !changed {
			proposal.Status = preserveGeneratedProposalStatus(existing.Status)
			if existing.UpdatedBy != "" {
				proposal.UpdatedBy = existing.UpdatedBy
			}
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("find existing page proposal %s: %w", proposalKey, err)
	}
	if err := s.proposalModel.UpsertProposal(ctx, proposal); err != nil {
		return fmt.Errorf("upsert page proposal %s: %w", proposalKey, err)
	}
	if changed {
		if _, err := createProposalVersionSnapshot(ctx, s.proposalVersions, proposal, "generate proposal from latest contracts", "system"); err != nil {
			return fmt.Errorf("snapshot page proposal %s: %w", proposalKey, err)
		}
	}
	return nil
}

func generatedProposalChanged(existing *model.PageProposal, next *model.PageProposal) bool {
	if existing == nil || next == nil {
		return true
	}
	return proposalComparableDigest(existing) != proposalComparableDigest(next)
}

// semanticsComparableDigest digests only the semantics' stable content; the single implementation
// lives in model.CapabilitySemantics.StableContentDigest (the model layer's UpsertSemantics
// content-change decision must share the same source as the proposal's SemanticsDigest, or the
// two projections inevitably drift). History: BUG-031 in two parts -- first fix "the whole struct
// feeding gorm timestamps into the digest", then fix "the row Version being unconditionally
// incremented and fed into the projection" (in production, resource proposals gained +3 versions
// per agent reconnect with FunctionDigest/PageSpec identical and only SemanticsDigest changing); it finally converged to a single model-layer stable content projection, and UpsertSemantics no longer bumps Version when content is unchanged.
func semanticsComparableDigest(semantics *model.CapabilitySemantics) string {
	// nil (no resource/no semantics row) is equivalent to the all-zero semantics projection: the digest
	// stays a non-empty 64 characters (the PageProposal.SemanticsDigest column contract) and is
	// indistinguishable from an "empty semantics row" -- the two never had any comparable content difference.
	if semantics == nil {
		semantics = &model.CapabilitySemantics{}
	}
	return semantics.StableContentDigest()
}

func proposalComparableDigest(proposal *model.PageProposal) string {
	if proposal == nil {
		return ""
	}
	return computeDigest(struct {
		ProposalKey      string
		PageKey          string
		PageType         string
		ResourceKey      string
		Quality          string
		GeneratorVersion string
		FunctionDigest   string
		SemanticsDigest  string
		Title            datatypes.JSONMap
		Description      datatypes.JSONMap
		CategoryKey      string
		PageSpec         model.JSON
		Diagnostics      model.JSON
	}{
		ProposalKey:      proposal.ProposalKey,
		PageKey:          proposal.PageKey,
		PageType:         proposal.PageType,
		ResourceKey:      proposal.ResourceKey,
		Quality:          proposal.Quality,
		GeneratorVersion: proposal.GeneratorVersion,
		FunctionDigest:   proposal.FunctionDigest,
		SemanticsDigest:  proposal.SemanticsDigest,
		Title:            proposal.Title,
		Description:      proposal.Description,
		CategoryKey:      proposal.CategoryKey,
		PageSpec:         canonicalJSONBytes(proposal.PageSpec),
		Diagnostics:      canonicalJSONBytes(proposal.Diagnostics),
	})
}

// canonicalJSONBytes normalizes JSON bytes into the canonical form of "parse, re-sort keys, re-serialize"
// (same idea as the model layer's contractSemanticallyEqual canonicalJSON).
// page_proposals.page_spec/diagnostics are jsonb: Postgres read-back and a fresh marshal never agree
// byte-for-byte (key reordering/whitespace removal), so a digest over raw bytes would make
// generatedProposalChanged always report "changed" -- every rebuild round would flood in a batch of
// version snapshots and the pages UI would fill with piles of phantom changes needing manual handling.
func canonicalJSONBytes(raw model.JSON) model.JSON {
	if len(raw) == 0 {
		return nil
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		return raw
	}
	out, err := json.Marshal(v)
	if err != nil {
		return raw
	}
	return model.JSON(out)
}

func preserveGeneratedProposalStatus(status dbenum.ProposalStatus) dbenum.ProposalStatus {
	switch status {
	case dbenum.ProposalStatusAccepted, dbenum.ProposalStatusRejected:
		return status
	default:
		return dbenum.ProposalStatusPending
	}
}

func resourceProposalKey(resourceKey string) string {
	key := sanitizeSourceKey(resourceKey)
	if key == "" {
		return ""
	}
	return "resource:" + key
}

func standaloneProposalKey(pageType spec.PageType, functionID string) string {
	kind := string(pageType)
	switch pageType {
	case spec.PageTypeTask, spec.PageTypeReport:
	default:
		kind = string(spec.PageTypeOperation)
	}
	key := sanitizeSourceKey(functionID)
	if key == "" {
		return ""
	}
	return kind + ":" + key
}

// RebuildAllProposals triggers proposal recalculation for all resources in a scope.
func (s *ContractService) RebuildAllProposals(ctx context.Context, gameID, env string) error {
	// Get all resource capabilities
	capabilities, err := s.capabilityModel.ListByScope(ctx, gameID, env)
	if err != nil {
		return fmt.Errorf("list capabilities: %w", err)
	}

	for _, cap := range capabilities {
		if err := s.RebuildProposalsForResource(ctx, gameID, env, cap.ResourceKey); err != nil {
			slog.Error("failed to rebuild proposals for resource",
				"game_id", gameID,
				"env", env,
				"resource_key", cap.ResourceKey,
				"error", err)
			// Continue with other resources
		}
	}

	return nil
}
