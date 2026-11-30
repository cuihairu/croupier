// Coverage goal: internal/platform/tlsutil contains only the ClientTLSConfig
// struct definition and no executable statements (go tool cover reports
// [no statements]). Add struct-field construction and zero-value cases here
// to pin the contract against accidental field removal or edits.
package tlsutil

import "testing"

func TestClientTLSConfig_Fields(t *testing.T) {
	cfg := ClientTLSConfig{
		CertFile:           "/etc/certs/server.crt",
		KeyFile:            "/etc/certs/server.key",
		CAFile:             "/etc/certs/ca.crt",
		ServerName:         "croupier-server",
		InsecureSkipVerify: true,
	}

	if cfg.CertFile != "/etc/certs/server.crt" {
		t.Fatalf("CertFile = %q", cfg.CertFile)
	}
	if cfg.KeyFile != "/etc/certs/server.key" {
		t.Fatalf("KeyFile = %q", cfg.KeyFile)
	}
	if cfg.CAFile != "/etc/certs/ca.crt" {
		t.Fatalf("CAFile = %q", cfg.CAFile)
	}
	if cfg.ServerName != "croupier-server" {
		t.Fatalf("ServerName = %q", cfg.ServerName)
	}
	if !cfg.InsecureSkipVerify {
		t.Fatal("InsecureSkipVerify should be true")
	}
}

func TestClientTLSConfig_ZeroValue(t *testing.T) {
	var cfg ClientTLSConfig
	if cfg.CertFile != "" || cfg.KeyFile != "" || cfg.CAFile != "" || cfg.ServerName != "" {
		t.Fatal("zero value should have empty string fields")
	}
	if cfg.InsecureSkipVerify {
		t.Fatal("zero value InsecureSkipVerify should default to false (安全默认)")
	}
}
