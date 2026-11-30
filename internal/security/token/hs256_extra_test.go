package token

import (
	"crypto/hmac"
	"crypto/sha256"
	"testing"
)

// signSegment computes a valid signature segment for any "h.p" input with the given secret,
// so Verify passes signature validation and reaches the subsequent payload decoding step.
func signSegment(secret, head, payload string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(head + "." + payload))
	return b64enc(mac.Sum(nil))
}

// TestManager_Verify_InvalidPayloadBase64 covers the base64 decode failure branch
// of the claims segment in Verify (hs256.go:53):
// signature valid (covers "!!!", a string of invalid base64url characters) but payload cannot be decoded.
func TestManager_Verify_InvalidPayloadBase64(t *testing.T) {
	m := NewManager("s3cret")

	tok := "AAA.!!!" + "." + signSegment("s3cret", "AAA", "!!!")

	username, roles, err := m.Verify(tok)
	if err == nil {
		t.Fatalf("expected base64 decode error, got user=%q roles=%v", username, roles)
	}
}

// TestManager_Verify_InvalidClaimsJSON covers the claims JSON unmarshal failure branch
// in Verify (hs256.go:57):
// payload is valid base64 but its content is not JSON.
func TestManager_Verify_InvalidClaimsJSON(t *testing.T) {
	m := NewManager("s3cret")

	payload := b64enc([]byte("not-json-at-all"))
	tok := "AAA." + payload + "." + signSegment("s3cret", "AAA", payload)

	username, roles, err := m.Verify(tok)
	if err == nil {
		t.Fatalf("expected json unmarshal error, got user=%q roles=%v", username, roles)
	}
}
