package settings

import (
	"context"
	"log/slog"

	"github.com/cuihairu/croupier/internal/platform/vault"
)

var secretResolver vault.Resolver

// SetSecretResolver injects the credential expansion function (called once
// during server assembly; tests reset it with SetSecretResolver(nil)). Also
// safe when the Layered singleton is not yet initialized — the expansion
// function is package-level wiring, and getters pick it up on demand.
func SetSecretResolver(r vault.Resolver) { secretResolver = r }

// secretStr reads secretKeys-class keys and expands references inside the
// value: vault:// references are expanded via the resolver, inline values pass
// through. Resolution failure → empty string + warn log (fail-closed:
// consumers degrade to "not configured", and the reference string is never
// sent out as if it were a real credential). Logs contain only the key name
// and the reference path, never plaintext.
func (l *Layered) secretStr(ctx context.Context, key string) string {
	v, _, ok := l.GetString(ctx, key)
	if !ok || v == "" {
		return ""
	}
	if secretResolver == nil || !vault.IsVaultRef(v) {
		return v
	}
	resolved, err := secretResolver(ctx, v)
	if err != nil {
		slog.WarnContext(ctx, "settings: secret resolve failed; treat as unset",
			"key", key, "error", err)
		return ""
	}
	return resolved
}
