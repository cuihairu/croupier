// Copyright 2025 Croupier Authors
// Licensed under the Apache License, Version 2.0

package croupier

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	sdkv1 "github.com/cuihairu/croupier/sdks/go/pkg/pb/croupier/sdk/v1"
	"google.golang.org/protobuf/proto"

	"github.com/cuihairu/croupier/sdks/go/pkg/croupier/protocol"
)

// Drain request: sets the state, immediately acks empty, idempotent; new
// Invoke calls are rejected while draining.
func TestDrainHandler_AcksIdempotentAndRejectsInvoke(t *testing.T) {
	handler := newTestRPCHandler(t)
	handler.manager.handlers["test.fn"] = func(ctx context.Context, payload []byte) ([]byte, error) {
		return []byte(`{}`), nil
	}

	// Pin the in-flight counter: handleDrain starts drainAndRecover in the
	// background and clears draining asynchronously — without pinning, the
	// assertions race with the recovery goroutine's scheduling.
	handler.manager.inflightCalls.Add(1)
	releaseInflight := func() {
		handler.manager.inflightCalls.Add(-1)
		deadline := time.Now().Add(2 * time.Second)
		for handler.manager.draining.Load() && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
	}
	defer releaseInflight()

	drainReq, _ := proto.Marshal(&sdkv1.ProviderDrainRequest{SessionId: "s-1", Reason: "rolling-restart", RetryAfterMs: 1000})
	respBody, err := handler.handleDrain(context.Background(), protocol.MsgProviderDrainRequest, 1, drainReq)
	if err != nil {
		t.Fatalf("handleDrain: %v", err)
	}
	if err := proto.Unmarshal(respBody, &sdkv1.ProviderDrainResponse{}); err != nil {
		t.Fatalf("response must be ProviderDrainResponse: %v", err)
	}
	if !handler.manager.draining.Load() {
		t.Fatal("draining must be set after first drain request")
	}

	// Idempotent: a repeated drain must not re-trigger recovery
	if _, err := handler.handleDrain(context.Background(), protocol.MsgProviderDrainRequest, 2, drainReq); err != nil {
		t.Fatalf("idempotent drain: %v", err)
	}

	// New Invoke calls are rejected during drain: the payload carries the
	// provider is draining error and the handler does not run
	called := false
	handler.manager.handlers["test.fn"] = func(ctx context.Context, payload []byte) ([]byte, error) {
		called = true
		return []byte(`{}`), nil
	}
	invokeReq, _ := proto.Marshal(&sdkv1.InvokeRequest{FunctionId: "test.fn"})
	respBody, err = handler.invoke(context.Background(), protocol.MsgInvokeRequest, 3, invokeReq)
	if err != nil {
		t.Fatalf("invoke during drain must not be transport error: %v", err)
	}
	if called {
		t.Fatal("handler must not run while draining")
	}
	resp := &sdkv1.InvokeResponse{}
	if err := proto.Unmarshal(respBody, resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if string(resp.Payload) != `{"error":"provider is draining"}` {
		t.Fatalf("unexpected draining payload: %s", resp.Payload)
	}

	// Recovery waits for in-flight to reach 0, then handleDisconnect: no
	// onDisconnect and nil Reconnect → disconnect
	if handler.manager.config.Reconnect != nil && handler.manager.config.Reconnect.Enabled {
		handler.manager.config.Reconnect.Enabled = false
	}
	releaseInflight()
	handler.manager.drainAndRecover()
	if handler.manager.draining.Load() {
		t.Fatal("draining must clear after recovery")
	}
}

// In-flight count: inflight>0 while an invoke runs; drainAndRecover waits for it to drain to zero.
func TestDrain_WaitsForInflightCalls(t *testing.T) {
	handler := newTestRPCHandler(t)
	handler.manager.config.Reconnect = nil
	handler.manager.handlers["slow.fn"] = func(ctx context.Context, payload []byte) ([]byte, error) {
		time.Sleep(200 * time.Millisecond)
		return []byte(`{}`), nil
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = handler.invoke(context.Background(), protocol.MsgInvokeRequest, 1, mustMarshal(t, &sdkv1.InvokeRequest{FunctionId: "slow.fn"}))
	}()
	time.Sleep(50 * time.Millisecond) // wait for invoke to enter the handler
	if n := handler.manager.inflightCalls.Load(); n != 1 {
		t.Fatalf("inflight = %d, want 1", n)
	}

	recovered := make(chan struct{})
	go func() {
		handler.manager.draining.Store(true)
		handler.manager.drainAndRecover()
		close(recovered)
	}()
	select {
	case <-recovered:
		t.Fatal("drainAndRecover must wait for in-flight call")
	case <-time.After(100 * time.Millisecond):
	}
	<-done
	select {
	case <-recovered:
	case <-time.After(time.Second):
		t.Fatal("drainAndRecover did not finish after in-flight completed")
	}
}

// After drain, handleDisconnect fires onDisconnect (aligning with the existing reconnect orchestration entry).
func TestDrain_FiresOnDisconnectForReconnect(t *testing.T) {
	handler := newTestRPCHandler(t)
	handler.manager.config.Reconnect = &ReconnectConfig{Enabled: true}
	var fired atomic.Bool
	handler.manager.onDisconnect = func() { fired.Store(true) }
	handler.manager.connected = true
	handler.manager.draining.Store(true)

	handler.manager.drainAndRecover()

	if !fired.Load() {
		t.Fatal("onDisconnect must fire so client.go reconnect loop takes over")
	}
}

func mustMarshal(t *testing.T, m proto.Message) []byte {
	t.Helper()
	b, err := proto.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

// Single-threaded game server compatibility mode: with InboundWorkers=1 the inbound
// business lane has just 1 worker (handlers run serially, never concurrently);
// heartbeats use the control lane and are unaffected.
func TestInboundWorkers_SerialMode(t *testing.T) {
	cfg := DefaultClientConfig()
	cfg.InboundWorkers = 1
	manager, err := NewTCPManager(*cfg, map[string]FunctionHandler{})
	if err != nil {
		t.Fatalf("NewTCPManager: %v", err)
	}
	m := manager.(*TCPManager)
	// The inbox is not created while disconnected; verify the transport config handoff chain directly
	if m.config.InboundWorkers != 1 {
		t.Fatalf("config.InboundWorkers = %d, want 1", m.config.InboundWorkers)
	}
}
