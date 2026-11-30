package cluster

import (
	"sync"
	"time"
)

// Readiness records the runtime state of the cluster readiness surface (coordinator
// membership/lease, interconnect listener) for ARCH-004 (cluster readiness and failure
// degradation semantics): when a cluster is required, an unavailable coordinator, listener
// or lease makes /readyz return 503; standalone degrade needs explicit config (reason observable).
//
// Created by cmd/server when cluster.enabled; shared with Lifecycle (join result,
// renewal success/failure, interconnect binding) and /readyz; concurrency-safe
// (the renewal loop and probe reads do not race).
type Readiness struct {
	heartbeat time.Duration
	leaseTTL  time.Duration

	mu sync.RWMutex
	// joined: whether member registration completed (coordinator usable + registration succeeded).
	joined bool
	// degrade: reason for startup degradation when coordinator/registration is unavailable (empty = not degraded).
	// Set only when allowStandaloneDegrade is explicitly configured (degradation is an accepted mode).
	degrade string
	// consecFail: number of consecutive renewal failures (0 = last renewal succeeded or no attempt yet).
	consecFail int
	lastErr    string
	// interconnectUp: whether the interconnect listener bound successfully (failure = interconnect unavailable).
	interconnectUp  bool
	interconnectErr string
}

// NewReadiness builds the readiness surface. heartbeat/leaseTTL define the lease health window
// (consecutive failures * heartbeat >= lease TTL means the lease is unavailable).
func NewReadiness(heartbeat, leaseTTL time.Duration) *Readiness {
	return &Readiness{heartbeat: heartbeat, leaseTTL: leaseTTL}
}

// SetJoined records the member registration result (coordinator usable + self-registration succeeded).
func (r *Readiness) SetJoined(joined bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.joined = joined
	r.mu.Unlock()
}

// RecordDegrade records the reason for startup degradation to standalone (coordinator/registration unavailable).
// The degradation decision itself comes from the caller via explicit config; this only records the observable fact.
func (r *Readiness) RecordDegrade(reason string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.degrade = reason
	r.mu.Unlock()
}

// RenewOK records a successful renewal (resets the consecutive failure count).
func (r *Readiness) RenewOK() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.consecFail = 0
	r.lastErr = ""
	r.mu.Unlock()
}

// RenewFail records a failed renewal (increments consecutive failures).
func (r *Readiness) RenewFail(err error) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.consecFail++
	if err != nil {
		r.lastErr = err.Error()
	}
	r.mu.Unlock()
}

// SetInterconnect records the interconnect listener binding result.
func (r *Readiness) SetInterconnect(up bool, err error) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.interconnectUp = up
	if err != nil {
		r.interconnectErr = err.Error()
	} else {
		r.interconnectErr = ""
	}
	r.mu.Unlock()
}

// ReadinessSnapshot is a consistent snapshot of the readiness surface.
type ReadinessSnapshot struct {
	// Joined: whether member registration completed (coordinator usable).
	Joined bool
	// Degraded: reason for startup degradation to standalone (empty = not degraded).
	Degraded string
	// LeaseHealthy: whether the lease is healthy (consecutive failures * heartbeat < lease TTL).
	LeaseHealthy bool
	// LeaseErr: reason for the latest renewal failure (empty when LeaseHealthy).
	LeaseErr string
	// InterconnectUp: whether the interconnect listener bound successfully.
	InterconnectUp bool
	// InterconnectErr: reason for interconnect listener binding failure (empty on success).
	InterconnectErr string
	// Healthy: whether the cluster readiness surface is healthy (registration + lease + interconnect all OK).
	Healthy bool
}

// Snapshot returns the current readiness snapshot.
func (r *Readiness) Snapshot() ReadinessSnapshot {
	if r == nil {
		// nil readiness surface (not created): not treated as a cluster requirement; caller decides by config.
		return ReadinessSnapshot{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	leaseHealthy := r.consecFail == 0 ||
		time.Duration(r.consecFail)*r.heartbeat < r.leaseTTL
	return ReadinessSnapshot{
		Joined:          r.joined,
		Degraded:        r.degrade,
		LeaseHealthy:    leaseHealthy,
		LeaseErr:        r.lastErr,
		InterconnectUp:  r.interconnectUp,
		InterconnectErr: r.interconnectErr,
		Healthy:         r.joined && leaseHealthy && r.interconnectUp,
	}
}
