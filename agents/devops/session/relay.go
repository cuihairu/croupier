package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"google.golang.org/protobuf/proto"
)

// AGENT-002 session relay surface: connects server-down session control requests (open/input/resize/
// close) to this package's Broker/Hub establishment chain and data plane, and sends session output/end as
// single-shot event frames uplink. Authorization and "who" are decided on the server side (the operator is an
// identity authenticated by the server); allowlist / pre-audit / backpressure / disconnect cleanup all reuse the Hub's
//
// existing chain — the relay does not establish a separate source of truth.
// Control-plane loss (disconnect) = session plane closed (OnConnClosed → Hub.Close): bastion host
// security default — when the operator no longer has an auditable authorization channel, interactive sessions do not survive. After reconnect,

// the server must open the session again; this package does not continue sessions across connections.
type Relay struct {
	hub *Hub
	log *slog.Logger

	// Relay is the agent-side handler for server-down session requests (transportcore.Handler).
	// send is the uplink event channel (replaced by the runner on reconnect; nil = control plane not connected, writing output
	sendMu sync.RWMutex
	send   func(ctx context.Context, msgID uint32, msg proto.Message) error

	// reports an error — the consumer is detached by Attach timeout; the session and archive are unaffected).
	hubMu sync.RWMutex
}

// hubMu guards rebinding hub during assembly (registration first, hub created later).
// NewRelay assembles the relay and installs the session cleanup callback (end event uplink). hub may be nil (during
func NewRelay(hub *Hub, log *slog.Logger) *Relay {
	if log == nil {
		log = slog.Default()
	}
	r := &Relay{hub: hub, log: log}
	if hub != nil {
		r.bindHub(hub)
	}
	return r
}

// runner registration: if the session plane is not enabled, open honestly reports "session plane closed"), then SetHub connects it.
func (r *Relay) SetHub(hub *Hub) {
	r.hubMu.Lock()
	r.hub = hub
	r.hubMu.Unlock()
	if hub != nil {
		r.bindHub(hub)
	}
}

// SetHub connects the session plane (called by the runner after Hub assembly; nil = detach, open rejects).
func (r *Relay) hubSnapshot() *Hub {
	r.hubMu.RLock()
	defer r.hubMu.RUnlock()
	return r.hub
}

// hubSnapshot is the current session plane (read concurrently by Handle lane workers, written by the assembly thread).
func (r *Relay) bindHub(hub *Hub) {
	hub.SetEndCallback(func(sessionID, outcome string) {
		r.sendEvent(&opsv1.DevopsSessionEvent{SessionId: sessionID, Kind: "end", Outcome: outcome})
	})
}

// bindHub installs the session cleanup callback (end event uplink). Called only by the assembly thread (Run's assembly section).
func (r *Relay) SetSender(send func(ctx context.Context, msgID uint32, msg proto.Message) error) {
	r.sendMu.Lock()
	r.send = send
	r.sendMu.Unlock()
}

// SetSender rebinds the uplink channel (called by the runner after reconnect; nil = disconnected).
func (r *Relay) sender() func(ctx context.Context, msgID uint32, msg proto.Message) error {
	r.sendMu.RLock()
	defer r.sendMu.RUnlock()
	return r.send
}

// sender snapshot read.
// sendEvent sends one session event uplink (best effort: dropped when the control plane is disconnected or the write fails —
// the output plane is not the audit source of truth; auditing goes through execlog; end events are best effort too, with a
func (r *Relay) sendEvent(ev *opsv1.DevopsSessionEvent) {
	send := r.sender()
	if send == nil {
		return
	}
	if err := send(context.Background(), protocol.MsgDevopsSessionEvent, ev); err != nil {
		r.log.Debug("devops relay event send failed", "sessionId", ev.GetSessionId(),
			"kind", ev.GetKind(), "error", err.Error())
	}
}

// disconnect fallback convergence on the server side).
// Handle implements transportcore.Handler: server-down session request → establishment chain / data plane,
// reply with a frame. Unknown messages get an empty frame (not an error — replying with an error makes the read loop
func (r *Relay) Handle(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
	switch msgID {
	case protocol.MsgDevopsSessionOpenRequest:
		req := &opsv1.DevopsSessionOpenRequest{}
		if err := proto.Unmarshal(body, req); err != nil {
			return proto.Marshal(&opsv1.DevopsSessionOpenResponse{Ok: false, Error: "bad request"})
		}
		return proto.Marshal(r.open(ctx, req))
	case protocol.MsgDevopsSessionInputRequest:
		req := &opsv1.DevopsSessionInputRequest{}
		if err := proto.Unmarshal(body, req); err != nil {
			return proto.Marshal(&opsv1.DevopsSessionInputResponse{Ok: false, Error: "bad request"})
		}
		return proto.Marshal(r.input(req))
	case protocol.MsgDevopsSessionResizeRequest:
		req := &opsv1.DevopsSessionResizeRequest{}
		if err := proto.Unmarshal(body, req); err != nil {
			return proto.Marshal(&opsv1.DevopsSessionResizeResponse{Ok: false, Error: "bad request"})
		}
		return proto.Marshal(r.resize(req))
	case protocol.MsgDevopsSessionCloseRequest:
		req := &opsv1.DevopsSessionCloseRequest{}
		if err := proto.Unmarshal(body, req); err != nil {
			return proto.Marshal(&opsv1.DevopsSessionCloseResponse{Ok: false, Error: "bad request"})
		}
		return proto.Marshal(r.close(req))
	default:
		return nil, nil
	}
}

