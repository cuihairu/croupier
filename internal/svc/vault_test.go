// Vault wiring coverage (vault-provider design §4): enabled=false means no wiring,
// providers are built by registry key, startup unlock precheck is fail-soft, and unknown providers are rejected.
// Acceptance criterion 1 (todo 4252 batch header: "switching provider for real requires a config change only") is evidenced
// in TestWireVaultProviderSwitchConfigOnly: over the same credential-fetch call surface, changing only
// the config provider key makes the local/env providers deliver the same credential in turn.
package svc

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/platform/vault"
)

// vaultConsumer simulates a business integration point: it depends only on the Provider interface and neither knows nor cares
// which provider backs it (the target shape of the 4251 integration-point refactor).
func vaultConsumer(p vault.Provider, path string) (string, error) {
	return p.Read(context.Background(), path)
}

func vaultConfig(provider string, providers map[string]config.VaultSourceConfig) config.Config {
	return config.Config{Vault: config.VaultConfig{
		Enabled:   true,
		Provider:  provider,
		Providers: providers,
	}}
}

func TestWireVaultDisabledStaysNil(t *testing.T) {
	ctx := &ServiceContext{}
	wireVault(ctx)
	if ctx.Vault != nil {
		t.Fatal("disabled vault must stay nil (zero behavior change)")
	}
}

func TestWireVaultLocalRoundtrip(t *testing.T) {
	t.Setenv("CROUPIER_TEST_VAULT_PASS", "svc-pass-1")
	path := filepath.Join(t.TempDir(), "vault.json")
	ctx := &ServiceContext{Config: vaultConfig(vault.ProviderLocal, map[string]config.VaultSourceConfig{
		vault.ProviderLocal: {Path: path, PassphraseEnv: "CROUPIER_TEST_VAULT_PASS"},
	})}
	wireVault(ctx)
	if ctx.Vault == nil {
		t.Fatal("enabled local vault must be wired")
	}
	if err := ctx.Vault.Write(context.Background(), "channels/payment", "merchant-key"); err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, err := vaultConsumer(ctx.Vault, "channels/payment")
	if err != nil || got != "merchant-key" {
		t.Fatalf("consumer read = %q, %v", got, err)
	}
}

// Evidence for acceptance criterion 1: over the same consumer call surface, changing only the config provider key (local -> env),
// the credential is still retrieved — zero changes to business code.
func TestWireVaultProviderSwitchConfigOnly(t *testing.T) {
	t.Setenv("CROUPIER_TEST_VAULT_PASS", "svc-pass-1")
	t.Setenv("TEST_SWITCH_SMTP_PASSWORD", "smtp-secret-via-env")
	path := filepath.Join(t.TempDir(), "vault.json")

	ctx := &ServiceContext{Config: vaultConfig(vault.ProviderLocal, map[string]config.VaultSourceConfig{
		vault.ProviderLocal: {Path: path, PassphraseEnv: "CROUPIER_TEST_VAULT_PASS"},
	})}
	wireVault(ctx)
	if ctx.Vault == nil || ctx.Vault.Name() != vault.ProviderLocal {
		t.Fatalf("first config should wire local, got %v", ctx.Vault)
	}
	if err := ctx.Vault.Write(context.Background(), "smtp/password", "smtp-secret-via-env"); err != nil {
		t.Fatalf("local write: %v", err)
	}
	got, err := vaultConsumer(ctx.Vault, "smtp/password")
	if err != nil || got != "smtp-secret-via-env" {
		t.Fatalf("local consumer read = %q, %v", got, err)
	}

	// Config change only: switch provider to env (same credential value, now sourced from an orchestration-layer env var).
	ctx2 := &ServiceContext{Config: vaultConfig(vault.ProviderEnv, map[string]config.VaultSourceConfig{
		vault.ProviderEnv: {Prefix: "TEST_SWITCH_"},
	})}
	wireVault(ctx2)
	if ctx2.Vault == nil || ctx2.Vault.Name() != vault.ProviderEnv {
		t.Fatalf("switched config should wire env, got %v", ctx2.Vault)
	}
	got, err = vaultConsumer(ctx2.Vault, "smtp/password")
	if err != nil || got != "smtp-secret-via-env" {
		t.Fatalf("env consumer read = %q, %v", got, err)
	}
}

