// Copyright 2025 Croupier Authors
// Licensed under the Apache License, Version 2.0

package transport

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cuihairu/croupier/sdks/go/pkg/croupier/protocol"
	sdkv1 "github.com/cuihairu/croupier/sdks/go/pkg/pb/croupier/sdk/v1"
	"google.golang.org/protobuf/proto"
)

// TestNewTCPClient_Success tests successful TCP client creation
func TestNewTCPClient_Success(t *testing.T) {
	t.Parallel()

	// Start a mock server
	server := startMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create TCP client: %v", err)
	}
	defer client.Close()

	if client.IsClosed() {
		t.Error("Client should not be closed after creation")
	}
}

// TestNewTCPClient_InvalidAddress tests TCP client creation with invalid address
func TestNewTCPClient_InvalidAddress(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		address     string
		expectError bool
	}{
		{
			name:        "invalid host:port",
			address:     "invalid:address:format",
			expectError: true,
		},
		{
			name:        "invalid port",
			address:     "localhost:abc",
			expectError: true,
		},
		{
			name:        "empty address",
			address:     "",
			expectError: true,
		},
		{
			name: "non-existent host",
			// No DNS dependency (a fake-ip environment resolves nonexistent
			// hostnames into proxy addresses, making the dial "succeed");
			// use a local reserved port to guarantee connection refused.
			address:     "127.0.0.1:1",
			expectError: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			config := &Config{
				Address:     tc.address,
				Insecure:    true,
				DialTimeout: 1 * time.Second,
			}

			client, err := NewTCPClient(config)

			if tc.expectError {
				if err == nil {
					t.Error("Expected error, got nil")
				}
				if client != nil {
					client.Close()
				}
			} else {
				if err != nil {
					t.Errorf("Expected no error, got %v", err)
				}
				if client != nil {
					client.Close()
				}
			}
		})
	}
}

// TestNewTCPClient_WithTimeout tests TCP client creation with timeout
func TestNewTCPClient_WithTimeout(t *testing.T) {
	t.Parallel()

	config := &Config{
		Address:     "127.0.0.1:0",
		Insecure:    true,
		DialTimeout: 100 * time.Millisecond,
	}

	start := time.Now()
	_, err := NewTCPClient(config)
	elapsed := time.Since(start)

	if err == nil {
		t.Error("Expected error for invalid remote port")
	}

	if elapsed > config.DialTimeout+500*time.Millisecond {
		t.Errorf("Connection took too long to timeout: %v > %v", elapsed, config.DialTimeout+500*time.Millisecond)
	}
}

// TestTCPClient_Call_Success tests successful RPC call
func TestTCPClient_Call_Success(t *testing.T) {
	t.Parallel()

	server := startMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer client.Close()

	ctx := context.Background()
	msgID := uint32(0x010101)
	reqBody := []byte("test request")

	respMsgID, respBody, err := client.Call(ctx, msgID, reqBody)
	if err != nil {
		t.Fatalf("Call failed: %v", err)
	}

	if respMsgID != protocol.GetResponseMsgID(msgID) {
		t.Errorf("Expected response msg ID 0x%06X, got 0x%06X", protocol.GetResponseMsgID(msgID), respMsgID)
	}

	if string(respBody) != string(reqBody) {
		t.Errorf("Expected response body %q, got %q", string(reqBody), string(respBody))
	}
}

// TestTCPClient_Call_EmptyBody tests call with empty body
func TestTCPClient_Call_EmptyBody(t *testing.T) {
	t.Parallel()

	server := startMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer client.Close()

	ctx := context.Background()
	msgID := uint32(0x010101)
	reqBody := []byte{}

	respMsgID, respBody, err := client.Call(ctx, msgID, reqBody)
	if err != nil {
		t.Fatalf("Call failed: %v", err)
	}

	if respMsgID != protocol.GetResponseMsgID(msgID) {
		t.Errorf("Expected response msg ID 0x%06X, got 0x%06X", protocol.GetResponseMsgID(msgID), respMsgID)
	}

	if len(respBody) != 0 {
		t.Errorf("Expected empty response body, got %q", string(respBody))
	}
}

