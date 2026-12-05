package targetref

import (
	"fmt"
	"strings"
)

// Candidate is one live provider instance that could serve a function within
// an exact (gameId, env) scope. ServerID is the provider-reported business
// server identity (provider metadata "serverId") — the business zone/server
// the instance hosts, never a host address.
type Candidate struct {
	AgentID    string
	ProviderID string
	ServerID   string
	Addr       string
}

// RegistrationSurface enumerates the live registration surface for exact
// scopes. Implementations answer: which provider instances currently host
// functionID within this gameId/env?
type RegistrationSurface interface {
	Candidates(functionID, gameID, env string) ([]Candidate, error)
}

// ExecutionTarget is the resolved single execution target for a business
// reference. It carries what the dispatcher needs to pin the call
// (TargetServiceID semantics: the provider instance identity) plus the audit
// trail (server + fingerprint), so callers never re-derive it.
type ExecutionTarget struct {
	FunctionID string
	AgentID    string
	ProviderID string
	ServerID   string
	// TargetServiceID is the routing key the invoke metadata expects
	// (targeted mode pinning).
	TargetServiceID string
	// RefFingerprint is the resolved reference's identity fingerprint for
	// audit/snapshot correlation; empty when resolution ran against a bare
	// server reference.
	RefFingerprint string
}

// ResolveExecutionTarget maps a business target onto exactly one live
// execution target under a multi-game registration surface.
//
// Rules (draft GAME-008 / ADR 0002 decision 4):
//   - Scope is matched exactly. A reference from another game/env is refused
//     with ErrCrossScopeRefusal — never silently re-scoped, never defaulted
//     to the requested scope.
//   - The business server comes from the reference. server is taken from
//     ServerID; player_role already carries one; player_account and
//     player_cohort must first resolve their server through the mapping
//     source. A host address, the gameId, or the env is never accepted as a
//     business server.
//   - Candidates are filtered by (functionID, exact scope, serverId).
//     Zero matches → ErrUnresolvedTarget; more than one → ErrAmbiguousTarget
//     (no sort-order picks, no load-balancing fallback for a business
//     target); exactly one → the ExecutionTarget.
func ResolveExecutionTarget(surface RegistrationSurface, source MappingSource, functionID string, scope Scope, ref Ref) (ExecutionTarget, error) {
	if surface == nil {
		return ExecutionTarget{}, fmt.Errorf("registration surface is required")
	}
	if strings.TrimSpace(functionID) == "" {
		return ExecutionTarget{}, fmt.Errorf("%w: functionID is required", ErrInvalidRef)
	}
	if strings.TrimSpace(scope.GameID) == "" || strings.TrimSpace(scope.Env) == "" {
		return ExecutionTarget{}, fmt.Errorf("%w: resolution scope invalid: scope.gameId and scope.env are required", ErrInvalidRef)
	}

	serverID := ref.ServerID
	if ref.TargetType != "" {
		if err := Validate(ref); err != nil {
			return ExecutionTarget{}, err
		}
		// Exact scope match: the reference must already live in the scope
		// resolution was asked for.
		if ref.Scope.GameID != scope.GameID || ref.Scope.Env != scope.Env {
			return ExecutionTarget{}, fmt.Errorf("%w: ref scope %s/%s != requested scope %s/%s",
				ErrCrossScopeRefusal, ref.Scope.GameID, ref.Scope.Env, scope.GameID, scope.Env)
		}
		// account/cohort references do not carry a server by themselves; the
		// mapping source (game authority) must supply the current server.
		if serverID == "" {
			resolved, err := resolveServerViaMappings(source, ref)
			if err != nil {
				return ExecutionTarget{}, err
			}
			serverID = resolved
		}
	}
	if strings.TrimSpace(serverID) == "" {
		// No business server reference and no mapping resolved one: refusing
		// is the contract (gameId/env/host are never stand-ins).
		return ExecutionTarget{}, fmt.Errorf("%w: no business serverId on the reference and no mapping resolved one",
			ErrUnresolvedTarget)
	}

	candidates, err := surface.Candidates(functionID, scope.GameID, scope.Env)
	if err != nil {
		return ExecutionTarget{}, fmt.Errorf("registration surface lookup failed: %w", err)
	}
	matching := make([]Candidate, 0, 1)
	for _, c := range candidates {
		if c.ServerID == serverID {
			matching = append(matching, c)
		}
	}
	switch len(matching) {
	case 0:
		return ExecutionTarget{}, fmt.Errorf("%w: no live instance of %q on server %q in %s/%s",
			ErrUnresolvedTarget, functionID, serverID, scope.GameID, scope.Env)
	case 1:
		c := matching[0]
		return ExecutionTarget{
			FunctionID:      functionID,
			AgentID:         c.AgentID,
			ProviderID:      c.ProviderID,
			ServerID:        c.ServerID,
			TargetServiceID: c.ProviderID,
			RefFingerprint:  fingerprintIfPresent(ref),
		}, nil
	default:
		ids := make([]string, 0, len(matching))
		for _, c := range matching {
			ids = append(ids, c.ProviderID)
		}
		return ExecutionTarget{}, fmt.Errorf("%w: %q on server %q in %s/%s is served by %d live instances (%s)",
			ErrAmbiguousTarget, functionID, serverID, scope.GameID, scope.Env, len(matching), strings.Join(ids, ", "))
	}
}

// resolveServerViaMappings resolves the current server for account/cohort
// references through the mapping source, reusing the 0-or-1 rule.
func resolveServerViaMappings(source MappingSource, ref Ref) (string, error) {
	if source == nil {
		return "", fmt.Errorf("%w: %s targets require a mapping source to resolve their current server",
			ErrUnresolvedTarget, string(ref.TargetType))
	}
	resolution, err := ResolveCurrentRef(source, ref)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(resolution.Current.ServerID) == "" {
		return "", fmt.Errorf("%w: mapping resolved the %s but carries no serverId",
			ErrUnresolvedTarget, string(ref.TargetType))
	}
	return resolution.Current.ServerID, nil
}

// fingerprintIfPresent returns the reference fingerprint when a typed
// reference was supplied.
func fingerprintIfPresent(ref Ref) string {
	if ref.TargetType == "" {
		return ""
	}
	return IdentityFingerprint(ref)
}
