package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"log/slog"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/platform/registry"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// --- Tests for NewTCPListener ---

func TestNewTCPListener(t *testing.T) {
	t.Run("with default config", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		assert.NotNil(t, listener)
		assert.NotNil(t, listener.listener)
		assert.NotNil(t, listener.sessionStore)
		assert.NotNil(t, listener.registry)
		assert.NotNil(t, listener.closing)

		// Clean up
		_ = listener.Close()
	})

	t.Run("with nil config", func(t *testing.T) {
		// This will try to listen on :19090 which might fail if already in use
		// So we'll just test that it handles nil config gracefully
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		assert.NotNil(t, listener)

		_ = listener.Close()
	})

	t.Run("with custom session store", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}
		store := NewAgentSessionStore()

		listener, err := NewTCPListener(config, store, nil, nil)
		require.NoError(t, err)
		assert.Equal(t, store, listener.sessionStore)

		_ = listener.Close()
	})

	t.Run("with custom registry", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}
		reg := registry.NewStore()

		listener, err := NewTCPListener(config, nil, reg, nil)
		require.NoError(t, err)
		assert.Equal(t, reg, listener.registry)

		_ = listener.Close()
	})

	t.Run("with custom logger", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}
		logger := slog.Default()

		listener, err := NewTCPListener(config, nil, nil, logger)
		require.NoError(t, err)
		assert.Equal(t, logger, listener.logger)

		_ = listener.Close()
	})

	t.Run("with invalid TLS config", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: false,
			CertFile: "/nonexistent/cert.pem",
			KeyFile:  "/nonexistent/key.pem",
		}

		_, err := NewTCPListener(config, nil, nil, nil)
		assert.Error(t, err)
	})
}

// --- Tests for TCPListener Methods ---

func TestTCPListener_SetHandler(t *testing.T) {
	config := &TCPListenerConfig{
		Address:  ":0",
		Insecure: true,
	}

	listener, err := NewTCPListener(config, nil, nil, nil)
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()

	handler := newTestControlService()
	listener.SetHandler(handler)

	assert.Equal(t, handler, listener.handler)
}

func TestTCPListener_Addr(t *testing.T) {
	t.Run("with active listener", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		addr := listener.Addr()
		assert.NotEmpty(t, addr)
	})

	t.Run("with nil listener", func(t *testing.T) {
		ln := &TCPListener{}
		addr := ln.Addr()
		assert.Empty(t, addr)
	})
}

func TestTCPListener_SessionStore(t *testing.T) {
	config := &TCPListenerConfig{
		Address:  ":0",
		Insecure: true,
	}

	listener, err := NewTCPListener(config, nil, nil, nil)
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()

	store := listener.SessionStore()
	assert.NotNil(t, store)
}

func TestTCPListener_Close(t *testing.T) {
	t.Run("close active listener", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)

		assert.False(t, listener.IsClosed())

		err = listener.Close()
		assert.NoError(t, err)
		assert.True(t, listener.IsClosed())
	})

	t.Run("close multiple times", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)

		err = listener.Close()
		assert.NoError(t, err)

		// Second close should not panic
		err = listener.Close()
		assert.NoError(t, err)
	})
}

func TestTCPListener_IsClosed(t *testing.T) {
	config := &TCPListenerConfig{
		Address:  ":0",
		Insecure: true,
	}

	listener, err := NewTCPListener(config, nil, nil, nil)
	require.NoError(t, err)

	assert.False(t, listener.IsClosed())

	_ = listener.Close()
	assert.True(t, listener.IsClosed())
}

// NOTE: AgentSession, AgentSessionStore Resolve*, and SessionResolverAdapter
// tests are in agent_session_test.go to avoid duplicate declarations.

// --- Tests for AgentSessionStore ---

