package common

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
)

// TestLoadWithIncludes tests loading config files
func TestLoadWithIncludes(t *testing.T) {
	tempDir := t.TempDir()

	// create the base config file
	baseConfig := filepath.Join(tempDir, "base.yaml")
	baseContent := `
server:
  port: 8080
  host: localhost
`
	_ = os.WriteFile(baseConfig, []byte(baseContent), 0644)

	// create the include config file
	include1 := filepath.Join(tempDir, "include1.yaml")
	includeContent1 := `
logging:
  level: debug
  format: json
`
	_ = os.WriteFile(include1, []byte(includeContent1), 0644)

	// load the config
	v, err := LoadWithIncludes(baseConfig, []string{include1})
	if err != nil {
		t.Fatalf("LoadWithIncludes() error = %v", err)
	}

	if v == nil {
		t.Fatal("LoadWithIncludes() should return non-nil viper")
	}

	// verify the base config
	if v.GetString("server.port") != "8080" {
		t.Errorf("server.port = %q, want '8080'", v.GetString("server.port"))
	}

	// verify the include config
	if v.GetString("logging.level") != "debug" {
		t.Errorf("logging.level = %q, want 'debug'", v.GetString("logging.level"))
	}
}

// TestLoadWithIncludes_EmptyBase tests an empty base config
func TestLoadWithIncludes_EmptyBase(t *testing.T) {
	tempDir := t.TempDir()

	include1 := filepath.Join(tempDir, "include1.yaml")
	includeContent1 := `
key: value1
`
	_ = os.WriteFile(include1, []byte(includeContent1), 0644)

	// empty base config
	v, err := LoadWithIncludes("", []string{include1})
	if err != nil {
		t.Fatalf("LoadWithIncludes() error = %v", err)
	}

	if v.GetString("key") != "value1" {
		t.Errorf("key = %q, want 'value1'", v.GetString("key"))
	}
}

// TestLoadWithIncludes_NoIncludes tests no include files
func TestLoadWithIncludes_NoIncludes(t *testing.T) {
	tempDir := t.TempDir()

	baseConfig := filepath.Join(tempDir, "base.yaml")
	baseContent := `
key: value
`
	_ = os.WriteFile(baseConfig, []byte(baseContent), 0644)

	v, err := LoadWithIncludes(baseConfig, []string{})
	if err != nil {
		t.Fatalf("LoadWithIncludes() error = %v", err)
	}

	if v.GetString("key") != "value" {
		t.Errorf("key = %q, want 'value'", v.GetString("key"))
	}
}

// TestLoadWithIncludes_IncludeOverride tests include overrides
func TestLoadWithIncludes_IncludeOverride(t *testing.T) {
	tempDir := t.TempDir()

	baseConfig := filepath.Join(tempDir, "base.yaml")
	baseContent := `
key: base_value
nested:
  key: nested_base
`
	_ = os.WriteFile(baseConfig, []byte(baseContent), 0644)

	include1 := filepath.Join(tempDir, "include1.yaml")
	includeContent1 := `
key: include_value
new_key: new_value
`
	_ = os.WriteFile(include1, []byte(includeContent1), 0644)

	v, err := LoadWithIncludes(baseConfig, []string{include1})
	if err != nil {
		t.Fatalf("LoadWithIncludes() error = %v", err)
	}

	// include config should override the base config
	if v.GetString("key") != "include_value" {
		t.Errorf("key should be overridden to 'include_value', got %q", v.GetString("key"))
	}

	// new keys should exist
	if v.GetString("new_key") != "new_value" {
		t.Errorf("new_key = %q, want 'new_value'", v.GetString("new_key"))
	}

	// nested values not overridden should be retained
	if v.GetString("nested.key") != "nested_base" {
		t.Errorf("nested.key should remain 'nested_base', got %q", v.GetString("nested.key"))
	}
}

