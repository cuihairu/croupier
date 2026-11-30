package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/db/dbctx"
	"github.com/cuihairu/croupier/internal/function/registrationguard"
	"github.com/cuihairu/croupier/internal/platform/registry/sdkversion"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// contractRemovalGracePeriod is the default removal grace period: when a function disappears from the
// registration surface, its contract is first marked pending and automatically cleared if it is
// re-registered within the grace period; only after expiry does SweepExpiredContractRemovals delete it.
// It is a package-level variable following the backgroundLoopInterval test-injection convention (no config
// precedent exists, so no config item is added).
var contractRemovalGracePeriod = 10 * time.Minute

// SweepExpiredContractRemovals sweeps pending contracts whose removal grace period has expired (called
// once per backgroundLoopInterval by the background loop). It is a no-op when contractService is not wired
// (in-memory registration surface).
func (s *Store) SweepExpiredContractRemovals(ctx context.Context) (int, error) {
	if s == nil || s.contractService == nil {
		return 0, nil
	}
	return s.contractService.FinalizeExpiredContractRemovals(ctx, contractRemovalGracePeriod)
}

// carryProviderSessionHistory preserves a provider's in-process historical observations during registration
// merge (in-memory state) (#27②): FirstSeenUnix takes the earlier non-zero observation from either side (a new
// observation defaults to now); VersionHWM only moves up, and unparseable versions never win (aligned with
// sdkversion high-water semantics; if none are parseable it stays empty and the display layer falls back to
// Version). prev == nil means a brand-new session (first registration). next is modified in place and then
// replaces the session's Providers as a whole.
func carryProviderSessionHistory(prev, next []ProviderSession) {
	prevByID := make(map[string]ProviderSession, len(prev))
	for _, p := range prev {
		prevByID[p.ProviderID] = p
	}
	now := time.Now().Unix()
	for i := range next {
		n := &next[i]
		first := n.FirstSeenUnix
		if p, ok := prevByID[n.ProviderID]; ok && p.FirstSeenUnix > 0 && (first == 0 || p.FirstSeenUnix < first) {
			first = p.FirstSeenUnix
		}
		if first == 0 {
			first = now
		}
		n.FirstSeenUnix = first
		n.VersionHWM = providerVersionHWM(prevByID[n.ProviderID], *n)
	}
}

// providerVersionHWM merges the version high-water mark of two observations: candidates are both sides' HWM
// and current Version; the highest parseable one wins, or an empty string if none are parseable (the display
// layer falls back to Version).
func providerVersionHWM(prev, cur ProviderSession) string {
	best := ""
	for _, cand := range []string{prev.VersionHWM, prev.Version, cur.VersionHWM, cur.Version} {
		if !sdkversion.Parseable(cand) {
			continue
		}
		if best == "" || sdkversion.Higher(cand, best) {
			best = cand
		}
	}
	return best
}

// regenTemplatesAfterRegistration performs a single component template rebuild (T2) after a successful
// registration write (transaction or direct write). It does not fire when the snapshot has no
// Added/Changed/Removed — no wasted work when the function set is unchanged under heartbeat/reconnect storms
// (aligned with the original digest gate semantics). Failures only warn (written to registrationWarnings with
// Code=template_regen_failed, visible in the UI) and do not affect the committed registration result (manual
// regenerate remains the fallback).
func (s *Store) regenTemplatesAfterRegistration(ctx context.Context, session *AgentSession, diff functionSnapshotDiff) {
	if s.contractService == nil || session == nil {
		return
	}
	if len(diff.Added) == 0 && len(diff.Changed) == 0 && len(diff.Removed) == 0 {
		return
	}
	if err := s.contractService.RegenerateContractTemplates(ctx, session.GameID, session.Env); err != nil {
		slog.Default().Warn("auto regenerate component templates after agent registration failed (manual regenerate remains as fallback)",
			"agent_id", session.AgentID,
			"game_id", session.GameID,
			"env", session.Env,
			"error", err)
		s.UpsertRegistrationWarning(ctx, FunctionRegistrationWarning{
			GameID:  session.GameID,
			Env:     session.Env,
			AgentID: session.AgentID,
			Code:    WarningCodeTemplateRegenFailed,
			Message: err.Error(),
		})
	}
}

