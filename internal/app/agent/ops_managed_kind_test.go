package agent

// Managed-process kind extension cases (agent-supervisor-design §10.1/§10.8): one managed
// process represents both a game helper program and an external probe adapter (kind: program
// | probe-adapter), both kinds share one lifecycle; missing kind defaults to program (zero drift
// for existing configs), unknown kind fails at config load (closed set, mirroring the snapshotProfile
// precedent), and kind=probe-adapter requires an adapter identity (minimal anchor for probe-face references and auth checks).

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestManagedProcessKindDefaultsToProgram(t *testing.T) {
	// Missing kind (empty) → program (zero drift for existing config behavior).
	var empty ManagedProcessConfig
	assert.Equal(t, "program", empty.EffectiveKind())

	explicit := ManagedProcessConfig{Kind: "program"}
	assert.Equal(t, "program", explicit.EffectiveKind())

	adapter := ManagedProcessConfig{Kind: "probe-adapter", AdapterID: "com.example.game-a"}
	assert.Equal(t, "probe-adapter", adapter.EffectiveKind())
	assert.Equal(t, "croupier-probe-jsonl-v1", adapter.EffectiveAdapterProtocol(),
		"协议缺省走 croupier-probe-jsonl-v1 契约名")
}

func TestValidateRejectsUnknownKind(t *testing.T) {
	cases := map[string]ManagedProcessConfig{
		"empty":     {Kind: ""},
		"program":   {Kind: "program"},
		"adapter":   {Kind: "probe-adapter", AdapterID: "com.example.game-a"},
		"bogus":     {Kind: "probe_plugin"},
		"wrongcase": {Kind: "Probe-Adapter", AdapterID: "x"},
	}
	for name, cfg := range cases {
		err := cfg.Validate()
		switch name {
		case "bogus", "wrongcase":
			require.Error(t, err, "%s", name)
			assert.Contains(t, err.Error(), "kind")
		default:
			assert.NoError(t, err, "%s", name)
		}
	}
}

func TestValidateProbeAdapterRequiresIdentity(t *testing.T) {
	// Adapter identity is the minimal anchor for probe-face references and authorization checks — no declaration without it.
	missing := ManagedProcessConfig{Kind: "probe-adapter"}
	err := missing.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "adapterId")

	blank := ManagedProcessConfig{Kind: "probe-adapter", AdapterID: "  "}
	require.Error(t, blank.Validate())

	ok := ManagedProcessConfig{Kind: "probe-adapter", AdapterID: "com.example.game-a", AdapterVersion: "1.0.0"}
	assert.NoError(t, ok.Validate())

	// The program kind does not require an adapter identity.
	program := ManagedProcessConfig{Kind: "program"}
	assert.NoError(t, program.Validate())
}

func TestManagedProcessKindYAMLRoundTrip(t *testing.T) {
	// Config contract: keys are always lowerCamelCase.
	raw := []byte(`
kind: probe-adapter
command: ./bin/game-a-probe
autoRestart: true
adapterId: com.example.game-a
adapterVersion: 1.0.0
adapterProtocol: croupier-probe-jsonl-v1
adapterCapabilities: [login, handshake]
`)
	var cfg ManagedProcessConfig
	require.NoError(t, yaml.Unmarshal(raw, &cfg))
	require.Equal(t, "probe-adapter", cfg.EffectiveKind())
	assert.Equal(t, "com.example.game-a", cfg.AdapterID)
	assert.Equal(t, "1.0.0", cfg.AdapterVersion)
	assert.Equal(t, "croupier-probe-jsonl-v1", cfg.AdapterProtocol)
	assert.ElementsMatch(t, []string{"login", "handshake"}, cfg.AdapterCapabilities)

	// Keys serialized back out must be canonical (lowerCamelCase); no drift allowed.
	out, err := yaml.Marshal(map[string]ManagedProcessConfig{"game-a": cfg})
	require.NoError(t, err)
	for _, key := range []string{"kind:", "adapterId:", "adapterVersion:", "adapterProtocol:", "adapterCapabilities:"} {
		assert.Contains(t, string(out), key)
	}
}

func TestManagedProcessKindSurvivesBootstrap(t *testing.T) {
	// kind=probe-adapter follows the same lifecycle: boot auto-start, and the snapshot entry exposes kind.
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "sleeper")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	bin := filepath.Join(dir, "sleeper")
	require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\nsleep 30\n"), 0o755))

	s := NewOpsServer(&OpsConfig{
		Enabled: true,
		ManagedProcesses: map[string]ManagedProcessConfig{
			"sidecar-app":    {Command: bin, AutoRestart: true, SnapshotProfile: "go"},
			"game-a-adapter": {Command: bin, AutoRestart: true, Kind: "probe-adapter", AdapterID: "com.example.game-a", AdapterVersion: "1.0.0"},
		},
	}, "agent-a", "test", nil)
	require.NoError(t, s.Start())
	defer s.Stop()

	snaps := s.SampleSupervisedProcesses()
	require.Len(t, snaps, 2)
	byName := map[string]string{}
	for _, sp := range snaps {
		byName[sp.GetName()] = sp.GetKind()
	}
	assert.Equal(t, "program", byName["sidecar-app"], "缺省 kind 面板呈现为 program")
	assert.Equal(t, "probe-adapter", byName["game-a-adapter"])
}
