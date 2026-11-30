package otp

// Coverage targets: the GenerateSecret happy path (base32 encoding of a 160-bit random secret,
// uniqueness, and round-trip verification against VerifyTOTP). The rand.Read failure branch cannot be injected, so it is not covered.

import (
	"crypto/rand"
	"encoding/base32"
	"testing"
	"time"
)

func TestGenerateSecret_Base32NoPadding(t *testing.T) {
	secret, err := GenerateSecret()
	if err != nil {
		t.Fatalf("GenerateSecret() error = %v", err)
	}
	// 20 bytes = 160 bits; base32 without padding is fixed at 32 characters.
	if len(secret) != 32 {
		t.Fatalf("secret length = %d, want 32", len(secret))
	}
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatalf("secret %q is not valid base32: %v", secret, err)
	}
	if len(decoded) != 20 {
		t.Fatalf("decoded length = %d, want 20", len(decoded))
	}
}

func TestGenerateSecret_Unique(t *testing.T) {
	seen := make(map[string]bool, 32)
	for i := 0; i < 32; i++ {
		secret, err := GenerateSecret()
		if err != nil {
			t.Fatalf("GenerateSecret() error = %v", err)
		}
		if seen[secret] {
			t.Fatalf("duplicate secret generated: %s", secret)
		}
		seen[secret] = true
	}
}

func TestGenerateSecret_VerifyRoundTrip(t *testing.T) {
	secret, err := GenerateSecret()
	if err != nil {
		t.Fatalf("GenerateSecret() error = %v", err)
	}
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatalf("decode secret: %v", err)
	}

	step := time.Now().Unix() / 30
	code := hotp(decoded, uint64(step), 6)
	if !VerifyTOTP(secret, code, 0) {
		t.Fatalf("VerifyTOTP with current-step code should succeed, secret=%s code=%s", secret, code)
	}
	// Codes one time step before/after should also pass with skew=1.
	if !VerifyTOTP(secret, hotp(decoded, uint64(step+1), 6), 1) {
		t.Fatal("VerifyTOTP with next-step code and skew=1 should succeed")
	}
	if VerifyTOTP(secret, hotp(decoded, uint64(step+5), 6), 0) {
		t.Fatal("VerifyTOTP with out-of-window code and skew=0 should fail")
	}
}

func TestGenerateSecret_NotAllZero(t *testing.T) {
	// The probability of generating several all-zero secrets in a row is negligible; this confirms the entropy source works.
	zero := make([]byte, 20)
	allZero := true
	for i := 0; i < 8; i++ {
		secret, err := GenerateSecret()
		if err != nil {
			t.Fatalf("GenerateSecret() error = %v", err)
		}
		decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
		if err != nil {
			t.Fatalf("decode secret: %v", err)
		}
		for j := range decoded {
			if decoded[j] != zero[j] {
				allZero = false
			}
		}
	}
	if allZero {
		t.Fatal("GenerateSecret returned all-zero secrets; entropy source looks broken")
	}
	_ = rand.Reader // keep the same entropy source reference as the production implementation
}
