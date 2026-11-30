package otp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"strconv"
	"strings"
	"time"
)

// randRead is an injectable seam over crypto/rand.Read (defaults to production
// behavior; tests replace it to cover the entropy-read failure branch).
var randRead = rand.Read

// GenerateSecret generates a random 160-bit TOTP secret, base32-encoded
// without padding (the form authenticator apps expect).
func GenerateSecret() (string, error) {
	buf := make([]byte, 20)
	if _, err := randRead(buf); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf), nil
}

// TOTP parameters. These are the defaults mandated by RFC 4226 / RFC 6238; authenticator
// apps (Google/Microsoft Authenticator, 1Password, etc.) default to the same set.
const (
	// Period is the time step (seconds).
	Period = 30
	// Digits is the number of digits in the code.
	Digits = 6
)

// VerifyTOTP verifies an RFC 6238 TOTP code with 30s step and given skew steps.
// secret can be base32 (no padding) as common authenticator apps export.
func VerifyTOTP(secret string, code string, skew int) bool {
	return VerifyTOTPAt(secret, code, skew, time.Now())
}

// VerifyTOTPAt is VerifyTOTP with an injectable instant.
//
// Exposing "current time" as a parameter serves two purposes:
//   - lock the implementation to the official RFC 6238 Appendix B test vectors (they use
//     fixed timestamps, which implementations relying on time.Now() cannot reproduce);
//   - allow deterministic assertions of the skew lookback/lookahead behavior.
func VerifyTOTPAt(secret string, code string, skew int, at time.Time) bool {
	if len(code) < 6 || len(code) > 8 {
		return false
	}
	key, ok := DecodeSecret(secret)
	if !ok {
		return false
	}
	step := at.Unix() / Period
	// check within [-skew, +skew]
	for i := -skew; i <= skew; i++ {
		if hotp(key, uint64(step+int64(i)), Digits) == code {
			return true
		}
	}
	return false
}

// DecodeSecret normalizes and base32-decodes a TOTP secret.
//
// Authenticator apps export secrets in varied forms (lowercase/uppercase, with or
// without '=' padding, sometimes space-grouped); all must be accepted.
func DecodeSecret(secret string) ([]byte, bool) {
	s := strings.ReplaceAll(secret, " ", "")
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.TrimRight(s, "=")
	if s == "" {
		return nil, false
	}
	dec, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(s)
	if err != nil || len(dec) == 0 {
		return nil, false
	}
	return dec, true
}

// CodeAt computes the TOTP code at a given instant. Exported to lock the generation
// side with RFC test vectors and to echo "what your app should show now" in binding flows.
func CodeAt(secret string, at time.Time) (string, bool) {
	key, ok := DecodeSecret(secret)
	if !ok {
		return "", false
	}
	return hotp(key, uint64(at.Unix()/Period), Digits), true
}

func hotp(key []byte, counter uint64, digits int) string {
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(buf)
	sum := mac.Sum(nil)
	// dynamic truncation
	offset := int(sum[len(sum)-1] & 0x0F)
	bin := (int(sum[offset])&0x7f)<<24 | int(sum[offset+1])<<16 | int(sum[offset+2])<<8 | int(sum[offset+3])
	mod := 1
	for i := 0; i < digits; i++ {
		mod *= 10
	}
	val := bin % mod
	s := strconv.Itoa(val)
	for len(s) < digits {
		s = "0" + s
	}
	return s
}
