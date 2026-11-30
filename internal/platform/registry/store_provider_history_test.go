package registry_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/platform/registry"
)

// findSnapshot gets the snapshot by providerID.
func findSnapshot(t *testing.T, snapshots []registry.ProviderSessionSnapshot, providerID string) registry.ProviderSessionSnapshot {
	t.Helper()
	for _, s := range snapshots {
		if s.ProviderID == providerID {
			return s
		}
	}
	t.Fatalf("provider %q not found in %d snapshots", providerID, len(snapshots))
	return registry.ProviderSessionSnapshot{}
}

// #27②: on a provider's first registration the server stamps the import time
// (FirstSeenUnix) and the version high-water mark (VersionHWM) takes that
// registration's Version. Both are in-memory only (lost on session expiry/restart).
func TestProviderSessionHistory_FirstRegistrationStampsFirstSeenAndHWM(t *testing.T) {
	s := registry.NewStore()
	before := time.Now().Unix()
	require.NoError(t, s.UpsertAgent(&registry.AgentSession{
		AgentID: "agent-1",
		GameID:  "demo",
		Env:     "prod",
		Providers: []registry.ProviderSession{{
			ProviderID: "provider:players",
			Version:    "1.2.0",
		}},
	}))
	after := time.Now().Unix()

	snapshots := s.ProviderSessionSnapshots()
	require.Len(t, snapshots, 1)
	snap := findSnapshot(t, snapshots, "provider:players")
	assert.GreaterOrEqual(t, snap.FirstSeenUnix, before)
	assert.LessOrEqual(t, snap.FirstSeenUnix, after)
	assert.Equal(t, "1.2.0", snap.VersionHWM)
}

// #27②: repeated registrations (heartbeat/reconnect) must inherit history —
// FirstSeenUnix is not wiped by new observations; VersionHWM only moves up and
// never regresses (after a lower-version registration the HWM still holds the
// previous maximum), while the current Version faithfully reflects the latest
// registration.
func TestProviderSessionHistory_ReregistrationCarriesFirstSeenAndHWM(t *testing.T) {
	s := registry.NewStore()
	require.NoError(t, s.UpsertAgent(&registry.AgentSession{
		AgentID: "agent-1",
		GameID:  "demo",
		Env:     "prod",
		Providers: []registry.ProviderSession{{
			ProviderID: "provider:players",
			Version:    "1.2.0",
		}},
	}))
	firstSeen := findSnapshot(t, s.ProviderSessionSnapshots(), "provider:players").FirstSeenUnix
	require.Greater(t, firstSeen, int64(0))

	// Reconnect: downgrade to version 1.1.0, and add a new session for provider:ops
	require.NoError(t, s.UpsertAgent(&registry.AgentSession{
		AgentID: "agent-1",
		GameID:  "demo",
		Env:     "prod",
		Providers: []registry.ProviderSession{
			{ProviderID: "provider:players", Version: "1.1.0"},
			{ProviderID: "provider:ops", Version: "0.9.0"},
		},
	}))

	snapshots := s.ProviderSessionSnapshots()
	require.Len(t, snapshots, 2)
	players := findSnapshot(t, snapshots, "provider:players")
	assert.Equal(t, firstSeen, players.FirstSeenUnix, "FirstSeenUnix 必须跨注册继承")
	assert.Equal(t, "1.1.0", players.Version, "当次 Version 反映最新注册")
	assert.Equal(t, "1.2.0", players.VersionHWM, "VersionHWM 走高不回退")

	// Register again at 1.3.0: the HWM moves up, FirstSeen stays unchanged
	require.NoError(t, s.UpsertAgent(&registry.AgentSession{
		AgentID: "agent-1",
		GameID:  "demo",
		Env:     "prod",
		Providers: []registry.ProviderSession{
			{ProviderID: "provider:players", Version: "1.3.0"},
		},
	}))
	players = findSnapshot(t, s.ProviderSessionSnapshots(), "provider:players")
	assert.Equal(t, firstSeen, players.FirstSeenUnix)
	assert.Equal(t, "1.3.0", players.VersionHWM)
}

// #27②: if the wire side explicitly carries an earlier FirstSeenUnix (future
// SDKs reporting the real first-seen time), the earlier value wins;
// unparseable versions (unknown/garbage) are never eligible for the HWM, and
// when all are unparseable it stays empty (the display layer falls back to
// Version).
func TestProviderSessionHistory_EarlierFirstSeenWinsAndUnparseableNeverHWM(t *testing.T) {
	s := registry.NewStore()
	early := time.Now().Add(-24 * time.Hour).Unix()
	require.NoError(t, s.UpsertAgent(&registry.AgentSession{
		AgentID: "agent-1",
		GameID:  "demo",
		Env:     "prod",
		Providers: []registry.ProviderSession{{
			ProviderID:    "provider:players",
			Version:       "unknown",
			FirstSeenUnix: early,
		}},
	}))

	snap := findSnapshot(t, s.ProviderSessionSnapshots(), "provider:players")
	assert.Equal(t, early, snap.FirstSeenUnix, "显式更早的首见时间优先于服务端打点")
	assert.Empty(t, snap.VersionHWM, "不可解析版本不进高水位")
	assert.Equal(t, "unknown", snap.Version)
}
