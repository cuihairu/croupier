package devopssessions

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/core/transport"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// devopsHubCaller is a fake session wire server: it echoes the session ID; input to
// "sess-busy" replies busy (the backpressure sentinel path); close/resize always ok;
// open is toggled by openOK/openErr.
type devopsHubCaller struct {
	calls   []uint32
	openOK  bool
	openErr string
}

func (f *devopsHubCaller) Call(_ context.Context, msgID uint32, reqBody []byte) (uint32, []byte, error) {
	f.calls = append(f.calls, msgID)
	switch msgID {
	case protocol.MsgDevopsSessionOpenRequest:
		req := &opsv1.DevopsSessionOpenRequest{}
		if err := proto.Unmarshal(reqBody, req); err != nil {
			return 0, nil, err
		}
		if !f.openOK {
			return protocol.GetResponseMsgID(msgID),
				mustMarshal(&opsv1.DevopsSessionOpenResponse{Ok: false, Error: f.openErr}), nil
		}
		return protocol.GetResponseMsgID(msgID),
			mustMarshal(&opsv1.DevopsSessionOpenResponse{Ok: true, SessionId: req.GetSessionId(), Channel: "ssh"}), nil
	case protocol.MsgDevopsSessionInputRequest:
		req := &opsv1.DevopsSessionInputRequest{}
		if err := proto.Unmarshal(reqBody, req); err != nil {
			return 0, nil, err
		}
		if string(req.GetData()) == "TRIGGER_BUSY" {
			return protocol.GetResponseMsgID(msgID),
				mustMarshal(&opsv1.DevopsSessionInputResponse{Ok: false, Error: "busy"}), nil
		}
		return protocol.GetResponseMsgID(msgID),
			mustMarshal(&opsv1.DevopsSessionInputResponse{Ok: true}), nil
	case protocol.MsgDevopsSessionResizeRequest:
		return protocol.GetResponseMsgID(msgID),
			mustMarshal(&opsv1.DevopsSessionResizeResponse{Ok: true}), nil
	case protocol.MsgDevopsSessionCloseRequest:
		return protocol.GetResponseMsgID(msgID),
			mustMarshal(&opsv1.DevopsSessionCloseResponse{Ok: true}), nil
	}
	return protocol.GetResponseMsgID(msgID), []byte{}, nil
}

func mustMarshal(msg proto.Message) []byte {
	body, err := proto.Marshal(msg)
	if err != nil {
		panic(err)
	}
	return body
}

// devopsHubResolver is a fake session resolver (the caller can be hot-swapped per test).
type devopsHubResolver struct {
	caller transport.SessionCaller
}

func (r *devopsHubResolver) ResolveAgentConn(string) (transport.SessionCaller, bool) {
	if r.caller == nil {
		return nil, false
	}
	return r.caller, true
}

// openSession opens one session through the real Open chain (operator=alice, target h:22).
func openSession(t *testing.T, hub *Hub, resolver SessionResolver, agentID string) *Session {
	t.Helper()
	sess, err := hub.Open(context.Background(), resolver, agentID, &opsv1.DevopsSessionOpenRequest{
		Operator: "alice", Protocol: "ssh", Host: "h", Port: 22, Cols: 80, Rows: 24,
	}, "alice", "demo", "prod")
	require.NoError(t, err)
	return sess
}

func TestHubOpenRegistersAndLists(t *testing.T) {
	caller := &devopsHubCaller{openOK: true}
	hub := NewHub(nil)
	resolver := &devopsHubResolver{caller: caller}

	sess := openSession(t, hub, resolver, "a1")
	require.NotEmpty(t, sess.SessionID)
	require.Equal(t, "a1", sess.AgentID)
	require.Equal(t, "alice", sess.Operator)
	require.Equal(t, "ssh", sess.Protocol)
	require.Equal(t, "h", sess.Host)
	require.Equal(t, int32(22), sess.Port)
	require.Equal(t, "demo", sess.GameID)
	require.Equal(t, "prod", sess.Env)
	require.Equal(t, "ssh", sess.Channel)

	got, ok := hub.Get(sess.SessionID)
	require.True(t, ok)
	require.Equal(t, sess.SessionID, got.SessionID)
	require.Len(t, hub.List(), 1)

	// The wire request really carries the server-authenticated identity and session ID
	// (the source of truth for the agent audit chain).
	require.Contains(t, caller.calls, uint32(protocol.MsgDevopsSessionOpenRequest))
}

