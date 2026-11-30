// Package agent provides provider integration for Agent.
package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	agentlocal "github.com/cuihairu/croupier/internal/platform/agentlocal"
	"gopkg.in/yaml.v3"
)

func TestNewProviderManager(t *testing.T) {
	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, "/tmp", nil)

	if pm == nil {
		t.Fatal("NewProviderManager() returned nil")
	}
	if pm.providers == nil {
		t.Error("providers map should be initialized")
	}
	if pm.store != store {
		t.Error("store should be set")
	}
	if pm.configDir != "/tmp" {
		t.Errorf("configDir = %q, want %q", pm.configDir, "/tmp")
	}
	if pm.logger == nil {
		t.Error("logger should have default value")
	}
}

func TestProviderManagerLoadNoConfig(t *testing.T) {
	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, "/nonexistent/path", nil)

	err := pm.Load(context.Background())
	if err != nil {
		t.Errorf("Load() should not error when config doesn't exist: %v", err)
	}
}

func TestProviderManagerLoadWithConfig(t *testing.T) {
	// Create test server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status": "ok",
			"data":   map[string]string{"id": "123"},
		})
	}))
	defer server.Close()

	// Create temp directory with config
	tmpDir, err := os.MkdirTemp("", "platform-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	configContent := `
providers:
  test_server:
    enabled: true
    type: openapi
    config:
      base_url: "` + server.URL + `"
      methods:
        - name: get_user
          path: /api/user
          method: GET
        - name: create_user
          path: /api/user
          method: POST
`
	configPath := filepath.Join(tmpDir, "providers.yaml")
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, tmpDir, nil)

	if err := pm.Load(context.Background()); err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	// Check provider was loaded
	if len(pm.providers) != 1 {
		t.Errorf("expected 1 provider, got %d", len(pm.providers))
	}

	if _, ok := pm.providers["test_server"]; !ok {
		t.Error("test_server provider not found")
	}
}

func TestProviderManagerLoadDisabledPlatform(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "platform-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	configContent := `
providers:
  disabled_server:
    enabled: false
    type: openapi
    config:
      base_url: "http://example.com"
      methods:
        - name: test
          path: /test
          method: GET
`
	configPath := filepath.Join(tmpDir, "providers.yaml")
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, tmpDir, nil)

	if err := pm.Load(context.Background()); err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if len(pm.providers) != 0 {
		t.Errorf("expected 0 providers (disabled), got %d", len(pm.providers))
	}
}

func TestProviderManagerCall(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":   "123",
			"name": "Test User",
		})
	}))
	defer server.Close()

	tmpDir, err := os.MkdirTemp("", "platform-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	configContent := `
providers:
  game_server:
    enabled: true
    type: openapi
    config:
      baseUrl: "` + server.URL + `"
      methods:
        - name: get_player
          path: /api/player
          method: GET
`
	configPath := filepath.Join(tmpDir, "providers.yaml")
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, tmpDir, nil)

	if err := pm.Load(context.Background()); err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	// Test successful call
	resp, err := pm.Call(context.Background(), "game_server.get_player", nil)
	if err != nil {
		t.Fatalf("Call() error = %v", err)
	}

	var result map[string]interface{}
	if err := json.Unmarshal(resp, &result); err != nil {
		t.Fatalf("failed to unmarshal response: %v", err)
	}

	if result["id"] != "123" {
		t.Errorf("result.id = %v, want '123'", result["id"])
	}
}

func TestProviderManagerCallNotFound(t *testing.T) {
	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, "/tmp", nil)

	_, err := pm.Call(context.Background(), "nonexistent.method", nil)
	if err == nil {
		t.Error("Call() should return error for nonexistent provider")
	}
}

func TestProviderManagerCallInvalidFunctionID(t *testing.T) {
	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, "/tmp", nil)

	tests := []string{
		"invalid",
		"",
		"no_dot_here",
	}

	for _, funcID := range tests {
		_, err := pm.Call(context.Background(), funcID, nil)
		if err == nil {
			t.Errorf("Call(%q) should return error for invalid function ID", funcID)
		}
	}
}

func TestProviderManagerIsPlatformFunction(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	}))
	defer server.Close()

	tmpDir, err := os.MkdirTemp("", "platform-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	configContent := `
providers:
  game_server:
    enabled: true
    type: openapi
    config:
      base_url: "` + server.URL + `"
      methods:
        - name: test
          path: /test
          method: GET
`
	configPath := filepath.Join(tmpDir, "providers.yaml")
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, tmpDir, nil)

	if err := pm.Load(context.Background()); err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	tests := []struct {
		functionID string
		want       bool
	}{
		{"game_server.test", true},
		{"game_server.other", true}, // Provider exists, even if method doesn't
		{"other_platform.test", false},
		{"invalid", false},
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.functionID, func(t *testing.T) {
			got := pm.IsPlatformFunction(tt.functionID)
			if got != tt.want {
				t.Errorf("IsPlatformFunction(%q) = %v, want %v", tt.functionID, got, tt.want)
			}
		})
	}
}

func TestProviderManagerClose(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	}))
	defer server.Close()

	tmpDir, err := os.MkdirTemp("", "platform-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	configContent := `
providers:
  test1:
    enabled: true
    type: openapi
    config:
      base_url: "` + server.URL + `"
      methods:
        - name: m1
          path: /m1
          method: GET
  test2:
    enabled: true
    type: openapi
    config:
      base_url: "` + server.URL + `"
      methods:
        - name: m2
          path: /m2
          method: GET
`
	configPath := filepath.Join(tmpDir, "providers.yaml")
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, tmpDir, nil)

	if err := pm.Load(context.Background()); err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if len(pm.providers) != 2 {
		t.Fatalf("expected 2 providers, got %d", len(pm.providers))
	}

	if err := pm.Close(); err != nil {
		t.Errorf("Close() error = %v", err)
	}

	if len(pm.providers) != 0 {
		t.Errorf("providers should be cleared after Close(), got %d", len(pm.providers))
	}
}

func TestExpandEnvVars(t *testing.T) {
	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, "/tmp", nil)

	// Set test env var
	_ = os.Setenv("TEST_TOKEN", "secret-token-123")
	defer func() { _ = os.Unsetenv("TEST_TOKEN") }()

	tests := []struct {
		name  string
		input map[string]interface{}
		want  map[string]interface{}
	}{
		{
			name: "simple env var",
			input: map[string]interface{}{
				"token": "${TEST_TOKEN}",
			},
			want: map[string]interface{}{
				"token": "secret-token-123",
			},
		},
		{
			name: "nested config",
			input: map[string]interface{}{
				"auth": map[string]interface{}{
					"token": "${TEST_TOKEN}",
				},
			},
			want: map[string]interface{}{
				"auth": map[string]interface{}{
					"token": "secret-token-123",
				},
			},
		},
		{
			name: "no env var",
			input: map[string]interface{}{
				"value": "plain-value",
			},
			want: map[string]interface{}{
				"value": "plain-value",
			},
		},
		{
			name: "undefined env var",
			input: map[string]interface{}{
				"value": "${UNDEFINED_VAR}",
			},
			want: map[string]interface{}{
				"value": "", // os.ExpandEnv expands undefined vars to empty string
			},
		},
		{
			name: "non-string values",
			input: map[string]interface{}{
				"number": 123,
				"bool":   true,
				"array":  []interface{}{"a", "b"},
			},
			want: map[string]interface{}{
				"number": 123,
				"bool":   true,
				"array":  []interface{}{"a", "b"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pm.expandEnvVars(tt.input)

			// Simple comparison for top-level values
			for k, wantV := range tt.want {
				gotV := got[k]
				switch wv := wantV.(type) {
				case string:
					if gv, ok := gotV.(string); !ok || gv != wv {
						t.Errorf("expandEnvVars()[%q] = %v, want %v", k, gotV, wantV)
					}
				case map[string]interface{}:
					if gm, ok := gotV.(map[string]interface{}); ok {
						for nk, nv := range wv {
							if gm[nk] != nv {
								t.Errorf("expandEnvVars()[%q][%q] = %v, want %v", k, nk, gm[nk], nv)
							}
						}
					}
				}
			}
		})
	}
}

func TestExpandEnvString(t *testing.T) {
	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, "/tmp", nil)

	_ = os.Setenv("TEST_VAR", "test-value")
	defer func() { _ = os.Unsetenv("TEST_VAR") }()

	tests := []struct {
		input string
		want  string
	}{
		{"${TEST_VAR}", "test-value"},
		{"plain-string", "plain-string"},
		{"${UNDEFINED}", ""}, // os.ExpandEnv expands undefined to empty
		{"prefix-${TEST_VAR}-suffix", "prefix-test-value-suffix"},
		{"", ""},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := pm.expandEnvString(tt.input)
			if got != tt.want {
				t.Errorf("expandEnvString(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestProviderManagerLoadInvalidYAML(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "platform-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	configContent := `invalid: yaml: content: [[[`
	configPath := filepath.Join(tmpDir, "providers.yaml")
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, tmpDir, nil)

	err = pm.Load(context.Background())
	if err == nil {
		t.Error("Load() should return error for invalid YAML")
	}
}

func TestProviderManagerLoadUnsupportedType(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "platform-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	configContent := `
providers:
  unsupported:
    enabled: true
    type: unknown_type
    config:
      base_url: "http://example.com"
`
	configPath := filepath.Join(tmpDir, "providers.yaml")
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, tmpDir, nil)

	// Should not return error, just log warning for unsupported type
	err = pm.Load(context.Background())
	if err != nil {
		t.Errorf("Load() should not fail for unsupported type, got: %v", err)
	}

	// Provider should not be loaded
	if len(pm.providers) != 0 {
		t.Errorf("expected 0 providers, got %d", len(pm.providers))
	}
}

func TestConfigParsing(t *testing.T) {
	configYAML := `
providers:
  server1:
    enabled: true
    type: openapi
    config:
      key: value
  server2:
    enabled: false
    type: openapi
    config:
      key: value2
`
	var config Config
	err := yaml.Unmarshal([]byte(configYAML), &config)
	if err != nil {
		t.Fatalf("failed to parse config: %v", err)
	}

	if len(config.Providers) != 2 {
		t.Errorf("expected 2 providers, got %d", len(config.Providers))
	}

	if !config.Providers["server1"].Enabled {
		t.Error("server1 should be enabled")
	}

	if config.Providers["server2"].Enabled {
		t.Error("server2 should be disabled")
	}

	if config.Providers["server1"].Type != "openapi" {
		t.Errorf("server1.Type = %q, want 'openapi'", config.Providers["server1"].Type)
	}
}

func TestProviderManagerSyncExtensionProviders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok": true,
		})
	}))
	defer server.Close()

	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, "/tmp", nil)

	err := pm.SyncExtensionProviders(context.Background(), map[string]ProviderEntry{
		"extsrv": {
			Enabled: true,
			Type:    "openapi",
			Config: map[string]interface{}{
				"baseUrl": server.URL,
				"methods": []map[string]interface{}{
					{"name": "echo", "path": "/echo", "method": "GET"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("SyncExtensionProviders failed: %v", err)
	}
	if !pm.IsPlatformFunction("extsrv.echo") {
		t.Fatalf("expected extsrv provider function to be available")
	}
	resp, err := pm.Call(context.Background(), "extsrv.echo", nil)
	if err != nil {
		t.Fatalf("provider call failed: %v", err)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(resp, &out); err != nil {
		t.Fatalf("unmarshal response failed: %v", err)
	}
	if out["ok"] != true {
		t.Fatalf("unexpected response: %+v", out)
	}

	err = pm.SyncExtensionProviders(context.Background(), map[string]ProviderEntry{})
	if err != nil {
		t.Fatalf("sync empty extension providers failed: %v", err)
	}
	if pm.IsPlatformFunction("extsrv.echo") {
		t.Fatalf("expected extsrv provider to be removed after empty sync")
	}
}

func TestProviderManagerLoadExtensionOnlyMode(t *testing.T) {
	t.Setenv("CROUPIER_EXTENSION_PROVIDERS_ONLY", "true")

	tmpDir, err := os.MkdirTemp("", "platform-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	configContent := `
providers:
  static_server:
    enabled: true
    type: openapi
    config:
      base_url: "http://127.0.0.1:65535"
      methods:
        - name: ping
          path: /ping
          method: GET
`
	configPath := filepath.Join(tmpDir, "providers.yaml")
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, tmpDir, nil)
	if err := pm.Load(context.Background()); err != nil {
		t.Fatalf("load in extension-only mode failed: %v", err)
	}
	if len(pm.providers) != 0 {
		t.Fatalf("expected no static providers in extension-only mode, got %d", len(pm.providers))
	}
}

func TestProviderManagerSyncExtensionProvidersOverrideStatic(t *testing.T) {
	t.Setenv("CROUPIER_EXTENSION_PROVIDER_OVERRIDE_STATIC", "true")

	staticSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"source": "static"})
	}))
	defer staticSrv.Close()
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"source": "extension"})
	}))
	defer extSrv.Close()

	tmpDir, err := os.MkdirTemp("", "platform-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	configContent := `
providers:
  onepanel:
    enabled: true
    type: openapi
    config:
      baseUrl: "` + staticSrv.URL + `"
      methods:
        - name: list_apps
          path: /list_apps
          method: GET
`
	configPath := filepath.Join(tmpDir, "providers.yaml")
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, tmpDir, nil)
	if err := pm.Load(context.Background()); err != nil {
		t.Fatalf("load static providers failed: %v", err)
	}
	respStatic, err := pm.Call(context.Background(), "onepanel.list_apps", nil)
	if err != nil {
		t.Fatalf("static call failed: %v", err)
	}
	var staticOut map[string]interface{}
	_ = json.Unmarshal(respStatic, &staticOut)
	if staticOut["source"] != "static" {
		t.Fatalf("expected static source before override, got %+v", staticOut)
	}

	err = pm.SyncExtensionProviders(context.Background(), map[string]ProviderEntry{
		"onepanel": {
			Enabled: true,
			Type:    "openapi",
			Config: map[string]interface{}{
				"baseUrl": extSrv.URL,
				"methods": []map[string]interface{}{
					{"name": "list_apps", "path": "/list_apps", "method": "GET"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("sync extension providers failed: %v", err)
	}

	respExt, err := pm.Call(context.Background(), "onepanel.list_apps", nil)
	if err != nil {
		t.Fatalf("call after override failed: %v", err)
	}
	var extOut map[string]interface{}
	_ = json.Unmarshal(respExt, &extOut)
	if extOut["source"] != "extension" {
		t.Fatalf("expected extension source after override, got %+v", extOut)
	}
}

// Provider registration must carry the scope declared in providers.yaml into Instance.Metadata:
// upstream buildProviders only assembles AgentProcess from the metadata gameId/env keys;
// the server-side validateProviderScope hard-fail rule reports an empty scope as provider_scope_mismatch.
func TestProviderManagerRegisterCarriesScopeMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "ok"})
	}))
	defer server.Close()

	tmpDir, err := os.MkdirTemp("", "provider-scope-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	configContent := `
providers:
  demo:
    enabled: true
    type: openapi
    game_id: demo_game
    env: dev
    config:
      base_url: "` + server.URL + `"
      methods:
        - name: get_user
          path: /api/user
          method: GET
`
	configPath := filepath.Join(tmpDir, "providers.yaml")
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, tmpDir, nil)
	if err := pm.Load(context.Background()); err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	instances := store.List()["demo.get_user"]
	if len(instances) == 0 {
		t.Fatalf("expected registered instance for demo.get_user, got none")
	}
	meta := instances[0].Metadata
	if meta["gameId"] != "demo_game" {
		t.Errorf("metadata gameId = %q, want demo_game", meta["gameId"])
	}
	if meta["env"] != "dev" {
		t.Errorf("metadata env = %q, want dev", meta["env"])
	}

	// Providers without an explicitly declared scope do not fall back to inheritance: the metadata keys
	// exist but stay empty, and the server reports provider_scope_mismatch per the hard-fail rule (scope spec §14).
	emptyDir, err := os.MkdirTemp("", "provider-scope-empty-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(emptyDir) }()
	emptyConfig := `
providers:
  bare:
    enabled: true
    type: openapi
    config:
      base_url: "` + server.URL + `"
      methods:
        - name: ping
          path: /api/ping
          method: GET
`
	if err := os.WriteFile(filepath.Join(emptyDir, "providers.yaml"), []byte(emptyConfig), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}
	store2 := agentlocal.NewLocalStore()
	pm2 := NewProviderManager(store2, emptyDir, nil)
	if err := pm2.Load(context.Background()); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	bare := store2.List()["bare.ping"]
	if len(bare) == 0 {
		t.Fatalf("expected registered instance for bare.ping, got none")
	}
	if bare[0].Metadata["gameId"] != "" || bare[0].Metadata["env"] != "" {
		t.Errorf("bare provider scope should stay empty (no fallback), got gameId=%q env=%q",
			bare[0].Metadata["gameId"], bare[0].Metadata["env"])
	}
}

// Provider method descriptors must pass through the inputSchema derived from the openapi spec —
// both server-side contract persistence and dashboard form generation depend on it (root cause of empty players.* forms).
func TestProviderManagerLoadCarriesInputSchema(t *testing.T) {
	specServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
		  "openapi": "3.0.3",
		  "info": {"version": "1.0.0"},
		  "paths": {"/players/{id}": {"delete": {
		    "operationId": "player.delete",
		    "parameters": [{"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}]
		  }}}
		}`))
	}))
	defer specServer.Close()

	tmpDir, err := os.MkdirTemp("", "provider-input-schema-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	configContent := `
providers:
  players:
    enabled: true
    type: openapi
    game_id: demo
    env: dev
    config:
      openapiSpec: "` + specServer.URL + `"
`
	if err := os.WriteFile(filepath.Join(tmpDir, "providers.yaml"), []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	store := agentlocal.NewLocalStore()
	pm := NewProviderManager(store, tmpDir, nil)
	if err := pm.Load(context.Background()); err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	meta := store.FunctionMetadata()["players.player.delete"]
	if meta == nil {
		t.Fatal("players.player.delete not registered")
	}
	if meta.InputSchema == "" {
		t.Fatal("registered function must carry the derived inputSchema")
	}
	var schema map[string]interface{}
	if err := json.Unmarshal([]byte(meta.InputSchema), &schema); err != nil {
		t.Fatalf("InputSchema is not valid JSON: %v", err)
	}
	props, _ := schema["properties"].(map[string]interface{})
	if _, ok := props["id"]; !ok {
		t.Errorf("path parameter should be in input schema, got %v", schema)
	}
}
