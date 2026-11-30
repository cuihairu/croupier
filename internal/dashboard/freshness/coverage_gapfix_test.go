package freshness

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
)

// When marshalCanonical fails, digestRaw must fall back to raw-byte sha256,
// consistent with the fallback algorithm for non-JSON input (determinism sentinel).
func TestDigestRaw_MarshalCanonicalFailureFallback(t *testing.T) {
	raw := []byte(`{"a":1,"b":[1,2]}`)
	sum := sha256.Sum256(raw)
	want := hex.EncodeToString(sum[:])

	orig := marshalCanonical
	marshalCanonical = func(v interface{}) ([]byte, error) {
		return nil, errors.New("injected marshal failure")
	}
	t.Cleanup(func() { marshalCanonical = orig })

	if got := digestRaw(raw); got != want {
		t.Fatalf("digestRaw(marshal failure) = %q, want raw sha256 %q", got, want)
	}
	if got := CanonicalDigest(raw); got != want {
		t.Fatalf("CanonicalDigest(marshal failure) = %q, want raw sha256 %q", got, want)
	}
}

// After the seam is restored, the normal canonical path is unaffected by the injection.
func TestDigestRaw_SeamRestoredAfterInjection(t *testing.T) {
	orig := marshalCanonical
	marshalCanonical = func(v interface{}) ([]byte, error) {
		return nil, errors.New("injected marshal failure")
	}
	t.Cleanup(func() { marshalCanonical = orig })

	digestRaw([]byte(`{}`))

	marshalCanonical = orig

	a := []byte(`{"x":1}`)
	b := []byte(`{ "x" : 1 }`)
	if CanonicalDigest(a) != CanonicalDigest(b) {
		t.Fatal("canonical digest must recover after seam restore")
	}
}
