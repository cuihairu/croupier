package dispatch

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	apperrors "github.com/cuihairu/croupier/internal/errors"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
)

// ListFunctionAgents returns agent IDs that currently expose the function.
func (d *Dispatcher) ListFunctionAgents(functionID string) []string {
	now := time.Now()
	d.store.Mu().RLock()
	defer d.store.Mu().RUnlock()
	var ids []string
	for _, agent := range d.store.AgentsUnsafe() {
		if agent == nil || agent.AgentID == "" {
			continue
		}
		if !agent.ExpireAt.After(now) {
			continue
		}
		if meta, ok := agent.Functions[functionID]; ok && meta.Enabled {
			ids = append(ids, agent.AgentID)
		}
	}
	return ids
}

func pickAgentByHash(candidates []*reg.AgentSession, key string) *reg.AgentSession {
	if len(candidates) == 0 {
		return nil
	}
	if len(candidates) == 1 {
		return candidates[0]
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return candidates[0]
	}
	// FNV-1a
	var h uint32 = 2166136261
	for i := 0; i < len(key); i++ {
		h ^= uint32(key[i])
		h *= 16777619
	}
	idx := int(h % uint32(len(candidates)))
	return candidates[idx]
}

// pickAgent returns a live agent that owns the function without a scope
// constraint. Scoped HTTP execution always uses pickAgentWithRouting.
func (d *Dispatcher) pickAgent(functionID string) (*reg.AgentSession, error) {
	return d.pickAgentInScope(functionID, "", "", false)
}

func (d *Dispatcher) pickAgentInScope(functionID, gameID, env string, scoped bool) (*reg.AgentSession, error) {
	candidates := d.listAgentsForFunctionInScope(functionID, gameID, env, scoped)
	return d.selectAgent(functionID, candidates, gameID, env, scoped)
}

func (d *Dispatcher) selectAgent(functionID string, candidates []*reg.AgentSession, gameID, env string, scoped bool) (*reg.AgentSession, error) {
	if len(candidates) == 0 {
		return nil, d.noLiveAgentError(functionID, gameID, env, scoped)
	}

	// Use load balancer if HA is enabled
	d.mu.RLock()
	useLoadBalancer := d.loadBalancer != nil
	tracker := d.healthTracker
	d.mu.RUnlock()

	if useLoadBalancer && tracker != nil {
		// Build candidates with health state
		candidateList := d.loadBalancer.BuildCandidates(candidates, functionID)
		if len(candidateList) == 0 {
			return nil, noHealthyAgentError(functionID, gameID, env, scoped)
		}

		selected, err := d.loadBalancer.Select(functionID, candidateList)
		if err != nil {
			return nil, err
		}
		return selected.Session, nil
	}

	// Fallback to original min_id selection
	var chosen *reg.AgentSession
	for _, agent := range candidates {
		if chosen == nil || agent.AgentID < chosen.AgentID {
			chosen = agent
		}
	}
	return chosen, nil
}

func (d *Dispatcher) pickAgentWithRouting(ctx context.Context, functionID string, metadata map[string]string, exclude ...map[string]bool) (*reg.AgentSession, error) {
	gameID, env, scoped, err := routingScopeFromMetadata(metadata)
	if err != nil {
		return nil, err
	}

	serviceID := strings.TrimSpace(metadata["targetServiceId"])
	hashKey := strings.TrimSpace(metadata["hashKey"])
	candidates := d.listAgentsForFunctionInScope(functionID, gameID, env, scoped)
	if len(exclude) > 0 && exclude[0] != nil {
		filtered := make([]*reg.AgentSession, 0, len(candidates))
		for _, a := range candidates {
			if !exclude[0][a.AgentID] {
				filtered = append(filtered, a)
			}
		}
		candidates = filtered
	}
	// Candidate-set expansion: when the set is empty after exclusion (no local
	// candidates, or failover has exhausted the local candidates) and a remote
	// catalog is wired in, query the ownership table synchronously to add
	// remote candidates — this backstops new registrations inside the 30s
	// refreshRemoteSnapshots refill window, refill failures, and missing
	// snapshots. Once a remote candidate is chosen, callAgentRouted forwards
	// the call to the owner. Note the trigger condition is "empty after
	// filtering", not "empty local list"; otherwise failover rounds 2 and 3
	// would never try the remote side. The expanded set is filtered by exclude
	// as well — already-tried failed remote candidates are not offered twice,
	// and once all are exhausted noLiveAgentError closes it out (the
	// failover exhausted → 503 semantics depend on returning empty here).
	if len(candidates) == 0 {
		var excluded map[string]bool
		if len(exclude) > 0 {
			excluded = exclude[0]
		}
		for _, a := range d.expandRemoteCandidates(ctx, functionID, gameID, env, scoped) {
			if a == nil || (excluded != nil && excluded[a.AgentID]) {
				continue
			}
			candidates = append(candidates, a)
		}
	}
	if len(candidates) == 0 {
		return nil, d.noLiveAgentError(functionID, gameID, env, scoped)
	}

	// Targeted: choose the agent that owns the service_id.
	if serviceID != "" {
		var chosen *reg.AgentSession
		for _, agent := range candidates {
			if agentHasService(agent, serviceID, functionID) {
				if chosen == nil || agent.AgentID < chosen.AgentID {
					chosen = agent
				}
			}
		}
		if chosen != nil {
			return chosen, nil
		}
		return nil, apperrors.Newf(apperrors.ErrCodeServiceUnavailable, "select_agent", nil,
			"no live agent for function %s%s with service_id %s", functionID, formatRoutingScope(gameID, env, scoped), serviceID)
	}

	// Hash: choose a stable agent among the already scope-filtered candidates.
	if hashKey != "" {
		sort.Slice(candidates, func(i, j int) bool {
			return candidates[i].AgentID < candidates[j].AgentID
		})
		chosen := pickAgentByHash(candidates, hashKey)
		// pickAgentByHash only returns nil when the input slice is empty;
		// len(candidates)==0 above already returned an error, so chosen is never
		// nil here — the nil branch was dead code and has been removed.
		return chosen, nil
	}

	return d.selectAgent(functionID, candidates, gameID, env, scoped)
}

