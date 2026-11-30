package server

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/platform/registry"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
)

// First SDK version registration: no high watermark -> allowed, function enters session, watermark raised after successful registration.
func TestSDKVersionFloor_FirstRegistrationRaises(t *testing.T) {
	svc := newScopeTestService(t)
	ctx := context.Background()

	resp, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-floor",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "player.list", Version: "1.0.0", Enabled: true},
		},
		Processes: []*agentv1.AgentProcess{
			{ServiceId: "svc-go", SdkLanguage: "go", SdkVersion: "0.3.0", FunctionIds: []string{"player.list"}, GameId: "game-1", Env: "dev"},
		},
	}, "")
	require.NoError(t, err)
	assert.Empty(t, resp.GetWarnings())

	sess := svc.registry.AgentsUnsafe()["agent-floor"]
	require.NotNil(t, sess)
	assert.Contains(t, sess.Functions, "player.list")
	assert.Equal(t, "0.3.0", svc.registry.GetSDKVersionFloor("game-1", "dev", "go"))
}

// Two minors behind the high watermark: function registration rejected (does not enter session/contract),
// connection preserved (handleRegisterRequest returns no error), rejection conveyed via registration
// warning + response warnings; the watermark is not lowered by an older version.
func TestSDKVersionFloor_RejectBehindTwoMinors(t *testing.T) {
	svc := newScopeTestService(t)
	ctx := context.Background()
	seed := func() {
		_, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
			AgentId: "agent-floor",
			GameId:  "game-1",
			Env:     "dev",
			Functions: []*agentv1.FunctionDescriptor{
				{Id: "player.list", Version: "1.0.0", Enabled: true},
			},
			Processes: []*agentv1.AgentProcess{
				{ServiceId: "svc-go", SdkLanguage: "go", SdkVersion: "0.3.0", FunctionIds: []string{"player.list"}, GameId: "game-1", Env: "dev"},
			},
		}, "")
		require.NoError(t, err)
	}
	seed()

	// 0.1.4 is two minors below 0.3.0 -> reject its exclusive function.
	resp, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-floor",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "player.ban", Version: "1.0.0", Enabled: true},
		},
		Processes: []*agentv1.AgentProcess{
			{ServiceId: "svc-go", SdkLanguage: "go", SdkVersion: "0.1.4", FunctionIds: []string{"player.ban"}, GameId: "game-1", Env: "dev"},
		},
	}, "")
	require.NoError(t, err, "rejection must keep the connection (no register error)")

	sess := svc.registry.AgentsUnsafe()["agent-floor"]
	require.NotNil(t, sess)
	assert.NotContains(t, sess.Functions, "player.ban", "rejected function must not enter the session")
	// Provider process record is kept (the process exists as a fact; the first dispatch gate is agent.Functions).
	require.Len(t, sess.Providers, 1)
	assert.Equal(t, "0.1.4", sess.Providers[0].SDKVersion)

	assert.Equal(t, "0.3.0", svc.registry.GetSDKVersionFloor("game-1", "dev", "go"), "low version must not lower the floor")

	// Registration warning + response warnings dual channel.
	got := svc.registry.ListRegistrationWarnings(registry.RegistrationWarningFilter{
		GameID: "game-1", Env: "dev", AgentID: "agent-floor", Code: registry.WarningCodeSDKVersionFloorRejected,
	})
	require.Len(t, got, 1)
	assert.Contains(t, got[0].Message, "svc-go")
	assert.Contains(t, got[0].Message, "function registration rejected")

	var found bool
	for _, w := range resp.GetWarnings() {
		if strings.Contains(w, "function registration rejected") && strings.Contains(w, "svc-go") {
			found = true
		}
	}
	assert.True(t, found, "response warnings must carry the rejection, got %v", resp.GetWarnings())
}

