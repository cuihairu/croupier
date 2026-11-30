// Vault wiring (vault-provider design §4): config→vault.SourceOptions field-by-field
// mapping + startup unlock preflight. enabled=false or a provider build failure -> ctx.Vault=nil
// (callers need no changes and keep current behaviour); preflight failures do not block startup (fail-soft, same as a missing outlet
// token - callers handle ErrLocked/ErrPassphraseMissing themselves).
package svc

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/platform/vault"
	"github.com/cuihairu/croupier/internal/security/jwtutil"
)

// newVaultProvider builds the vault provider from config (todo 4251 wiring order: DB DSN and other
// entry points may be vault:// references, so the provider must be in place before openDatabase).
// enabled=false -> nil (no behaviour change for existing inline deployments); build failure -> nil + warn.
// Unlock preflight is fail-soft: a missing or mismatched passphrase surfaces in startup logs rather than on first credential fetch.
func newVaultProvider(c config.Config) vault.Provider {
	cfg := c.Vault
	if !cfg.Enabled {
		return nil
	}
	p, err := buildVaultProvider(cfg)
	if err != nil {
		slog.WarnContext(context.Background(), "vault enabled but provider build failed; vault stays unwired",
			"provider", cfg.Provider, "error", err)
		return nil
	}
	if err := p.Unlock(context.Background()); err != nil {
		slog.WarnContext(context.Background(), "vault unlock failed at startup; callers get ErrLocked until unlock",
			"provider", p.Name(), "error", err)
	}
	return p
}

// wireVault wires the vault config into ctx.Vault / ctx.Secrets. Switching providers = changing only
// the vault.provider config key (acceptance criterion 1: the business call surface uses the Provider/Resolver interfaces
// with zero changes).
func wireVault(ctx *ServiceContext) {
	p := newVaultProvider(ctx.Config)
	if p == nil {
		return
	}
	ctx.Vault = p
	if ctx.Secrets == nil {
		ctx.Secrets = vault.NewResolver(p)
	}
	slog.InfoContext(context.Background(), "vault provider wired", "provider", p.Name())
}

// resolveJWTSecret expands any reference inside the JWT secret value before passing it to ResolveSecret (todo 4251).
// A reference resolution failure returns an error - callers must fail hard and must not fall back to DevSecret (fail-closed).
func resolveJWTSecret(cfg config.Config, secrets vault.Resolver) (string, error) {
	s, err := secrets(context.Background(), cfg.Auth.JWTSecret)
	if err != nil {
		return "", fmt.Errorf("jwt secret resolve: %w", err)
	}
	cfg.Auth.JWTSecret = s
	return jwtutil.ResolveSecret(cfg)
}

// resolveSecretOrPassthrough expands references inside a credential value (todo 4251): when resolver is
// nil or the value is not a reference, it is returned unchanged (legacy passthrough).
func resolveSecretOrPassthrough(ctx context.Context, resolve vault.Resolver, value string) (string, error) {
	if resolve == nil || !vault.IsVaultRef(value) {
		return value, nil
	}
	return resolve(ctx, value)
}

// buildVaultProvider maps config→SourceOptions field by field (default provider=local).
func buildVaultProvider(cfg config.VaultConfig) (vault.Provider, error) {
	provider := cfg.Provider
	if provider == "" {
		provider = vault.ProviderLocal
	}
	src := cfg.Providers[provider]
	return vault.Build(provider, vault.SourceOptions{
		Path:          src.Path,
		PassphraseEnv: src.PassphraseEnv,
		Prefix:        src.Prefix,
		SessionTTL:    time.Duration(cfg.SessionTtlSeconds) * time.Second,
	})
}
