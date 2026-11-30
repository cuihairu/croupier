package server

// tcp_listener.go supplementary tests: AgentIdentityFromContext nil ctx / identity-less ctx /
// identity round-trip, warning degradation on full-path heartbeat failure (upstream HandleHeartbeat
// errors do not interrupt the reply) and on disconnect reaper failure (cleanup must not block removal).
//
// Note: TestServeConn_HeartbeatRequestErrorWarn in coverage_gapfill_j_test.go registers with a
// frame missing Env, gets rejected, and the heartbeat never reaches the full path - this file
// registers with a complete triple to actually touch :570-572.

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgentIdentityFromContextNilAndRoundTrip(t *testing.T) {
	// nil ctx -> nil (not the control-plane entry)
	require.Nil(t, AgentIdentityFromContext(nil))
	// identity-less ctx -> nil
	require.Nil(t, AgentIdentityFromContext(context.Background()))

	// identity round-trip
	identity := &AgentIdentity{AgentID: "agent-1", GameID: "demo", Env: "prod"}
	got := AgentIdentityFromContext(withAgentIdentity(context.Background(), identity))
	require.NotNil(t, got)
	require.Equal(t, "agent-1", got.AgentID)
	require.Equal(t, "demo", got.GameID)
	require.Equal(t, "prod", got.Env)
}

// newPipeListener starts serveConn over a net.Pipe and returns three closures: write frame,
// wait for registration, and active disconnect.
func newPipeListener(t *testing.T, listener *TCPListener) (
	writeFrame func(uint32, uint32, []byte),
	waitRegistered func(string) bool,
	disconnect func(),
) {
	t.Helper()
	serverEnd, clientEnd := net.Pipe()
	t.Cleanup(func() { _ = clientEnd.Close() })
	go func() { // drain: mux response frames are written to the pipe synchronously
		buf := make([]byte, 4096)
		for {
			if _, err := clientEnd.Read(buf); err != nil {
				return
			}
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go listener.serveConn(ctx, serverEnd)

	writeFrame = func(msgID, reqID uint32, body []byte) {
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
	waitRegistered = func(agentID string) bool {
		store := listener.SessionStore()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if _, ok := store.Get(agentID); ok {
				return true
			}
			time.Sleep(10 * time.Millisecond)
		}
		return false
	}
	disconnect = func() { _ = clientEnd.Close() }
	return writeFrame, waitRegistered, disconnect
}

func TestServeConn_HeartbeatFullPathErrorDegrades(t *testing.T) {
	config := &TCPListenerConfig{Address: "127.0.0.1:0", Insecure: true}
	listener, err := NewTCPListener(config, NewAgentSessionStore(), nil, nil)
	require.NoError(t, err)

	// upstream heartbeat always fails -> full-path failure only warns, heartbeat still answered (:570-572)
	svc := newTestControlService()
	svc.SetUpstreamHandler(&mockHandler{heartbeatErr: errors.New("upstream down")})
	listener.SetHandler(svc)

	writeFrame, waitRegistered, _ := newPipeListener(t, listener)

	regReq := mustProto(t, &agentv1.RegisterRequest{
		AgentId: "agent-hb", GameId: "demo", Env: "prod",
	})
	writeFrame(protocol.MsgRegisterRequest, 1, regReq)
	require.True(t, waitRegistered("agent-hb"), "complete register must create session")

	hb := mustProto(t, &agentv1.HeartbeatRequest{AgentId: "agent-hb"})

	writeFrame(protocol.MsgHeartbeatRequest, 2, hb)
	time.Sleep(120 * time.Millisecond)

	_, still := listener.SessionStore().Get("agent-hb")
	assert.True(t, still, "heartbeat full-path failure must not evict session")
}

func TestServeConn_DisconnectReaperErrorDegrades(t *testing.T) {
	config := &TCPListenerConfig{Address: "127.0.0.1:0", Insecure: true}
	listener, err := NewTCPListener(config, NewAgentSessionStore(), nil, nil)
	require.NoError(t, err)

	// disconnect reaper always fails -> only warns, must not block session removal (:263-267)
	var reaped atomic.Int32
	listener.SetAgentDisconnectReaper(func(context.Context, string) error {
		reaped.Add(1)
		return errors.New("task db down")
	})

	writeFrame, waitRegistered, disconnect := newPipeListener(t, listener)
	regReq := mustProto(t, &agentv1.RegisterRequest{
		AgentId: "agent-reap", GameId: "demo", Env: "prod",
	})
	writeFrame(protocol.MsgRegisterRequest, 1, regReq)
	require.True(t, waitRegistered("agent-reap"))

	// active disconnect -> session removal + reaper callback fires (reaper failure only warns)
	disconnect()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if reaped.Load() > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	require.Positive(t, reaped.Load(), "disconnect reaper must fire on session removal")
	_, still := listener.SessionStore().Get("agent-reap")
	assert.False(t, still, "reaper failure must not block session removal")
}