// registrationRebuildPlan is the derivative rebuild plan collected inside a registration transaction
// (executed after commit). The set is empty when the snapshot is unchanged (heartbeat/reconnect), so the
// post-commit rebuild is naturally skipped.
type registrationRebuildPlan struct {
	Resources           []string
	StandaloneFunctions []string
}

func (s *Store) materializeScopedTransaction(
	scopeCtx context.Context,
	session *AgentSession,
	materialize func(context.Context, *AgentSession, functionSnapshotDiff) (*registrationRebuildPlan, error),
	diff functionSnapshotDiff,
) (*registrationRebuildPlan, error) {
	scopeDB := dbctx.Resolve(scopeCtx, s.db)
	if scopeDB == nil {
		return nil, fmt.Errorf("registration projection database is not initialized")
	}
	var plan *registrationRebuildPlan
	if err := scopeDB.Transaction(func(tx *gorm.DB) error {
		p, err := materialize(dbctx.WithDB(scopeCtx, tx), session, diff)
		if err != nil {
			return err
		}
		plan = p
		return nil
	}); err != nil {
		return nil, err
	}
	return plan, nil
}

// materializeAgent materializes the authoritative state of a registration (contracts + resource capability
// aggregation) and collects the derivative rebuild plan for page proposals. Proposal rebuilds are not executed
// inside this transaction — see rebuildProposalsAfterRegistration.
func (s *Store) materializeAgent(ctx context.Context, session *AgentSession, sessionDiff functionSnapshotDiff) (*registrationRebuildPlan, error) {
	if s.contractService == nil || session == nil || session.Functions == nil {
		return nil, nil
	}
	var rebuildErrors []error
	resources := stringSet(sessionDiff.Resources)
	standaloneFunctions := make(map[string]bool)
	for _, functionID := range sortedFunctionIDs(session.Functions) {
		meta := session.Functions[functionID]
		if err := s.rebuildFunctionContract(ctx, session.GameID, session.Env, functionID, meta, resources, standaloneFunctions); err != nil {
			rebuildErrors = append(rebuildErrors, err)
		}
	}
	for _, functionID := range sessionDiff.Removed {
		if meta, ok := s.survivingFunctionMeta(session.AgentID, session.GameID, session.Env, functionID); ok {
			if err := s.rebuildFunctionContract(ctx, session.GameID, session.Env, functionID, meta, resources, standaloneFunctions); err != nil {
				rebuildErrors = append(rebuildErrors, err)
			}
			continue
		}
		// Removal grace: when a function disappears from this registration, only mark it pending instead of
		// deleting it immediately — transient removals (restart window / threshold misconfiguration / brief
		// disconnect) no longer produce removed+created version noise and stale page churn; after the grace
		// period (10min by default) SweepExpiredContractRemovals actually deletes it and backfills removed
		// history. Resource capability aggregation needs no rebuild at this point (contract rows are still
		// alive and the aggregate content is unchanged).
		if err := s.contractService.MarkContractRemovalPending(ctx, session.GameID, session.Env, functionID); err != nil {
			rebuildErrors = append(rebuildErrors, fmt.Errorf("mark function contract removal pending %s: %w", functionID, err))
			continue
		}
	}
	for _, resource := range sortedStringSet(resources) {
		if err := s.contractService.RebuildResourceCapability(ctx, session.GameID, session.Env, resource); err != nil {
			rebuildErrors = append(rebuildErrors, fmt.Errorf("rebuild resource capability %s: %w", resource, err))
			continue
		}
	}
	if len(rebuildErrors) > 0 {
		return nil, fmt.Errorf("agent registration contract rebuild failed: %w", errors.Join(rebuildErrors...))
	}
	return &registrationRebuildPlan{
		Resources:           sortedStringSet(resources),
		StandaloneFunctions: sortedStringSet(standaloneFunctions),
	}, nil
}

