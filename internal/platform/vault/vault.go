// Package vault is the vault abstraction (vault batch 2026-10-13, todo 4249):
// the unified access surface for sensitive configuration such as channel and
// payment merchant keys, upstream service and database credentials. The new
// persona upgrade has implemented a vault usable as a website password vault;
// each project's vault should be abstracted behind an interface with a
// replaceable provider — this package is that abstraction, with Provider
// implementations wired via a compile-time registry (same shape as
// serverstatus/outlet); switching providers = only changing the config
// provider key.
//
// Hard rules (todo 4250 batch header): secrets do not go into the repo;
// unlock passphrases and plaintext credentials are never logged and never
// appear in error messages. Plaintext obtained by callers may only be passed
// in memory — never write it into logs, audit payloads or error wraps.
package vault

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Closed set of vault errors (machine-branchable; messages contain no passphrase/plaintext credentials).
var (
	// ErrLocked: session not unlocked or expired (local sliding TTL; caller must Unlock again).
	ErrLocked = errors.New("vault locked")
	// ErrNotFound: no credential at the given path.
	ErrNotFound = errors.New("vault entry not found")
	// ErrPassphraseMissing: master passphrase env var not set (passphrase is never in config files).
	ErrPassphraseMissing = errors.New("vault passphrase env not set")
	// ErrPassphraseMismatch: passphrase mismatch or store corrupted (check block cannot be opened).
	ErrPassphraseMismatch = errors.New("vault unlock failed: passphrase mismatch or store corrupted")
	// ErrReadOnly: provider is read-only (e.g. the env source).
	ErrReadOnly = errors.New("vault provider is read-only")
	// ErrInvalidPath: invalid credential path (empty, containing "..", or with an empty segment).
	ErrInvalidPath = errors.New("vault entry path invalid")
)

// EntryMeta is credential entry metadata (path and update time only, never plaintext).
type EntryMeta struct {
	Path      string
	UpdatedAt time.Time
}

// Provider is the vault abstraction (same shape as the persona vault:
// unlock/read/write/list/delete). Implementations own session semantics
// (local: master passphrase KDF + sliding TTL; env: always unlocked).
type Provider interface {
	// Name is the registry key (ProviderLocal / ProviderEnv / ...).
	Name() string
	// Unlock unlocks the session. local reads the passphrase from the master
	// passphrase env var for KDF verification; repeated calls = renewal.
	// Failures return ErrPassphraseMissing / ErrPassphraseMismatch.
	Unlock(ctx context.Context) error
	// Locked reports whether the current state is locked (prerequisite for Read/Write/List/Delete).
	Locked() bool
	// Lock locks immediately (zeroes the session key; does not delete the store).
	Lock()
	// Read returns the credential plaintext (in-memory only; ErrLocked if not unlocked, ErrNotFound if no entry).
	Read(ctx context.Context, path string) (string, error)
	// Write writes/overwrites a credential (ErrLocked if not unlocked; ErrReadOnly for read-only implementations).
	Write(ctx context.Context, path, value string) error
	// List lists credential paths and update times (no plaintext; ErrLocked if not unlocked).
	List(ctx context.Context) ([]EntryMeta, error)
	// Delete deletes a credential (ErrLocked if not unlocked; ErrNotFound if no
	// entry; ErrReadOnly for read-only implementations).
	Delete(ctx context.Context, path string) error
}

// ValidatePath checks path validity (shared by implementations): non-empty,
// no leading/trailing whitespace, no "..", and no empty segment when split
// on "/". Credential paths look like "smtp/password", "channels/dingtalk".
func ValidatePath(path string) error {
	if path == "" || strings.TrimSpace(path) != path || strings.Contains(path, "..") {
		return ErrInvalidPath
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == "" {
			return ErrInvalidPath
		}
	}
	return nil
}

// VaultRefPrefix is the in-value reference prefix (todo 4251 credential
// integration-point rework): a credential config value like
// "vault://smtp/password" denotes a vault path reference; other values are
// treated as inline (existing deployments pass through unchanged). The prefix
// is machine-scannable — `grep -rn "vault://"` inventories all credential
// references repo-wide; the config surface (L1 yaml) and settings surface
// (L3 DB) share the same rule.
const VaultRefPrefix = "vault://"

// IsVaultRef reports whether a config value is a vault path reference.
func IsVaultRef(value string) bool {
	return strings.HasPrefix(value, VaultRefPrefix)
}

// Resolve is the unified credential-value resolution entry point: a vault://
// reference → Provider.Read(path); inline values pass through. If p is nil
// and the value is a reference → explicit error (fail-closed; never silently
// send the reference string as a real credential). Error messages contain
// only the reference path, never plaintext.
func Resolve(ctx context.Context, p Provider, value string) (string, error) {
	if !IsVaultRef(value) {
		return value, nil
	}
	path := strings.TrimPrefix(value, VaultRefPrefix)
	if p == nil {
		return "", fmt.Errorf("vault reference %q but no vault provider wired (fail closed)", path)
	}
	return p.Read(ctx, path)
}

// Resolver expands in-value credential references (decoupling surfaces that
// hold reference values, such as settings/svc, from concrete Provider
// implementations; injection timing is decided by the wiring layer).
type Resolver func(ctx context.Context, value string) (string, error)

// NewResolver adapts a Provider into a Resolver. p may be nil: references
// always error, inline values pass through (preserving legacy inline behavior
// when the vault is disabled; references are fail-closed).
func NewResolver(p Provider) Resolver {
	return func(ctx context.Context, value string) (string, error) {
		return Resolve(ctx, p, value)
	}
}