// One minor behind (within tolerance window): allowed with warning, watermark not raised.
func TestSDKVersionFloor_AllowBehindOneMinorWithWarning(t *testing.T) {
	svc := newScopeTestService(t)
	ctx := context.Background()
	// Raise the base high watermark directly via the store.
	svc.registry.ObserveSDKVersion("game-1", "dev", "go", "0.3.0")

	resp, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-warn",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "order.list", Version: "1.0.0", Enabled: true},
		},
		Processes: []*agentv1.AgentProcess{
			{ServiceId: "svc-go", SdkLanguage: "go", SdkVersion: "0.2.5", FunctionIds: []string{"order.list"}, GameId: "game-1", Env: "dev"},
		},
	}, "")
	require.NoError(t, err)

	sess := svc.registry.AgentsUnsafe()["agent-warn"]
	require.NotNil(t, sess)
	assert.Contains(t, sess.Functions, "order.list", "within-tolerance version must register")
	assert.Equal(t, "0.3.0", svc.registry.GetSDKVersionFloor("game-1", "dev", "go"), "behind version must not raise the floor")

	got := svc.registry.ListRegistrationWarnings(registry.RegistrationWarningFilter{
		GameID: "game-1", Env: "dev", AgentID: "agent-warn", Code: registry.WarningCodeSDKVersionBehind,
	})
	require.Len(t, got, 1)
	var found bool
	for _, w := range resp.GetWarnings() {
		if strings.Contains(w, "behind high watermark") {
			found = true
		}
	}
	assert.True(t, found, "response warnings must carry the behind notice, got %v", resp.GetWarnings())
}

// Unparseable version ("unknown"): always allowed, not treated as a watermark.
func TestSDKVersionFloor_UnparseableVersionPasses(t *testing.T) {
	svc := newScopeTestService(t)
	ctx := context.Background()
	svc.registry.ObserveSDKVersion("game-1", "dev", "python", "0.3.0")

	resp, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-unknown",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "mail.send", Version: "1.0.0", Enabled: true},
		},
		Processes: []*agentv1.AgentProcess{
			{ServiceId: "svc-py", SdkLanguage: "python", SdkVersion: "unknown", FunctionIds: []string{"mail.send"}, GameId: "game-1", Env: "dev"},
		},
	}, "")
	require.NoError(t, err)
	assert.Empty(t, resp.GetWarnings())

	sess := svc.registry.AgentsUnsafe()["agent-unknown"]
	require.NotNil(t, sess)
	assert.Contains(t, sess.Functions, "mail.send")
	assert.Equal(t, "0.3.0", svc.registry.GetSDKVersionFloor("game-1", "dev", "python"))
}

// Cross-provider protection: functions exclusive to rejected processes are dropped; functions also declared by allowed processes are kept.
func TestSDKVersionFloor_CrossProvidedFunctionKept(t *testing.T) {
	svc := newScopeTestService(t)
	ctx := context.Background()
	svc.registry.ObserveSDKVersion("game-1", "dev", "go", "1.0.0")

	_, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-cross",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "solo.fn", Version: "1.0.0", Enabled: true},
			{Id: "shared.fn", Version: "1.0.0", Enabled: true},
		},
		Processes: []*agentv1.AgentProcess{
			// go/0.8.0 is one major behind -> rejected, exclusive solo.fn dropped, shared.fn co-provided.
			{ServiceId: "svc-old", SdkLanguage: "go", SdkVersion: "0.8.0", FunctionIds: []string{"solo.fn", "shared.fn"}, GameId: "game-1", Env: "dev"},
			// python at current version -> allowed, declares shared.fn.
			{ServiceId: "svc-py", SdkLanguage: "python", SdkVersion: "0.3.0", FunctionIds: []string{"shared.fn"}, GameId: "game-1", Env: "dev"},
		},
	}, "")
	require.NoError(t, err)

	sess := svc.registry.AgentsUnsafe()["agent-cross"]
	require.NotNil(t, sess)
	assert.NotContains(t, sess.Functions, "solo.fn", "rejected-process-only function must be dropped")
	assert.Contains(t, sess.Functions, "shared.fn", "cross-provided function must survive")
}

// Processes with no SDK self-report (custom game server direct connect): not subject to the floor,
// functions are allowed normally, watermark not raised.
func TestSDKVersionFloor_PlainGameServerUnaffected(t *testing.T) {
	svc := newScopeTestService(t)
	ctx := context.Background()

	resp, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-plain",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "guild.kick", Version: "1.0.0", Enabled: true},
		},
		Processes: []*agentv1.AgentProcess{
			{ServiceId: "gamesvr-1", FunctionIds: []string{"guild.kick"}, GameId: "game-1", Env: "dev"},
		},
	}, "")
	require.NoError(t, err)
	assert.Empty(t, resp.GetWarnings())

	sess := svc.registry.AgentsUnsafe()["agent-plain"]
	require.NotNil(t, sess)
	assert.Contains(t, sess.Functions, "guild.kick")
	assert.Empty(t, svc.registry.GetSDKVersionFloor("game-1", "dev", ""))
}

