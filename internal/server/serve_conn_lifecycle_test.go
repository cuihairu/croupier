package server

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// End-to-end serveConn lifecycle (net.Pipe): register creates session -> heartbeat full path ->
// agent_id mismatch rejection -> disconnect cleanup (RemoveSession + clusterHooks).
// Covers the serveConn cleanup block / validateHeartbeatAgentID / handleHeartbeatRequest.
func TestServeConn_LifecycleOverPipe(t *testing.T) {
	config := &TCPListenerConfig{Address: "127.0.0.1:0", Insecure: true}
	listener, err := NewTCPListener(config, NewAgentSessionStore(), nil, nil)
	require.NoError(t, err)

	svc := newTestControlService()
	listener.SetHandler(svc)

	hooks := &lifecycleHook{}
	listener.SetClusterHooks(hooks)

	serverEnd, clientEnd := net.Pipe()
	defer func() { _ = clientEnd.Close() }()
	go func() { // drain: mux response frames written to the pipe synchronously
		buf := make([]byte, 4096)
		for {
			if _, err := clientEnd.Read(buf); err != nil {
				return
			}
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go listener.serveConn(ctx, serverEnd)

	writeFrame := func(msgID uint32, reqID uint32, body []byte) {
		frame := protocol.NewMessageBody(msgID, reqID, body)
		wrapped := make([]byte, 4+len(frame))
		wrapped[0] = byte(len(frame) >> 24)
		wrapped[1] = byte(len(frame) >> 16)
		wrapped[2] = byte(len(frame) >> 8)
		wrapped[3] = byte(len(frame))
		copy(wrapped[4:], frame)
		_, werr := clientEnd.Write(wrapped)
		require.NoError(t, werr)
	}

	// 1. Register: create the session (agent-1)
	regReq, _ := proto.Marshal(&agentv1.RegisterRequest{AgentId: "agent-1", GameId: "game-1", Env: "dev"})
	writeFrame(protocol.MsgRegisterRequest, 1, regReq)

	// Wait for the registration to take effect: session appears in the store
	store := listener.SessionStore()
	deadline := time.Now().Add(2 * time.Second)
	var registered bool
	for time.Now().Before(deadline) {
		if _, ok := store.Get("agent-1"); ok {
			registered = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	require.True(t, registered, "register must create agent session")

	// 2. Heartbeat (agent_id matches, with owner self-report) -> full-path handling
	hb, _ := proto.Marshal(&agentv1.HeartbeatRequest{AgentId: "agent-1", OwnerInstanceId: "inst-9"})
	writeFrame(protocol.MsgHeartbeatRequest, 2, hb)
	time.Sleep(100 * time.Millisecond)

	// 3. Heartbeat with mismatched agent_id -> validateHeartbeatAgentID rejects
	hbBad, _ := proto.Marshal(&agentv1.HeartbeatRequest{AgentId: "agent-2"})
	writeFrame(protocol.MsgHeartbeatRequest, 3, hbBad)
	time.Sleep(100 * time.Millisecond)

	_, still := store.Get("agent-1")
	assert.True(t, still, "mismatched heartbeat must not evict session")

	// 4. Disconnect -> serveConn cleanup: RemoveSession + OnAgentDisconnected
	_ = clientEnd.Close()
	deadline = time.Now().Add(2 * time.Second)
	var removed bool
	for time.Now().Before(deadline) {
		if _, ok := store.Get("agent-1"); !ok {
			removed = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	assert.True(t, removed, "disconnect must remove session")
	assert.True(t, hooks.disconnected.Load(), "clusterHooks.OnAgentDisconnected must fire")
}

// Hook for the lifecycle tests (carries assertion state).
type lifecycleHook struct {
	disconnected atomic.Bool
}

func (h *lifecycleHook) OnAgentRegistered(context.Context, string, string, string, map[string]string) {
}
func (h *lifecycleHook) OnAgentHeartbeat(context.Context, string) {}
func (h *lifecycleHook) OnAgentDisconnected(context.Context, string) {
	h.disconnected.Store(true)
}

// serveConn extra branches: bad-frame tolerance (unmarshal failure does not abort), invalid
// registration warning, and the "already replaced" skip branch when an old connection drops after a new one replaced its session.
func TestServeConn_EdgeBranches(t *testing.T) {
	config := &TCPListenerConfig{Address: "127.0.0.1:0", Insecure: true}
	listener, err := NewTCPListener(config, NewAgentSessionStore(), nil, nil)
	require.NoError(t, err)
	listener.SetHandler(newTestControlService())

	// Sub-scenario A: empty AgentId registration failure branch (separate connection, to avoid polluting the later registration state machine)
	{
		se, ce := net.Pipe()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		go listener.serveConn(ctx, se)
		frame := protocol.NewMessageBody(protocol.MsgRegisterRequest, 3,
			mustProto(t, &agentv1.RegisterRequest{AgentId: "", GameId: "g"}))
		wrapped := make([]byte, 4+len(frame))
		wrapped[0] = byte(len(frame) >> 24)
		wrapped[1] = byte(len(frame) >> 16)
		wrapped[2] = byte(len(frame) >> 8)
		wrapped[3] = byte(len(frame))
		_, _ = ce.Write(wrapped)
		time.Sleep(100 * time.Millisecond)
		_ = ce.Close()
		_ = se.Close()
	}

	serverEnd, clientEnd := net.Pipe()
	defer func() { _ = clientEnd.Close() }()
	// Drain: mux response-frame writes to the pipe are synchronous; with no reader the response write stalls
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := clientEnd.Read(buf); err != nil {
				return
			}
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go listener.serveConn(ctx, serverEnd)

	writeFrame := func(msgID uint32, reqID uint32, body []byte) {
		frame := protocol.NewMessageBody(msgID, reqID, body)
		wrapped := make([]byte, 4+len(frame))
		wrapped[0] = byte(len(frame) >> 24)
		wrapped[1] = byte(len(frame) >> 16)
		wrapped[2] = byte(len(frame) >> 8)
		wrapped[3] = byte(len(frame))
		copy(wrapped[4:], frame)
		_, werr := clientEnd.Write(wrapped)
		require.NoError(t, werr)
	}
	waitSession := func(id string, want bool) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if _, ok := listener.SessionStore().Get(id); ok == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	// 1. Invalid registration (empty AgentId): proto is valid but validation fails -> warning branch (353)
	writeFrame(protocol.MsgRegisterRequest, 3,
		mustProto(t, &agentv1.RegisterRequest{AgentId: "", GameId: "g"}))
	time.Sleep(80 * time.Millisecond)

	// 2. Normal registration of agent-1 (session-old)
	writeFrame(protocol.MsgRegisterRequest, 4,
		mustProto(t, &agentv1.RegisterRequest{AgentId: "agent-1", GameId: "game-1", Env: "dev"}))
	waitSession("agent-1", true)
	_, regCheck := listener.SessionStore().Get("agent-1")
	require.True(t, regCheck, "edge: register must create session")

	// 3. After registration: re-register / heartbeat with a bad protobuf body -> their respective
	//    unmarshal failure branches (255 / 291); the connection stays up
	writeFrame(protocol.MsgRegisterRequest, 5, []byte{0xff, 0xff, 0xff})
	writeFrame(protocol.MsgHeartbeatRequest, 6, []byte{0xff, 0xff, 0xff})
	time.Sleep(80 * time.Millisecond)
	_, still2 := listener.SessionStore().Get("agent-1")
	require.True(t, still2, "bad frames must not kill session")

	// 3b. Valid protobuf but invalid function (empty function ID) -> handleRegisterRequest
	//     failure warning branch (353); the session is kept
	writeFrame(protocol.MsgRegisterRequest, 7, mustProto(t, &agentv1.RegisterRequest{
		AgentId: "agent-1", GameId: "game-1", Env: "dev",
		Functions: []*agentv1.FunctionDescriptor{{Id: ""}},
	}))
	time.Sleep(80 * time.Millisecond)
	_, still3 := listener.SessionStore().Get("agent-1")
	require.True(t, still3, "failed re-register must keep session")

	// 4. Simulate a new-connection replacement: inject a new session for the same agent -> after the old connection drops, the "already replaced" branch should be taken
	require.NoError(t, listener.SessionStore().Upsert(&AgentSession{
		AgentID: "agent-1", GameID: "game-1", Env: "dev", SessionID: "session-new",
	}))

	_ = clientEnd.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := listener.SessionStore().Get("agent-1"); !ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// session-new is still there (old-connection cleanup must not evict the new session)
	_, still := listener.SessionStore().Get("agent-1")
	assert.True(t, still, "old connection cleanup must not evict newer session")
}

// tcpListenAddress nil fallback.
func TestTcpListenAddress_NilConfig(t *testing.T) {
	addr := tcpListenAddress(nil)
	assert.NotEmpty(t, addr)
}

func mustProto(t *testing.T, m proto.Message) []byte {
	t.Helper()
	b, err := proto.Marshal(m)
	require.NoError(t, err)
	return b
}
