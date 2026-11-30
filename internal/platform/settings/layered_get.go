package settings

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// GetString resolves a string setting through the layers.
// Returns (value, source, found).
func (l *Layered) GetString(ctx context.Context, key string) (string, string, bool) {
	if !IsValidKey(key) {
		return "", "invalid", false
	}
	if l == nil {
		return "", "default", false
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	if raw, ok := l.l3[key]; ok && l.l3Loaded {
		var v string
		if err := json.Unmarshal(raw, &v); err == nil {
			return v, "database", true
		}
	}
	if raw, ok := l.l2Values[key]; ok {
		var v string
		if err := json.Unmarshal(raw, &v); err == nil {
			return v, "config", true
		}
	}
	return "", "default", false
}

// GetBool resolves a boolean setting through the layers.
// Returns def when not found (fail-open is the caller's decision).
func (l *Layered) GetBool(key string, def bool) bool {
	if !IsValidKey(key) {
		return def
	}
	if l == nil {
		return def
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	read := func(raw json.RawMessage) (bool, bool) {
		var v bool
		if err := json.Unmarshal(raw, &v); err == nil {
			return v, true
		}
		return false, false
	}
	if raw, ok := l.l3[key]; ok && l.l3Loaded {
		if v, ok := read(raw); ok {
			return v
		}
	}
	if raw, ok := l.l2Values[key]; ok {
		if v, ok := read(raw); ok {
			return v
		}
	}
	return def
}

// getBoolWithSource resolves a boolean setting through the layers and reports
// which layer provided it (database/config) and whether any did. A raw bool
// cannot be read back through GetString (string unmarshal fails), so probe
// coverage must go through this method.
func (l *Layered) getBoolWithSource(key string, def bool) (bool, string, bool) {
	if !IsValidKey(key) || l == nil {
		return def, "default", false
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	read := func(raw json.RawMessage) (bool, bool) {
		var v bool
		if err := json.Unmarshal(raw, &v); err == nil {
			return v, true
		}
		return false, false
	}
	if raw, ok := l.l3[key]; ok && l.l3Loaded {
		if v, ok := read(raw); ok {
			return v, "database", true
		}
	}
	if raw, ok := l.l2Values[key]; ok {
		if v, ok := read(raw); ok {
			return v, "config", true
		}
	}
	return def, "default", false
}

// GetInt resolves an integer setting through the layers.
func (l *Layered) GetInt(key string, def int) int {
	if !IsValidKey(key) {
		return def
	}
	if l == nil {
		return def
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	read := func(raw json.RawMessage) (int, bool) {
		var v int
		if err := json.Unmarshal(raw, &v); err == nil {
			return v, true
		}
		// Tolerate numbers stored as strings.
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
				return n, true
			}
		}
		return 0, false
	}
	if raw, ok := l.l3[key]; ok && l.l3Loaded {
		if v, ok := read(raw); ok {
			return v
		}
	}
	if raw, ok := l.l2Values[key]; ok {
		if v, ok := read(raw); ok {
			return v
		}
	}
	return def
}

// FeatureEnabled composes a five-domain feature switch: L2 (deployment-level
// physical trimming) AND L3 (operations-level soft switch).
//
//   - L2 explicitly false → always false (L3 cannot enable a domain trimmed
//     away at deployment)
//   - L2 unset (enabled by default) → follow L3; L3 also unset → true
//     (fail-open)
//
// name takes a config.Flag* constant value.
func (l *Layered) FeatureEnabled(name string) bool {
	l2 := true
	if l != nil {
		l.mu.RLock()
		if raw, ok := l.l2Values[featureKey(name)]; ok {
			var v bool
			if err := json.Unmarshal(raw, &v); err == nil {
				l2 = v
			}
		}
		l.mu.RUnlock()
	}
	if !l2 {
		return false
	}
	return l.GetBool(featureKey(name), true)
}

// stringOrEmpty discards GetString's found flag for convenient snapshot
// assembly.
//
//nolint:revive // the _ parameter keeps call sites readable
func stringOrEmpty(v string, _ string, _ bool) string { return v }

// ---- In-value credential reference expansion (todo 4251) ----
//
// secretKeys-class keys support vault:// path references (vault-provider
// design §5); L1 yaml and L3 DB share the same rule. The expansion function is
// injected at svc assembly time (nil = vault not wired, every value passes
// through unchanged — zero behavior change for existing inline deployments).

// intSafe narrows an int64 config value to int: it falls back to the default
// when the value exceeds the int32 representable range. On 32-bit platforms
// (GOARCH=386/arm) int is 32 bits and a plain int(v) would truncate silently
// (CodeQL go/incorrect-integer-conversion); clamping uniformly at the int32
// boundary keeps behavior consistent across platforms, and sane config values
// sit far below that boundary.
func intSafe(v, def int64) int {
	if v < math.MinInt32 || v > math.MaxInt32 {
		return int(def)
	}
	return int(v)
}

// getIntWithSource reads an integer together with its source
// (database/config/default); the layer logic matches GetInt (including the
// number-stored-as-string fallback). GetString only decodes strings and GetInt
// carries no source, while the perf.* snapshot needs both, so this lives in
// its own helper (same precedent as getBoolWithSource).
func (l *Layered) getIntWithSource(key string, def int64) (int64, string) {
	if !IsValidKey(key) || l == nil {
		return def, "default"
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	read := func(raw json.RawMessage) (int64, bool) {
		var v int64
		if err := json.Unmarshal(raw, &v); err == nil {
			return v, true
		}
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			if n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
				return n, true
			}
		}
		return 0, false
	}
	if raw, ok := l.l3[key]; ok && l.l3Loaded {
		if v, ok := read(raw); ok {
			return v, "database"
		}
	}
	if raw, ok := l.l2Values[key]; ok {
		if v, ok := read(raw); ok {
			return v, "config"
		}
	}
	return def, "default"
}
