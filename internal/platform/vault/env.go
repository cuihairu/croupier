package vault

import (
	"context"
	"os"
	"sort"
	"strings"
	"time"
)

// DefaultEnvPrefix is the default environment variable name prefix for the env source.
const DefaultEnvPrefix = "CROUPIER_VAULT_ENV_"

// EnvProvider is the environment variable source (read-only): credential paths
// map to prefixed environment variable names. Zero crypto surface for container
// deployments (the orchestration layer manages secrets), zero passwords for
// local development. Path normalization: "/" and "-" are folded into "_" then
// uppercased — "smtp/password" and "smtp_password" both resolve to
// CROUPIER_VAULT_ENV_SMTP_PASSWORD.
type EnvProvider struct {
	prefix string
}

// NewEnvProvider constructs the env source (empty prefix falls back to DefaultEnvPrefix).
func NewEnvProvider(opts SourceOptions) *EnvProvider {
	prefix := opts.Prefix
	if prefix == "" {
		prefix = DefaultEnvPrefix
	}
	return &EnvProvider{prefix: prefix}
}

func (p *EnvProvider) Name() string { return ProviderEnv }

// Unlock always succeeds (the environment is the store; there is no session concept).
func (p *EnvProvider) Unlock(context.Context) error { return nil }

// Locked always returns false.
func (p *EnvProvider) Locked() bool { return false }

// Lock is a no-op.
func (p *EnvProvider) Lock() {}

// envName maps a path to an environment variable name.
func (p *EnvProvider) envName(path string) string {
	n := strings.ReplaceAll(path, "/", "_")
	n = strings.ReplaceAll(n, "-", "_")
	return p.prefix + strings.ToUpper(n)
}

// Read returns the environment variable value; unset/empty means ErrNotFound.
func (p *EnvProvider) Read(_ context.Context, path string) (string, error) {
	if err := ValidatePath(path); err != nil {
		return "", err
	}
	if v, ok := os.LookupEnv(p.envName(path)); ok && v != "" {
		return v, nil
	}
	return "", ErrNotFound
}

// Write is not supported on a read-only source.
func (p *EnvProvider) Write(context.Context, string, string) error { return ErrReadOnly }

// Delete is not supported on a read-only source.
func (p *EnvProvider) Delete(context.Context, string) error { return ErrReadOnly }

// List enumerates prefixed environment variables (reports names only, not
// values); the reverse mapping is lossy — "_" is not restored to "/", so the
// read side uses the "smtp_password" form consistent with List output
// ("smtp/password" is an equivalent read-side alias).
func (p *EnvProvider) List(context.Context) ([]EntryMeta, error) {
	now := time.Now().UTC()
	var metas []EntryMeta
	for _, kv := range os.Environ() {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(name, p.prefix) {
			continue
		}
		suffix := strings.ToLower(strings.TrimPrefix(name, p.prefix))
		metas = append(metas, EntryMeta{Path: suffix, UpdatedAt: now})
	}
	sort.Slice(metas, func(i, j int) bool { return metas[i].Path < metas[j].Path })
	return metas, nil
}
