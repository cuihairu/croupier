package svc

import (
	"context"

	"github.com/cuihairu/croupier/internal/cluster"
	"github.com/cuihairu/croupier/internal/platform/lbstats"
)

// ClusterRuntime exposes runtime handles for multi-instance HA (diagnostics, ops views, forwarding wiring).
type ClusterRuntime struct {
	InstanceID string
	Epoch      uint64
	Mesh       *cluster.MeshInterconnect
	// OwnerHooks holds the Agent session ownership hooks (injected by the control/tcp listener).
	OwnerHooks *cluster.OwnerHooks
	// LBStats is a read-only proxy for LB monitoring (nil when Prometheus is not configured).
	LBStats *lbstats.LBStatsService
	// Membership is the member table (the ops cluster view reads live instances from it).
	Membership cluster.Membership
	// Resolver is the shared ownership resolver (heartbeat self-healing reads back the scope).
	Resolver cluster.OwnerStore
	// OwnerStats returns instance -> number of held agents (aggregated from the shared ownership table).
	OwnerStats func(ctx context.Context) map[string]int64
	// ListAgentOwners returns all ownership records within the TTL (the full
	// source for the cluster-mode agent list; the local registry only holds
	// connections of this instance).
	ListAgentOwners func(ctx context.Context) ([]cluster.AgentOwnerRecord, error)
}