func TestWireVaultUnknownProviderRejected(t *testing.T) {
	ctx := &ServiceContext{Config: vaultConfig("no-such", nil)}
	wireVault(ctx)
	if ctx.Vault != nil {
		t.Fatal("unknown provider must leave vault unwired")
	}
}

func TestWireVaultStartupUnlockWarnNotFatal(t *testing.T) {
	// Missing passphrase env var: the precheck fails without blocking (fail-soft), the provider stays wired,
	// and the caller handles ErrLocked on its own (same policy as a missing outlet token).
	path := filepath.Join(t.TempDir(), "vault.json")
	ctx := &ServiceContext{Config: vaultConfig(vault.ProviderLocal, map[string]config.VaultSourceConfig{
		vault.ProviderLocal: {Path: path, PassphraseEnv: "CROUPIER_TEST_VAULT_PASS_MISSING"},
	})}
	wireVault(ctx)
	if ctx.Vault == nil {
		t.Fatal("unlock failure must not unwire the provider")
	}
	if !ctx.Vault.Locked() {
		t.Fatal("vault without passphrase must report Locked")
	}
	if _, err := vaultConsumer(ctx.Vault, "smtp/password"); err == nil {
		t.Fatal("locked vault consumer read must fail")
	}
}

// ---- Reference-in-credential-value integration point (todo 4251) ----

// refStubProvider is a minimal Provider stub: Read hits a fixed table; all other reads return errors.
type refStubProvider struct{ entries map[string]string }

func (p *refStubProvider) Name() string                 { return "stub" }
func (p *refStubProvider) Unlock(context.Context) error { return nil }
func (p *refStubProvider) Locked() bool                 { return false }
func (p *refStubProvider) Lock()                        {}
func (p *refStubProvider) Read(_ context.Context, path string) (string, error) {
	if v, ok := p.entries[path]; ok {
		return v, nil
	}
	return "", vault.ErrNotFound
}
func (p *refStubProvider) Write(context.Context, string, string) error { return vault.ErrReadOnly }
func (p *refStubProvider) List(context.Context) ([]vault.EntryMeta, error) {
	return nil, vault.ErrReadOnly
}
func (p *refStubProvider) Delete(context.Context, string) error { return vault.ErrReadOnly }

// DSN reference expansion: the expanded scheme drives auto detection (postgres://).
//
// Environment isolation: the CI Unit job globally exports DATABASE_URL=":memory:" (also used by db_test),
// so resolveDriverAndDSN's env override would override the struct DSN built by this test — all three cases
// must first clear DB_DRIVER/DATABASE_URL before testing the struct surface.
func neutralizeDSNEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DB_DRIVER", "")
	t.Setenv("DATABASE_URL", "")
}

func TestResolveDriverAndDSN_VaultRefExpanded(t *testing.T) {
	neutralizeDSNEnv(t)
	secrets := vault.NewResolver(&refStubProvider{entries: map[string]string{
		"db/dsn": "postgres://u:p@dbhost:5432/gamedb",
	}})
	driver, dsn, err := resolveDriverAndDSN(config.Config{
		Database: config.DatabaseConfig{DataSource: "vault://db/dsn"},
	}, secrets)
	if err != nil {
		t.Fatalf("resolveDriverAndDSN: %v", err)
	}
	if driver != "postgres" {
		t.Fatalf("driver = %q, want postgres (auto-detect on expanded DSN)", driver)
	}
	if dsn != "postgres://u:p@dbhost:5432/gamedb" {
		t.Fatalf("dsn = %q, want expanded", dsn)
	}
}

// nil resolver (CLI surface): references pass through as-is, no expansion and no error.
func TestResolveDriverAndDSN_VaultRefNilResolverPassthrough(t *testing.T) {
	neutralizeDSNEnv(t)
	driver, dsn, err := resolveDriverAndDSN(config.Config{
		Database: config.DatabaseConfig{DataSource: "vault://db/dsn"},
	}, nil)
	if err != nil {
		t.Fatalf("resolveDriverAndDSN: %v", err)
	}
	if dsn != "vault://db/dsn" {
		t.Fatalf("dsn = %q, want raw ref passthrough", dsn)
	}
	if driver != "sqlite" {
		t.Fatalf("driver = %q, want sqlite (ref has no scheme)", driver)
	}
}

