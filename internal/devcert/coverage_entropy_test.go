package devcert

import (
	"crypto/rand"
	"errors"
	"io"
	"testing"
)

// failingRandReader simulates an entropy-source read failure.
type failingRandReader struct{}

func (failingRandReader) Read(p []byte) (int, error) { return 0, errors.New("entropy unavailable") }

// swapRandReader replaces crypto/rand.Reader with r, restored after the test.
// Go 1.26 semantics: crypto/rand.Prime (inside rsa.GenerateKey) ignores a
// custom reader and uses system entropy by default, passing it through only
// when GODEBUG=cryptocustomrand=1; x509.CreateCertificate serial numbers
// always use io.ReadFull(random). These inject at key generation and signing.
func swapRandReader(t *testing.T, r io.Reader) {
	t.Helper()
	prev := rand.Reader
	rand.Reader = r
	t.Cleanup(func() { rand.Reader = prev })
}

// TestEnsureDevCA_CreateCertificateEntropyFailure covers devcert.go:66-68:
// without GODEBUG, rsa.GenerateKey still succeeds using system entropy, but
// a rand.Int failure leaves SerialNumber nil, and x509.CreateCertificate
// then reads the serial number from the failing reader and errors.
func TestEnsureDevCA_CreateCertificateEntropyFailure(t *testing.T) {
	swapRandReader(t, failingRandReader{})

	caCrt, caKey, err := EnsureDevCA(t.TempDir())
	if err == nil {
		t.Fatal("expected CreateCertificate error when serial-number entropy read fails")
	}
	if caCrt != "" || caKey != "" {
		t.Errorf("error path must return empty paths, got (%q, %q)", caCrt, caKey)
	}
}

// TestEnsureDevCA_GenerateKeyEntropyFailure covers devcert.go:62-64:
// GODEBUG=cryptocustomrand=1 makes rsa.GenerateKey pass the failing reader
// through, so key generation errors immediately.
func TestEnsureDevCA_GenerateKeyEntropyFailure(t *testing.T) {
	t.Setenv("GODEBUG", "cryptocustomrand=1")
	swapRandReader(t, failingRandReader{})

	caCrt, caKey, err := EnsureDevCA(t.TempDir())
	if err == nil {
		t.Fatal("expected GenerateKey error when custom random reader fails")
	}
	if caCrt != "" || caKey != "" {
		t.Errorf("error path must return empty paths, got (%q, %q)", caCrt, caKey)
	}
}

// TestEnsureServerCert_GenerateKeyEntropyFailure covers devcert.go:130-132.
func TestEnsureServerCert_GenerateKeyEntropyFailure(t *testing.T) {
	caDir := t.TempDir()
	caCrt, caKey, err := EnsureDevCA(caDir)
	if err != nil {
		t.Fatalf("prepare real CA: %v", err)
	}

	t.Setenv("GODEBUG", "cryptocustomrand=1")
	swapRandReader(t, failingRandReader{})

	crtPath, keyPath, err := EnsureServerCert(t.TempDir(), caCrt, caKey, []string{"localhost"})
	if err == nil {
		t.Fatal("expected GenerateKey error when custom random reader fails")
	}
	if crtPath != "" || keyPath != "" {
		t.Errorf("error path must return empty paths, got (%q, %q)", crtPath, keyPath)
	}
}

// TestEnsureAgentCert_GenerateKeyEntropyFailure covers devcert.go:191-193.
func TestEnsureAgentCert_GenerateKeyEntropyFailure(t *testing.T) {
	caDir := t.TempDir()
	caCrt, caKey, err := EnsureDevCA(caDir)
	if err != nil {
		t.Fatalf("prepare real CA: %v", err)
	}

	t.Setenv("GODEBUG", "cryptocustomrand=1")
	swapRandReader(t, failingRandReader{})

	crtPath, keyPath, err := EnsureAgentCert(t.TempDir(), caCrt, caKey, "agent-entropy-fail")
	if err == nil {
		t.Fatal("expected GenerateKey error when custom random reader fails")
	}
	if crtPath != "" || keyPath != "" {
		t.Errorf("error path must return empty paths, got (%q, %q)", crtPath, keyPath)
	}
}
