package server

// AGENT-002 server-side wiring tests: ControlService dispatches
// MsgDevopsSessionEvent to the relay operations surface (verifiable via
// fanout); TCPListener disconnect cleanup closes the agent's proxied
// sessions (control-plane loss = session-plane close, symmetric with the
// agent side's OnConnClosed).

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/cuihairu/croupier/core/transport"
	"github.com/cuihairu/croupier/internal/platform/devopssessions"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// devopsTestCaller is a fake agent on the devops session wire: open always
// returns ok (echoing the session ID).
type devopsTestCaller struct{}

func (devopsTestCaller) Call(_ context.Context, msgID uint32, reqBody []byte) (uint32, []byte, error) {
	req := &opsv1.DevopsSessionOpenRequest{}
	_ = proto.Unmarshal(reqBody, req)
	body, _ := proto.Marshal(&opsv1.DevopsSessionOpenResponse{Ok: true, SessionId: req.GetSessionId(), Channel: "ssh"})
	return protocol.GetResponseMsgID(msgID), body, nil
}

type devopsTestResolver struct{}

func (devopsTestResolver) ResolveAgentConn(string) (transport.SessionCaller, bool) {
	return devopsTestCaller{}, true
}

// openDevopsSession registers a proxied session via the real Open chain
// (operator=alice).
func openDevopsSession(t *testing.T, hub *devopssessions.Hub, agentID string) *devopssessions.Session {
	t.Helper()
	sess, err := hub.Open(context.Background(), devopsTestResolver{}, agentID, &opsv1.DevopsSessionOpenRequest{
		Operator: "alice", Protocol: "ssh", Host: "h", Port: 22,
	}, "alice", "demo", "prod")
	require.NoError(t, err)
	return sess
}

func TestControlServiceRoutesDevopsSessionEvent(t *testing.T) {
	hub := devopssessions.NewHub(nil)
	svc := newTestControlService()
	svc.SetDevopsSessions(hub)

	sess := openDevopsSession(t, hub, "agent-1")
	sub, ok := hub.AttachConsumer(sess.SessionID)
	require.True(t, ok)

	data, err := proto.Marshal(&opsv1.DevopsSessionEvent{SessionId: sess.SessionID, Kind: "output", Data: []byte("hi")})
	require.NoError(t, err)
	// One-way event frame: the return value is always nil (the MuxConn event
	// path discards return values and sends no reply frame).
	resp, err := svc.handleRequestAsAgent(context.Background(), protocol.MsgDevopsSessionEvent, data,
		&AgentIdentity{AgentID: "agent-1", GameID: "demo", Env: "prod"})
	require.NoError(t, err)
	require.Nil(t, resp)

	select {
	case ev := <-sub.C:
		require.Equal(t, "output", ev.GetKind())
		require.Equal(t, "hi", string(ev.GetData()))
	case <-time.After(2 * time.Second):
		t.Fatal("routed event never reached consumer")
	}

	// Unknown session / cross-agent events: silently dropped, no crash.
	resp, err = svc.handleRequestAsAgent(context.Background(), protocol.MsgDevopsSessionEvent, data,
		&AgentIdentity{AgentID: "agent-1"})
	require.NoError(t, err)
	require.Nil(t, resp)
	resp, err = svc.handleRequestAsAgent(context.Background(), protocol.MsgDevopsSessionEvent, data,
		&AgentIdentity{AgentID: "other-agent"})
	require.NoError(t, err)
	require.Nil(t, resp)

	// Bad payload: silently dropped.
	resp, err = svc.handleRequestAsAgent(context.Background(), protocol.MsgDevopsSessionEvent, []byte("{bad"),
		&AgentIdentity{AgentID: "agent-1"})
	require.NoError(t, err)
	require.Nil(t, resp)
}

// TestControlServiceDevopsEventWithoutHub verifies that with no relay wired
// (nil hub) an event frame neither crashes nor gets a reply (the event
// surface is not an audit source of truth and may be dropped).
func TestControlServiceDevopsEventWithoutHub(t *testing.T) {
	svc := newTestControlService()
	data, _ := proto.Marshal(&opsv1.DevopsSessionEvent{SessionId: "s", Kind: "output"})
	resp, err := svc.handleRequestAsAgent(context.Background(), protocol.MsgDevopsSessionEvent, data,
		&AgentIdentity{AgentID: "agent-1"})
	require.NoError(t, err)
	require.Nil(t, resp)
}

// TestTCPListenerDisconnectClosesDevopsSessions verifies that serveConn's
// disconnect cleanup closes all of the agent's proxied sessions: registration
// creates the session -> the hub pre-registers agent-1's proxied session ->
// the pipe is disconnected -> the session routing state is removed and the
// consumer receives a synthetic end.
func TestTCPListenerDisconnectClosesDevopsSessions(t *testing.T) {
	config := &TCPListenerConfig{Address: "127.0.0.1:0", Insecure: true}
	listener, err := NewTCPListener(config, NewAgentSessionStore(), nil, nil)
	require.NoError(t, err)
	svc := newTestControlService()
	listener.SetHandler(svc)

	hub := devopssessions.NewHub(nil)
	svc.SetDevopsSessions(hub)
	listener.SetDevopsSessions(hub)

	sess := openDevopsSession(t, hub, "agent-1")
	sub, ok := hub.AttachConsumer(sess.SessionID)
	require.True(t, ok)

	serverEnd, clientEnd := net.Pipe()
	defer func() { _ = clientEnd.Close() }()
	go func() { // drain: mux response frames are written to the pipe synchronously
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

	regReq, _ := proto.Marshal(&agentv1.RegisterRequest{AgentId: "agent-1", GameId: "demo", Env: "prod"})
	frame := protocol.NewMessageBody(protocol.MsgRegisterRequest, 1, regReq)
	wrapped := make([]byte, 4+len(frame))
	wrapped[0] = byte(len(frame) >> 24)
	wrapped[1] = byte(len(frame) >> 16)
	wrapped[2] = byte(len(frame) >> 8)
	wrapped[3] = byte(len(frame))
	copy(wrapped[4:], frame)
	_, werr := clientEnd.Write(wrapped)
	require.NoError(t, werr)

	// Wait for the registration to take effect.
	store := listener.SessionStore()
	deadline := time.Now().Add(2 * time.Second)
	registered := false
	for time.Now().Before(deadline) {
		if _, ok := store.Get("agent-1"); ok {
			registered = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	require.True(t, registered, "register must create agent session")

	// Disconnect: serveConn cleanup -> RemoveSession + CloseAgentSessions.
	_ = clientEnd.Close()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := hub.Get(sess.SessionID); !ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, ok = hub.Get(sess.SessionID)
	require.False(t, ok, "proxied session must be closed on agent disconnect")
	select {
	case ev := <-sub.C:
		require.Equal(t, "end", ev.GetKind())
		require.Equal(t, "agent_disconnected", ev.GetOutcome())
	default:
		t.Fatal("synthetic end event never delivered")
	}
}