// rebuildProposalsAfterRegistration rebuilds page proposals (derivative data, fully recomputable from
// committed contracts) after a successful registration write (transaction or direct write). Failures only
// warn (Code=proposal_rebuild_failed, visible in the UI) and do not affect the committed registration result —
// manual POST /pages/proposals/rebuild remains the fallback.
func (s *Store) rebuildProposalsAfterRegistration(ctx context.Context, session *AgentSession, plan *registrationRebuildPlan) {
	if s.contractService == nil || session == nil || plan == nil {
		return
	}
	for _, resource := range plan.Resources {
		if err := s.contractService.RebuildProposalsForResource(ctx, session.GameID, session.Env, resource); err != nil {
			slog.Default().Warn("rebuild page proposals after agent registration failed (manual proposals rebuild remains as fallback)",
				"agent_id", session.AgentID,
				"game_id", session.GameID,
				"env", session.Env,
				"resource", resource,
				"error", err)
			s.UpsertRegistrationWarning(ctx, FunctionRegistrationWarning{
				GameID:  session.GameID,
				Env:     session.Env,
				AgentID: session.AgentID,
				Code:    WarningCodeProposalRebuildFailed,
				Message: fmt.Sprintf("resource %s: %s", resource, err.Error()),
			})
		}
	}
	for _, functionID := range plan.StandaloneFunctions {
		if err := s.contractService.RebuildProposalForFunction(ctx, session.GameID, session.Env, functionID); err != nil {
			slog.Default().Warn("rebuild standalone page proposal after agent registration failed (manual proposals rebuild remains as fallback)",
				"agent_id", session.AgentID,
				"game_id", session.GameID,
				"env", session.Env,
				"function_id", functionID,
				"error", err)
			s.UpsertRegistrationWarning(ctx, FunctionRegistrationWarning{
				GameID:  session.GameID,
				Env:     session.Env,
				AgentID: session.AgentID,
				Code:    WarningCodeProposalRebuildFailed,
				Message: fmt.Sprintf("function %s: %s", functionID, err.Error()),
			})
		}
	}
}

func functionSnapshot(session *AgentSession) map[string]FunctionMeta {
	if session == nil || session.Functions == nil {
		return nil
	}
	functions := make(map[string]FunctionMeta, len(session.Functions))
	for functionID, meta := range session.Functions {
		functions[functionID] = meta
	}
	return functions
}

func (s *Store) prepareRegistrationOperation(target, previous *AgentSession) (*AgentRegistrationOperationDB, error) {
	targetJSON, err := json.Marshal(target)
	if err != nil {
		return nil, fmt.Errorf("marshal target registration session: %w", err)
	}
	previousJSON, err := json.Marshal(previous)
	if err != nil {
		return nil, fmt.Errorf("marshal previous registration session: %w", err)
	}
	operation := &AgentRegistrationOperationDB{
		OperationID:     uuid.NewString(),
		AgentID:         target.AgentID,
		GameID:          target.GameID,
		Env:             target.Env,
		PreviousSession: string(previousJSON),
		TargetSession:   string(targetJSON),
		Status:          "pending",
	}
	if err := s.db.Create(operation).Error; err != nil {
		return nil, fmt.Errorf("create registration recovery operation: %w", err)
	}
	return operation, nil
}

func (s *Store) markRegistrationOperation(operationID, status string, cause error) {
	if s == nil || s.db == nil || strings.TrimSpace(operationID) == "" {
		return
	}
	lastError := ""
	if cause != nil {
		lastError = cause.Error()
	}
	if err := s.markRegistrationOperationWithDB(s.db, operationID, status, lastError); err != nil {
		slog.Default().Error("failed to update registration recovery operation", "operation_id", operationID, "status", status, "error", err)
	}
}

func (s *Store) markRegistrationOperationWithDB(db *gorm.DB, operationID, status, lastError string) error {
	if db == nil {
		return fmt.Errorf("registration recovery database is not initialized")
	}
	return db.Model(&AgentRegistrationOperationDB{}).
		Where("operation_id = ?", operationID).
		Updates(map[string]interface{}{"status": status, "last_error": lastError}).Error
}

