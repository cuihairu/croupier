package croupier

import (
	"context"
	"testing"
	"time"
)

// The disconnect callback registered by client.Connect: when disconnectCh
// is already full, firing it again must take the default
// branch (non-blocking delivery) and must not block the caller of the
// callback.
func TestClientDisconnectCallbackNonBlockingWhenChannelFull(t *testing.T) {
	agent := startFakeAgent(t, "127.0.0.1:0", defaultAgentHandler("sess-dd"))
	c := NewClient(newTestClientConfig(agent.addr()))
	cl := c.(*client)
	if err := cl.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	tcp := cl.manager.(*TCPManager)
	tcp.mu.Lock()
	onDisconnect := tcp.onDisconnect
	tcp.mu.Unlock()
	if onDisconnect == nil {
		t.Fatal("Connect must register an onDisconnect callback")
	}

	done := make(chan struct{})
	go func() {
		onDisconnect() // First delivery fills the buffered channel
		onDisconnect() // Second delivery hits the default branch
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("callback blocked on full disconnect channel")
	}

	_ = cl.Close()
}

// tcpInvoker.connect fast path: return nil immediately when already
// connected.
func TestTCPInvokerConnectFastPathWhenConnected(t *testing.T) {
	inv := &tcpInvoker{}
	inv.connected = true
	if err := inv.connect(context.Background()); err != nil {
		t.Fatalf("connect fast path = %v, want nil", err)
	}
}
