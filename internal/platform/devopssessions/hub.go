// Package devopssessions implements the server-side operational plane for devops session relay (AGENT-002):
// the panel proxies open/input/resize/close down to the devops agent through the server (reusing
// AgentSessionResolver's existing session resolution), and agent-originated DevopsSessionEvent
// messages are fanned out by sessionID to panel consumers (SSE). Bounded consumer queues, eviction
// on overflow, and a replay ring apply (for backpressure semantics, see the relay wire contract:
// when the panel cannot keep up, its stream is dropped but the session is not).
//
// Truth boundary: authorization and "who" are handled in the REST layer (operator is the identity
// authenticated by the server); allowlisting, audit pre-checks, and data-plane backpressure live in
// the agent-side Hub/Broker (no separate source of truth); this package holds only the routing state
// for which sessions the server is proxying. Losing the control plane (agent disconnect) means all
// proxied sessions of that agent are closed (symmetric with agent-side OnConnClosed).
package devopssessions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/cuihairu/croupier/core/transport"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"google.golang.org/protobuf/proto"
)

// SessionResolver resolves sessions (a structural subset of dispatch.AgentSessionResolver;
// ops proxy calls use the same source).
type SessionResolver interface {
	ResolveAgentConn(agentID string) (transport.SessionCaller, bool)
}

// wireCallTimeout is the budget for a single downlink session request (SSH setup may be slower than
// the usual RPC budget, so leave headroom aligned with the control-plane RecvTimeout of 30s).
const wireCallTimeout = 15 * time.Second

// replayCap is the replay ring capacity: SSE reconnects receive the most recent N events (output
// chunks are truncated by agent-side CastChunk, so each entry is memory-bounded; 256 ≈ one screenful).
const replayCap = 256

// consumerCap is the per-consumer queue depth. A full queue evicts that consumer (sessions and
// archives are unaffected; the panel can reconnect for replay) — the routing loop never blocks on a
// slow consumer.
const consumerCap = 256

// Consumer eviction reasons (readable after the consumer channel is closed; SSE uses them to wrap up).
const (
	// EvictOverflow: the consumer queue is full (the panel cannot keep up with output).
	EvictOverflow = "overflow"
	// EvictEnded: the session closed (explicit close / agent-reported end / agent disconnect fallback).
	EvictEnded = "session_ended"
)

// ErrSessionBusy is the input-backpressure sentinel: the agent-side input queue timed out while full
// (server-side mirror of busyReason, mapped to 429 by REST).
var ErrSessionBusy = fmt.Errorf("session busy")

// Session is the routing state for one devops session currently proxied by the server (read-only snapshot fields).
type Session struct {
	SessionID string
	AgentID   string
	Operator  string
	Protocol  string
	Host      string
	Port      int32
	GameID    string
	Env       string
	Channel   string
	CreatedAt time.Time
}

// Subscription is a panel consumer handle (SSE stream). Closing C terminates the stream; read
// EvictReason to distinguish how it ended.
type Subscription struct {
	// C is the event channel (receive-only; closing it terminates the stream).
	C <-chan *opsv1.DevopsSessionEvent
	// Replay is the replay snapshot at subscription time (most recent replayCap entries, oldest first).
	Replay []*opsv1.DevopsSessionEvent

	// ch is the send-side handle (used only by this package for fan-out and teardown).
	ch         chan *opsv1.DevopsSessionEvent
	id         uint64
	session    *trackedSession
	evictMu    sync.Mutex
	evictState string
}

// EvictReason returns the eviction reason; empty while the stream is still alive.
func (s *Subscription) EvictReason() string {
	s.evictMu.Lock()
	defer s.evictMu.Unlock()
	return s.evictState
}

func (s *Subscription) evict(reason string) {
	s.evictMu.Lock()
	s.evictState = reason
	s.evictMu.Unlock()
}

// trackedSession is the routing state for one proxied session plus its consumer set and replay ring.
type trackedSession struct {
	meta Session

	mu        sync.Mutex
	consumers map[uint64]*Subscription
	replay    []*opsv1.DevopsSessionEvent
	nextSubID uint64
	ended     bool
}

// Hub is the server-side session relay operational plane. Nil-safe: the REST layer reports
// "not wired up" for a nil hub.
type Hub struct {
	log *slog.Logger

	mu       sync.Mutex
	sessions map[string]*trackedSession // key: SessionID
	subSeq   uint64
}

