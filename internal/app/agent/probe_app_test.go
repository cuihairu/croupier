package agent

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/core/healthprobe"
)

// WithProbeConfig assembly face (§12 R2): assemble only when the config is valid, error
// otherwise — a broken observability config that silently skips probing is more dangerous than erroring.
// newProbeTestApp builds an App with an upstream (upstream is only an assembly dependency, no dialing).
func newProbeTestApp(t *testing.T) *App {
	t.Helper()
	return New("127.0.0.1:1", "agent-probe-test")
}

func TestWithProbeConfigAssembles(t *testing.T) {
	app := newProbeTestApp(t)

	require.NoError(t, app.WithProbeConfig(&ProbeConfig{Targets: []healthprobe.TargetConfig{
		{Name: "down", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: deadTCPTarget, FailThreshold: 1},
	}}))
	pm := app.ProbeManager()
	require.NotNil(t, pm)
	assert.Len(t, pm.Probes(), 1)

	// Stats fold into the metrics batch face (healthy-state aggregation face, §13.1).
	pm.ProbeManagerOnce(context.Background())
	stats := pm.DrainProbeStats()
	require.Len(t, stats, 1)
	assert.EqualValues(t, 1, stats[0].Failed)
}

func TestWithProbeConfigRejectsInvalid(t *testing.T) {
	app := newProbeTestApp(t)

	err := app.WithProbeConfig(&ProbeConfig{Targets: []healthprobe.TargetConfig{
		{Name: "no-address", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP},
	}})
	require.Error(t, err)
	assert.Nil(t, app.ProbeManager(), "invalid config must not leave a half-assembled probe face")

	// Duplicate target names would cross-wire upstream routing and must be rejected.
	err = app.WithProbeConfig(&ProbeConfig{Targets: []healthprobe.TargetConfig{
		{Name: "dup", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: deadTCPTarget},
		{Name: "dup", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: deadTCPTarget},
	}})
	require.Error(t, err)
	assert.Nil(t, app.ProbeManager())
}

func TestWithProbeConfigNilIsNoop(t *testing.T) {
	app := newProbeTestApp(t)
	// No probe: section = no probe face (R4 contract unchanged: a nil config still does not assemble).
	require.NoError(t, app.WithProbeConfig(nil))
	assert.Nil(t, app.ProbeManager())
	// A probe: section with empty targets = a valid declaration (empty static + dynamic add/remove; assembled since R4).
	require.NoError(t, app.WithProbeConfig(&ProbeConfig{}))
	assert.NotNil(t, app.ProbeManager())
	assert.Empty(t, app.ProbeManager().DynamicTargets())

	// The start path does not panic when probing is not configured.
	app.startProbes(context.Background())

	var nilApp *App
	assert.Nil(t, nilApp.ProbeManager())
	require.NoError(t, nilApp.WithProbeConfig(&ProbeConfig{}))
	nilApp.startProbes(context.Background())
}

func TestWithProbeConfigWithoutUpstream(t *testing.T) {
	app := &App{}
	assert.Error(t, app.WithProbeConfig(&ProbeConfig{Targets: []healthprobe.TargetConfig{
		{Name: "t", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: deadTCPTarget},
	}}))
}

func TestStartProbesStopsOnCancel(t *testing.T) {
	app := newProbeTestApp(t)
	require.NoError(t, app.WithProbeConfig(&ProbeConfig{Targets: []healthprobe.TargetConfig{
		{
			Name: "up", Category: healthprobe.TargetCategoryThirdParty, Type: healthprobe.TargetTypeHTTP,
			URL: "http://127.0.0.1:1/healthz", Interval: 10 * time.Millisecond,
		},
	}}))

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		app.startProbes(ctx)
		// startProbes itself returns immediately (it spawns a goroutine internally); wait briefly
		// to confirm the probe goroutine also exits with ctx: after the context is cancelled, no new stats windows are produced.
		time.Sleep(60 * time.Millisecond)
		cancel()
		time.Sleep(30 * time.Millisecond)
		stats := app.ProbeManager().DrainProbeStats()
		first := len(stats)
		time.Sleep(40 * time.Millisecond)
		assert.Len(t, app.ProbeManager().DrainProbeStats(), 0, "probes must stop on cancel")
		assert.GreaterOrEqual(t, first, 1)
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("probe start/stop did not settle")
	}
}
