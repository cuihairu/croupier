package main

import (
	"context"

	"github.com/cuihairu/croupier/internal/cluster"
	"github.com/cuihairu/croupier/internal/platform/dispatch"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"gorm.io/gorm"
)

// ownerAgentSource implements dispatch.RemoteAgentSource: the shared
// ownership table (cluster_agent_owners, alive while within TTL) is the
// full set of remote online agents; only agents held by peer instances are
// kept (this instance's own agents go through the local registry and are
// not supplied twice), with details read from the shared agent_sessions
// snapshot table (Providers/Functions are already persisted as JSON and the
// dispatcher side re-checks them with the same agentCanInvoke). An
// unreachable ownership table or missing snapshot rows (the race where the
// owner has already Released) yield an empty or partial set — the candidate
// fallback is best effort and must not amplify the failure.
type ownerAgentSource struct {
	owners func(ctx context.Context) ([]cluster.AgentOwnerRecord, error)
	db     *gorm.DB
	selfID string
}

// RemoteAgentSessions returns agent sessions held by peer instances that
// match the scope and have an active snapshot row. With scoped=false the
// scope is not filtered (same semantics as local candidates).
func (s *ownerAgentSource) RemoteAgentSessions(ctx context.Context, gameID, env string, scoped bool) ([]*reg.AgentSession, error) {
	if s == nil || s.owners == nil || s.db == nil {
		return nil, nil
	}
	recs, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	agentIDs := make([]string, 0, len(recs))
	for _, rec := range recs {
		if rec.InstanceID == s.selfID {
			continue
		}
		if scoped && (rec.GameID != gameID || rec.Env != env) {
			continue
		}
		agentIDs = append(agentIDs, rec.AgentID)
	}
	if len(agentIDs) == 0 {
		return nil, nil
	}
	// Agents whose snapshot row is missing are skipped silently (the race
	// window where the ownership table TTL is out of sync with the snapshot
	// row lifetime): consistent with the fallback semantics of the
	// /functions/instances aggregation.
	return reg.NewAgentSessionModel(s.db).LoadActiveSessionsByAgentIDs(ctx, agentIDs)
}

var _ dispatch.RemoteAgentSource = (*ownerAgentSource)(nil)

// activeAgentIDDirectory adapts ControlService.SetActiveAgentDirectory: the
// full agent set from the shared ownership table (alive while within TTL),
// not limited to this instance — agents holding connections here and on
// peers all have a ClaimOwner row; no row = held by no instance = the
// snapshot row is a zombie.
type activeAgentIDDirectory struct {
	resolver cluster.OwnerStore
}

// ActiveAgentIDs returns the deduplicated set of active agent IDs from the ownership table.
func (d activeAgentIDDirectory) ActiveAgentIDs(ctx context.Context) ([]string, error) {
	if d.resolver == nil {
		return nil, nil
	}
	recs, err := d.resolver.ListAliveOwners(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(recs))
	seen := make(map[string]bool, len(recs))
	for _, rec := range recs {
		if seen[rec.AgentID] {
			continue
		}
		seen[rec.AgentID] = true
		ids = append(ids, rec.AgentID)
	}
	return ids, nil
}
