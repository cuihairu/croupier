package targetref

import (
	"fmt"
	"strings"

	"github.com/cuihairu/croupier/internal/platform/registry"
)

// RegistrySurface adapts the live agent registry to RegistrationSurface. It
// reads the in-memory session snapshot under the store lock and reports, per
// exact (gameId, env) scope, which provider instances host a function and on
// which business server (provider metadata "serverId").
//
// The adapter is read-only and mechanism-only: nothing writes to the
// registry, and no dispatch path consults it yet (GAME-008 draft boundary).
type RegistrySurface struct {
	store *registry.Store
}

// NewRegistrySurface wraps a registry store.
func NewRegistrySurface(store *registry.Store) *RegistrySurface {
	return &RegistrySurface{store: store}
}

// Candidates implements RegistrationSurface. A provider counts when its agent
// session is live for the exact scope, the session hosts functionID, and the
// provider reports metadata["serverId"]. Providers without a serverId are
// skipped: without a business server identity they cannot be named by a
// target reference (observability-only metadata stays out of routing
// elsewhere; here the reference itself demands the identity).
func (r *RegistrySurface) Candidates(functionID, gameID, env string) ([]Candidate, error) {
	if r.store == nil {
		return nil, fmt.Errorf("registry store is required")
	}
	mu := r.store.Mu()
	mu.RLock()
	defer mu.RUnlock()

	out := make([]Candidate, 0, 2)
	for _, sess := range r.store.AgentsUnsafe() {
		if sess == nil || sess.GameID != gameID || sess.Env != env {
			continue
		}
		if _, hosted := sess.Functions[functionID]; !hosted {
			continue
		}
		for _, p := range sess.Providers {
			serverID := strings.TrimSpace(p.Metadata["serverId"])
			if serverID == "" {
				continue
			}
			out = append(out, Candidate{
				AgentID:    sess.AgentID,
				ProviderID: p.ProviderID,
				ServerID:   serverID,
				Addr:       p.Addr,
			})
		}
	}
	return out, nil
}