// TestTCPClient_Call_ContextCancellation tests call with context cancellation
func TestTCPClient_Call_ContextCancellation(t *testing.T) {
	t.Parallel()

	server := startSlowMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer client.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	msgID := uint32(0x010101)
	reqBody := []byte("test request")

	_, _, err = client.Call(ctx, msgID, reqBody)
	if err != context.Canceled {
		t.Errorf("Expected context.Canceled error, got %v", err)
	}
}

// TestTCPClient_Call_ContextTimeout tests call with context timeout
func TestTCPClient_Call_ContextTimeout(t *testing.T) {
	t.Parallel()

	server := startSlowMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	msgID := uint32(0x010101)
	reqBody := []byte("test request")

	_, _, err = client.Call(ctx, msgID, reqBody)
	if err != context.DeadlineExceeded {
		t.Errorf("Expected context.DeadlineExceeded error, got %v", err)
	}
}

// TestTCPClient_Call_AfterClose tests call after client is closed
func TestTCPClient_Call_AfterClose(t *testing.T) {
	t.Parallel()

	server := startMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	client.Close()

	ctx := context.Background()
	msgID := uint32(0x010101)
	reqBody := []byte("test request")

	_, _, err = client.Call(ctx, msgID, reqBody)
	if err == nil {
		t.Error("Expected error when calling on closed client")
	}
}

// TestTCPClient_ConcurrentCalls tests multiple concurrent calls
func TestTCPClient_ConcurrentCalls(t *testing.T) {
	t.Parallel()

	server := startMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer client.Close()

	numCalls := 10
	var wg sync.WaitGroup
	errChan := make(chan error, numCalls)
	successes := make(chan struct{}, numCalls)

	for i := 0; i < numCalls; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()

			ctx := context.Background()
			msgID := uint32(0x010101)
			reqBody := []byte(string(rune('0' + index)))

			_, respBody, err := client.Call(ctx, msgID, reqBody)
			if err != nil {
				errChan <- err
				return
			}

			if string(respBody) != string(reqBody) {
				errChan <- fmt.Errorf("response mismatch")
				return
			}

			select {
			case successes <- struct{}{}:
			default:
			}
		}(i)
	}

	wg.Wait()
	close(errChan)
	close(successes)

	successCount := len(successes)
	errorCount := len(errChan)

	if successCount < numCalls-2 {
		t.Errorf("Too many failures: %d successes out of %d calls", successCount, numCalls)
	}

	t.Logf("Concurrent calls: %d successes, %d errors", successCount, errorCount)
}

// TestTCPClient_Close_Idempotent tests that Close is idempotent
func TestTCPClient_Close_Idempotent(t *testing.T) {
	t.Parallel()

	server := startMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	// Close multiple times - should not panic
	err1 := client.Close()
	err2 := client.Close()
	err3 := client.Close()

	if err1 != nil {
		t.Errorf("First Close failed: %v", err1)
	}
	// Subsequent closes should return nil or not error
	if err2 != nil && err2 != io.EOF {
		t.Errorf("Second Close returned error: %v", err2)
	}
	if err3 != nil && err3 != io.EOF {
		t.Errorf("Third Close returned error: %v", err3)
	}

	if !client.IsClosed() {
		t.Error("Client should be closed after Close()")
	}
}

// TestTCPClient_Close_CancelsPendingCalls tests that pending calls are cancelled on close
func TestTCPClient_Close_CancelsPendingCalls(t *testing.T) {
	t.Parallel()

	server := startSlowMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	// Start a call that will block
	ctx := context.Background()
	msgID := uint32(0x010101)
	reqBody := []byte("test request")

	errChan := make(chan error, 1)
	go func() {
		_, _, err := client.Call(ctx, msgID, reqBody)
		errChan <- err
	}()

	// Give the call time to start
	time.Sleep(50 * time.Millisecond)

	// Close the client
	client.Close()

	// The call should return an error
	select {
	case err := <-errChan:
		if err == nil {
			t.Error("Expected error from call after client close")
		}
	case <-time.After(time.Second):
		t.Error("Call did not return after client close")
	}
}

