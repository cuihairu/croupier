// AUD-040 regression: agent registration credentials and game/env
// authorization gate.
//
// Root cause: register only required non-empty agent_id/game_id/env, with no
// token/mTLS identity check, and the default config had Insecure:true — an
// attacker able to reach the control port could register a fake agent, hijack
// an agent id, and register malicious functions to take over control-plane
// calls. The fix: explicit hardening via RequireAuth (the listener must be in
// mTLS or startup fails closed; registration requires a verified client
// certificate identity from the peer) + AllowedGameEnvs scope allowlist
// (game/env authorization). Both off/empty by default = compatible with
// existing deployments (insecure can still start, with a startup WARN that
// it is not hardened).
package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// writeAud040TestCert generates a self-signed certificate and writes
// cert/key/ca files (reusing the TLS test pattern).
func writeAud040TestCert(t *testing.T, dir string) (certPath, keyPath, caPath string) {
	t.Helper()
	certPath = filepath.Join(dir, "cert.pem")
	keyPath = filepath.Join(dir, "key.pem")
	caPath = filepath.Join(dir, "ca.pem")

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IsCA:         true,
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	require.NoError(t, err)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)})
	require.NoError(t, os.WriteFile(certPath, certPEM, 0o600))
	require.NoError(t, os.WriteFile(keyPath, keyPEM, 0o600))
	require.NoError(t, os.WriteFile(caPath, certPEM, 0o600))
	return certPath, keyPath, caPath
}

// TestTCPListener_Aud040_RequireAuthStartupValidation verifies RequireAuth's
// startup fail-closed behavior: the listener must be in mTLS (CA configured
// and not plaintext), or startup is refused.
func TestTCPListener_Aud040_RequireAuthStartupValidation(t *testing.T) {
	certPath, keyPath, caPath := writeAud040TestCert(t, t.TempDir())

	t.Run("requireAuth with full mTLS starts", func(t *testing.T) {
		ln, err := NewTCPListener(&TCPListenerConfig{
			Address: "127.0.0.1:0", Insecure: false,
			CertFile: certPath, KeyFile: keyPath, CAFile: caPath,
			RequireAuth: true,
		}, nil, nil, nil)
		require.NoError(t, err)
		_ = ln.Close()
	})

	t.Run("requireAuth with insecure rejected", func(t *testing.T) {
		_, err := NewTCPListener(&TCPListenerConfig{
			Address: "127.0.0.1:0", Insecure: true, RequireAuth: true,
		}, nil, nil, nil)
		require.ErrorContains(t, err, "RequireAuth=true requires mTLS")
	})

	t.Run("requireAuth with server-cert-only rejected", func(t *testing.T) {
		// Server-cert-only (no CA, no client cert check) does not count as mTLS.
		_, err := NewTCPListener(&TCPListenerConfig{
			Address: "127.0.0.1:0", Insecure: false,
			CertFile: certPath, KeyFile: keyPath,
			RequireAuth: true,
		}, nil, nil, nil)
		require.ErrorContains(t, err, "RequireAuth=true requires mTLS")
	})
}

// TestAgentSessionHandler_Aud040_RegisterAuthorization verifies the
// registration-level gate: RequireAuth demands a peer mTLS identity;
// AllowedGameEnvs restricts the declarable scopes.
func TestAgentSessionHandler_Aud040_RegisterAuthorization(t *testing.T) {
	certPath, keyPath, caPath := writeAud040TestCert(t, t.TempDir())

	// newAuthHandler builds a handler with the given peerIdentity; the
	// listener is configured with valid mTLS (RequireAuth startup check
	// passes), and peerIdentity is injected directly by the test to simulate
	// serveConn.
	newAuthHandler := func(peerID string, allowed []GameEnvScope) (*agentSessionHandler, *TCPListener) {
		listener, err := NewTCPListener(&TCPListenerConfig{
			Address: "127.0.0.1:0", Insecure: false,
			CertFile: certPath, KeyFile: keyPath, CAFile: caPath,
			RequireAuth: true, AllowedGameEnvs: allowed,
		}, nil, nil, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = listener.Close() })
		return &agentSessionHandler{listener: listener, peerIdentity: peerID}, listener
	}
	registerReq := func(agentID, gameID, env string) []byte {
		data, err := proto.Marshal(&agentv1.RegisterRequest{
			AgentId: agentID, GameId: gameID, Env: env, Version: "1.0.0",
		})
		require.NoError(t, err)
		return data
	}

	t.Run("requireAuth without peer identity rejected", func(t *testing.T) {
		// serveConn always fills peerIdentity under mTLS; the empty value here
		// simulates a handshake that produced no identity (a second line of
		// defense at registration).
		h, listener := newAuthHandler("", nil)
		_, err := h.handleRegister(context.Background(), registerReq("a1", "game-1", "prod"))
		require.ErrorContains(t, err, "mTLS client identity")
		_, ok := listener.sessionStore.Get("a1")
		require.False(t, ok, "未授权注册不得物化会话")
	})

	t.Run("requireAuth with peer identity allowed", func(t *testing.T) {
		h, _ := newAuthHandler("cn=agent-1", nil)
		resp, err := h.handleRegister(context.Background(), registerReq("a1", "game-1", "prod"))
		require.NoError(t, err)
		require.NotNil(t, resp)
	})

	t.Run("allowlist allows matching scope", func(t *testing.T) {
		h, _ := newAuthHandler("cn=agent-1", []GameEnvScope{{GameID: "game-1", Env: "prod"}})
		_, err := h.handleRegister(context.Background(), registerReq("a1", "game-1", "prod"))
		require.NoError(t, err)
	})

	t.Run("allowlist rejects out-of-scope", func(t *testing.T) {
		h, listener := newAuthHandler("cn=agent-1", []GameEnvScope{{GameID: "game-1", Env: "prod"}})
		_, err := h.handleRegister(context.Background(), registerReq("a2", "game-2", "prod"))
		require.ErrorContains(t, err, "not authorized for game_id")
		_, ok := listener.sessionStore.Get("a2")
		require.False(t, ok, "越权作用域注册不得物化会话")
	})
}

// TestCertificateIdentity_Aud040 verifies client certificate identity
// derivation: CN first, DNS SAN when CN is missing, empty when neither is
// present (left for RequireAuth to reject).
func TestCertificateIdentity_Aud040(t *testing.T) {
	assert.Equal(t, "agent-1", certificateIdentity(&x509.Certificate{
		Subject: pkix.Name{CommonName: "agent-1"},
	}))
	assert.Equal(t, "node-a.example.com", certificateIdentity(&x509.Certificate{
		DNSNames: []string{"node-a.example.com"},
	}))
	assert.Empty(t, certificateIdentity(&x509.Certificate{}))
	assert.Empty(t, certificateIdentity(nil))
}