// Catch-up loop: after a lagging process upgrades to the high watermark, the same function re-registers successfully with no new warnings.
func TestSDKVersionFloor_CatchUpReRegisters(t *testing.T) {
	svc := newScopeTestService(t)
	ctx := context.Background()

	reg := func(version string) *agentv1.RegisterResponse {
		resp, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
			AgentId: "agent-catchup",
			GameId:  "game-1",
			Env:     "dev",
			Functions: []*agentv1.FunctionDescriptor{
				{Id: "player.query", Version: "1.0.0", Enabled: true},
			},
			Processes: []*agentv1.AgentProcess{
				{ServiceId: "svc-go", SdkLanguage: "go", SdkVersion: version, FunctionIds: []string{"player.query"}, GameId: "game-1", Env: "dev"},
			},
		}, "")
		require.NoError(t, err)
		return resp
	}

	reg("0.3.0")
	reg("0.1.0") // two minors behind, rejected
	sess := svc.registry.AgentsUnsafe()["agent-catchup"]
	require.NotNil(t, sess)
	assert.NotContains(t, sess.Functions, "player.query")

	final := reg("0.3.0") // caught up to the watermark -> re-registration succeeds
	sess = svc.registry.AgentsUnsafe()["agent-catchup"]
	require.NotNil(t, sess)
	assert.Contains(t, sess.Functions, "player.query")
	for _, w := range final.GetWarnings() {
		assert.NotContains(t, w, "sdk_version_floor_rejected")
	}
}

// Configured minimum version (registry.sdkVersionMinimums go=0.3.0): even with no watermark
// observations, functions exclusively declared by a provider self-reporting 0.1.0 are not registered;
// rejection is conveyed via registration warning + response warnings dual channel, connection preserved.
func TestSDKVersionFloor_ConfiguredMinimumRejects(t *testing.T) {
	svc := newScopeTestService(t)
	svc.SetSDKVersionMinimums(map[string]string{"go": "0.3.0"})
	ctx := context.Background()

	resp, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-min",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "player.ban", Version: "1.0.0", Enabled: true},
		},
		Processes: []*agentv1.AgentProcess{
			{ServiceId: "svc-go", SdkLanguage: "go", SdkVersion: "0.1.0", FunctionIds: []string{"player.ban"}, GameId: "game-1", Env: "dev"},
		},
	}, "")
	require.NoError(t, err, "rejection must keep the connection (no register error)")

	sess := svc.registry.AgentsUnsafe()["agent-min"]
	require.NotNil(t, sess)
	assert.NotContains(t, sess.Functions, "player.ban", "below configured minimum must not register")
	require.Len(t, sess.Providers, 1, "provider record must be kept")

	got := svc.registry.ListRegistrationWarnings(registry.RegistrationWarningFilter{
		GameID: "game-1", Env: "dev", AgentID: "agent-min", Code: registry.WarningCodeSDKVersionBelowMinimum,
	})
	require.Len(t, got, 1)
	assert.Contains(t, got[0].Message, "below configured minimum 0.3.0")

	var found bool
	for _, w := range resp.GetWarnings() {
		if strings.Contains(w, "below configured minimum") && strings.Contains(w, "svc-go") {
			found = true
		}
	}
	assert.True(t, found, "response warnings must carry the rejection, got %v", resp.GetWarnings())
}