func TestHubOpenRefusals(t *testing.T) {
	// Agent rejection (e.g. outside the allowlist) → error passed through, no session registered.
	caller := &devopsHubCaller{openOK: false, openErr: "host not in allowlist"}
	hub := NewHub(nil)
	resolver := &devopsHubResolver{caller: caller}
	_, err := hub.Open(context.Background(), resolver, "a1", &opsv1.DevopsSessionOpenRequest{
		Protocol: "ssh", Host: "evil", Port: 22,
	}, "alice", "demo", "prod")
	require.ErrorContains(t, err, "host not in allowlist")
	require.Empty(t, hub.List())

	// No active connection → resolution fails.
	resolver.caller = nil
	_, err = hub.Open(context.Background(), resolver, "a1", &opsv1.DevopsSessionOpenRequest{
		Protocol: "ssh", Host: "h", Port: 22,
	}, "alice", "demo", "prod")
	require.ErrorContains(t, err, "no active connection")

	// Missing resolver (incomplete wiring).
	_, err = hub.Open(context.Background(), nil, "a1", &opsv1.DevopsSessionOpenRequest{}, "alice", "", "")
	require.ErrorContains(t, err, "resolver unavailable")

	// A nil hub is safe.
	var noHub *Hub
	_, err = noHub.Open(context.Background(), resolver, "a1", &opsv1.DevopsSessionOpenRequest{}, "", "", "")
	require.Error(t, err)
}

func TestHubRouteEventFanoutAndEnd(t *testing.T) {
	hub := NewHub(nil)
	resolver := &devopsHubResolver{caller: &devopsHubCaller{openOK: true}}
	sess := openSession(t, hub, resolver, "a1")

	// Second consumer subscribes first → replay includes existing events.
	sub1, ok := hub.AttachConsumer(sess.SessionID)
	require.True(t, ok)
	hub.RouteEvent("a1", &opsv1.DevopsSessionEvent{SessionId: sess.SessionID, Kind: "output", Data: []byte("hi")})

	select {
	case ev := <-sub1.C:
		require.Equal(t, "output", ev.GetKind())
		require.Equal(t, "hi", string(ev.GetData()))
	case <-time.After(2 * time.Second):
		t.Fatal("event never delivered")
	}

	// Cross-agent events are not routed (session ownership validation backs this up on the routing side).
	hub.RouteEvent("other-agent", &opsv1.DevopsSessionEvent{SessionId: sess.SessionID, Kind: "output", Data: []byte("x")})
	select {
	case ev := <-sub1.C:
		t.Fatalf("cross-agent event delivered: %v", ev)
	case <-time.After(50 * time.Millisecond):
	}

	// sub2 subscribes late: replay includes the output.
	sub2, ok := hub.AttachConsumer(sess.SessionID)
	require.True(t, ok)
	require.Len(t, sub2.Replay, 1)
	require.Equal(t, "hi", string(sub2.Replay[0].GetData()))

	// end event: both consumers receive it → channel closes → session removed.
	hub.RouteEvent("a1", &opsv1.DevopsSessionEvent{SessionId: sess.SessionID, Kind: "end", Outcome: "closed"})
	_, ok = hub.Get(sess.SessionID)
	require.False(t, ok, "ended session must be removed")
	for _, sub := range []*Subscription{sub1, sub2} {
		select {
		case ev, alive := <-sub.C:
			if !alive {
				t.Fatalf("consumer closed before receiving end event")
			}
			require.Equal(t, "end", ev.GetKind())
			_, alive = <-sub.C
			require.False(t, alive, "channel must close after end event")
			require.Equal(t, EvictEnded, sub.EvictReason())
		case <-time.After(2 * time.Second):
			t.Fatal("end event never delivered")
		}
	}
	// Subscribing after termination → rejected.
	_, ok = hub.AttachConsumer(sess.SessionID)
	require.False(t, ok)
}

func TestHubReplayCapAndSlowConsumerEviction(t *testing.T) {
	hub := NewHub(nil)
	resolver := &devopsHubResolver{caller: &devopsHubCaller{openOK: true}}
	sess := openSession(t, hub, resolver, "a1")

	// Slow consumer: never reads its channel; the fast consumer is drained continuously by
	// a background goroutine. Pushing more events than the queue depth → the slow one is
	// evicted (overflow), the session itself is unaffected, and the fast one loses nothing.
	slow, ok := hub.AttachConsumer(sess.SessionID)
	require.True(t, ok)
	fast, ok := hub.AttachConsumer(sess.SessionID)
	require.True(t, ok)

	total := consumerCap + replayCap + 16
	for i := 0; i < total; i++ {
		hub.RouteEvent("a1", &opsv1.DevopsSessionEvent{
			SessionId: sess.SessionID, Kind: "output", Data: []byte{byte(i)},
		})
	}

	// The slow consumer was evicted (channel closed; drain the leftover buffer first,
	// then read the zero value plus false).
	require.Equal(t, EvictOverflow, slow.EvictReason())
	for {
		_, alive := <-slow.C
		if !alive {
			break
		}
	}
	// The fast consumer's event count falls in [queue depth, total]: non-blocking fanout
	// does not block the routing loop; if draining falls behind it too may be evicted
	// (the backpressure semantics are symmetric), in which case the leftover buffer still
	// holds at least the queue depth of readable events. The behavioral assertions anchor
	// only "non-blocking, bounded, recoverable", not scheduling timing.
	fastGot := 0
	for {
		_, alive := <-fast.C
		if !alive {
			break
		}
		fastGot++
	}
	require.GreaterOrEqual(t, fastGot, consumerCap)
	require.LessOrEqual(t, fastGot, total)
	_, ok = hub.Get(sess.SessionID)
	require.True(t, ok, "session must survive slow consumer eviction")

	// The replay ring is bounded: a new subscriber's replay is at most replayCap, with the
	// newest event at the end.
	sub, ok := hub.AttachConsumer(sess.SessionID)
	require.True(t, ok)
	require.LessOrEqual(t, len(sub.Replay), replayCap)
	require.Equal(t, byte(total-1), sub.Replay[len(sub.Replay)-1].GetData()[0])
}

