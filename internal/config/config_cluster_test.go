package config

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestUnmarshalClusterConfig_CanonicalKeys(t *testing.T) {
	input := `
cluster:
  enabled: true
  instanceId: server-a
  advertiseAddr: "10.0.1.11:8444"
  interconnectAddr: "10.0.1.11:8445"
  heartbeatInterval: 5s
  leaseTtl: 15s
  ownerTtl: 3m
  peerPollInterval: 10s
  insecureSkipTls: false
  interconnectTls:
    enabled: true
    certFile: /etc/croupier/ic.crt
    keyFile: /etc/croupier/ic.key
    caFile: /etc/croupier/ic-ca.crt
    serverName: cluster.internal
    insecureSkipVerify: false
`
	var cfg Config
	if err := yaml.Unmarshal([]byte(input), &cfg); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}
	c := cfg.Cluster
	if !c.Enabled || c.InstanceID != "server-a" || c.AdvertiseAddr != "10.0.1.11:8444" {
		t.Fatalf("base fields mismatch: %+v", c)
	}
	if c.InterconnectAddr != "10.0.1.11:8445" || c.HeartbeatInterval != "5s" || c.LeaseTTL != "15s" {
		t.Fatalf("detail fields mismatch: %+v", c)
	}
	if c.OwnerTTL != "3m" || c.PeerPollInterval != "10s" || c.InsecureSkipTLS {
		t.Fatalf("extra fields mismatch: %+v", c)
	}
	if !c.InterconnectTLS.EffectiveEnabled() || c.InterconnectTLS.CertFile != "/etc/croupier/ic.crt" ||
		c.InterconnectTLS.KeyFile != "/etc/croupier/ic.key" || c.InterconnectTLS.CAFile != "/etc/croupier/ic-ca.crt" ||
		c.InterconnectTLS.ServerName != "cluster.internal" {
		t.Fatalf("interconnectTLS mismatch: %+v", c.InterconnectTLS)
	}
}

func TestUnmarshalClusterConfig_DisabledByDefault(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("server:\n  port: 18780\n"), &cfg); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}
	if cfg.Cluster.Enabled {
		t.Fatal("cluster must be disabled by default")
	}
}

// Review finding 709: interconnect TLS required explicit enabled=true, so
// deployments with complete certs but no enabled silently fell back to plaintext;
// now complete certs enable it by default (ARCH-003).
func TestUnmarshalClusterConfig_TLSEnabledByDefaultWhenCertsPresent(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte(`
cluster:
  enabled: true
  interconnectTls:
    certFile: /etc/croupier/ic.crt
    keyFile: /etc/croupier/ic.key
    caFile: /etc/croupier/ic-ca.crt
`), &cfg); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}
	if !cfg.Cluster.InterconnectTLS.EffectiveEnabled() {
		t.Fatal("certs present without explicit enabled must default to mTLS enabled")
	}
}

func TestUnmarshalClusterConfig_TLSExplicitDisabledStaysOff(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte(`
cluster:
  enabled: true
  interconnectTls:
    enabled: false
    certFile: /etc/croupier/ic.crt
    keyFile: /etc/croupier/ic.key
    caFile: /etc/croupier/ic-ca.crt
`), &cfg); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}
	if cfg.Cluster.InterconnectTLS.EffectiveEnabled() {
		t.Fatal("explicit enabled:false must keep TLS off")
	}
}

// CR-FIX-03 (P0-3) fail-closed: refuse startup with a clear reason when the
// cluster is enabled but interconnect certs are missing/skipped, unless allowPlaintextInterconnect=true is set.
func TestValidateInterconnectTLS_ClusterDisabledOK(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("server:\n  port: 18780\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Cluster.ValidateInterconnectTLS(); err != nil {
		t.Fatalf("disabled cluster must validate: %v", err)
	}
}