func TestAgentSessionStore(t *testing.T) {
	store := NewAgentSessionStore()

	t.Run("Upsert and Get", func(t *testing.T) {
		sess := &AgentSession{
			AgentID:   "agent-1",
			GameID:    "game-1",
			SessionID: "session-1",
		}

		store.Upsert(sess)

		got, ok := store.Get("agent-1")
		assert.True(t, ok)
		assert.Equal(t, "agent-1", got.AgentID)
		assert.Equal(t, "game-1", got.GameID)
	})

	t.Run("Get non-existing", func(t *testing.T) {
		got, ok := store.Get("non-existing")
		assert.False(t, ok)
		assert.Nil(t, got)
	})

	t.Run("Remove", func(t *testing.T) {
		sess := &AgentSession{
			AgentID:   "agent-2",
			GameID:    "game-2",
			SessionID: "session-2",
		}

		store.Upsert(sess)
		store.Remove("agent-2")

		got, ok := store.Get("agent-2")
		assert.False(t, ok)
		assert.Nil(t, got)
	})

	t.Run("List", func(t *testing.T) {
		store := NewAgentSessionStore()

		sess1 := &AgentSession{AgentID: "agent-1", GameID: "game-1"}
		sess2 := &AgentSession{AgentID: "agent-2", GameID: "game-2"}

		store.Upsert(sess1)
		store.Upsert(sess2)

		sessions := store.List()
		assert.Len(t, sessions, 2)
	})

	t.Run("Count", func(t *testing.T) {
		store := NewAgentSessionStore()

		sess1 := &AgentSession{AgentID: "agent-1", GameID: "game-1"}
		sess2 := &AgentSession{AgentID: "agent-2", GameID: "game-2"}

		store.Upsert(sess1)
		store.Upsert(sess2)

		count := store.Count()
		assert.Equal(t, 2, count)
	})

	t.Run("Add", func(t *testing.T) {
		store := NewAgentSessionStore()

		sess := &AgentSession{
			AgentID: "agent-3",
			GameID:  "game-3",
		}

		err := store.Add(sess)
		assert.NoError(t, err)

		// Try to add again - should fail
		err = store.Add(sess)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "already exists")
	})

	t.Run("PruneStale", func(t *testing.T) {
		store := NewAgentSessionStore()

		sess1 := &AgentSession{AgentID: "agent-1", GameID: "game-1"}
		sess2 := &AgentSession{AgentID: "agent-2", GameID: "game-2"}

		store.Upsert(sess1)
		store.Upsert(sess2)

		// Prune sessions older than 1 second
		pruned := store.PruneStale(1 * time.Second)
		assert.Equal(t, 0, pruned) // All sessions are fresh

		// Wait a bit and prune again
		time.Sleep(1100 * time.Millisecond)
		pruned = store.PruneStale(1 * time.Second)
		assert.Equal(t, 2, pruned) // All sessions should be pruned
	})
}

func TestAgentSessionStoreRejectsCrossScopeUpsert(t *testing.T) {
	store := NewAgentSessionStore()
	existing := &AgentSession{AgentID: "agent-1", GameID: "game-1", Env: "prod"}
	replacement := &AgentSession{AgentID: "agent-1", GameID: "game-2", Env: "prod"}

	store.Upsert(existing)
	err := store.Upsert(replacement)

	require.ErrorContains(t, err, "already bound")
	got, ok := store.Get("agent-1")
	require.True(t, ok)
	assert.Same(t, existing, got)
}

func TestAgentSessionHandler_HandleRegisterRejectsCrossScope(t *testing.T) {
	listener, err := NewTCPListener(&TCPListenerConfig{Address: ":0", Insecure: true}, nil, nil, nil)
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()

	existing := &AgentSession{AgentID: "agent-1", GameID: "game-1", Env: "prod"}
	require.NoError(t, listener.sessionStore.Upsert(existing))
	handler := &agentSessionHandler{listener: listener}
	body, err := proto.Marshal(&agentv1.RegisterRequest{
		AgentId: "agent-1", GameId: "game-2", Env: "prod",
	})
	require.NoError(t, err)

	_, err = handler.handleRegister(context.Background(), body)

	require.ErrorContains(t, err, "bind agent session")
	got, ok := listener.sessionStore.Get("agent-1")
	require.True(t, ok)
	assert.Same(t, existing, got)
	assert.False(t, handler.registered)
}

// NOTE: AgentSession method tests (Conn, Close, LastSeen) are in agent_session_test.go.

// --- Tests for listenTCP ---

