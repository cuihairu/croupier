package freshness

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// MatchesDigest is the public entry point sync-selectors uses to verify prev
// schema snapshot consistency: a hit on either the canonical or raw-bytes algorithm counts as consistent; an empty digest is compatible (old snapshots).
func TestMatchesDigestWrapper(t *testing.T) {
	schema := []byte(`{"b":1,"a":2}`)

	// canonical digest: same schema with different key order keeps the digest stable
	if !MatchesDigest(schema, CanonicalDigest([]byte(`{"a":2,"b":1}`))) {
		t.Fatal("canonical digest of the same schema must match")
	}

	// raw-bytes digest of an old snapshot (the algorithm stored at publish time)
	rawSum := sha256.Sum256(schema)
	if !MatchesDigest(schema, hex.EncodeToString(rawSum[:])) {
		t.Fatal("legacy raw-bytes digest must match")
	}

	// empty / whitespace-only stored: old snapshots carry no digest, treated as compatible
	if !MatchesDigest(schema, "") || !MatchesDigest(schema, "  \t ") {
		t.Fatal("empty stored digest must be treated as compatible")
	}

	// digest of a different schema: no match
	otherSum := sha256.Sum256([]byte(`{"b":2,"a":1}`))
	if MatchesDigest(schema, hex.EncodeToString(otherSum[:])) {
		t.Fatal("digest of a different schema must not match")
	}
	if MatchesDigest(schema, CanonicalDigest([]byte(`{"b":2,"a":1}`))) {
		t.Fatal("canonical digest of a different schema must not match")
	}

	// non-JSON input falls back to the raw-bytes hash
	plain := []byte("not-a-json")
	plainSum := sha256.Sum256(plain)
	if !MatchesDigest(plain, hex.EncodeToString(plainSum[:])) {
		t.Fatal("non-JSON schema must fall back to raw-bytes digest")
	}
}