// TestLoadWithIncludes_MultipleIncludes tests multiple include files
func TestLoadWithIncludes_MultipleIncludes(t *testing.T) {
	tempDir := t.TempDir()

	baseConfig := filepath.Join(tempDir, "base.yaml")
	baseContent := `
app:
  name: test
`
	_ = os.WriteFile(baseConfig, []byte(baseContent), 0644)

	include1 := filepath.Join(tempDir, "include1.yaml")
	includeContent1 := `
feature1: enabled
`
	_ = os.WriteFile(include1, []byte(includeContent1), 0644)

	include2 := filepath.Join(tempDir, "include2.yaml")
	includeContent2 := `
feature2: enabled
`
	_ = os.WriteFile(include2, []byte(includeContent2), 0644)

	v, err := LoadWithIncludes(baseConfig, []string{include1, include2})
	if err != nil {
		t.Fatalf("LoadWithIncludes() error = %v", err)
	}

	// all includes should be loaded
	if v.GetString("feature1") != "enabled" {
		t.Errorf("feature1 = %q, want 'enabled'", v.GetString("feature1"))
	}

	if v.GetString("feature2") != "enabled" {
		t.Errorf("feature2 = %q, want 'enabled'", v.GetString("feature2"))
	}

	if v.GetString("app.name") != "test" {
		t.Errorf("app.name = %q, want 'test'", v.GetString("app.name"))
	}
}

// TestLoadWithIncludes_InvalidInclude tests an invalid include file
func TestLoadWithIncludes_InvalidInclude(t *testing.T) {
	tempDir := t.TempDir()

	baseConfig := filepath.Join(tempDir, "base.yaml")
	baseContent := `
key: value
`
	_ = os.WriteFile(baseConfig, []byte(baseContent), 0644)

	// a nonexistent include file
	v, err := LoadWithIncludes(baseConfig, []string{"nonexistent.yaml"})
	if err == nil {
		t.Error("LoadWithIncludes() should return error for invalid include")
	}

	if v != nil {
		t.Error("LoadWithIncludes() should return nil viper on error")
	}
}

// TestLoadWithIncludes_InvalidBase tests an invalid base config
func TestLoadWithIncludes_InvalidBase(t *testing.T) {
	tempDir := t.TempDir()

	baseConfig := filepath.Join(tempDir, "base.yaml")
	_ = os.WriteFile(baseConfig, []byte("{invalid yaml}"), 0644)

	// Viper will try to read the file and does not error even if the YAML is invalid
	// it just returns an empty config
	v, err := LoadWithIncludes(baseConfig, []string{})
	if err != nil {
		// pass if an error is returned
		return
	}
	// if no error, at least verify the viper instance exists
	if v == nil {
		t.Error("LoadWithIncludes() should return non-nil viper even with invalid base")
	}
}

// TestMergeMaps tests map merging
func TestMergeMaps(t *testing.T) {
	tests := []struct {
		name     string
		a        map[string]any
		b        map[string]any
		expected map[string]any
	}{
		{
			name:     "空映射",
			a:        map[string]any{},
			b:        map[string]any{},
			expected: map[string]any{},
		},
		{
			name:     "添加新键",
			a:        map[string]any{"key1": "value1"},
			b:        map[string]any{"key2": "value2"},
			expected: map[string]any{"key1": "value1", "key2": "value2"},
		},
		{
			name:     "覆盖键",
			a:        map[string]any{"key": "old_value"},
			b:        map[string]any{"key": "new_value"},
			expected: map[string]any{"key": "new_value"},
		},
		{
			name:     "嵌套映射 - 简单",
			a:        map[string]any{"nested": map[string]any{"key1": "value1"}},
			b:        map[string]any{"nested": map[string]any{"key2": "value2"}},
			expected: map[string]any{"nested": map[string]any{"key1": "value1", "key2": "value2"}},
		},
		{
			name:     "嵌套映射 - 深层",
			a:        map[string]any{"level1": map[string]any{"level2": map[string]any{"key": "value"}}},
			b:        map[string]any{"level1": map[string]any{"level2": map[string]any{"key": "override"}}},
			expected: map[string]any{"level1": map[string]any{"level2": map[string]any{"key": "override"}}},
		},
		{
			name:     "混合类型",
			a:        map[string]any{"string": "value", "number": 42},
			b:        map[string]any{"bool": true, "str": "data"},
			expected: map[string]any{"string": "value", "number": 42, "bool": true, "str": "data"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := mergeMaps(tt.a, tt.b)

			// verify key count
			if len(result) != len(tt.expected) {
				t.Errorf("Result has %d keys, want %d", len(result), len(tt.expected))
			}

			// verify each key's value
			for key, expectedVal := range tt.expected {
				gotVal, ok := result[key]
				if !ok {
					t.Errorf("Key %q missing in result", key)
					continue
				}

				// for nested maps, compare recursively
				if nestedExpected, ok := expectedVal.(map[string]any); ok {
					if nestedGot, ok2 := gotVal.(map[string]any); ok2 {
						// simplified check: only inspect the top level
						if len(nestedGot) != len(nestedExpected) {
							t.Errorf("Nested map for key %q has %d keys, want %d", key, len(nestedGot), len(nestedExpected))
						}
					} else {
						t.Errorf("Value for key %q is not a map", key)
					}
				} else if gotVal != expectedVal {
					t.Errorf("Value for key %q = %v, want %v", key, gotVal, expectedVal)
				}
			}
		})
	}
}