func (s *Store) rebuildFunctionContract(
	ctx context.Context,
	gameID string,
	env string,
	functionID string,
	meta FunctionMeta,
	resources map[string]bool,
	standaloneFunctions map[string]bool,
) error {
	input := spec.FunctionContractInput{
		ID:                functionID,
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
	if err := s.contractService.RebuildContractFromFunctionMeta(ctx, gameID, env, "sdk", input); err != nil {
		return fmt.Errorf("rebuild function contract %s: %w", functionID, err)
	}
	if meta.Resource != "" {
		resources[meta.Resource] = true
	} else {
		standaloneFunctions[functionID] = true
	}
	return nil
}

func (s *Store) previousFunctions(agentID string) map[string]FunctionMeta {
	s.mu.RLock()
	defer s.mu.RUnlock()
	current := s.agents[agentID]
	if current == nil || current.Functions == nil {
		return nil
	}
	functions := make(map[string]FunctionMeta, len(current.Functions))
	for functionID, meta := range current.Functions {
		functions[functionID] = meta
	}
	return functions
}

func sortedFunctionIDs(functions map[string]FunctionMeta) []string {
	ids := make([]string, 0, len(functions))
	for functionID := range functions {
		ids = append(ids, functionID)
	}
	sort.Strings(ids)
	return ids
}

func classifyFunctionSnapshot(previous, current map[string]FunctionMeta) functionSnapshotDiff {
	// nil means the registration omitted the snapshot; it must not delete all
	// existing functions during heartbeat-compatible registrations.
	if current == nil {
		return functionSnapshotDiff{}
	}
	diff := functionSnapshotDiff{}
	resources := map[string]struct{}{}
	for functionID, previousMeta := range previous {
		currentMeta, ok := current[functionID]
		if !ok {
			diff.Removed = append(diff.Removed, functionID)
			if resource := strings.TrimSpace(previousMeta.Resource); resource != "" {
				resources[resource] = struct{}{}
			}
			continue
		}
		if !reflect.DeepEqual(previousMeta, currentMeta) {
			diff.Changed = append(diff.Changed, functionID)
		}
		for _, resource := range []string{previousMeta.Resource, currentMeta.Resource} {
			if resource = strings.TrimSpace(resource); resource != "" {
				resources[resource] = struct{}{}
			}
		}
	}
	for functionID, currentMeta := range current {
		if _, ok := previous[functionID]; !ok {
			diff.Added = append(diff.Added, functionID)
		}
		if resource := strings.TrimSpace(currentMeta.Resource); resource != "" {
			resources[resource] = struct{}{}
		}
	}
	sort.Strings(diff.Added)
	sort.Strings(diff.Changed)
	sort.Strings(diff.Removed)
	for resource := range resources {
		diff.Resources = append(diff.Resources, resource)
	}
	sort.Strings(diff.Resources)
	return diff
}

func sortedStringSet(values map[string]bool) []string {
	items := make([]string, 0, len(values))
	for value := range values {
		if value != "" {
			items = append(items, value)
		}
	}
	sort.Strings(items)
	return items
}

func stringSet(values []string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			set[value] = true
		}
	}
	return set
}

// validateAgentFunctionContracts keeps the registry write boundary aligned
// with the SDK and OpenAPI adapters. A caller that bypasses the control
// handler must not persist a dashboard presentation extension in a schema.
func validateAgentFunctionContracts(functions map[string]FunctionMeta) error {
	functionIDs := make([]string, 0, len(functions))
	for functionID := range functions {
		functionIDs = append(functionIDs, functionID)
	}
	sort.Strings(functionIDs)

	for _, functionID := range functionIDs {
		meta := functions[functionID]
		if violation, ok := registrationguard.FindPresentationViolation(nil, meta.InputSchema, meta.OutputSchema); ok {
			return fmt.Errorf("function %q %s contains forbidden presentation field %q", functionID, violation.Location, violation.Field)
		}
	}
	return nil
}