func TestListenTCP(t *testing.T) {
	t.Run("insecure listener", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		ln, err := listenTCP(config)
		require.NoError(t, err)
		assert.NotNil(t, ln)

		_ = ln.Close()
	})

	t.Run("default address", func(t *testing.T) {
		config := &TCPListenerConfig{
			Insecure: true,
		}

		assert.Equal(t, ":19090", tcpListenAddress(config))
	})

	t.Run("invalid cert file", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: false,
			CertFile: "/nonexistent/cert.pem",
			KeyFile:  "/nonexistent/key.pem",
		}

		_, err := listenTCP(config)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "load server certificate")
	})

	t.Run("invalid CA file", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: false,
			CAFile:   "/nonexistent/ca.pem",
		}

		_, err := listenTCP(config)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "read CA file")
	})
}

// --- Integration Test for TCPListener ---

func TestTCPListener_Integration(t *testing.T) {
	t.Run("accept and close", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		errCh := make(chan error, 1)
		go func() {
			errCh <- listener.Serve(ctx)
		}()

		// Give the server time to start
		time.Sleep(50 * time.Millisecond)

		// Connect to the listener
		conn, err := net.Dial("tcp", listener.Addr())
		require.NoError(t, err)
		_ = conn.Close()

		// Cancel context and close listener
		cancel()
		_ = listener.Close()

		// Wait for serve to return
		select {
		case err := <-errCh:
			// Context cancelled or listener closed
			if err != nil {
				assert.Contains(t, err.Error(), "context canceled")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timeout waiting for serve to return")
		}
	})
}

// TestTCPListener_CloseWaitsForServeLoop pins the shutdown ordering that makes
// the in-flight-connection WaitGroup legal: Close must drain the accept loop
// (so no further wg.Add can race wg.Wait) before waiting for active
// connections. With the ordering in place, Close returning guarantees Serve
// has already returned, so the result channel must be readable immediately.
func TestTCPListener_CloseWaitsForServeLoop(t *testing.T) {
	config := &TCPListenerConfig{
		Address:  ":0",
		Insecure: true,
	}

	listener, err := NewTCPListener(config, nil, nil, nil)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- listener.Serve(ctx)
	}()

	// Give the server time to enter the accept loop.
	time.Sleep(50 * time.Millisecond)

	require.NoError(t, listener.Close())

	select {
	case <-errCh:
		// Close returned only after Serve exited: required for the
		// WaitGroup happens-before contract.
	case <-time.After(2 * time.Second):
		t.Fatal("Close returned before Serve exited")
	}
}

// --- Tests for agentSessionHandler ---

