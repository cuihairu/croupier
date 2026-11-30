// Package gameops hosts the platform half of high-risk business operations
// (GAME-009 approval protocol D1–D5, GAME-010 delivery scope): the operationId
// composite identifier, parameter fingerprints, GameOperationResult envelope
// parsing, and business_operation_credentials credential read/write. Durable
// game-side deduplication is self-attested by the integrating party per the
// durableIdempotency capability declaration; this package neither simulates
// nor replaces it.
package gameops

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// MaxOperationIDLength and the character set follow D1: ≤128 ASCII, [a-z0-9:-].
const MaxOperationIDLength = 128

var operationIDPattern = regexp.MustCompile(`^[a-z0-9:-]+$`)

// GenerateOperationID generates the D1 composite identifier
// `<gameId>:<env>:<domain>:<intentUUID>`: the intentUUID is a UUIDv7
// (time-ordered, index-friendly). Generation implicitly validates each segment
// — an invalid segment (empty, uppercase or illegal characters) errors out
// directly, never producing an untraceable identifier.
func GenerateOperationID(gameID, env, domain string) (string, error) {
	intent, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("generate intent uuid: %w", err)
	}
	id := strings.ToLower(gameID) + ":" + strings.ToLower(env) + ":" + strings.ToLower(domain) + ":" + intent.String()
	if err := ValidateOperationID(id); err != nil {
		return "", err
	}
	return id, nil
}

// ValidateOperationID checks the D1 shape: 4 colon-separated segments, ≤128,
// character set [a-z0-9:-], and a valid UUIDv7 in the last segment.
func ValidateOperationID(operationID string) error {
	parts := strings.Split(operationID, ":")
	if len(parts) != 4 {
		return fmt.Errorf("operationId %q must be <gameId>:<env>:<domain>:<intentUUID> (4 segments)", operationID)
	}
	for i, part := range parts {
		if part == "" {
			return fmt.Errorf("operationId %q segment %d is empty", operationID, i+1)
		}
		if len(operationID) > MaxOperationIDLength {
			return fmt.Errorf("operationId exceeds %d ASCII characters", MaxOperationIDLength)
		}
		if !operationIDPattern.MatchString(part) {
			return fmt.Errorf("operationId %q segment %d contains characters outside [a-z0-9:-]", operationID, i+1)
		}
	}
	intent, err := uuid.Parse(parts[3])
	if err != nil {
		return fmt.Errorf("operationId %q intent segment is not a UUID: %v", operationID, err)
	}
	if intent.Version() != 7 {
		return fmt.Errorf("operationId %q intent segment is UUIDv%d, want v7", operationID, intent.Version())
	}
	return nil
}

// ParseOperationID splits out (domain, intentUUID). Scope segments are not
// returned — the caller's scope comes from ctx middleware resolution and does
// not trust the segments embedded in the identifier (same principle as Invoke).
func ParseOperationID(operationID string) (domain string, intentUUID string, err error) {
	if err := ValidateOperationID(operationID); err != nil {
		return "", "", err
	}
	parts := strings.Split(operationID, ":")
	return parts[2], parts[3], nil
}

// FingerprintParams computes the SHA-256 fingerprint of "contract function +
// canonical parameter JSON". Canonicalization = encoding/json serialization of
// a Go map (keys in lexicographic order) — the same parameters always yield the
// same fingerprint, with no drift from key ordering; array order is preserved
// (semantically ordered).
func FingerprintParams(functionID string, params json.RawMessage) string {
	hasher := sha256.New()
	_, _ = hasher.Write([]byte(functionID))
	_, _ = hasher.Write([]byte{0})
	_, _ = hasher.Write(canonicalJSON(params))
	return hex.EncodeToString(hasher.Sum(nil))
}

// canonicalJSON folds raw parameters into the canonical "unmarshal into
// map/slice then marshal" form; invalid JSON is hashed as-is (the caller has
// already performed contract validation before fingerprinting, so invalid
// input never reaches this function).
func canonicalJSON(params json.RawMessage) []byte {
	if len(params) == 0 {
		return []byte("null")
	}
	var value interface{}
	if err := json.Unmarshal(params, &value); err != nil {
		return params
	}
	normalized, err := json.Marshal(value)
	if err != nil {
		return params
	}
	return normalized
}
