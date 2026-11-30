// Regression test: OpsServer.Stop once took the managedProcess write lock
// (mu.Lock) but released it with a read unlock (mu.RUnlock); with processes
// non-empty the Go runtime fatals "sync: RUnlock of unlocked RWMutex",
// crashing the whole agent process — the production path Start() registering
// an AutoRestart process then Close()→Stop() triggers it, so this loop body had never been exercised by a test before.
package agent

import (
	"testing"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpsServerStopUnlocksWriteLock_K(t *testing.T) {
	s := NewOpsServer(nil, "agent-k-stop", "1.0.0", nil)

	// Seed a minimal managed process directly (nil cmd + closed stopCh):
	// stopProcess takes the "already closed" and nil-cmd early returns; the focus is lock pairing and the state flip.
	p := &managedProcess{
		name:   "sleeper",
		state:  opsv1.ProcessState_PROCESS_STATE_RUNNING,
		stopCh: make(chan struct{}),
	}
	s.processes[p.name] = p

	// Before the fix this call fataled the whole test process (RUnlock of unlocked RWMutex).
	s.Stop()

	assert.Equal(t, opsv1.ProcessState_PROCESS_STATE_STOPPED, p.state, "process state must flip to STOPPED")

	// The lock is really released: it can be taken again (if Stop leaked the write lock, this would deadlock and time out).
	p.mu.Lock()
	p.mu.Unlock() //nolint:staticcheck // the empty critical section is the assertion itself: if Stop leaked the write lock, this deadlocks and times out

	// Idempotence: Stop does not clear the map; a second call on the already-stopped
	// process (stopCh closed, nil cmd) takes the early returns again, no fatal and no panic.
	require.NotPanics(t, s.Stop)
}
