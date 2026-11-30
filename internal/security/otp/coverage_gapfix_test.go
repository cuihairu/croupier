package otp

// Coverage target: GenerateSecret's rand.Read failure branch (crypto/rand entropy source
// read error). In production crypto/rand.Read is backed by the OS entropy source and cannot
// actually fail; here the fault is injected through the randRead seam, asserting the error propagates as-is and no partially encoded secret is returned.

import (
	"errors"
	"testing"
)

func TestGenerateSecret_RandReadError(t *testing.T) {
	injected := errors.New("injected entropy failure")
	orig := randRead
	randRead = func(b []byte) (int, error) { return 0, injected }
	t.Cleanup(func() { randRead = orig })

	secret, err := GenerateSecret()
	if !errors.Is(err, injected) {
		t.Fatalf("GenerateSecret() error = %v, want injected entropy failure", err)
	}
	if secret != "" {
		t.Fatalf("GenerateSecret() secret = %q, want empty string on entropy failure", secret)
	}
}