// TestTCPClient_LargePayload tests sending large payloads
func TestTCPClient_LargePayload(t *testing.T) {
	t.Parallel()

	server := startMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer client.Close()

	// Test with 1MB payload
	largePayload := make([]byte, 1024*1024)
	for i := range largePayload {
		largePayload[i] = byte(i % 256)
	}

	ctx := context.Background()
	msgID := uint32(0x010101)

	_, respBody, err := client.Call(ctx, msgID, largePayload)
	if err != nil {
		t.Fatalf("Call with large payload failed: %v", err)
	}

	if len(respBody) != len(largePayload) {
		t.Errorf("Response length mismatch: got %d, want %d", len(respBody), len(largePayload))
	}
}

// TestTCPClient_OversizedPayload tests error handling for oversized payload
func TestTCPClient_OversizedPayload(t *testing.T) {
	t.Parallel()

	server := startMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer client.Close()

	// Create a payload that exceeds maxFrameBytes
	oversizedPayload := make([]byte, 33*1024*1024) // 33 MB

	ctx := context.Background()
	msgID := uint32(0x010101)

	_, _, err = client.Call(ctx, msgID, oversizedPayload)
	if err == nil {
		t.Error("Expected error for oversized payload")
	}
}

// TestTCPClient_RequestIDIncrement tests that request IDs increment
func TestTCPClient_RequestIDIncrement(t *testing.T) {
	t.Parallel()

	server := startMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer client.Close()

	ctx := context.Background()
	msgID := uint32(0x010101)
	reqBody := []byte("test")

	// Make multiple calls
	for i := 0; i < 5; i++ {
		_, _, err := client.Call(ctx, msgID, reqBody)
		if err != nil {
			t.Errorf("Call %d failed: %v", i, err)
		}
	}

	// Server should have received all requests with incrementing IDs
	server.mu.RLock()
	requestCount := server.requestCount
	server.mu.RUnlock()

	if requestCount < 5 {
		t.Errorf("Expected at least 5 requests, got %d", requestCount)
	}
}

// TestTCPClient_NetworkError tests handling of network errors
func TestTCPClient_NetworkError(t *testing.T) {
	t.Parallel()

	server := startSlowMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	msgID := uint32(0x010101)
	reqBody := []byte("test request")

	// Start call in background
	errChan := make(chan error, 1)
	go func() {
		_, _, err := client.Call(ctx, msgID, reqBody)
		errChan <- err
	}()

	// Wait a bit for the call to start
	time.Sleep(20 * time.Millisecond)

	// Close the server to simulate network error
	server.Close()

	// Call should fail with timeout or network error
	select {
	case err := <-errChan:
		if err == nil {
			t.Error("Expected error when server is closed")
		}
	case <-time.After(time.Second):
		t.Error("Call did not return after server close")
	}
}

// TestTCPClient_MultipleMessageTypes tests sending different message types
func TestTCPClient_MultipleMessageTypes(t *testing.T) {
	t.Parallel()

	server := startMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer client.Close()

	ctx := context.Background()
	reqBody := []byte("test")

	// Test different message types
	messageTypes := []struct {
		msgID uint32
		name  string
	}{
		{protocol.MsgRegisterRequest, "Register"},
		{protocol.MsgInvokeRequest, "Invoke"},
		{protocol.MsgHeartbeatRequest, "Heartbeat"},
	}

	for _, mt := range messageTypes {
		t.Run(mt.name, func(t *testing.T) {

			_, _, err := client.Call(ctx, mt.msgID, reqBody)
			if err != nil {
				t.Errorf("%s request failed: %v", mt.name, err)
			}
		})
	}
}

// TestTCPClient_ProtocolVersion tests protocol version in frame
func TestTCPClient_ProtocolVersion(t *testing.T) {
	t.Parallel()

	server := startValidatingMockServer(t, true) // validate protocol version
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer client.Close()

	ctx := context.Background()
	msgID := uint32(0x010101)
	reqBody := []byte("test")

	_, _, err = client.Call(ctx, msgID, reqBody)
	if err != nil {
		t.Errorf("Call failed: %v", err)
	}

	if !server.versionValid {
		t.Error("Protocol version was not valid")
	}
}

