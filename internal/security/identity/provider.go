// Package identity defines the authentication identity provider abstraction.
//
// Design intent: the login flow must not hard-code the assumption that users must
// come from the local admins table into core logic. All credential checks must go
// through this package's interfaces, so external sources plug in as new Providers.
//
// Boundary contract: roles and permissions are always decided by the local RBAC
// system (admins/roles tables); a Provider only proves "who you are", not "what
// you can do". External users are JIT persisted as local shadow accounts.
package identity

import (
	"context"
	"errors"
)

// ProviderKind values are the kind identifiers of identity providers.
const (
	KindLocal  = "local"
	KindLDAP   = "ldap"
	KindOIDC   = "oidc"
	KindGitHub = "github"
)

// ErrInvalidCredentials means credential validation failed (unknown user or wrong password).
// Provider implementations must return it (checkable with errors.Is) so callers can uniformly
// reply "wrong username or password" without leaking whether the user exists.
var ErrInvalidCredentials = errors.New("invalid credentials")

// Identity is the authenticated subject. The Provider field identifies the source;
// for local providers the login flow usually has the admin record directly,
// for external providers it JIT-creates the user before resolving the local record.
type Identity struct {
	Provider string
	Username string
	Nickname string
	Email    string
}

// PasswordProvider is a username/password identity provider (local, LDAP).
//
// Implementation requirements:
//   - must return ErrInvalidCredentials (or an error wrapping it) on bad credentials
//   - implementations must be concurrency-safe
type PasswordProvider interface {
	// Kind returns the provider kind identifier (KindLocal / KindLDAP / ...).
	Kind() string
	// Authenticate validates username/password credentials, returning an Identity on success.
	Authenticate(ctx context.Context, username, password string) (*Identity, error)
}

// OAuthProvider is a redirect-authorization identity provider (OIDC).
// The login entry builds the redirect URL; the callback exchanges the code for an identity.
type OAuthProvider interface {
	// Kind returns the provider kind identifier (KindOIDC).
	Kind() string
	// AuthCodeURL builds the authorization URL redirecting to the identity source; state passes through unchanged.
	AuthCodeURL(state string) string
	// Exchange exchanges the authorization code carried by the callback for a verified identity.
	Exchange(ctx context.Context, code string) (*Identity, error)
}