// Resolution failure = explicit error (fail-closed): never send the reference string to the driver as a real DSN.
func TestResolveDriverAndDSN_VaultRefFailureFailsClosed(t *testing.T) {
	neutralizeDSNEnv(t)
	secrets := vault.NewResolver(nil)
	_, _, err := resolveDriverAndDSN(config.Config{
		Database: config.DatabaseConfig{DataSource: "vault://db/dsn"},
	}, secrets)
	if err == nil {
		t.Fatal("ref resolve failure must error (fail closed)")
	}
	if !strings.Contains(err.Error(), "db/dsn") {
		t.Fatalf("error = %q, want reference path in message", err.Error())
	}
}

// JWT secret inline passthrough (zero behavior change for existing paths).
func TestResolveJWTSecret_InlinePassthrough(t *testing.T) {
	secret, err := resolveJWTSecret(config.Config{
		Auth: config.AuthConfig{JWTSecret: "inline-jwt-secret"},
	}, vault.NewResolver(nil))
	if err != nil || secret != "inline-jwt-secret" {
		t.Fatalf("secret = %q err = %v, want passthrough", secret, err)
	}
}

// JWT secret reference expansion: the plaintext comes from the vault (in-memory only).
func TestResolveJWTSecret_RefExpanded(t *testing.T) {
	secret, err := resolveJWTSecret(config.Config{
		Auth: config.AuthConfig{JWTSecret: "vault://auth/jwt"},
	}, vault.NewResolver(&refStubProvider{entries: map[string]string{"auth/jwt": "vaulted-jwt-secret"}}))
	if err != nil || secret != "vaulted-jwt-secret" {
		t.Fatalf("secret = %q err = %v, want expanded", secret, err)
	}
}

// JWT secret reference resolution failure = hard error (fail-closed): never fall back to DevSecret.
func TestResolveJWTSecret_RefFailureFailsClosed(t *testing.T) {
	_, err := resolveJWTSecret(config.Config{
		Auth: config.AuthConfig{JWTSecret: "vault://auth/jwt"},
	}, vault.NewResolver(nil))
	if err == nil {
		t.Fatal("ref resolve failure must error, never fall back to DevSecret")
	}
	if strings.Contains(err.Error(), "DevSecret") || err == nil {
		t.Fatalf("error = %v, want explicit resolve failure", err)
	}
}

// wireVault wires the Resolver: when enabled, ctx.Vault and ctx.Secrets are set up together.
func TestWireVaultWiresSecretsResolver(t *testing.T) {
	t.Setenv("CROUPIER_TEST_VAULT_PASS", "svc-pass-2")
	dir := t.TempDir()
	src := map[string]config.VaultSourceConfig{
		"local": {Path: filepath.Join(dir, "vault.json"), PassphraseEnv: "CROUPIER_TEST_VAULT_PASS"},
	}
	ctx := &ServiceContext{Config: vaultConfig(vault.ProviderLocal, src)}
	wireVault(ctx)
	if ctx.Vault == nil || ctx.Secrets == nil {
		t.Fatalf("Vault=%v Secrets=%v, want both wired when enabled", ctx.Vault, ctx.Secrets)
	}
	// Read a reference through the Resolver (write -> read round trip).
	if err := ctx.Vault.Write(context.Background(), "auth/jwt", "jwt-value"); err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, err := ctx.Secrets(context.Background(), "vault://auth/jwt")
	if err != nil || got != "jwt-value" {
		t.Fatalf("Secrets(ref) = %q, %v; want jwt-value", got, err)
	}

	// Disabled: Secrets stays nil (the top of NewServiceContext wires a non-nil one separately).
	ctx2 := &ServiceContext{}
	wireVault(ctx2)
	if ctx2.Secrets != nil {
		t.Fatal("disabled vault must not wire Secrets")
	}
}