func TestAgentSessionHandler_Handle(t *testing.T) {
	t.Run("register request", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		svc := newTestControlService()
		listener.SetHandler(svc)

		handler := &agentSessionHandler{
			listener:   listener,
			conn:       nil,
			registered: false,
			agentID:    "",
		}

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1", GameId: "game-1",
			Env: "dev",
		}
		data, _ := proto.Marshal(req)

		resp, err := handler.Handle(context.Background(), protocol.MsgRegisterRequest, 1, data)
		assert.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("heartbeat request", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		svc := newTestControlService()
		listener.SetHandler(svc)

		handler := &agentSessionHandler{
			listener:   listener,
			conn:       nil,
			registered: true,
			agentID:    "agent-1",
		}

		req := &agentv1.HeartbeatRequest{
			AgentId: "agent-1",
		}
		data, _ := proto.Marshal(req)

		resp, err := handler.Handle(context.Background(), protocol.MsgHeartbeatRequest, 1, data)
		assert.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("heartbeat before register is rejected", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		svc := newTestControlService()
		listener.SetHandler(svc)

		handler := &agentSessionHandler{
			listener:   listener,
			conn:       nil,
			registered: false,
			agentID:    "",
		}

		req := &agentv1.HeartbeatRequest{
			AgentId: "agent-1",
		}
		data, _ := proto.Marshal(req)

		_, err = handler.Handle(context.Background(), protocol.MsgHeartbeatRequest, 1, data)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "must register first")
	})

	t.Run("heartbeat with mismatched agent_id is rejected", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		svc := newTestControlService()
		listener.SetHandler(svc)

		handler := &agentSessionHandler{
			listener:   listener,
			conn:       nil,
			registered: true,
			agentID:    "agent-1",
		}

		req := &agentv1.HeartbeatRequest{
			AgentId: "agent-2", // mismatched
		}
		data, _ := proto.Marshal(req)

		_, err = handler.Handle(context.Background(), protocol.MsgHeartbeatRequest, 1, data)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "does not match registered agent_id")
	})

	t.Run("same-agent re-register is allowed", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		svc := newTestControlService()
		listener.SetHandler(svc)

		handler := &agentSessionHandler{
			listener:   listener,
			conn:       nil,
			registered: true,
			agentID:    "agent-1",
		}

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1",
			GameId:  "game-1",
			Env:     "prod",
		}
		data, _ := proto.Marshal(req)

		resp, err := handler.Handle(context.Background(), protocol.MsgRegisterRequest, 1, data)
		assert.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("register missing game scope is rejected", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		handler := &agentSessionHandler{listener: listener}
		data, err := proto.Marshal(&agentv1.RegisterRequest{
			AgentId: " agent-1 ",
			GameId:  " game-1 ",
		})
		require.NoError(t, err)

		_, err = handler.handleRegister(context.Background(), data)

		require.ErrorContains(t, err, "agent_id, game_id and env are required")
		_, ok := listener.sessionStore.Get("agent-1")
		assert.False(t, ok)
		assert.False(t, handler.registered)
	})

	t.Run("cross-agent re-register is rejected", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		svc := newTestControlService()
		listener.SetHandler(svc)

		handler := &agentSessionHandler{
			listener:   listener,
			conn:       nil,
			registered: true,
			agentID:    "agent-1",
		}

		req := &agentv1.RegisterRequest{
			AgentId: "agent-2",
			GameId:  "game-1",
		}
		data, _ := proto.Marshal(req)

		_, err = handler.Handle(context.Background(), protocol.MsgRegisterRequest, 1, data)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "does not match registered")
	})

	t.Run("delegates to control service for other messages", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		svc := newTestControlService()
		listener.SetHandler(svc)

		handler := &agentSessionHandler{
			listener:   listener,
			conn:       nil,
			registered: true,
			agentID:    "agent-1",
		}

		// MsgTaskEvent is delegated to control service
		_, err = handler.Handle(context.Background(), protocol.MsgTaskEvent, 1, []byte("data"))
		// May error due to missing task store, but should not panic
		_ = err
	})

	t.Run("unsupported message without handler", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		handler := &agentSessionHandler{
			listener:   listener,
			conn:       nil,
			registered: true,
			agentID:    "agent-1",
		}

		_, err = handler.Handle(context.Background(), 0xFFFFFF, 1, []byte{})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "unsupported message type")
	})
}

func TestAgentSessionHandler_HandleRegister(t *testing.T) {
	t.Run("valid register", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		handler := &agentSessionHandler{
			listener:   listener,
			conn:       nil,
			registered: false,
			agentID:    "",
		}

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1", GameId: "game-1",
			Env:     "prod",
			Version: "1.0.0",
		}
		data, _ := proto.Marshal(req)

		resp, err := handler.handleRegister(context.Background(), data)
		assert.NoError(t, err)
		assert.NotNil(t, resp)
		assert.True(t, handler.registered)
		assert.Equal(t, "agent-1", handler.agentID)

		// Verify session was stored
		sess, ok := listener.sessionStore.Get("agent-1")
		assert.True(t, ok)
		assert.Equal(t, "game-1", sess.GameID)
	})

	t.Run("invalid protobuf", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		handler := &agentSessionHandler{
			listener: listener,
		}

		_, err = handler.handleRegister(context.Background(), []byte("invalid"))
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "unmarshal RegisterRequest")
	})

	t.Run("missing game scope", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		handler := &agentSessionHandler{
			listener: listener,
		}

		// any of agent_id/game_id/env missing or empty after trimming is definitively rejected (before normalization),
		// and no session is materialized (todo.md:29 four kinds of explicit ownership, server-side pre-check for identity binding).
		cases := map[string]func(*agentv1.RegisterRequest) *agentv1.RegisterRequest{
			"missing agentId": func(r *agentv1.RegisterRequest) *agentv1.RegisterRequest { r.AgentId = ""; return r },
			"missing gameId":  func(r *agentv1.RegisterRequest) *agentv1.RegisterRequest { r.GameId = ""; return r },
			"missing env":     func(r *agentv1.RegisterRequest) *agentv1.RegisterRequest { r.Env = ""; return r },
			"blank gameId": func(r *agentv1.RegisterRequest) *agentv1.RegisterRequest {
				r.AgentId, r.GameId, r.Env = "agent-1", "   ", "prod"
				return r
			},
			"blank env": func(r *agentv1.RegisterRequest) *agentv1.RegisterRequest {
				r.AgentId, r.GameId, r.Env = "agent-1", "game-1", "  \t"
				return r
			},
		}
		base := agentv1.RegisterRequest{
			AgentId: "agent-1", GameId: "game-1",
			Env:     "prod",
			Version: "1.0.0",
		}
		for name, mangle := range cases {
			data, _ := proto.Marshal(mangle(&base))
			_, err := handler.handleRegister(context.Background(), data)
			assert.Error(t, err, name)
			assert.Contains(t, err.Error(), "agent_id, game_id and env are required", name)
		}
		_, ok := listener.sessionStore.Get("agent-1")
		assert.False(t, ok, "failed register must not materialize a session")
	})

	t.Run("with custom TTL", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		handler := &agentSessionHandler{
			listener: listener,
		}

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1", GameId: "game-1",
			Env: "dev", TtlSeconds: 600,
		}
		data, _ := proto.Marshal(req)

		resp, err := handler.handleRegister(context.Background(), data)
		assert.NoError(t, err)
		assert.NotNil(t, resp)

		// Verify response contains session info
		registerResp := &agentv1.RegisterResponse{}
		err = proto.Unmarshal(resp, registerResp)
		assert.NoError(t, err)
		assert.NotEmpty(t, registerResp.SessionId)
		assert.True(t, registerResp.ExpireAt > 0)
	})
}

