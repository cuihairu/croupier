package cluster

import (
	"context"
)

// OwnerStore is the storage abstraction over the shared ownership table. Two production implementations:
//   - DBOwnerResolver: shared relational database (postgres/mysql/sqlite, default)
//   - RedisOwnerResolver: Redis (cluster.store: redis, leases rely on key TTL)
//
// Single-instance deployments do not construct an OwnerStore (Cluster is nil, hooks no-op).
type OwnerStore interface {
	// ClaimOwner declares instanceID as holding this Agent (overwrite on register/reconnect).
	ClaimOwner(ctx context.Context, agentID, gameID, env, instanceID string, epoch uint64, labels map[string]string) error
	// Touch renews the lease (only if the record still belongs to this instance; silently no-op when taken over).
	Touch(ctx context.Context, agentID string) error
	// Release releases ownership (only records held by this instance).
	Release(ctx context.Context, agentID string) error

	// ResolveOwner returns the alive instance holding this Agent; (nil) when none alive.
	// Alive = owner record not expired AND member lease not expired (peers cross-check).
	ResolveOwner(ctx context.Context, agentID string) (*PeerInfo, error)
	// FindOwner reads back the ownership record (no TTL filtering; used for heartbeat scope
	// self-healing). In Redis an expired key is treated as absent (minor near-expiry window).
	FindOwner(ctx context.Context, agentID string) (*AgentOwnerRecord, error)
	// ListAliveOwners returns all ownership records within TTL (the full cross-instance agent list).
	ListAliveOwners(ctx context.Context) ([]AgentOwnerRecord, error)
	// CountAgentsByOwner aggregates the active agent count held per instance (cluster page).
	CountAgentsByOwner(ctx context.Context) (map[string]int64, error)
	// SelfOwnerScope returns the agent's scope, only when this instance is the current Claim holder.
	SelfOwnerScope(ctx context.Context, agentID string) (gameID, env string, ok bool)

	// SetMesh injects the mesh (used by ResolveOwner to cross-validate instance leases).
	SetMesh(m *MeshInterconnect)
}

// Compile-time assertion: the DB implementation satisfies the abstraction.
var _ OwnerStore = (*DBOwnerResolver)(nil)