// Self-reported version equal to or above the configured minimum: registers normally, no warnings.
func TestSDKVersionFloor_ConfiguredMinimumAllowsAtOrAbove(t *testing.T) {
	svc := newScopeTestService(t)
	svc.SetSDKVersionMinimums(map[string]string{"go": "0.3.0"})
	ctx := context.Background()

	for _, tc := range []struct{ agent, version, fn string }{
		{"agent-min-eq", "0.3.0", "player.list"},
		{"agent-min-hi", "0.4.1", "player.get"},
	} {
		resp, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
			AgentId: tc.agent,
			GameId:  "game-1",
			Env:     "dev",
			Functions: []*agentv1.FunctionDescriptor{
				{Id: tc.fn, Version: "1.0.0", Enabled: true},
			},
			Processes: []*agentv1.AgentProcess{
				{ServiceId: "svc-go", SdkLanguage: "go", SdkVersion: tc.version, FunctionIds: []string{tc.fn}, GameId: "game-1", Env: "dev"},
			},
		}, "")
		require.NoError(t, err)
		assert.Empty(t, resp.GetWarnings(), "version %s at/above minimum must pass silently", tc.version)
		sess := svc.registry.AgentsUnsafe()[tc.agent]
		require.NotNil(t, sess)
		assert.Contains(t, sess.Functions, tc.fn)
	}
}

// The configured minimum has no effect on unparseable self-reported versions (Below always false),
// conservative like the watermark floor.
func TestSDKVersionFloor_ConfiguredMinimumUnparseablePasses(t *testing.T) {
	svc := newScopeTestService(t)
	svc.SetSDKVersionMinimums(map[string]string{"go": "0.3.0"})
	ctx := context.Background()

	resp, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-min-unknown",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "player.list", Version: "1.0.0", Enabled: true},
		},
		Processes: []*agentv1.AgentProcess{
			{ServiceId: "svc-go", SdkLanguage: "go", SdkVersion: "unknown", FunctionIds: []string{"player.list"}, GameId: "game-1", Env: "dev"},
		},
	}, "")
	require.NoError(t, err)
	assert.Empty(t, resp.GetWarnings())
	sess := svc.registry.AgentsUnsafe()["agent-min-unknown"]
	require.NotNil(t, sess)
	assert.Contains(t, sess.Functions, "player.list")
}

// Languages without a configured minimum are unaffected by the config floor (only the sliding
// watermark applies); language keys are case-insensitive (config "Go" matches self-reported "go").
func TestSDKVersionFloor_ConfiguredMinimumScopeAndCase(t *testing.T) {
	svc := newScopeTestService(t)
	svc.SetSDKVersionMinimums(map[string]string{"Go": "0.3.0"})
	ctx := context.Background()

	// python unconfigured: 0.0.1 is allowed too.
	resp, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-py",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "player.list", Version: "1.0.0", Enabled: true},
		},
		Processes: []*agentv1.AgentProcess{
			{ServiceId: "svc-py", SdkLanguage: "python", SdkVersion: "0.0.1", FunctionIds: []string{"player.list"}, GameId: "game-1", Env: "dev"},
		},
	}, "")
	require.NoError(t, err)
	assert.Empty(t, resp.GetWarnings())
	assert.Contains(t, svc.registry.AgentsUnsafe()["agent-py"].Functions, "player.list")

	// go self-reports 0.1.0: normalized config key "Go" still matches -> rejected.
	resp2, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-go",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "player.ban", Version: "1.0.0", Enabled: true},
		},
		Processes: []*agentv1.AgentProcess{
			{ServiceId: "svc-go", SdkLanguage: "go", SdkVersion: "0.1.0", FunctionIds: []string{"player.ban"}, GameId: "game-1", Env: "dev"},
		},
	}, "")
	require.NoError(t, err)
	assert.NotContains(t, svc.registry.AgentsUnsafe()["agent-go"].Functions, "player.ban")
	var found bool
	for _, w := range resp2.GetWarnings() {
		if strings.Contains(w, "below configured minimum") {
			found = true
		}
	}
	assert.True(t, found, "case-insensitive language key must match, got %v", resp2.GetWarnings())
}