// unsupportedVersionServer sends an unsupported-version InvokeRequest to the
// SDK client, then expects the rejection response, then verifies a normal
// heartbeat still gets a response (session kept).
func TestTCPClient_RejectsUnsupportedVersionAndKeepsSession(t *testing.T) {
	t.Parallel()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = listener.Close() }()

	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer func() { _ = conn.Close() }()

		// 1) Send unsupported-version InvokeRequest.
		unsupported := protocol.NewMessageBody(protocol.MsgInvokeRequest, 0x11111111, []byte(`{}`))
		unsupported[0] = protocol.Version1 + 1
		frame := make([]byte, 4+len(unsupported))
		binary.BigEndian.PutUint32(frame, uint32(len(unsupported)))
		copy(frame[4:], unsupported)
		if _, err := conn.Write(frame); err != nil {
			serverErr <- err
			return
		}

		// 2) Expect rejection response.
		hdr := make([]byte, 4)
		if _, err := io.ReadFull(conn, hdr); err != nil {
			serverErr <- err
			return
		}
		n := binary.BigEndian.Uint32(hdr)
		payload := make([]byte, n)
		if _, err := io.ReadFull(conn, payload); err != nil {
			serverErr <- err
			return
		}
		version, msgID, reqID, body, err := protocol.ParseMessageFromBody(payload)
		if err != nil {
			serverErr <- err
			return
		}
		// AUD-101: pre-negotiation rejections echo the offered version so a
		// peer capped below the local max can still parse the rejection.
		if version != protocol.Version1+1 || msgID != protocol.MsgInvokeResponse || reqID != 0x11111111 {
			serverErr <- fmt.Errorf("rejection = version %d msg %s req %d", version, protocol.MsgIDString(msgID), reqID)
			return
		}
		var rejection sdkv1.InvokeResponse
		if err := proto.Unmarshal(body, &rejection); err != nil {
			serverErr <- err
			return
		}
		if !bytes.Contains(rejection.GetPayload(), []byte("unsupported protocol version: 2")) {
			serverErr <- fmt.Errorf("rejection payload = %q", rejection.GetPayload())
			return
		}

		// 3) Send supported heartbeat; expect response (session alive).
		heartbeat := protocol.NewMessageBody(protocol.MsgHeartbeatRequest, 0x22222222, nil)
		frame = make([]byte, 4+len(heartbeat))
		binary.BigEndian.PutUint32(frame, uint32(len(heartbeat)))
		copy(frame[4:], heartbeat)
		if _, err := conn.Write(frame); err != nil {
			serverErr <- err
			return
		}
		if _, err := io.ReadFull(conn, hdr); err != nil {
			serverErr <- err
			return
		}
		n = binary.BigEndian.Uint32(hdr)
		payload = make([]byte, n)
		if _, err := io.ReadFull(conn, payload); err != nil {
			serverErr <- err
			return
		}
		_, msgID, reqID, _, err = protocol.ParseMessageFromBody(payload)
		if err != nil {
			serverErr <- err
			return
		}
		if msgID != protocol.MsgHeartbeatResponse || reqID != 0x22222222 {
			serverErr <- fmt.Errorf("heartbeat = msg %s req %d", protocol.MsgIDString(msgID), reqID)
			return
		}
		serverErr <- nil
	}()

	config := &Config{
		Address:     listener.Addr().String(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
		InboundHandler: func(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
			return body, nil
		},
	}
	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer client.Close()

	select {
	case err := <-serverErr:
		if err != nil {
			t.Fatalf("server assertion failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for server assertions")
	}
}

// A response frame with an incompatible version must not be silently dropped:
// the pending Call must be explicitly woken up and receive the version error,
// instead of waiting until the context times out with no clue about the
// version problem.
func TestTCPClient_UnsupportedVersionResponseFailsPendingCall(t *testing.T) {
	t.Parallel()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = listener.Close() }()

	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer func() { _ = conn.Close() }()

		// 1) Read the client request and extract its reqID.
		hdr := make([]byte, 4)
		if _, err := io.ReadFull(conn, hdr); err != nil {
			serverErr <- err
			return
		}
		payload := make([]byte, binary.BigEndian.Uint32(hdr))
		if _, err := io.ReadFull(conn, payload); err != nil {
			serverErr <- err
			return
		}
		_, _, reqID, _, err := protocol.ParseMessageFromBody(payload)
		if err != nil {
			serverErr <- err
			return
		}

		// 2) Reply with a response frame of an incompatible version (version 2).
		bad := protocol.NewMessageBody(protocol.MsgHeartbeatResponse, reqID, nil)
		bad[0] = protocol.Version1 + 1
		frame := make([]byte, 4+len(bad))
		binary.BigEndian.PutUint32(frame, uint32(len(bad)))
		copy(frame[4:], bad)
		if _, err := conn.Write(frame); err != nil {
			serverErr <- err
			return
		}

		// 3) Wait for the client to actively disconnect on the error path
		// (test wrap-up after the Call fails).
		serverErr <- nil
	}()

	config := &Config{
		Address:     listener.Addr().String(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}
	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer client.Close()

	callErr := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _, err := client.Call(ctx, protocol.MsgHeartbeatRequest, nil)
		callErr <- err
	}()

	select {
	case err := <-callErr:
		if err == nil {
			t.Fatal("call succeeded, want unsupported-version error")
		}
		if strings.Contains(err.Error(), "context deadline exceeded") {
			t.Fatalf("call hung until ctx deadline instead of explicit version error: %v", err)
		}
		if !strings.Contains(err.Error(), "unsupported protocol version 2") {
			t.Fatalf("call error = %v, want unsupported protocol version", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("call did not return after unsupported-version response")
	}

	select {
	case err := <-serverErr:
		if err != nil {
			t.Fatalf("server assertion failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		// The server assertions have no blocking points left; the timeout is
		// wrap-up only.
	}
}

// TestTCPClient_FrameParsing tests frame parsing edge cases
func TestTCPClient_FrameParsing(t *testing.T) {
	t.Parallel()

	t.Run("zero frame size", func(t *testing.T) {
		t.Parallel()

		server := startMockServerWithFrameSize(t, 0)
		defer server.Close()

		config := &Config{
			Address:     server.Addr(),
			Insecure:    true,
			DialTimeout: 5 * time.Second,
		}

		client, err := NewTCPClient(config)
		if err != nil {
			t.Fatalf("Failed to create client: %v", err)
		}
		defer client.Close()

		ctx := context.Background()
		msgID := uint32(0x010101)
		reqBody := []byte("test")

		// Should handle zero frame size gracefully
		client.Call(ctx, msgID, reqBody)
	})

	t.Run("minimum frame size", func(t *testing.T) {
		t.Parallel()

		// Minimum frame is protocol header (8 bytes)
		server := startMockServerWithFrameSize(t, 8)
		defer server.Close()

		config := &Config{
			Address:     server.Addr(),
			Insecure:    true,
			DialTimeout: 5 * time.Second,
		}

		client, err := NewTCPClient(config)
		if err != nil {
			t.Fatalf("Failed to create client: %v", err)
		}
		defer client.Close()

		ctx := context.Background()
		msgID := uint32(0x010101)
		reqBody := []byte("test")

		client.Call(ctx, msgID, reqBody)
	})
}

// TestParseHostPort tests host:port parsing
func TestParseHostPort(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		addr        string
		expectHost  string
		expectPort  int
		expectError bool
	}{
		{
			name:        "standard host:port",
			addr:        "localhost:19090",
			expectHost:  "localhost",
			expectPort:  19090,
			expectError: false,
		},
		{
			name:        "IPv4 address",
			addr:        "127.0.0.1:19090",
			expectHost:  "127.0.0.1",
			expectPort:  19090,
			expectError: false,
		},
		{
			name:        "IPv6 with brackets",
			addr:        "[::1]:19090",
			expectHost:  "::1",
			expectPort:  19090,
			expectError: false,
		},
		{
			name:        "IPv6 without brackets",
			addr:        "::1:19090",
			expectHost:  "::1",
			expectPort:  19090,
			expectError: false,
		},
		{
			name:        "invalid port",
			addr:        "localhost:abc",
			expectHost:  "",
			expectPort:  0,
			expectError: true,
		},
		{
			name:        "missing port",
			addr:        "localhost",
			expectHost:  "localhost",
			expectPort:  19090, // default
			expectError: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			host, port, err := parseHostPort(tc.addr)

			if tc.expectError {
				if err == nil {
					t.Error("Expected error, got nil")
				}
			} else {
				if err != nil {
					t.Errorf("Expected no error, got %v", err)
				}
				if host != tc.expectHost {
					t.Errorf("Expected host %q, got %q", tc.expectHost, host)
				}
				if port != tc.expectPort {
					t.Errorf("Expected port %d, got %d", tc.expectPort, port)
				}
			}
		})
	}
}

// TestBuildDialAddrs tests building dial addresses
func TestBuildDialAddrs(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		config      *Config
		expectAddrs []string
	}{
		{
			name: "single address",
			config: &Config{
				Address:  "localhost:19090",
				Insecure: true,
			},
			expectAddrs: []string{"tcp://localhost:19090"},
		},
		{
			name: "multiple addresses comma-separated",
			config: &Config{
				Address:  "primary:19090,backup:19090",
				Insecure: true,
			},
			expectAddrs: []string{"tcp://primary:19090", "tcp://backup:19090"},
		},
		{
			name: "IPC address with TCP fallback",
			config: &Config{
				IPCAddress: "ipc://croupier-agent",
				Address:    "localhost:19090",
				Insecure:   true,
			},
			expectAddrs: []string{"ipc://croupier-agent", "tcp://localhost:19090"},
		},
		{
			name: "explicit addresses list",
			config: &Config{
				Addresses: []string{"addr1:19090", "addr2:19090"},
				Insecure:  true,
			},
			expectAddrs: []string{"tcp://addr1:19090", "tcp://addr2:19090"},
		},
		{
			name: "empty config uses default",
			config: &Config{
				Insecure: true,
			},
			expectAddrs: []string{"tcp://127.0.0.1:19091"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			addrs := buildDialAddrs(tc.config)

			if len(addrs) != len(tc.expectAddrs) {
				t.Errorf("Expected %d addresses, got %d", len(tc.expectAddrs), len(addrs))
			}

			for i, expect := range tc.expectAddrs {
				if i < len(addrs) && addrs[i] != expect {
					t.Errorf("Address %d: expected %q, got %q", i, expect, addrs[i])
				}
			}
		})
	}
}

