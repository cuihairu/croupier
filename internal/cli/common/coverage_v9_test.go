package common

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
)

// TestLoadWithIncludes_MissingBaseFileV9 covers the base config read failure branch at config.go:13-15.
func TestLoadWithIncludes_MissingBaseFileV9(t *testing.T) {
	tmpDir := t.TempDir()
	v, err := LoadWithIncludes(filepath.Join(tmpDir, "no-such-base.yaml"), nil)
	if err == nil {
		t.Fatal("expected error for missing base config file")
	}
	if v != nil {
		t.Fatal("expected nil viper on base read error")
	}
}

// TestApplySectionAndProfile_ProfileMissingInSectionV9 covers config.go:57-59:
// profiles exist in the section but the requested profile does not.
func TestApplySectionAndProfile_ProfileMissingInSectionV9(t *testing.T) {
	v := viper.New()
	v.Set("server.port", 8080)
	v.Set("server.profiles.dev.port", 8081)

	_, err := ApplySectionAndProfile(v, "server", "staging")
	if err == nil {
		t.Fatal("expected error for missing profile inside section")
	}
}

// Logging implementations (coloredTextHandler/isTerminal/countHandler) moved to core/logx
// (K1), along with their branch tests; only shim-based assembly tests remain here.

// TestSetupLoggerWithFile_OutputEnvStderrV9 covers the two env var branches at logging.go:117-122.
func TestSetupLoggerWithFile_OutputEnvStderrV9(t *testing.T) {
	t.Setenv("LOG_OUTPUT", "stderr")
	SetupLoggerWithFile("info", "console", "", 1, 1, 1, false)

	t.Setenv("LOG_OUTPUT", "")
	t.Setenv("CROUPIER_LOG_OUTPUT", "stderr")
	SetupLoggerWithFile("info", "console", "", 1, 1, 1, false)
	slog.Info("after env stderr")
}

// TestSetupLoggerWithFile_MkdirFailV9 covers the log dir creation failure branch at logging.go:128-131.
func TestSetupLoggerWithFile_MkdirFailV9(t *testing.T) {
	tmpDir := t.TempDir()
	blocker := filepath.Join(tmpDir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("write blocker: %v", err)
	}

	logFile := filepath.Join(blocker, "sub", "app.log")
	SetupLoggerWithFile("info", "console", logFile, 1, 1, 1, false)
	slog.Info("mkdir failed fallback")
}

// TestSetupLoggerWithFile_WarnErrorLevelsV9 covers the warn/error level branches at logging.go:148-151.
func TestSetupLoggerWithFile_WarnErrorLevelsV9(t *testing.T) {
	SetupLoggerWithFile("warn", "console", "", 1, 1, 1, false)
	slog.Warn("warn level")

	SetupLoggerWithFile("error", "console", "", 1, 1, 1, false)
	slog.Error("error level")
}

// TestValidateTLS_NonStrictMissingKeyAndCAV9 covers validate.go:44-51:
// key/ca provided but files missing in non-strict mode.
func TestValidateTLS_NonStrictMissingKeyAndCAV9(t *testing.T) {
	tmpDir := t.TempDir()
	keyFile := filepath.Join(tmpDir, "key.pem")
	caFile := filepath.Join(tmpDir, "ca.pem")
	_ = os.WriteFile(keyFile, []byte("k"), 0o644)
	_ = os.WriteFile(caFile, []byte("c"), 0o644)

	if err := ValidateTLS("", filepath.Join(tmpDir, "missing-key"), "", false); err == nil {
		t.Error("expected error for missing key file in non-strict mode")
	}
	if err := ValidateTLS("", "", filepath.Join(tmpDir, "missing-ca"), false); err == nil {
		t.Error("expected error for missing ca file in non-strict mode")
	}
	if err := ValidateTLS("", keyFile, caFile, false); err != nil {
		t.Errorf("existing key/ca should pass: %v", err)
	}
}