// NewHub creates the relay operational plane.
func NewHub(log *slog.Logger) *Hub {
	if log == nil {
		log = slog.Default()
	}
	return &Hub{log: log, sessions: make(map[string]*trackedSession)}
}

// Open establishes a session through the agent and registers routing state. The session ID is
// generated by the server (routing truth lives on the server); the wire request carries operator (the
// server-authenticated identity, recorded in the agent audit chain; client-supplied identity is not trusted).
func (h *Hub) Open(ctx context.Context, resolver SessionResolver, agentID string, req *opsv1.DevopsSessionOpenRequest, operator, gameID, env string) (*Session, error) {
	if h == nil {
		return nil, fmt.Errorf("devops session relay not configured")
	}
	if resolver == nil {
		return nil, fmt.Errorf("session resolver unavailable")
	}
	caller, ok := resolver.ResolveAgentConn(agentID)
	if !ok {
		return nil, fmt.Errorf("agent %q not found or no active connection", agentID)
	}
	sessionID, err := newSessionID()
	if err != nil {
		return nil, fmt.Errorf("generate session id: %w", err)
	}
	req.SessionId = sessionID
	resp := &opsv1.DevopsSessionOpenResponse{}
	if err := callWire(ctx, caller, protocol.MsgDevopsSessionOpenRequest, req, resp); err != nil {
		return nil, err
	}
	if !resp.GetOk() {
		return nil, fmt.Errorf("%s", resp.GetError())
	}
	ts := &trackedSession{
		meta: Session{
			SessionID: sessionID,
			AgentID:   agentID,
			Operator:  operator,
			Protocol:  req.GetProtocol(),
			Host:      req.GetHost(),
			Port:      req.GetPort(),
			GameID:    gameID,
			Env:       env,
			Channel:   resp.GetChannel(),
			CreatedAt: time.Now(),
		},
		consumers: make(map[uint64]*Subscription),
	}
	h.mu.Lock()
	h.sessions[sessionID] = ts
	h.mu.Unlock()
	h.log.Info("devops proxy session opened", "sessionId", sessionID, "agent", agentID,
		"operator", operator, "target", fmt.Sprintf("%s:%d", req.GetHost(), req.GetPort()))
	return &ts.meta, nil
}