func TestValidateInterconnectTLS_MissingCertsFailsClosed(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("cluster:\n  enabled: true\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	err := cfg.Cluster.ValidateInterconnectTLS()
	if err == nil {
		t.Fatal("cluster enabled + no cert surface must fail closed")
	}
	// The error must state the reason, including a cert-surface hint.
	if !contains(err.Error(), "certificate surface") {
		t.Fatalf("must state certificate-surface reason, got: %v", err)
	}
}

func TestValidateInterconnectTLS_ExplicitPlaintextAllows(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("cluster:\n  enabled: true\n  allowPlaintextInterconnect: true\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Cluster.ValidateInterconnectTLS(); err != nil {
		t.Fatalf("explicit allowPlaintextInterconnect must permit plaintext: %v", err)
	}
}

func TestValidateInterconnectTLS_CompleteCertsOK(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("cluster:\n  enabled: true\n  interconnectTls:\n    certFile: /etc/croupier/ic.crt\n    keyFile: /etc/croupier/ic.key\n    caFile: /etc/croupier/ic-ca.crt\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Cluster.ValidateInterconnectTLS(); err != nil {
		t.Fatalf("complete cert surface must validate: %v", err)
	}
}

func TestValidateInterconnectTLS_InsecureSkipFailsClosed(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("cluster:\n  enabled: true\n  insecureSkipTls: true\n  interconnectTls:\n    certFile: /etc/croupier/ic.crt\n    keyFile: /etc/croupier/ic.key\n    caFile: /etc/croupier/ic-ca.crt\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Cluster.ValidateInterconnectTLS(); err == nil {
		t.Fatal("insecureSkipTls=true must fail closed without explicit plaintext confirmation")
	}
	if err := cfg.Cluster.ValidateInterconnectTLS(); err != nil && !contains(err.Error(), "allowPlaintextInterconnect") {
		t.Fatalf("must suggest the explicit confirmation, got: %v", err)
	}
}

// Explicit interconnectTls.enabled=false opts out of mTLS, but CR-FIX-03
// still requires allowPlaintextInterconnect as a second confirmation.
func TestValidateInterconnectTLS_ExplicitDisabledDiagnostic(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte(`
cluster:
  enabled: true
  interconnectTls:
    enabled: false
    certFile: /etc/croupier/ic.crt
    keyFile: /etc/croupier/ic.key
    caFile: /etc/croupier/ic-ca.crt
`), &cfg); err != nil {
		t.Fatal(err)
	}
	err := cfg.Cluster.ValidateInterconnectTLS()
	if err == nil {
		t.Fatal("explicit enabled=false without allowPlaintextInterconnect must fail closed")
	}
	if !contains(err.Error(), "interconnectTls.enabled=false") {
		t.Fatalf("diagnostic must name the disabled switch, got: %v", err)
	}
}

// With complete certs and skipped verification, the diagnostic must name the skip switch.
func TestValidateInterconnectTLS_SkipWithCompleteCertsDiagnostic(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte(`
cluster:
  enabled: true
  insecureSkipTls: true
  interconnectTls:
    certFile: /etc/croupier/ic.crt
    keyFile: /etc/croupier/ic.key
    caFile: /etc/croupier/ic-ca.crt
`), &cfg); err != nil {
		t.Fatal(err)
	}
	err := cfg.Cluster.ValidateInterconnectTLS()
	if err == nil {
		t.Fatal("insecureSkipTls=true must fail closed")
	}
	if !contains(err.Error(), "insecureSkipTls=true") {
		t.Fatalf("diagnostic must name insecureSkipTls, got: %v", err)
	}
	if contains(err.Error(), "missing certFile") || contains(err.Error(), "missing keyFile") || contains(err.Error(), "missing caFile") {
		t.Fatalf("diagnostic must not claim missing certs when all are set, got: %v", err)
	}
}

// AUD-040: config-level fail-closed for control.requireAuth (same pattern as
// ValidateInterconnectTLS): requireAuth=true with an incomplete mTLS surface must fail before startup.
func TestValidateControlRequireAuth_MissingCertsFailsClosed(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("control:\n  requireAuth: true\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	err := cfg.Control.ValidateControlRequireAuth()
	if err == nil {
		t.Fatal("requireAuth=true + no cert surface must fail closed")
	}
	for _, want := range []string{"requireAuth=true", "missing cert/key/ca"} {
		if !contains(err.Error(), want) {
			t.Fatalf("diagnostic must contain %q, got: %v", want, err)
		}
	}
}

func TestValidateControlRequireAuth_DisabledOK(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("control:\n  addr: :19090\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Control.ValidateControlRequireAuth(); err != nil {
		t.Fatalf("requireAuth=false must validate: %v", err)
	}
}

func TestValidateControlRequireAuth_CompleteCertsOK(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("control:\n  requireAuth: true\n  cert: /etc/croupier/c.pem\n  key: /etc/croupier/k.pem\n  ca: /etc/croupier/ca.pem\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Control.ValidateControlRequireAuth(); err != nil {
		t.Fatalf("complete mTLS surface must validate: %v", err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
