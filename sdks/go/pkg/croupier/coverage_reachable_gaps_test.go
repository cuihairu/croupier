package croupier

import (
	"context"
	"testing"
	"time"
)

// Covers the double-check in tcpInvoker.connect's slow path after acquiring the write lock:
// not connected at snapshot read time, and another holder finished connecting while waiting for the write lock -> return success directly.
func TestTCPInvoker_Connect_DoubleCheckAfterWriteLock(t *testing.T) {
	i := newTCPInvoker(&InvokerConfig{
		Address:  "127.0.0.1:19090",
		Insecure: true,
	}).(*tcpInvoker)

	ready := make(chan struct{})
	done := make(chan error, 1)

	// Lock holder: grab the write lock first so connect blocks in the slow path, then mark connected and release.
	go func() {
		i.mu.Lock()
		close(ready)
		time.Sleep(50 * time.Millisecond)
		i.connected = true
		i.mu.Unlock()
	}()

	<-ready
	go func() { done <- i.connect(context.Background()) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("connect should succeed via double-check, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("connect did not return")
	}

	i.mu.Lock()
	connected := i.connected
	i.mu.Unlock()
	if !connected {
		t.Fatal("connected flag must stay true")
	}
}