// A provider below the configured minimum and an allowed provider cross-declare the same function:
// the function is kept (rejection does not create an availability gap), but the rejection warning is still recorded.
func TestSDKVersionFloor_ConfiguredMinimumCrossProvidedKept(t *testing.T) {
	svc := newScopeTestService(t)
	svc.SetSDKVersionMinimums(map[string]string{"go": "0.3.0"})
	ctx := context.Background()

	resp, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-cross",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "player.list", Version: "1.0.0", Enabled: true},
		},
		Processes: []*agentv1.AgentProcess{
			{ServiceId: "svc-old", SdkLanguage: "go", SdkVersion: "0.1.0", FunctionIds: []string{"player.list"}, GameId: "game-1", Env: "dev"},
			{ServiceId: "svc-new", SdkLanguage: "go", SdkVersion: "0.3.0", FunctionIds: []string{"player.list"}, GameId: "game-1", Env: "dev"},
		},
	}, "")
	require.NoError(t, err)
	assert.Contains(t, svc.registry.AgentsUnsafe()["agent-cross"].Functions, "player.list",
		"cross-provided function must survive the rejection")

	got := svc.registry.ListRegistrationWarnings(registry.RegistrationWarningFilter{
		GameID: "game-1", Env: "dev", AgentID: "agent-cross", Code: registry.WarningCodeSDKVersionBelowMinimum,
	})
	require.Len(t, got, 1)
	assert.Contains(t, got[0].Message, "svc-old")
	var found bool
	for _, w := range resp.GetWarnings() {
		if strings.Contains(w, "below configured minimum") {
			found = true
		}
	}
	assert.True(t, found)
}

// Function-level minimum version (function_version_floors): compares the descriptor's own
// version — player.ban registered at 1.0.0 with floor 2.0.0 does not materialize (prevents contract regression);
// player.list with no floor in the same request registers normally; rejection is conveyed via
// function_version_below_minimum warning + response warnings dual channel.
func TestFunctionVersionFloor_RejectsOnlyFlooredFunction(t *testing.T) {
	svc := newScopeTestService(t)
	require.NoError(t, svc.registry.SetFunctionVersionFloor("game-1", "dev", "player.ban", "2.0.0", "admin"))
	ctx := context.Background()

	resp, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-fnfloor",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "player.ban", Version: "1.0.0", Enabled: true},
			{Id: "player.list", Version: "1.0.0", Enabled: true},
		},
	}, "")
	require.NoError(t, err, "rejection must keep the connection (no register error)")

	sess := svc.registry.AgentsUnsafe()["agent-fnfloor"]
	require.NotNil(t, sess)
	assert.NotContains(t, sess.Functions, "player.ban", "old function version must not materialize")
	assert.Contains(t, sess.Functions, "player.list", "unfloored function must register")

	got := svc.registry.ListRegistrationWarnings(registry.RegistrationWarningFilter{
		GameID: "game-1", Env: "dev", AgentID: "agent-fnfloor", Code: registry.WarningCodeFunctionVersionBelowMinimum,
	})
	require.Len(t, got, 1)
	assert.Contains(t, got[0].Message, "player.ban")
	assert.Contains(t, got[0].Message, "version=1.0.0 below configured minimum 2.0.0")

	var found bool
	for _, w := range resp.GetWarnings() {
		if strings.Contains(w, "below configured minimum") && strings.Contains(w, "player.ban") {
			found = true
		}
	}
	assert.True(t, found, "response warnings must carry the rejection, got %v", resp.GetWarnings())
}

// Descriptor version equal to or above the floor: registers normally, no warnings.
func TestFunctionVersionFloor_AllowsAtOrAbove(t *testing.T) {
	svc := newScopeTestService(t)
	require.NoError(t, svc.registry.SetFunctionVersionFloor("game-1", "dev", "player.ban", "1.0.0", "admin"))
	ctx := context.Background()

	resp, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-fnok",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "player.ban", Version: "1.0.0", Enabled: true},
		},
	}, "")
	require.NoError(t, err)
	assert.Empty(t, resp.GetWarnings())
	assert.Contains(t, svc.registry.AgentsUnsafe()["agent-fnok"].Functions, "player.ban")
}

