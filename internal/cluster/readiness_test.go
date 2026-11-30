package cluster

import (
	"errors"
	"testing"
	"time"
)

// TestReadiness_HealthyJoined: register success + renew success + interconnect listener bound = ready.
func TestReadiness_HealthyJoined(t *testing.T) {
	r := NewReadiness(5*time.Second, 15*time.Second)
	r.SetJoined(true)
	r.SetInterconnect(true, nil)
	r.RenewOK()

	snap := r.Snapshot()
	if !snap.Joined || !snap.LeaseHealthy || !snap.InterconnectUp || !snap.Healthy {
		t.Fatalf("expected fully healthy, got %+v", snap)
	}
	if snap.Degraded != "" || snap.LeaseErr != "" || snap.InterconnectErr != "" {
		t.Fatalf("healthy snapshot must have no errors, got %+v", snap)
	}
}

// TestReadiness_LeaseWindow lease window: failures x heartbeat < TTL stays healthy
// (single blip does not drain traffic); reaching TTL marks the lease unavailable.
func TestReadiness_LeaseWindow(t *testing.T) {
	r := NewReadiness(5*time.Second, 15*time.Second)
	r.SetJoined(true)
	r.SetInterconnect(true, nil)

	// 2 failures (10s < 15s): still healthy (tolerates a single blip).
	r.RenewFail(errors.New("conn refused"))
	r.RenewFail(errors.New("conn refused"))
	if !r.Snapshot().LeaseHealthy {
		t.Fatal("2 consecutive failures must stay lease-healthy (10s < 15s window)")
	}

	// 3rd failure (15s >= 15s): lease marked unavailable.
	r.RenewFail(errors.New("conn refused"))
	snap := r.Snapshot()
	if snap.LeaseHealthy {
		t.Fatal("3 consecutive failures must mark lease unhealthy (window reached)")
	}
	if snap.Healthy {
		t.Fatal("unhealthy lease must make overall not healthy")
	}
	if snap.LeaseErr == "" {
		t.Fatal("lease error must be recorded")
	}

	// Recovery: renew success resets the counter.
	r.RenewOK()
	if !r.Snapshot().LeaseHealthy {
		t.Fatal("renew success must restore lease health")
	}
}

// TestReadiness_DegradeAndInterconnect startup degradation and interconnect failure are each observable.
func TestReadiness_DegradeAndInterconnect(t *testing.T) {
	r := NewReadiness(5*time.Second, 15*time.Second)

	// Startup coordination store unavailable: not joined + degrade reason.
	r.SetJoined(false)
	r.RecordDegrade("register: connection refused")
	snap := r.Snapshot()
	if snap.Joined || snap.Degraded == "" || snap.Healthy {
		t.Fatalf("degraded snapshot wrong: %+v", snap)
	}

	// Joined but interconnect listener failed: the half-joined state is not ready.
	r2 := NewReadiness(5*time.Second, 15*time.Second)
	r2.SetJoined(true)
	r2.RenewOK()
	r2.SetInterconnect(false, errors.New("address in use"))
	snap2 := r2.Snapshot()
	if !snap2.Joined || snap2.InterconnectUp || snap2.Healthy {
		t.Fatalf("interconnect-down snapshot wrong: %+v", snap2)
	}
	if snap2.InterconnectErr == "" {
		t.Fatal("interconnect error must be recorded")
	}
}

// TestReadiness_NilSafe nil readiness surface methods are always safe (snapshot is zero value).
func TestReadiness_NilSafe(t *testing.T) {
	var r *Readiness
	r.SetJoined(true)
	r.RecordDegrade("x")
	r.RenewOK()
	r.RenewFail(errors.New("x"))
	r.SetInterconnect(false, nil)
	snap := r.Snapshot()
	if snap.Healthy || snap.Joined || snap.LeaseHealthy || snap.InterconnectUp {
		t.Fatalf("nil snapshot must be zero, got %+v", snap)
	}
}