// List returns a snapshot of all current proxied sessions (oldest to newest by creation time).
func (h *Hub) List() []*Session {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	out := make([]*Session, 0, len(h.sessions))
	for _, ts := range h.sessions {
		meta := ts.meta
		out = append(out, &meta)
	}
	h.mu.Unlock()
	// There are few sessions (single-digit concurrent panel sessions); sorting keeps display stable.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].CreatedAt.Before(out[j-1].CreatedAt); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// Get returns a snapshot of one proxied session.
func (h *Hub) Get(sessionID string) (*Session, bool) {
	if h == nil {
		return nil, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ts, ok := h.sessions[sessionID]
	if !ok {
		return nil, false
	}
	meta := ts.meta
	return &meta, true
}

// AttachConsumer subscribes to a session's event stream (replay snapshot + live channel); returns false if the session does not exist.
func (h *Hub) AttachConsumer(sessionID string) (*Subscription, bool) {
	if h == nil {
		return nil, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ts, ok := h.sessions[sessionID]
	if !ok {
		return nil, false
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.ended {
		return nil, false
	}
	id := ts.nextSubID
	ts.nextSubID++
	ch := make(chan *opsv1.DevopsSessionEvent, consumerCap)
	sub := &Subscription{
		C:       ch,
		Replay:  append([]*opsv1.DevopsSessionEvent(nil), ts.replay...),
		ch:      ch,
		id:      id,
		session: ts,
	}
	ts.consumers[id] = sub
	return sub, true
}

// DetachConsumer unsubscribes explicitly (SSE disconnect cleanup).
func (h *Hub) DetachConsumer(sessionID string, sub *Subscription) {
	if h == nil || sub == nil {
		return
	}
	ts := sub.session
	if ts == nil {
		return
	}
	ts.mu.Lock()
	if cur, ok := ts.consumers[sub.id]; ok && cur == sub {
		delete(ts.consumers, sub.id)
	}
	ts.mu.Unlock()
}

// Input sends keyboard data downlink. Backpressure (agent-side input queue full) is normalized to ErrSessionBusy.
func (h *Hub) Input(ctx context.Context, resolver SessionResolver, sessionID string, data []byte) error {
	resp := &opsv1.DevopsSessionInputResponse{}
	err := h.callSession(ctx, resolver, sessionID, protocol.MsgDevopsSessionInputRequest,
		&opsv1.DevopsSessionInputRequest{SessionId: sessionID, Data: data}, resp)
	if err != nil {
		return err
	}
	if !resp.GetOk() {
		if resp.GetError() == "busy" {
			return ErrSessionBusy
		}
		return fmt.Errorf("%s", resp.GetError())
	}
	return nil
}

// Resize sends a window resize downlink.
func (h *Hub) Resize(ctx context.Context, resolver SessionResolver, sessionID string, cols, rows int32) error {
	resp := &opsv1.DevopsSessionResizeResponse{}
	return h.callSession(ctx, resolver, sessionID, protocol.MsgDevopsSessionResizeRequest,
		&opsv1.DevopsSessionResizeRequest{SessionId: sessionID, Cols: cols, Rows: rows}, resp)
}

// Close actively disconnects: downlink close plus local routing teardown (consumers receive an end event).
func (h *Hub) Close(ctx context.Context, resolver SessionResolver, sessionID, reason string) error {
	resp := &opsv1.DevopsSessionCloseResponse{}
	err := h.callSession(ctx, resolver, sessionID, protocol.MsgDevopsSessionCloseRequest,
		&opsv1.DevopsSessionCloseRequest{SessionId: sessionID, Reason: reason}, resp)
	// Even if the wire call fails (including an unreachable agent), local state is torn down: the session's
	// source of truth is on the agent, and a proxied session is meaningless once control is unreachable
	// (consistent with "control plane lost = session plane closed").
	h.endSession(sessionID, "closed")
	return err
}

// RouteEvent routes agent-originated events (ControlService dispatch entry point): matches a proxied
// session by (agent, sessionID), appends to the replay ring and non-blocking fans out; end events
// close the session. Unknown sessions (cleanup races / stale frames on reconnect) are silently dropped —
// the event plane is not an audit source of truth.
func (h *Hub) RouteEvent(agentID string, ev *opsv1.DevopsSessionEvent) {
	if h == nil || ev == nil {
		return
	}
	h.mu.Lock()
	ts, ok := h.sessions[ev.GetSessionId()]
	h.mu.Unlock()
	if !ok || ts.meta.AgentID != agentID {
		return
	}
	ts.mu.Lock()
	if ts.ended {
		ts.mu.Unlock()
		return
	}
	ts.replay = append(ts.replay, ev)
	if len(ts.replay) > replayCap {
		ts.replay = ts.replay[len(ts.replay)-replayCap:]
	}
	consumers := make([]*Subscription, 0, len(ts.consumers))
	for _, sub := range ts.consumers {
		consumers = append(consumers, sub)
	}
	isEnd := ev.GetKind() == "end"
	if isEnd {
		ts.ended = true
	}
	ts.mu.Unlock()

	for _, sub := range consumers {
		select {
		case sub.ch <- ev:
		default:
			// Slow consumer: evict without ending the session (backpressure semantics — what gets dropped
			// is the panel's stream, not session data; the agent-side archive remains the full source of truth).
			h.detachAndClose(ts, sub, EvictOverflow)
			h.log.Warn("devops session consumer evicted (overflow)",
				"sessionId", ev.GetSessionId(), "consumer", sub.id)
		}
	}
	if isEnd {
		h.closeAll(ts, EvictEnded)
		h.mu.Lock()
		delete(h.sessions, ev.GetSessionId())
		h.mu.Unlock()
	}
}

// CloseAgentSessions tears down all proxied sessions of a disconnected agent (TCPListener disconnect
// cleanup entry point): synthesizes an end event and fans it out for every proxied session of that
// agent (symmetric with agent-side OnConnClosed; control plane lost = session plane closed).
func (h *Hub) CloseAgentSessions(agentID, reason string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	var mine []*trackedSession
	for id, ts := range h.sessions {
		if ts.meta.AgentID == agentID {
			mine = append(mine, ts)
			delete(h.sessions, id)
		}
	}
	h.mu.Unlock()
	for _, ts := range mine {
		h.endTracked(ts, "agent_disconnected", reason)
	}
	if len(mine) > 0 {
		h.log.Info("devops proxy sessions closed on agent disconnect",
			"agent", agentID, "count", len(mine))
	}
}

// endSession closes a session (Close entry point): synthesizes an end event, fans it out, and removes the table entry.
func (h *Hub) endSession(sessionID, outcome string) {
	h.mu.Lock()
	ts, ok := h.sessions[sessionID]
	if ok {
		delete(h.sessions, sessionID)
	}
	h.mu.Unlock()
	if ok {
		h.endTracked(ts, outcome, "")
	}
}

// endTracked synthesizes an end event: first fan out to consumers (preserving order — output before end is
// already queued), then close all consumers.
func (h *Hub) endTracked(ts *trackedSession, outcome, reason string) {
	ts.mu.Lock()
	if ts.ended {
		ts.mu.Unlock()
		return
	}
	ts.ended = true
	end := &opsv1.DevopsSessionEvent{
		SessionId: ts.meta.SessionID,
		Kind:      "end",
		Outcome:   outcome,
		Data:      []byte(reason),
	}
	ts.replay = append(ts.replay, end)
	if len(ts.replay) > replayCap {
		ts.replay = ts.replay[len(ts.replay)-replayCap:]
	}
	consumers := make([]*Subscription, 0, len(ts.consumers))
	for _, sub := range ts.consumers {
		consumers = append(consumers, sub)
	}
	ts.mu.Unlock()

	for _, sub := range consumers {
		select {
		case sub.ch <- end:
		default:
		}
	}
	h.closeAll(ts, EvictEnded)
}

// closeAll closes all consumers of a session (channels closed, EvictReason=session_ended).
func (h *Hub) closeAll(ts *trackedSession, reason string) {
	ts.mu.Lock()
	consumers := make([]*Subscription, 0, len(ts.consumers))
	for _, sub := range ts.consumers {
		consumers = append(consumers, sub)
	}
	ts.consumers = make(map[uint64]*Subscription)
	ts.mu.Unlock()
	for _, sub := range consumers {
		sub.evict(reason)
		close(sub.ch)
	}
}

// detachAndClose evicts one consumer and closes its channel.
func (h *Hub) detachAndClose(ts *trackedSession, sub *Subscription, reason string) {
	ts.mu.Lock()
	if cur, ok := ts.consumers[sub.id]; ok && cur == sub {
		delete(ts.consumers, sub.id)
	}
	ts.mu.Unlock()
	sub.evict(reason)
	close(sub.ch)
}

// callSession sends a downlink request (input/resize/close) to the session owner: agentID comes from
// routing state; REST has already validated scope against the session owner.
func (h *Hub) callSession(ctx context.Context, resolver SessionResolver, sessionID string, msgID uint32, req, resp proto.Message) error {
	if h == nil {
		return fmt.Errorf("devops session relay not configured")
	}
	if resolver == nil {
		return fmt.Errorf("session resolver unavailable")
	}
	h.mu.Lock()
	ts, ok := h.sessions[sessionID]
	h.mu.Unlock()
	if !ok {
		return ErrSessionNotFound
	}
	caller, ok := resolver.ResolveAgentConn(ts.meta.AgentID)
	if !ok {
		return fmt.Errorf("agent %q not found or no active connection", ts.meta.AgentID)
	}
	return callWire(ctx, caller, msgID, req, resp)
}

// ErrSessionNotFound is an unknown session (mapped to 404 by REST).
var ErrSessionNotFound = fmt.Errorf("session not found")

// callWire performs a single downlink wire call (waits for a response frame within the timeout budget; frame decoding failure is a protocol error).
func callWire(ctx context.Context, caller transport.SessionCaller, msgID uint32, req, resp proto.Message) error {
	ctx, cancel := context.WithTimeout(ctx, wireCallTimeout)
	defer cancel()
	body, err := proto.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", protocol.MsgIDString(msgID), err)
	}
	_, respBody, err := caller.Call(ctx, msgID, body)
	if err != nil {
		return fmt.Errorf("%s: %w", protocol.MsgIDString(msgID), err)
	}
	if err := proto.Unmarshal(respBody, resp); err != nil {
		return fmt.Errorf("unmarshal %s response: %w", protocol.MsgIDString(msgID), err)
	}
	return nil
}

// newSessionID generates a server-side session ID (dops- + 16 random hex chars).
func newSessionID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "dops-" + hex.EncodeToString(buf), nil
}