// Unparseable version (empty string/"unknown"): never reaches the floor — upstream registration
// validation already rejects with invalid_version ("invalid semver and skipped"), no
// function_version_below_minimum warning is produced. That is, function versions on the platform are
// always parseable semver, so the floor's Below check is always meaningful.
func TestFunctionVersionFloor_UnparseableRejectedUpstream(t *testing.T) {
	svc := newScopeTestService(t)
	require.NoError(t, svc.registry.SetFunctionVersionFloor("game-1", "dev", "player.ban", "2.0.0", "admin"))
	ctx := context.Background()

	for _, tc := range []struct{ agent, version string }{
		{"agent-fn-v-empty", ""},
		{"agent-fn-v-unknown", "unknown"},
	} {
		resp, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
			AgentId: tc.agent,
			GameId:  "game-1",
			Env:     "dev",
			Functions: []*agentv1.FunctionDescriptor{
				{Id: "player.ban", Version: tc.version, Enabled: true},
			},
		}, "")
		require.NoError(t, err)
		assert.NotContains(t, svc.registry.AgentsUnsafe()[tc.agent].Functions, "player.ban",
			"unparseable version %q is rejected by upstream validation", tc.version)

		floorWarnings := svc.registry.ListRegistrationWarnings(registry.RegistrationWarningFilter{
			GameID: "game-1", Env: "dev", AgentID: tc.agent, Code: registry.WarningCodeFunctionVersionBelowMinimum,
		})
		assert.Empty(t, floorWarnings, "floor must not fire on unparseable versions")

		var found bool
		for _, w := range resp.GetWarnings() {
			if strings.Contains(w, "invalid semver") {
				found = true
			}
		}
		assert.True(t, found, "upstream invalid_version warning expected, got %v", resp.GetWarnings())
	}
}

// After clearing the function-level floor, the previously rejected old version registers normally (the setting is reversible).
func TestFunctionVersionFloor_ClearedFloorRegisters(t *testing.T) {
	svc := newScopeTestService(t)
	require.NoError(t, svc.registry.SetFunctionVersionFloor("game-1", "dev", "player.ban", "2.0.0", "admin"))
	require.NoError(t, svc.registry.DeleteFunctionVersionFloor("game-1", "dev", "player.ban"))
	ctx := context.Background()

	resp, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-fnclear",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "player.ban", Version: "1.0.0", Enabled: true},
		},
	}, "")
	require.NoError(t, err)
	assert.Empty(t, resp.GetWarnings())
	assert.Contains(t, svc.registry.AgentsUnsafe()["agent-fnclear"].Functions, "player.ban")
}

// E9 companion: rejection warnings must carry FunctionID/Version (the execution-side dispatcher
// filters warnings by (game,env,function) for floor attribution); registering a compliant version
// clears the function's historical rejection warnings (lifecycle follows registration behavior), ensuring
// "warning present => most recent registration still rejected", so the execution side does not misreport a recovered function as floor-rejected.
func TestFunctionVersionFloor_WarningCarriesFunctionAndClearsOnCompliant(t *testing.T) {
	svc := newScopeTestService(t)
	require.NoError(t, svc.registry.SetFunctionVersionFloor("game-1", "dev", "player.ban", "2.0.0", "admin"))
	ctx := context.Background()

	_, err := svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-fnflag",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "player.ban", Version: "1.0.0", Enabled: true},
		},
	}, "")
	require.NoError(t, err)
	got := svc.registry.ListRegistrationWarnings(registry.RegistrationWarningFilter{
		GameID: "game-1", Env: "dev", AgentID: "agent-fnflag", Code: registry.WarningCodeFunctionVersionBelowMinimum,
	})
	require.Len(t, got, 1)
	assert.Equal(t, "player.ban", got[0].FunctionID, "警告必须按函数可过滤")
	assert.Equal(t, "1.0.0", got[0].Version, "警告必须携带被拦版本")

	// Compliant registration after upgrade: warning cleared, function materialized.
	_, err = svc.handleRegisterRequest(ctx, &agentv1.RegisterRequest{
		AgentId: "agent-fnflag",
		GameId:  "game-1",
		Env:     "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{Id: "player.ban", Version: "2.1.0", Enabled: true},
		},
	}, "")
	require.NoError(t, err)
	assert.Contains(t, svc.registry.AgentsUnsafe()["agent-fnflag"].Functions, "player.ban")
	got = svc.registry.ListRegistrationWarnings(registry.RegistrationWarningFilter{
		GameID: "game-1", Env: "dev", FunctionID: "player.ban", Code: registry.WarningCodeFunctionVersionBelowMinimum,
	})
	assert.Empty(t, got, "达标注册必须清历史拦截警告")
}