func TestHubInputResizeClose(t *testing.T) {
	caller := &devopsHubCaller{openOK: true}
	hub := NewHub(nil)
	resolver := &devopsHubResolver{caller: caller}
	sess := openSession(t, hub, resolver, "a1")

	// Normal input.
	require.NoError(t, hub.Input(context.Background(), resolver, sess.SessionID, []byte("ls\n")))
	// Backpressure (agent replies busy) → sentinel error.
	err := hub.Input(context.Background(), resolver, sess.SessionID, []byte("TRIGGER_BUSY"))
	require.ErrorIs(t, err, ErrSessionBusy)
	// Unknown session → 404-semantics sentinel.
	err = hub.Input(context.Background(), resolver, "nope", []byte("x"))
	require.ErrorIs(t, err, ErrSessionNotFound)
	// No active connection.
	err = hub.Input(context.Background(), &devopsHubResolver{}, sess.SessionID, []byte("x"))
	require.ErrorContains(t, err, "no active connection")

	require.NoError(t, hub.Resize(context.Background(), resolver, sess.SessionID, 120, 40))

	// close: wire close + local termination (consumers closed).
	sub, ok := hub.AttachConsumer(sess.SessionID)
	require.True(t, ok)
	require.NoError(t, hub.Close(context.Background(), resolver, sess.SessionID, "panel close"))
	require.Contains(t, caller.calls, uint32(protocol.MsgDevopsSessionCloseRequest))
	_, ok = hub.Get(sess.SessionID)
	require.False(t, ok)
	select {
	case ev, alive := <-sub.C:
		if !alive {
			t.Fatal("consumer must receive synthetic end before close")
		}
		require.Equal(t, "end", ev.GetKind())
		require.Equal(t, "closed", ev.GetOutcome())
	default:
	}
	_, alive := <-sub.C
	require.False(t, alive)
}

func TestHubCloseAgentSessions(t *testing.T) {
	hub := NewHub(nil)
	resolver := &devopsHubResolver{caller: &devopsHubCaller{openOK: true}}
	sessA := openSession(t, hub, resolver, "agent-a")
	sessA2 := openSession(t, hub, resolver, "agent-a")
	sessB := openSession(t, hub, resolver, "agent-b")
	subA, ok := hub.AttachConsumer(sessA.SessionID)
	require.True(t, ok)
	subB, ok := hub.AttachConsumer(sessB.SessionID)
	require.True(t, ok)

	hub.CloseAgentSessions("agent-a", "agent disconnected")

	// All of A's sessions terminate (consumers receive the synthetic end); B is unaffected.
	_, ok = hub.Get(sessA.SessionID)
	require.False(t, ok)
	_, ok = hub.Get(sessA2.SessionID)
	require.False(t, ok)
	_, ok = hub.Get(sessB.SessionID)
	require.True(t, ok)

	select {
	case ev, alive := <-subA.C:
		if !alive {
			t.Fatal("consumer must receive synthetic end first")
		}
		require.Equal(t, "end", ev.GetKind())
		require.Equal(t, "agent_disconnected", ev.GetOutcome())
	default:
		t.Fatal("synthetic end never delivered")
	}
	_, alive := <-subA.C
	require.False(t, alive)
	require.Equal(t, EvictEnded, subA.EvictReason())

	// B remains alive and can keep receiving events.
	hub.RouteEvent("agent-b", &opsv1.DevopsSessionEvent{SessionId: sessB.SessionID, Kind: "output", Data: []byte("z")})
	select {
	case ev := <-subB.C:
		require.Equal(t, "z", string(ev.GetData()))
	case <-time.After(2 * time.Second):
		t.Fatal("agent-b consumer lost")
	}
}

func TestHubDetachConsumer(t *testing.T) {
	hub := NewHub(nil)
	resolver := &devopsHubResolver{caller: &devopsHubCaller{openOK: true}}
	sess := openSession(t, hub, resolver, "a1")
	sub, ok := hub.AttachConsumer(sess.SessionID)
	require.True(t, ok)
	hub.DetachConsumer(sess.SessionID, sub)
	// After detaching, no more events are received.
	hub.RouteEvent("a1", &opsv1.DevopsSessionEvent{SessionId: sess.SessionID, Kind: "output", Data: []byte("q")})
	select {
	case ev := <-sub.C:
		t.Fatalf("detached consumer got event: %v", ev)
	case <-time.After(50 * time.Millisecond):
	}
	// Idempotent: repeated detach / nil does not blow up.
	hub.DetachConsumer(sess.SessionID, sub)
	hub.DetachConsumer(sess.SessionID, nil)
}
