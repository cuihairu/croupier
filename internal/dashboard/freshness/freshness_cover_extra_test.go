package freshness

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// digestRawBytes must return empty string for empty input (sentinel for old snapshots that never wrote a digest).
func TestDigestRawBytes_EmptyInput(t *testing.T) {
	if got := digestRawBytes(nil); got != "" {
		t.Fatalf("digestRawBytes(nil) = %q, want empty", got)
	}
	if got := digestRawBytes([]byte{}); got != "" {
		t.Fatalf("digestRawBytes(empty) = %q, want empty", got)
	}
}

// Non-JSON input falls back to raw-byte hashing, using the same algorithm as digestRawBytes.
func TestDigestRawBytes_NonJSONFallback(t *testing.T) {
	raw := []byte("not-a-json")
	sum := sha256.Sum256(raw)
	want := hex.EncodeToString(sum[:])
	if got := digestRawBytes(raw); got != want {
		t.Fatalf("digestRawBytes(non-json) = %q, want %q", got, want)
	}
}

// A stored digest that is empty (old snapshots with no digest field) or whitespace-only must be treated as compatible.
func TestDigestMatch_EmptyStored(t *testing.T) {
	schema := []byte(`{"type":"object"}`)
	if !digestMatch(schema, "") {
		t.Fatal("empty stored digest must be treated as compatible")
	}
	if !digestMatch(schema, "   \t ") {
		t.Fatal("whitespace-only stored digest must be treated as compatible")
	}
	if !digestMatch(nil, "") {
		t.Fatal("empty schema with empty stored digest must be compatible")
	}
}

// CanonicalDigest is the shared public entry point on the publish side, matching internal digestRaw.
func TestCanonicalDigest_PublicHelper(t *testing.T) {
	a := []byte(`{"b":1,"a":2}`)
	b := []byte(`{ "a" : 2 , "b" : 1 }`)
	if CanonicalDigest(a) != CanonicalDigest(b) {
		t.Fatal("CanonicalDigest must be key-order independent")
	}
	if CanonicalDigest(nil) != "" || CanonicalDigest([]byte{}) != "" {
		t.Fatal("CanonicalDigest of empty input must be empty")
	}
	if CanonicalDigest([]byte("plain")) == "" {
		t.Fatal("CanonicalDigest of non-JSON must fall back to raw hash")
	}
}