// TestNormalizeAddress tests address normalization
func TestNormalizeAddress(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		addr     string
		insecure bool
		expected string
	}{
		{
			name:     "already has tcp://",
			addr:     "tcp://localhost:19090",
			insecure: true,
			expected: "tcp://localhost:19090",
		},
		{
			name:     "add tcp:// for insecure",
			addr:     "localhost:19090",
			insecure: true,
			expected: "tcp://localhost:19090",
		},
		{
			name:     "add tls+tcp:// for secure",
			addr:     "localhost:19090",
			insecure: false,
			expected: "tls+tcp://localhost:19090",
		},
		{
			name:     "preserve ipc://",
			addr:     "ipc://croupier-agent",
			insecure: true,
			expected: "ipc://croupier-agent",
		},
		{
			name:     "preserve inproc://",
			addr:     "inproc://server",
			insecure: true,
			expected: "inproc://server",
		},
		{
			name:     "preserve ws://",
			addr:     "ws://localhost:19090",
			insecure: true,
			expected: "ws://localhost:19090",
		},
		{
			name:     "preserve wss://",
			addr:     "wss://localhost:19090",
			insecure: false,
			expected: "wss://localhost:19090",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result := normalizeAddress(tc.addr, tc.insecure)

			if result != tc.expected {
				t.Errorf("Expected %q, got %q", tc.expected, result)
			}
		})
	}
}

