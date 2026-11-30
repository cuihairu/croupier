package identity

import (
	"context"
	"crypto/tls"
	"fmt"
	"strings"

	"github.com/go-ldap/ldap/v3"
)

// LDAPConfig holds LDAP provider parameters. Identity parameters are separate
// from business config (default role, etc.); this struct only describes "how to connect to and verify LDAP".
type LDAPConfig struct {
	// Addr is the LDAP server address, e.g. "ldap://ldap.example.com:389" or "ldaps://host:636".
	Addr string
	// BaseDN is the base DN for user search, e.g. "dc=example,dc=com".
	BaseDN string
	// BindDN / BindPassword is an optional service account for search-then-bind (recommended).
	// When empty, anonymous search (requires directory support) or UserDNTemplate direct binding is used.
	BindDN       string
	BindPassword string
	// UserFilter is the filter template for search by username; %s is replaced with the escaped username.
	// Defaults to "(uid=%s)".
	UserFilter string
	// UserDNTemplate is a DN template for search-free direct binding, e.g. "uid=%s,ou=people,dc=example,dc=com".
	// Only needed when BindDN is empty and the directory disallows anonymous search.
	UserDNTemplate string
	// StartTLS upgrades non-ldaps connections to TLS.
	StartTLS bool
	// InsecureSkipVerify skips TLS certificate verification (dev environments with self-signed directories only).
	InsecureSkipVerify bool
}

// ldapConn abstracts the go-ldap connection for test doubles.
type ldapConn interface {
	Bind(username, password string) error
	Search(searchRequest *ldap.SearchRequest) (*ldap.SearchResult, error)
	StartTLS(config *tls.Config) error
	Close() error
}

// LDAPProvider verifies username/password against an LDAP directory.
//
// Authentication flow:
//  1. Establish a connection (optionally with StartTLS)
//  2. If BindDN is configured: bind service account -> search user DN by UserFilter -> bind with user DN + password
//     If not configured: build DN from UserDNTemplate and bind directly (anonymous search if no template)
//  3. A successful bind means authentication passed; cn/mail are also extracted as display attributes
type LDAPProvider struct {
	cfg    LDAPConfig
	dial   func(addr string) (ldapConn, error)
	tlsCfg *tls.Config
}

// NewLDAPProvider creates an LDAP identity provider.
func NewLDAPProvider(cfg LDAPConfig) *LDAPProvider {
	if cfg.UserFilter == "" {
		cfg.UserFilter = "(uid=%s)"
	}
	return &LDAPProvider{
		cfg: cfg,
		dial: func(addr string) (ldapConn, error) {
			conn, err := ldap.DialURL(addr)
			if err != nil {
				return nil, err
			}
			return conn, nil
		},
		tlsCfg: &tls.Config{InsecureSkipVerify: cfg.InsecureSkipVerify}, // #nosec G402 -- explicit config option, defaults to false
	}
}

// Kind implements PasswordProvider.
func (p *LDAPProvider) Kind() string { return KindLDAP }

// Authenticate implements PasswordProvider.
func (p *LDAPProvider) Authenticate(ctx context.Context, username, password string) (*Identity, error) {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return nil, ErrInvalidCredentials
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	conn, err := p.dial(p.cfg.Addr)
	if err != nil {
		return nil, fmt.Errorf("ldap dial: %w", err)
	}
	defer func() { _ = conn.Close() }()

	if p.cfg.StartTLS && !strings.HasPrefix(strings.ToLower(p.cfg.Addr), "ldaps://") {
		if err := conn.StartTLS(p.tlsCfg); err != nil {
			return nil, fmt.Errorf("ldap starttls: %w", err)
		}
	}

	userDN, nickname, email, err := p.locateUser(conn, username)
	if err != nil {
		return nil, err
	}

	// Bind user DN + password; a successful bind proves the credentials valid.
	if err := conn.Bind(userDN, password); err != nil {
		return nil, ErrInvalidCredentials
	}

	ident := &Identity{
		Provider: KindLDAP,
		Username: username,
		Nickname: nickname,
		Email:    email,
	}
	if ident.Nickname == "" {
		ident.Nickname = username
	}
	return ident, nil
}

// locateUser resolves the user DN. Preference order: service account search, then DN template, then anonymous search.
func (p *LDAPProvider) locateUser(conn ldapConn, username string) (dn, nickname, email string, err error) {
	if p.cfg.BindDN != "" {
		if err := conn.Bind(p.cfg.BindDN, p.cfg.BindPassword); err != nil {
			return "", "", "", fmt.Errorf("ldap service bind: %w", err)
		}
		return p.searchUser(conn, username)
	}
	if p.cfg.UserDNTemplate != "" {
		return fmt.Sprintf(p.cfg.UserDNTemplate, ldap.EscapeFilter(username)), "", "", nil
	}
	// Anonymous search (some directories allow anonymous reads but forbid anonymous bind verification).
	return p.searchUser(conn, username)
}

func (p *LDAPProvider) searchUser(conn ldapConn, username string) (dn, nickname, email string, err error) {
	filter := fmt.Sprintf(p.cfg.UserFilter, ldap.EscapeFilter(username))
	req := ldap.NewSearchRequest(
		p.cfg.BaseDN,
		ldap.ScopeWholeSubtree,
		ldap.NeverDerefAliases,
		2, 0, false,
		filter,
		[]string{"dn", "cn", "mail"},
		nil,
	)
	res, err := conn.Search(req)
	if err != nil {
		return "", "", "", fmt.Errorf("ldap search: %w", err)
	}
	if len(res.Entries) == 0 {
		return "", "", "", ErrInvalidCredentials
	}
	if len(res.Entries) > 1 {
		return "", "", "", fmt.Errorf("ldap search: multiple entries for user %q", username)
	}
	entry := res.Entries[0]
	return entry.DN, entry.GetAttributeValue("cn"), entry.GetAttributeValue("mail"), nil
}