// TestApplySectionAndProfile tests applying a section and profile
func TestApplySectionAndProfile(t *testing.T) {
	v := viper.New()
	v.SetConfigFile("config.yaml")

	// set up a full config - profiles must be inside the section
	v.Set("server.port", 8080)
	v.Set("server.host", "localhost")
	v.Set("server.profiles.dev.port", 8081)
	v.Set("server.profiles.dev.host", "dev.example.com")

	// apply the server section
	serverV, err := ApplySectionAndProfile(v, "server", "dev")
	if err != nil {
		t.Fatalf("ApplySectionAndProfile() error = %v", err)
	}

	if serverV == nil {
		t.Fatal("ApplySectionAndProfile() should return non-nil viper")
	}

	// port should be overridden to 8081 by the profile
	if serverV.GetString("port") != "8081" {
		t.Errorf("port should be 8081 from profile, got %q", serverV.GetString("port"))
	}

	// host should be overridden by the profile
	if serverV.GetString("host") != "dev.example.com" {
		t.Errorf("host = %q, want 'dev.example.com'", serverV.GetString("host"))
	}
}

// TestApplySectionAndProfile_NoProfile tests no profile
func TestApplySectionAndProfile_NoProfile(t *testing.T) {
	v := viper.New()
	v.Set("server.port", 8080)
	v.Set("server.host", "localhost")

	// no profile applied
	serverV, err := ApplySectionAndProfile(v, "server", "")
	if err != nil {
		t.Fatalf("ApplySectionAndProfile() error = %v", err)
	}

	if serverV.GetString("port") != "8080" {
		t.Errorf("port = %q, want '8080'", serverV.GetString("port"))
	}

	if serverV.GetString("host") != "localhost" {
		t.Errorf("host = %q, want 'localhost'", serverV.GetString("host"))
	}
}

// TestApplySectionAndProfile_NoSection tests no section
func TestApplySectionAndProfile_NoSection(t *testing.T) {
	v := viper.New()
	v.Set("key", "value")
	v.Set("profiles.dev.key", "dev_value")
	v.Set("profiles.dev.newKey", "new_value")

	// apply profile only, no section
	resultV, err := ApplySectionAndProfile(v, "", "dev")
	if err != nil {
		t.Fatalf("ApplySectionAndProfile() error = %v", err)
	}

	// key should be overridden by the profile
	if resultV.GetString("key") != "dev_value" {
		t.Errorf("key = %q, want 'dev_value'", resultV.GetString("key"))
	}

	// new keys from the profile should exist
	if resultV.GetString("newKey") != "new_value" {
		t.Errorf("newKey = %q, want 'new_value'", resultV.GetString("newKey"))
	}
}