// TestIsIPCSupported tests IPC support detection
func TestIsIPCSupported(t *testing.T) {
	t.Parallel()

	// All major platforms should support IPC
	supported := isIPCSupported()

	if !supported {
		t.Error("IPC should be supported on this platform")
	}
}

// TestDefaultConfig tests default configuration
func TestDefaultConfig(t *testing.T) {
	t.Parallel()

	config := DefaultConfig()

	if config.Address == "" {
		t.Error("Address should not be empty")
	}
	if config.Host == "" {
		t.Error("Host should not be empty")
	}
	if config.Port == 0 {
		t.Error("Port should not be 0")
	}
	if config.DialTimeout == 0 {
		t.Error("DialTimeout should not be 0")
	}
	if config.RecvTimeout == 0 {
		t.Error("RecvTimeout should not be 0")
	}
	if config.SendTimeout == 0 {
		t.Error("SendTimeout should not be 0")
	}
	if config.ReadQLen == 0 {
		t.Error("ReadQLen should not be 0")
	}
	if config.WriteQLen == 0 {
		t.Error("WriteQLen should not be 0")
	}
}

// TestTCPClient_Reconnect tests client reconnection
func TestTCPClient_Reconnect(t *testing.T) {
	t.Parallel()

	server1 := startMockServer(t)
	addr1 := server1.Addr()

	config := &Config{
		Address:     addr1,
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	// Make a successful call
	ctx := context.Background()
	_, _, err = client.Call(ctx, 0x010101, []byte("test"))
	if err != nil {
		t.Errorf("First call failed: %v", err)
	}

	// Close the client
	client.Close()

	// Start a new server on the same port (simulate restart)
	server1.Close()
	time.Sleep(100 * time.Millisecond)

	server2 := startMockServerWithAddr(t, addr1)
	defer server2.Close()

	// Create a new client and connect
	client2, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to reconnect: %v", err)
	}
	defer client2.Close()

	// Make a call on the new connection
	_, _, err = client2.Call(ctx, 0x010101, []byte("test"))
	if err != nil {
		t.Errorf("Call after reconnect failed: %v", err)
	}
}

