package identity

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestLDAPProvider_DefaultDial_ConnectionRefused exercises NewLDAPProvider's built-in
// default dial closure (ldap.DialURL), connecting to a local port that will refuse, covering its error return path.
func TestLDAPProvider_DefaultDial_ConnectionRefused(t *testing.T) {
	p := NewLDAPProvider(LDAPConfig{Addr: "ldap://127.0.0.1:1"})

	ident, err := p.Authenticate(context.Background(), "alice", "s3cret")
	if err == nil {
		t.Fatalf("expected dial error, got identity %+v", ident)
	}
	if !strings.Contains(err.Error(), "ldap dial") {
		t.Fatalf("error should wrap dial failure, got: %v", err)
	}
}

// TestLDAPProvider_DefaultDial_Success covers the success return path of the default dial closure:
// after the TCP connection to a local listener succeeds, the server disconnects immediately so the following Bind fails.
func TestLDAPProvider_DefaultDial_Success(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			// Disconnect right after accepting, so the client's Bind gets a connection error.
			_ = conn.Close()
		}
	}()

	p := NewLDAPProvider(LDAPConfig{
		Addr:               "ldap://" + listener.Addr().String(),
		UserDNTemplate:     "uid=%s,ou=people,dc=example,dc=com",
		InsecureSkipVerify: true,
	})

	// dial itself succeeds; Bind fails because the server disconnected => ErrInvalidCredentials.
	_, err = p.Authenticate(context.Background(), "alice", "s3cret")
	if err == nil {
		t.Fatal("expected bind failure after successful dial")
	}
}

// TestOIDCProvider_DiscoveryFailure covers the branch in NewOIDCProvider where
// the discovery endpoint request fails (oidc.go:45).
func TestOIDCProvider_DiscoveryFailure(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)

	p, err := NewOIDCProvider(context.Background(), OIDCConfig{Issuer: srv.URL})
	if err == nil {
		t.Fatal("expected discovery error")
	}
	if p != nil {
		t.Fatalf("expected nil provider on error, got %+v", p)
	}
	if !strings.Contains(err.Error(), "oidc discovery") {
		t.Fatalf("error should wrap discovery failure, got: %v", err)
	}
}

// TestOIDCProvider_ExchangeClaimsUnmarshalFailure covers the branch in Exchange where
// idToken.Claims deserialization fails (oidc.go:95).
//
// Approach: during Verify, go-oidc first deserializes the payload into an internal struct (unknown field
// "big" is skipped without numeric range checks), and signature/issuer/aud/exp validation all pass;
// then when Claims decodes into map[string]interface{}, "big":1e999 fails because it exceeds the float64
// representable range.
func TestOIDCProvider_ExchangeClaimsUnmarshalFailure(t *testing.T) {
	_, cfg, sign, _ := newSignedIDP(t)
	sign(map[string]interface{}{
		"aud": "croupier",
		"sub": "u1",
		"exp": json.RawMessage("9999999999"),
		"iat": json.RawMessage("0"),
		// go-oidc's internal struct skips unknown fields (no numeric range check triggered),
		// while decoding map[string]interface{} into float64 reports an overflow.
		"big": json.RawMessage("1e999"),
	})

	p := mustProvider(t, cfg)

	ident, err := p.Exchange(context.Background(), "code")
	if err == nil {
		t.Fatalf("expected claims unmarshal error, got identity %+v", ident)
	}
	if !strings.Contains(err.Error(), "oidc parse claims") {
		t.Fatalf("error should wrap claims parse failure, got: %v", err)
	}
}