// TestValidateServerConfig_ErrorPathsV9 covers TLS/data file error branches of ValidateServerConfig.
func TestValidateServerConfig_ErrorPathsV9(t *testing.T) {
	tmpDir := t.TempDir()
	badJSON := filepath.Join(tmpDir, "bad.json")
	_ = os.WriteFile(badJSON, []byte("{ not json"), 0o644)
	validRBAC := filepath.Join(tmpDir, "rbac.json")
	_ = os.WriteFile(validRBAC, []byte(`{"allow": {}}`), 0o644)
	validUsers := filepath.Join(tmpDir, "users.json")
	_ = os.WriteFile(validUsers, []byte(`[]`), 0o644)
	certFile := filepath.Join(tmpDir, "cert.pem")
	keyFile := filepath.Join(tmpDir, "key.pem")
	caFile := filepath.Join(tmpDir, "ca.pem")
	_ = os.WriteFile(certFile, []byte("cert"), 0o644)
	_ = os.WriteFile(keyFile, []byte("key"), 0o644)
	_ = os.WriteFile(caFile, []byte("ca"), 0o644)

	newV := func(kv map[string]any) *viper.Viper {
		v := viper.New()
		for k, val := range kv {
			v.Set(k, val)
		}
		return v
	}
	base := map[string]any{
		"server.addr":      "localhost:8443",
		"server.http_addr": "localhost:18780",
	}

	tests := []struct {
		name   string
		extra  map[string]any
		strict bool
	}{
		{
			name: "strict 模式 TLS 文件齐全",
			extra: map[string]any{
				"server.cert": certFile, "server.key": keyFile, "server.ca": caFile,
			},
			strict: true,
		},
		{
			name:   "TLS cert 不存在",
			extra:  map[string]any{"server.cert": filepath.Join(tmpDir, "no-cert.pem")},
			strict: false,
		},
		{
			name:   "rbac_config 解析失败",
			extra:  map[string]any{"server.rbac_config": badJSON},
			strict: false,
		},
		{
			name:   "users_config 解析失败",
			extra:  map[string]any{"server.users_config": badJSON},
			strict: false,
		},
		{
			name: "strict 缺少 users_config",
			extra: map[string]any{
				"server.cert": certFile, "server.key": keyFile, "server.ca": caFile,
				"server.rbac_config": validRBAC,
			},
			strict: true,
		},
		{
			name:   "games_config 文件不存在",
			extra:  map[string]any{"server.games_config": filepath.Join(tmpDir, "no-games.yaml")},
			strict: false,
		},
		{
			name: "strict 缺少 games_config",
			extra: map[string]any{
				"server.cert": certFile, "server.key": keyFile, "server.ca": caFile,
				"server.rbac_config": validRBAC, "server.users_config": validUsers,
			},
			strict: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kv := make(map[string]any, len(base)+len(tt.extra))
			for k, v := range base {
				kv[k] = v
			}
			for k, v := range tt.extra {
				kv[k] = v
			}
			if err := ValidateServerConfig(newV(kv), tt.strict); err == nil {
				t.Errorf("ValidateServerConfig(%s) should return error", tt.name)
			}
		})
	}
}

// TestValidateAgentConfig_ErrorPathsV9 covers agent TLS and http_addr error branches at validate.go:128-133.
func TestValidateAgentConfig_ErrorPathsV9(t *testing.T) {
	newV := func(kv map[string]any) *viper.Viper {
		v := viper.New()
		for k, val := range kv {
			v.Set(k, val)
		}
		return v
	}

	if err := ValidateAgentConfig(newV(map[string]any{
		"agent.local_addr":  "localhost:19091",
		"agent.server_addr": "localhost:19090",
		"agent.http_addr":   "localhost:18780",
		"agent.cert":        "/nonexistent/cert.pem",
	}), false); err == nil {
		t.Error("expected TLS error for agent with missing cert")
	}

	if err := ValidateAgentConfig(newV(map[string]any{
		"agent.local_addr":  "localhost:19091",
		"agent.server_addr": "localhost:19090",
		"agent.http_addr":   "localhost",
	}), false); err == nil {
		t.Error("expected http_addr error for agent")
	}
}