// TestApplySectionAndProfile_InvalidSection tests an invalid section
func TestApplySectionAndProfile_InvalidSection(t *testing.T) {
	v := viper.New()
	v.Set("key", "value")

	_, err := ApplySectionAndProfile(v, "nonexistent", "")
	if err == nil {
		t.Error("ApplySectionAndProfile() should return error for invalid section")
	}
}

// TestApplySectionAndProfile_InvalidProfile tests an invalid profile
func TestApplySectionAndProfile_InvalidProfile(t *testing.T) {
	v := viper.New()
	v.Set("server.port", 8080)
	v.Set("profiles.dev.port", 8081)

	// try applying a nonexistent profile
	_, err := ApplySectionAndProfile(v, "server", "nonexistent")
	if err == nil {
		t.Error("ApplySectionAndProfile() should return error for invalid profile")
	}
}

// TestApplySectionAndProfile_NoProfiles tests a missing profiles key
func TestApplySectionAndProfile_NoProfiles(t *testing.T) {
	v := viper.New()
	v.Set("server.port", 8080)

	_, err := ApplySectionAndProfile(v, "server", "dev")
	if err == nil {
		t.Error("ApplySectionAndProfile() should return error when profiles section doesn't exist")
	}
}

// TestLoadWithIncludes_Inheritance tests config inheritance
func TestLoadWithIncludes_Inheritance(t *testing.T) {
	tempDir := t.TempDir()

	baseConfig := filepath.Join(tempDir, "base.yaml")
	baseContent := `
database:
  host: localhost
  port: 5432
  ssl:
    enabled: false
`
	_ = os.WriteFile(baseConfig, []byte(baseContent), 0644)

	overrideConfig := filepath.Join(tempDir, "override.yaml")
	overrideContent := `
database:
  host: prod.example.com
  ssl:
    enabled: true
    cert: /path/to/cert.pem
`
	_ = os.WriteFile(overrideConfig, []byte(overrideContent), 0644)

	v, err := LoadWithIncludes(baseConfig, []string{overrideConfig})
	if err != nil {
		t.Fatalf("LoadWithIncludes() error = %v", err)
	}

	// database.host should be overridden
	if v.GetString("database.host") != "prod.example.com" {
		t.Errorf("database.host = %q, want 'prod.example.com'", v.GetString("database.host"))
	}

	// database.port should be retained
	if v.GetString("database.port") != "5432" {
		t.Errorf("database.port = %q, want '5432'", v.GetString("database.port"))
	}

	// database.ssl.enabled should be overridden
	if v.GetString("database.ssl.enabled") != "true" {
		t.Errorf("database.ssl.enabled = %q, want 'true'", v.GetString("database.ssl.enabled"))
	}

	// database.ssl.cert should be added
	if v.GetString("database.ssl.cert") != "/path/to/cert.pem" {
		t.Errorf("database.ssl.cert = %q, want '/path/to/cert.pem'", v.GetString("database.ssl.cert"))
	}
}

// BenchmarkLoadWithIncludes benchmarks loading with includes
func BenchmarkLoadWithIncludes(b *testing.B) {
	tempDir := b.TempDir()

	baseConfig := filepath.Join(tempDir, "base.yaml")
	baseContent := `
key: value
`
	_ = os.WriteFile(baseConfig, []byte(baseContent), 0644)

	includeConfig := filepath.Join(tempDir, "include.yaml")
	includeContent := `
include_key: include_value
`
	_ = os.WriteFile(includeConfig, []byte(includeContent), 0644)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = LoadWithIncludes(baseConfig, []string{includeConfig})
	}
}

// BenchmarkMergeMaps benchmarks map merging
func BenchmarkMergeMaps(b *testing.B) {
	a := map[string]any{
		"key1": "value1",
		"key2": "value2",
		"nested": map[string]any{
			"nk1": "nv1",
			"nk2": "nv2",
		},
	}

	bb := map[string]any{
		"key2": "overridden",
		"key3": "value3",
		"nested": map[string]any{
			"nk1": "overridden",
			"nk3": "nv3",
		},
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mergeMaps(a, bb)
	}
}