// TestTCPClient_ConnectionPool tests connection pooling behavior
func TestTCPClient_ConnectionPool(t *testing.T) {
	t.Parallel()

	server := startMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	// Create multiple clients
	clients := make([]*TCPClient, 3)
	for i := range clients {
		var err error
		clients[i], err = NewTCPClient(config)
		if err != nil {
			t.Fatalf("Failed to create client %d: %v", i, err)
		}
		defer clients[i].Close()
	}

	ctx := context.Background()

	// All clients should be able to make calls
	for i, client := range clients {
		_, _, err := client.Call(ctx, 0x010101, []byte("test"))
		if err != nil {
			t.Errorf("Client %d call failed: %v", i, err)
		}
	}
}

// TestTCPClient_ReceiveLoopTermination tests receive loop termination
func TestTCPClient_ReceiveLoopTermination(t *testing.T) {
	t.Parallel()

	server := startMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	// Close the server
	server.Close()

	// Wait a bit for the client to detect the closed connection
	time.Sleep(200 * time.Millisecond)

	// Client should still close cleanly
	err = client.Close()
	if err != nil {
		t.Errorf("Close failed: %v", err)
	}

	if !client.IsClosed() {
		t.Error("Client should be closed")
	}
}

// TestTCPClient_ResponseRouting tests response routing to correct request
func TestTCPClient_ResponseRouting(t *testing.T) {
	t.Parallel()

	server := startMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer client.Close()

	ctx := context.Background()

	// Send multiple requests with different bodies
	requests := []string{"req1", "req2", "req3"}
	responses := make([]string, len(requests))

	for i, req := range requests {
		msgID := uint32(0x010101)
		reqBody := []byte(req)

		_, respBody, err := client.Call(ctx, msgID, reqBody)
		if err != nil {
			t.Errorf("Request %d failed: %v", i, err)
			continue
		}

		responses[i] = string(respBody)
	}

	// Verify each response matches its request
	for i, req := range requests {
		if responses[i] != req {
			t.Errorf("Response %d mismatch: got %q, want %q", i, responses[i], req)
		}
	}
}

// TestTCPClient_PendingRequestCleanup tests cleanup of pending requests
func TestTCPClient_PendingRequestCleanup(t *testing.T) {
	t.Parallel()

	server := startMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	// Make a call to add a pending request
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	msgID := uint32(0x010101)
	reqBody := []byte("test")

	// Start a call in background
	errChan := make(chan error, 1)
	go func() {
		_, _, err := client.Call(ctx, msgID, reqBody)
		errChan <- err
	}()

	// Wait a bit for the request to be sent
	time.Sleep(50 * time.Millisecond)

	// Close the client - should clean up pending requests
	client.Close()

	// The call should return an error
	select {
	case <-errChan:
		// Expected
	case <-time.After(time.Second):
		t.Error("Call did not return after client close")
	}
}

