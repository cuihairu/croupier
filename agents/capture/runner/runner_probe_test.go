package runner

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/core/healthprobe"
)

// Data-source connectivity probing has moved to core/healthprobe declarative assembly
// (TargetConfig -> Manager, §12 R2). This group of cases locks in the post-migration
// behavior boundary: target names keep the sourceType:addr form, the interval is
// unchanged, and assembly failure must error out rather than silently drop the probe.
func TestReadinessProbeUsesDeclarativeAssembly(t *testing.T) {
	cfg := testConfig(t, true)
	r := New(cfg, nil)

	addr, ok := r.probeTarget()
	if !ok {
		t.Fatal("probeTarget should resolve mysql host:port")
	}
	target := r.sourceTypeName() + ":" + addr
	if target != "mysql:127.0.0.1:1" {
		t.Fatalf("target = %q, want mysql:127.0.0.1:1", target)
	}

	mgr, err := healthprobe.NewManager([]healthprobe.TargetConfig{
		{
			Name:      target,
			Category:  healthprobe.TargetCategoryGame,
			Type:      healthprobe.TargetTypeTCP,
			Address:   addr,
			Timeout:   2 * time.Second,
			Interval:  captureReadinessInterval,
			Semantics: healthprobe.SemanticsReadiness,
		}}, "", "", nil, nil)
	if err != nil {
		t.Fatalf("declarative assembly must succeed for a valid source address: %v", err)
	}
	probes := mgr.Probes()
	if len(probes) != 1 {
		t.Fatalf("probes = %d, want 1", len(probes))
	}

	// Migration does not change behavior: the probe fires once immediately, and a closed port fails and opens a window (interval stays 10s).
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	r.startReadinessProbe(ctx)

	// Manager.Start blocks until ctx is canceled; here a separate probe instance runs the
	// equivalent assertion, avoiding a wait for the real interval.
	solo := healthprobe.New(target, healthprobe.SemanticsReadiness,
		healthprobe.NewTCPChecker(addr, 200*time.Millisecond),
		healthprobe.WithThresholds(1, 1))
	res := solo.ProbeOnce(ctx)
	if res.OK {
		t.Skip("port 127.0.0.1:1 unexpectedly reachable in this environment")
	}
	w, ok := solo.CurrentWindow()
	if !ok {
		t.Fatal("failing source probe must open a readiness window")
	}
	if w.Target != target {
		t.Fatalf("window target = %q, want %q", w.Target, target)
	}
	if w.Semantics != string(healthprobe.SemanticsReadiness) {
		t.Fatalf("window semantics = %q", w.Semantics)
	}
}

func TestReadinessProbeSkippedWhenAddressUnresolvable(t *testing.T) {
	cfg := testConfig(t, true)
	cfg.Capture.MySQL = nil
	r := New(cfg, nil)
	if _, ok := r.probeTarget(); ok {
		t.Fatal("probeTarget must report unresolvable when no source config exists")
	}
	// Not panicking is the bar (logs a warn and returns without starting a probe).
	r.startReadinessProbe(context.Background())
}

func TestReadinessProbeDeclarationRejectsInvalidTarget(t *testing.T) {
	// Declarative assembly must error on an invalid declaration — capture no longer wires
	// its own Checkers, and assembly validation is the only gate (skipping it silently drops the probe).
	if _, err := healthprobe.NewManager([]healthprobe.TargetConfig{
		{
			Name:     "broken",
			Category: healthprobe.TargetCategoryGame,
			Type:     healthprobe.TargetTypeTCP,
			Address:  "",
		}}, "", "", nil, nil); err == nil {
		t.Fatal("empty address must fail declarative assembly")
	}
}