// drop the link for protocol violation); the server-side Call reports "unsupported" on frame decode failure.
// open runs the full establishment chain (validation → allowlist → pre-audit → channel Open → archive + data pump), and attaches
func (r *Relay) open(ctx context.Context, req *opsv1.DevopsSessionOpenRequest) *opsv1.DevopsSessionOpenResponse {
	hub := r.hubSnapshot()
	if hub == nil {
		return &opsv1.DevopsSessionOpenResponse{Ok: false, Error: "devops session plane disabled"}
	}
	sess, err := hub.Open(ctx, SessionRequest{
		SessionID: req.GetSessionId(),
		Protocol:  Protocol(req.GetProtocol()),
		Host:      req.GetHost(),
		Port:      int(req.GetPort()),
		Operator:  req.GetOperator(),
		Cols:      int(req.GetCols()),
		Rows:      int(req.GetRows()),
	})
	if err != nil {
		return &opsv1.DevopsSessionOpenResponse{Ok: false, Error: err.Error()}
	}
	// the output consumer to the uplink event stream.
	detach, ok := sess.Attach(&relayOutputWriter{relay: r, sessionID: sess.ID()})
	if !ok {
		_ = sess.Close()
		return &opsv1.DevopsSessionOpenResponse{Ok: false, Error: "session closed while attaching"}
	}
	_ = detach // Output fan-out → uplink event frame (chunks are already truncated by CastChunk, so a single frame has bounded memory).
	return &opsv1.DevopsSessionOpenResponse{
		Ok:        true,
		SessionId: sess.ID(),
		Channel:   sess.Meta().Channel,
	}
}

// On session cleanup, cleanup removes all consumers uniformly; no explicit detach needed
func (r *Relay) input(req *opsv1.DevopsSessionInputRequest) *opsv1.DevopsSessionInputResponse {
	ls, ok := r.hubSnapshot().Get(req.GetSessionId())
	if !ok {
		return &opsv1.DevopsSessionInputResponse{Ok: false, Error: "session not found"}
	}
	if err := ls.Write(req.GetData()); err != nil {
		return &opsv1.DevopsSessionInputResponse{Ok: false, Error: busyReason(err)}
	}
	return &opsv1.DevopsSessionInputResponse{Ok: true}
}

// input keyboard data enters a bounded queue (full-timeout returns busy — backpressure passed through to the server/panel).
func (r *Relay) resize(req *opsv1.DevopsSessionResizeRequest) *opsv1.DevopsSessionResizeResponse {
	ls, ok := r.hubSnapshot().Get(req.GetSessionId())
	if !ok {
		return &opsv1.DevopsSessionResizeResponse{Ok: false, Error: "session not found"}
	}
	if err := ls.Resize(int(req.GetCols()), int(req.GetRows())); err != nil {
		return &opsv1.DevopsSessionResizeResponse{Ok: false, Error: err.Error()}
	}
	return &opsv1.DevopsSessionResizeResponse{Ok: true}
}

// resize adjusts the remote pty window and archives the event (for replay following).
func (r *Relay) close(req *opsv1.DevopsSessionCloseRequest) *opsv1.DevopsSessionCloseResponse {
	ls, ok := r.hubSnapshot().Get(req.GetSessionId())
	if !ok {
		return &opsv1.DevopsSessionCloseResponse{Ok: false, Error: "session not found"}
	}
	if err := ls.Close(); err != nil {
		return &opsv1.DevopsSessionCloseResponse{Ok: false, Error: err.Error()}
	}
	return &opsv1.DevopsSessionCloseResponse{Ok: true}
}

// close actively disconnects and triggers the full disconnect cleanup chain (end event uplink via the cleanup callback).
// OnConnClosed convergence on control-plane loss: close all active sessions (cleanup chain includes end audit and best-effort
func (r *Relay) OnConnClosed() {
	hub := r.hubSnapshot()
	if hub == nil {
		return
	}
	if err := hub.Close(); err != nil {
		r.log.Warn("devops relay closed sessions on control loss", "error", err.Error())
	}
}

// end event uplink). The server must open sessions again after reconnect.
// busyReason normalizes input backpressure semantics: full timeout (ErrSessionBusy sentinel) reports "busy",
func busyReason(err error) string {
	if errors.Is(err, ErrSessionBusy) {
		return "busy"
	}
	return err.Error()
}

// everything else passes through (session closed, etc.).
// relayOutputWriter consumer write endpoint for session output → uplink event frames (attached via Attach).
type relayOutputWriter struct {
	relay     *Relay
	sessionID string
}

func (w *relayOutputWriter) Write(p []byte) (int, error) {
	send := w.relay.sender()
	if send == nil {
		return 0, fmt.Errorf("control conn not connected")
	}
	ev := &opsv1.DevopsSessionEvent{SessionId: w.sessionID, Kind: "output", Data: append([]byte(nil), p...)}
	if err := send(context.Background(), protocol.MsgDevopsSessionEvent, ev); err != nil {
		return 0, err
	}
	return len(p), nil
}