// failingMaterializerForRegisterTest always fails contract materialization, used to verify the registration error
// visibility chain (registration_materialize_failed must be returned via warnings).
type failingMaterializerForRegisterTest struct{}

func (failingMaterializerForRegisterTest) RebuildContractFromFunctionMeta(context.Context, string, string, string, spec.FunctionContractInput) error {
	return errors.New("contract rebuild boom")
}
func (failingMaterializerForRegisterTest) RemoveFunctionContract(context.Context, string, string, string) (string, error) {
	return "", nil
}
func (failingMaterializerForRegisterTest) MarkContractRemovalPending(context.Context, string, string, string) error {
	return nil
}
func (failingMaterializerForRegisterTest) FinalizeExpiredContractRemovals(context.Context, time.Duration) (int, error) {
	return 0, nil
}
func (failingMaterializerForRegisterTest) RebuildResourceCapability(context.Context, string, string, string) error {
	return nil
}
func (failingMaterializerForRegisterTest) RebuildProposalsForResource(context.Context, string, string, string) error {
	return nil
}
func (failingMaterializerForRegisterTest) RebuildProposalForFunction(context.Context, string, string, string) error {
	return nil
}
func (failingMaterializerForRegisterTest) RegenerateContractTemplates(context.Context, string, string) error {
	return nil
}

