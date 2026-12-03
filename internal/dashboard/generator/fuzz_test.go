package generator

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
)

// FuzzRequiredProperties is the nightly fuzz entry point (CR-FIX-25): it feeds
// arbitrary bytes to requiredProperties and asserts that invalid JSON always
// yields an empty result, that valid input never panics, and that every
// returned key comes from the input bytes (panic/out-of-bounds defects are
// exposed directly by the fuzzer).
func FuzzRequiredProperties(f *testing.F) {
	f.Add([]byte(`{"required":["a","b"]}`))
	f.Add([]byte(`{"required":["uid",true,"name"]}`))
	f.Add([]byte(`{"required":"nope"}`))
	f.Add([]byte(`{"required":null}`))
	f.Add([]byte(`not json`))
	f.Add([]byte(`{}`))

	f.Fuzz(func(t *testing.T, schema []byte) {
		out := requiredProperties(spec.JSONSchema(schema))
		if !json.Valid(schema) {
			if len(out) != 0 {
				t.Fatalf("invalid JSON schema must yield empty result, got %v", out)
			}
			return
		}
		// Provenance is checked in the decoded world: requiredProperties returns
		// Unmarshal'd strings, so an escaped schema literal ("00\b000") yields a
		// key with a real control byte that has no matching sequence in the raw
		// bytes (fuzz counterexample 882f625656e2bcf3). decoding every string
		// token applies encoding/json's escape and UTF-8 coercion identically,
		// which also subsumes the former U+FFFD exemption (testdata
		// 189a00228b478025): coerced replacement runes appear on both sides.
		decoded := decodedJSONStrings(schema)
		for k := range out {
			if !decoded[k] {
				t.Fatalf("returned key %q does not occur among decoded schema strings", k)
			}
		}
	})
}

// decodedJSONStrings collects every string token of a valid JSON document
// after encoding/json's escape and invalid-UTF-8 coercion. Err is treated as
// end-of-stream: callers gate on json.Valid first.
func decodedJSONStrings(schema []byte) map[string]bool {
	out := map[string]bool{}
	dec := json.NewDecoder(bytes.NewReader(schema))
	for {
		tok, err := dec.Token()
		if err != nil {
			return out
		}
		if s, ok := tok.(string); ok {
			out[s] = true
		}
	}
}
