package config

import (
	"testing"

	"gopkg.in/yaml.v3"
)

// In the canonical `log:` block, the keys that only match canonicalLogConfig's explicit
// lowerCamelCase tags (maxSize/maxBackups) are invisible to plain Config (common.LogConfig uses
// lowercased field names maxsize/maxbackups, which do not match case-sensitively), so decoded.Logging
// stays at zero and the compatibility layer selects the canonical branch to backfill.
func TestUnmarshalYAMLCanonicalLogCamelKeysFallbackG(t *testing.T) {
	var cfg Config
	src := "log:\n  maxSize: 20\n  maxBackups: 5\n"
	if err := yaml.Unmarshal([]byte(src), &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if cfg.Logging.MaxSize != 20 || cfg.Logging.MaxBackups != 5 {
		t.Fatalf("canonical log fallback not applied: %+v", cfg.Logging)
	}
}

// Plain decoding succeeds (the maxSize key is invisible to common.LogConfig) but canonical decoding fails:
// the sequence value cannot be decoded into canonicalLogConfig.MaxSize int, so the third Decode returns an error.
func TestUnmarshalYAMLCanonicalLogDecodeErrorG(t *testing.T) {
	var cfg Config
	src := "log:\n  maxSize: [1, 2]\n"
	if err := yaml.Unmarshal([]byte(src), &cfg); err == nil {
		t.Fatal("expected canonical log decode error, got nil")
	}
}