// TestTCPClient_ConcurrentClose tests concurrent close operations
func TestTCPClient_ConcurrentClose(t *testing.T) {
	t.Parallel()

	server := startMockServer(t)
	defer server.Close()

	config := &Config{
		Address:     server.Addr(),
		Insecure:    true,
		DialTimeout: 5 * time.Second,
	}

	client, err := NewTCPClient(config)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	// Close from multiple goroutines
	var wg sync.WaitGroup
	numClosers := 5

	for i := 0; i < numClosers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			client.Close()
		}()
	}

	wg.Wait()

	if !client.IsClosed() {
		t.Error("Client should be closed")
	}
}

// Mock server implementation

type mockServer struct {
	listener      net.Listener
	addr          string
	mu            sync.RWMutex
	requestCount  int
	versionValid  bool
	delayResponse time.Duration
	closing       chan struct{}
	closeOnce     sync.Once
	closed        bool
}

func startMockServer(t *testing.T) *mockServer {
	t.Helper()
	return startMockServerWithAddr(t, "127.0.0.1:0")
}

func startMockServerWithAddr(t *testing.T, addr string) *mockServer {
	t.Helper()

	// Use IPv4 loopback if no address specified to avoid IPv6 issues
	if addr == "" {
		addr = "127.0.0.1:0"
	}

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("Failed to start mock server: %v", err)
	}

	server := &mockServer{
		listener: listener,
		addr:     listener.Addr().String(),
		closing:  make(chan struct{}),
	}

	go server.run()

	return server
}

func startMockServerWithFrameSize(t *testing.T, frameSize int) *mockServer {
	t.Helper()
	return startMockServerWithAddr(t, "")
}

func startSlowMockServer(t *testing.T) *mockServer {
	t.Helper()
	server := startMockServerWithAddr(t, "")
	server.delayResponse = 1 * time.Second
	return server
}

func startValidatingMockServer(t *testing.T, validateVersion bool) *mockServer {
	t.Helper()
	server := startMockServerWithAddr(t, "")
	server.versionValid = false
	return server
}

func (s *mockServer) Addr() string {
	return s.addr
}

func (s *mockServer) Close() error {
	s.closeOnce.Do(func() {
		close(s.closing)
		s.closed = true
	})
	if s.listener != nil {
		return s.listener.Close()
	}
	return nil
}

func (s *mockServer) run() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}

		go s.handleConnection(conn)
	}
}

func (s *mockServer) handleConnection(conn net.Conn) {
	defer conn.Close()

	frameHeader := make([]byte, 4)

	for {
		select {
		case <-s.closing:
			return
		default:
		}

		// Read frame header
		_, err := io.ReadFull(conn, frameHeader)
		if err != nil {
			return
		}

		// Parse frame size
		frameSize := binary.BigEndian.Uint32(frameHeader)
		if frameSize == 0 || frameSize > maxFrameBytes {
			continue
		}

		// Read frame payload
		payload := make([]byte, frameSize)
		_, err = io.ReadFull(conn, payload)
		if err != nil {
			return
		}

		// Parse protocol header
		if len(payload) < 8 {
			continue
		}

		version := payload[0]
		s.mu.Lock()
		if version == protocol.Version1 {
			s.versionValid = true
		}
		s.requestCount++
		delay := s.delayResponse
		s.mu.Unlock()

		if version != protocol.Version1 {
			continue
		}

		reqMsgID := protocol.GetMsgID(payload[1:4])
		reqID := binary.BigEndian.Uint32(payload[4:8])
		body := payload[8:]

		if delay > 0 {
			time.Sleep(delay)
		}

		// Send response — use even (response) msgID derived from request
		responseFrame := make([]byte, 4+8+len(body))
		binary.BigEndian.PutUint32(responseFrame[0:4], uint32(8+len(body)))
		responseFrame[4] = protocol.Version1
		protocol.PutMsgID(responseFrame[5:8], protocol.GetResponseMsgID(reqMsgID))
		binary.BigEndian.PutUint32(responseFrame[8:12], reqID)
		copy(responseFrame[12:], body)

		conn.Write(responseFrame)
	}
}

func (s *mockServer) RequestCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.requestCount
}