func routingScopeFromMetadata(metadata map[string]string) (gameID, env string, scoped bool, err error) {
	if len(metadata) == 0 {
		return "", "", false, nil
	}
	gameID = strings.TrimSpace(metadata["gameId"])
	env = strings.TrimSpace(metadata["env"])
	if gameID == "" && env == "" {
		return "", "", false, nil
	}
	if gameID == "" || env == "" {
		return "", "", false, fmt.Errorf("game_id and env must be supplied together for agent routing")
	}
	return gameID, env, true, nil
}

func agentCanInvoke(agent *reg.AgentSession, functionID string, now time.Time, gameID, env string, scoped bool) bool {
	if agent == nil || !agent.ExpireAt.After(now) {
		return false
	}
	// Draining nodes no longer receive new routes (ops drain; the agent-side
	// ProviderSession draining is a second line of defense). In-flight requests
	// are closed out by the drain grace window, not cancelled here.
	if agent.Draining {
		return false
	}
	if scoped && (strings.TrimSpace(agent.GameID) != gameID || strings.TrimSpace(agent.Env) != env) {
		return false
	}
	meta, ok := agent.Functions[functionID]
	return ok && meta.Enabled
}

func formatRoutingScope(gameID, env string, scoped bool) string {
	if !scoped {
		return ""
	}
	return fmt.Sprintf(" in game_id %s env %s", gameID, env)
}

// noLiveAgentError closes out "no available candidates for dispatch". When the
// function is blocked by a function-level version floor (a registration warning
// function_version_below_minimum exists and the floor is still configured), it
// returns the dedicated error code FUNCTION_VERSION_BELOW_MINIMUM —
// distinguishable by code from "the agent genuinely has no live session", so
// operators do not mistake a floor block for a connectivity failure and start
// inspecting agents; when it does not match, it falls back to the original 503
// service_unavailable semantics (E9).
func (d *Dispatcher) noLiveAgentError(functionID, gameID, env string, scoped bool) error {
	if w, ok := d.functionVersionFloorBlock(functionID, gameID, env, scoped); ok {
		version := w.Version
		if version == "" {
			version = "unknown"
		}
		return apperrors.Newf(apperrors.ErrCodeFunctionVersionBelowMinimum, "invoke", nil,
			"function %s%s blocked by version floor: registered version %s is below the configured minimum (upgrade the game server and re-register, or adjust the version floor in the function catalog)",
			functionID, formatRoutingScope(gameID, env, scoped), version)
	}
	return apperrors.Newf(apperrors.ErrCodeServiceUnavailable, "invoke", nil,
		"no live agent for function %s%s", functionID, formatRoutingScope(gameID, env, scoped))
}

// functionVersionFloorBlock decides whether valid version-floor block evidence
// exists for the function: it only matches when both conditions hold — the
// registration warning (a registration was actually rejected) and the floor
// still being configured (the authoritative side; deleting the floor does not
// automatically clear the warning). A stale warning for an already deleted
// floor must not misreport "the agent genuinely has no live session" as
// "blocked by the version floor".
func (d *Dispatcher) functionVersionFloorBlock(functionID, gameID, env string, scoped bool) (reg.FunctionRegistrationWarning, bool) {
	if d == nil || d.store == nil || !scoped {
		return reg.FunctionRegistrationWarning{}, false
	}
	warnings := d.store.ListRegistrationWarnings(reg.RegistrationWarningFilter{
		GameID:     gameID,
		Env:        env,
		FunctionID: functionID,
		Code:       reg.WarningCodeFunctionVersionBelowMinimum,
		Limit:      1,
	})
	if len(warnings) == 0 {
		return reg.FunctionRegistrationWarning{}, false
	}
	if d.store.GetFunctionVersionFloor(gameID, env, functionID) == "" {
		return reg.FunctionRegistrationWarning{}, false
	}
	return warnings[0], true
}

func noHealthyAgentError(functionID, gameID, env string, scoped bool) error {
	return apperrors.Newf(apperrors.ErrCodeServiceUnavailable, "invoke", nil,
		"no healthy agents available for function %s%s", functionID, formatRoutingScope(gameID, env, scoped))
}