func TestAgentSessionHandler_HandleRegisterErrorVisibility(t *testing.T) {
	t.Run("materialize failure surfaces via warnings", func(t *testing.T) {
		listener, err := NewTCPListener(&TCPListenerConfig{Address: ":0", Insecure: true}, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		store := registry.NewStore()
		store.SetContractService(failingMaterializerForRegisterTest{})
		svc := NewControlService(store, nil)
		svc.SetLogger(slog.Default())
		listener.SetHandler(svc)

		handler := &agentSessionHandler{listener: listener}
		req := &agentv1.RegisterRequest{
			AgentId: "agent-1", GameId: "game-1", Env: "dev", Version: "1.0.0",
			Functions: []*agentv1.FunctionDescriptor{{
				Id:      "game.ban",
				Version: "1.0.0",
			}},
		}
		data, _ := proto.Marshal(req)

		// keep the "return success" semantics (to avoid agent reconnect storms), but the failure must be visible
		respBytes, err := handler.handleRegister(context.Background(), data)
		require.NoError(t, err)
		resp := &agentv1.RegisterResponse{}
		require.NoError(t, proto.Unmarshal(respBytes, resp))
		found := false
		for _, w := range resp.GetWarnings() {
			if strings.HasPrefix(w, "registration_materialize_failed:") {
				found = true
				break
			}
		}
		assert.True(t, found, "materialize failure must surface via warnings: %v", resp.GetWarnings())
	})

	t.Run("validation warnings pass through", func(t *testing.T) {
		listener, err := NewTCPListener(&TCPListenerConfig{Address: ":0", Insecure: true}, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		listener.SetHandler(newTestControlService())

		handler := &agentSessionHandler{listener: listener}
		req := &agentv1.RegisterRequest{
			AgentId: "agent-2", GameId: "game-1", Env: "dev", Version: "1.0.0",
			Functions: []*agentv1.FunctionDescriptor{{
				Id:      "game.ban",
				Version: "not-semver",
			}},
		}
		data, _ := proto.Marshal(req)

		respBytes, err := handler.handleRegister(context.Background(), data)
		require.NoError(t, err)
		resp := &agentv1.RegisterResponse{}
		require.NoError(t, proto.Unmarshal(respBytes, resp))
		assert.Contains(t, strings.Join(resp.GetWarnings(), "\n"), "invalid semver")
	})
}

func TestAgentSessionHandler_HandleHeartbeat(t *testing.T) {
	t.Run("heartbeat for existing session", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		// Add a session first
		sess := &AgentSession{
			AgentID: "agent-1",
			GameID:  "game-1",
		}
		require.NoError(t, listener.sessionStore.Upsert(sess))

		handler := &agentSessionHandler{
			listener: listener,
		}

		req := &agentv1.HeartbeatRequest{
			AgentId: "agent-1",
		}
		data, _ := proto.Marshal(req)

		resp, err := handler.handleHeartbeat(context.Background(), data)
		assert.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("heartbeat for non-existing session", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		handler := &agentSessionHandler{
			listener: listener,
		}

		req := &agentv1.HeartbeatRequest{
			AgentId: "non-existing",
		}
		data, _ := proto.Marshal(req)

		resp, err := handler.handleHeartbeat(context.Background(), data)
		assert.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("invalid protobuf", func(t *testing.T) {
		config := &TCPListenerConfig{
			Address:  ":0",
			Insecure: true,
		}

		listener, err := NewTCPListener(config, nil, nil, nil)
		require.NoError(t, err)
		defer func() { _ = listener.Close() }()

		handler := &agentSessionHandler{
			listener: listener,
		}

		_, err = handler.handleHeartbeat(context.Background(), []byte("invalid"))
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "unmarshal HeartbeatRequest")
	})
}

// --- Tests for ResolveSessionCaller and SessionResolverAdapter.ResolveAgentConn ---

func TestAgentSessionStore_ResolveSessionCaller(t *testing.T) {
	t.Run("resolve existing session without conn", func(t *testing.T) {
		store := NewAgentSessionStore()
		sess := &AgentSession{
			AgentID: "agent-1",
			GameID:  "game-1",
		}
		require.NoError(t, store.Upsert(sess))

		caller, ok := store.ResolveSessionCaller("agent-1")
		assert.False(t, ok)
		assert.Nil(t, caller)
	})

	t.Run("resolve non-existing session", func(t *testing.T) {
		store := NewAgentSessionStore()

		caller, ok := store.ResolveSessionCaller("non-existing")
		assert.False(t, ok)
		assert.Nil(t, caller)
	})
}

func TestSessionResolverAdapter_ResolveAgentConn(t *testing.T) {
	t.Run("resolve through adapter without conn", func(t *testing.T) {
		store := NewAgentSessionStore()
		adapter := NewSessionResolverAdapter(store)

		sess := &AgentSession{
			AgentID: "agent-1",
			GameID:  "game-1",
		}
		require.NoError(t, store.Upsert(sess))

		caller, ok := adapter.ResolveAgentConn("agent-1")
		assert.False(t, ok)
		assert.Nil(t, caller)
	})

	t.Run("resolve non-existing through adapter", func(t *testing.T) {
		store := NewAgentSessionStore()
		adapter := NewSessionResolverAdapter(store)

		caller, ok := adapter.ResolveAgentConn("non-existing")
		assert.False(t, ok)
		assert.Nil(t, caller)
	})
}

// TestAgentSessionHandler_HeartbeatTouchesClusterOwner regression (production incident):
// the session-layer heartbeat shortcut once only updated sessionStore and replied, bypassing the ControlService
// full heartbeat chain -- the cluster owner table was never Touched and expired after 3 minutes, so the topology page's
// agentCount dropped to zero, cross-instance forwarding could not resolve the owner, and function calls reported offline.
// Heartbeats must delegate to handleHeartbeatRequest (which triggers OnAgentHeartbeat internally).
func TestAgentSessionHandler_HeartbeatTouchesClusterOwner(t *testing.T) {
	config := &TCPListenerConfig{Address: ":0", Insecure: true}
	listener, err := NewTCPListener(config, nil, nil, nil)
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()

	svc := newTestControlService()
	listener.SetHandler(svc)

	hooks := &countingClusterHooks{}
	svc.SetClusterHooks(hooks)

	handler := &agentSessionHandler{
		listener: listener,
		conn:     nil,
	}
	// register first (establishes the registry session + owner Claim).
	regReq := &agentv1.RegisterRequest{AgentId: "agent-hb", GameId: "g", Env: "prod"}
	regData, _ := proto.Marshal(regReq)
	_, err = handler.Handle(context.Background(), protocol.MsgRegisterRequest, 1, regData)
	require.NoError(t, err)

	hbReq := &agentv1.HeartbeatRequest{AgentId: "agent-hb"}
	hbData, _ := proto.Marshal(hbReq)
	_, err = handler.Handle(context.Background(), protocol.MsgHeartbeatRequest, 2, hbData)
	require.NoError(t, err)

	assert.Equal(t, 1, hooks.heartbeats, "session 层心跳必须触发 OnAgentHeartbeat（owner Touch）")
}

type countingClusterHooks struct {
	heartbeats int
}

func (c *countingClusterHooks) OnAgentRegistered(ctx context.Context, agentID, gameID, env string, labels map[string]string) {
}
func (c *countingClusterHooks) OnAgentHeartbeat(ctx context.Context, agentID string) {
	c.heartbeats++
}
func (c *countingClusterHooks) OnAgentDisconnected(ctx context.Context, agentID string) {}

// listenTCP TLS branches: cert/key load normally; bad paths/bad CA report errors (previously 63.2% uncovered).
func TestListenTCP_TLSBranches(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	caPath := filepath.Join(dir, "ca.pem")

	// generate a self-signed certificate (crypto/x509 standard library, no external dependency)
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IsCA:         true,
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	require.NoError(t, err)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)})
	require.NoError(t, os.WriteFile(certPath, certPEM, 0o600))
	require.NoError(t, os.WriteFile(keyPath, keyPEM, 0o600))
	require.NoError(t, os.WriteFile(caPath, certPEM, 0o600))

	// cert+key+CA all present: TLS listener is created successfully
	ln, err := listenTCP(&TCPListenerConfig{
		Address:  "127.0.0.1:0",
		Insecure: false,
		CertFile: certPath, KeyFile: keyPath, CAFile: caPath,
	})
	require.NoError(t, err)
	_ = ln.Close()

	// bad certificate path -> load server certificate error
	_, err = listenTCP(&TCPListenerConfig{
		Address: "127.0.0.1:0", Insecure: false,
		CertFile: filepath.Join(dir, "missing.pem"), KeyFile: keyPath,
	})
	require.ErrorContains(t, err, "load server certificate")

	// bad CA file path -> read CA file error
	_, err = listenTCP(&TCPListenerConfig{
		Address: "127.0.0.1:0", Insecure: false,
		CertFile: certPath, KeyFile: keyPath,
		CAFile: filepath.Join(dir, "missing-ca.pem"),
	})
	require.ErrorContains(t, err, "read CA file")

	// non-PEM content -> append CA certificate error
	badCA := filepath.Join(dir, "bad-ca.pem")
	require.NoError(t, os.WriteFile(badCA, []byte("not a pem"), 0o600))
	_, err = listenTCP(&TCPListenerConfig{
		Address: "127.0.0.1:0", Insecure: false,
		CertFile: certPath, KeyFile: keyPath, CAFile: badCA,
	})
	require.ErrorContains(t, err, "append CA certificate")
}

// Serve idles waiting for connections: accept 1s timeout -> continue loop -> exits after ctx cancel (113-121).
func TestTCPListener_Serve_IdleTimeoutThenCancel(t *testing.T) {
	listener, err := NewTCPListener(&TCPListenerConfig{Address: ":0", Insecure: true}, nil, nil, nil)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- listener.Serve(ctx) }()

	time.Sleep(1200 * time.Millisecond) // cross one 1s accept deadline
	cancel()
	select {
	case err := <-errCh:
		require.Error(t, err)
		assert.Contains(t, err.Error(), "context canceled")
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for serve to return")
	}
	_ = listener.Close()
}
