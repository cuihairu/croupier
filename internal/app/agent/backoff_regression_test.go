package agent

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/core/backoff"
)

// Backoff knob regression (the original newReconnectBackOff/newSyncBackOff
// assertions moved to the core/backoff and core/register default tiers as
// part of the K2 uplift): only assert that the core/backoff public
// constructors still produce the sidecar's historical parameters, guarding
// against default-tier drift after the uplift.

func TestCoreBackoffMatchesLegacyAgentKnobs(t *testing.T) {
	d := backoff.Exponential(5*time.Second, 60*time.Second, 1.5)
	require.Equal(t, 5*time.Second, d.InitialInterval)
	require.Equal(t, 1.5, d.Multiplier)
	require.Equal(t, 60*time.Second, d.MaxInterval)
	require.Equal(t, 0.5, d.RandomizationFactor)

	s := backoff.Exponential(200*time.Millisecond, 2*time.Second, 0)
	require.Equal(t, 200*time.Millisecond, s.InitialInterval)
	require.Equal(t, 2*time.Second, s.MaxInterval)
}
