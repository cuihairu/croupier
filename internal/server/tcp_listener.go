package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tcptr "github.com/cuihairu/croupier/core/transport/tcp"
	"github.com/cuihairu/croupier/internal/platform/devopssessions"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"google.golang.org/protobuf/proto"
)

// TCPListenerConfig holds the configuration for the Server-side TCP session listener.
type TCPListenerConfig struct {
	// Address is the listen address (e.g., ":19090").
	Address string

	// Insecure controls whether TLS is disabled.
	Insecure bool

	// TLS files.
	CertFile string
	KeyFile  string
	CAFile   string

	// Timeouts.
	RecvTimeout time.Duration
	SendTimeout time.Duration

	// RequireAuth tightens agent registration credentials (AUD-040): when true the
	// listener must be in mTLS state (CAFile configured + not Insecure), otherwise
	// NewTCPListener refuses to start (fail-closed); registration also requires the
	// peer to present a verified client certificate identity. Default false = compatible with existing deployments (insecure can still start, with a WARN in the startup log that it is not hardened).
	RequireAuth bool

	// AllowedGameEnvs is the scope whitelist an agent may declare at registration
	// (AUD-040 game/env authorization): when non-empty the declared (game_id, env)
	// must hit it or registration is rejected; empty = unrestricted (legacy-compatible, finer-grained authorization deferred). Exact match on (GameID, Env).
	AllowedGameEnvs []GameEnvScope
}

// GameEnvScope is one entry of the agent registration scope whitelist (AUD-040).
// Runtime value only, no YAML/JSON decoding (decoding lives in config.ControlConfig.allowedGameEnvs).
type GameEnvScope struct {
	GameID string
	Env    string
}

// TCPListener accepts Agent TCP sessions and creates AgentSession entries.
//
// Lifecycle:
//  1. Agent dials in → first frame must be RegisterRequest
//  2. Server validates and creates AgentSession → stores in AgentSessionStore
//  3. Subsequent Heartbeat/Invoke/StartTask/CancelTask flow through MuxConn
//  4. On disconnect, session is removed from store
type TCPListener struct {
	config       *TCPListenerConfig
	listener     net.Listener
	sessionStore *AgentSessionStore
	// clusterHooks cluster ownership hooks (released on disconnect; nil = disabled).
	clusterHooks interface {
		OnAgentDisconnected(ctx context.Context, agentID string)
	}
	// agentDisconnectReaper (ARCH-014 D3): reaps the agent's non-terminal task_runs
	// to unknown when its session is removed. nil = not wired (task rows are not
	// reaped). cmd/server injects the closure over the concrete task store at assembly time.
	agentDisconnectReaper func(ctx context.Context, agentID string) error
	// devopsSessions devops session-relay operations surface (AGENT-002): when a
	// session is truly removed it closes all proxy sessions of the agent (control plane lost = session plane closed). nil = not wired.
	devopsSessions *devopssessions.Hub
	registry       *reg.Store
	handler        *ControlService // control-plane service

	wg      sync.WaitGroup
	closing chan struct{}
	// stopOnce guards the accept-loop teardown (StopAccepting). Close
	// delegates to StopAccepting before waiting on wg, so the once must
	// cover the shared teardown, not the connection wait.
	stopOnce sync.Once
	// activeConns counts live serveConn goroutines. Purely observational
	// (shutdown orchestration waits on wg); tests poll it to know a dialed
	// connection was actually accepted before exercising the wait paths.
	activeConns atomic.Int64

	// serveStarted/serveExited bracket the accept loop: Close drains the
	// loop before waiting on wg so the WaitGroup contract (the first
	// positive delta must happen-before Wait) holds structurally.
	serveStarted   chan struct{}
	serveExited    chan struct{}
	serveStartOnce sync.Once
	serveExitOnce  sync.Once

	logger *slog.Logger
}

// agentIdentityKey carries the server-verified registration identity through
// control-plane dispatch so uplink payloads cannot override Agent scope.
type agentIdentityKey struct{}

// AgentIdentity is the scope bound to a live Agent session.
type AgentIdentity struct {
	AgentID string
	GameID  string
	Env     string
}

// AgentIdentityFromContext returns the verified identity attached to an Agent
// control connection. Nil means the request did not enter through one.
func AgentIdentityFromContext(ctx context.Context) *AgentIdentity {
	if ctx == nil {
		return nil
	}
	identity, _ := ctx.Value(agentIdentityKey{}).(*AgentIdentity)
	return identity
}

func withAgentIdentity(ctx context.Context, identity *AgentIdentity) context.Context {
	return context.WithValue(ctx, agentIdentityKey{}, identity)
}

// defaultControlAddress is the Server-side Agent control-plane listen address
// used when no configuration is supplied. Kept as a named constant so tests can
// assert the default without binding the port (see TestNewTCPListener_NilConfigDefaults).
const defaultControlAddress = ":19090"

// defaultTCPListenerConfig returns config with nil fields defaulted.
//
// Split out of NewTCPListener so the defaulting contract is testable without
// binding a fixed port: a test that constructs a listener with the real default
// address fails whenever a local Server (or a parallel test) already owns it.
func defaultTCPListenerConfig(config *TCPListenerConfig) *TCPListenerConfig {
	if config != nil {
		return config
	}
	return &TCPListenerConfig{Address: defaultControlAddress, Insecure: true}
}

// NewTCPListener creates a new TCP session listener.
func NewTCPListener(config *TCPListenerConfig, sessionStore *AgentSessionStore, registry *reg.Store, logger *slog.Logger) (*TCPListener, error) {
	config = defaultTCPListenerConfig(config)
	if sessionStore == nil {
		sessionStore = NewAgentSessionStore()
	}
	if logger == nil {
		logger = slog.Default()
	}
	if registry == nil {
		registry = reg.NewStore()
	}

	// AUD-040: RequireAuth is an explicit hardening switch (tightens the insecure
	// default; existing deployments stay compatible). When set, the listener must
	// be in mTLS (CAFile configured + not plaintext), otherwise fail-closed refuses
	// to start -- "claims to authenticate but runs plaintext / server-cert-only" is not allowed. When unset, plaintext / no client-certificate verification can still start (legacy-compatible), with a WARN flagging the gap (production should harden).
	if config.RequireAuth {
		if config.Insecure || config.CAFile == "" {
			return nil, fmt.Errorf("control listener RequireAuth=true requires mTLS (CAFile configured and Insecure=false); refusing to start unauthenticated listener")
		}
	} else if config.Insecure || config.CAFile == "" {
		logger.Warn("agent control listener is not authenticated: no mTLS client-certificate verification (set control.ca + control.requireAuth=true to enforce)")
	}

	ln, err := listenTCP(config)
	if err != nil {
		return nil, err
	}

	return &TCPListener{
		config:       config,
		listener:     ln,
		sessionStore: sessionStore,
		registry:     registry,
		closing:      make(chan struct{}),
		serveStarted: make(chan struct{}),
		serveExited:  make(chan struct{}),
		logger:       logger,
	}, nil
}

// SetHandler sets the control service for processing register/heartbeat.
func (l *TCPListener) SetHandler(h *ControlService) {
	l.handler = h
}

// Serve accepts connections until ctx is done or the listener is closed.
func (l *TCPListener) Serve(ctx context.Context) error {
	l.serveStartOnce.Do(func() { close(l.serveStarted) })
	defer l.serveExitOnce.Do(func() { close(l.serveExited) })

	for {
		if tcpln, ok := l.listener.(*net.TCPListener); ok {
			_ = tcpln.SetDeadline(time.Now().Add(time.Second))
		}

		conn, err := l.listener.Accept()
		if err != nil {
			select {
			case <-l.closing:
				return nil
			default:
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
				}
				continue
			}
			return fmt.Errorf("accept: %w", err)
		}

		l.wg.Add(1)
		l.activeConns.Add(1)
		go func() {
			defer func() {
				l.activeConns.Add(-1)
				l.wg.Done()
			}()
			l.serveConn(ctx, conn)
		}()
	}
}

// serveConn handles a single Agent TCP connection.
// First frame must be RegisterRequest; subsequent frames are bidirectional.
func (l *TCPListener) serveConn(ctx context.Context, conn net.Conn) {
	remoteAddr := conn.RemoteAddr().String()
	l.logger.Info("Agent TCP connection accepted", "remote", remoteAddr)
	defer func() {
		_ = conn.Close()
		l.logger.Info("Agent TCP connection closed", "remote", remoteAddr)
	}()

	muxCfg := &tcptr.Config{
		RecvTimeout: l.config.RecvTimeout,
		SendTimeout: l.config.SendTimeout,
	}

	// AUD-040: tls.Listener defers the handshake to the first read/write, so right
	// after Accept the ConnectionState has not produced the peer certificate yet --
	// identity must be settled before the registration gate reads it, so the
	// handshake is completed explicitly here (on failure the connection is dropped;
	// a client-certificate verification failure surfaces as a TLS alert, not as a misreported registration error deep inside the connection). The handshake is deadline-bounded: a peer stuck in the handshake phase is disconnected within this budget and no goroutine hangs.
	if tlsConn, ok := conn.(*tls.Conn); ok {
		handshakeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := tlsConn.HandshakeContext(handshakeCtx)
		cancel()
		if err != nil {
			l.logger.Warn("Agent TLS handshake failed", "remote", remoteAddr, "error", err)
			return
		}
	}

	// Create a handler that dispatches through the control plane logic
	// and also tracks AgentSession lifecycle.
	handler := &agentSessionHandler{
		listener:   l,
		conn:       nil, // set below
		registered: false,
		agentID:    "",
		sessionID:  "",
		// AUD-040: peer mTLS identity (handshake already done, State.PeerCertificates non-empty);
		// the registration gate uses it to decide whether the connection carries a verified client certificate.
		peerIdentity: peerIdentityFromConn(conn),
	}

	mux := tcptr.NewMuxConn(conn, muxCfg, handler)
	handler.conn = mux

	// Run blocks until connection closes or ctx is done.
	if err := mux.Run(ctx); err != nil {
		l.logger.Debug("Agent MuxConn ended", "remote", remoteAddr, "error", err)
	}
	// Join lane workers before reading handler state: registration runs on a
	// worker goroutine, and without this wait its writes to handler fields
	// race the disconnect cleanup below.
	mux.Wait()

	// Clean up session on disconnect.
	// Use RemoveSession (not Remove) so that an old connection's cleanup
	// does not delete a newer session that replaced it during a reconnect.
	if handler.agentID != "" {
		disconnectedAt := time.Now()
		removed := l.sessionStore.RemoveSession(handler.agentID, handler.sessionID)
		if removed {
			l.logger.Info("Agent session removed on disconnect",
				"agent_id", handler.agentID,
				"session_id", handler.sessionID)
			// Clear the registry's in-memory entry synchronously (function view / lb /
			// broadcast candidates become real immediately -- zombies previously
			// lingered until ExpireAt 24h). The notAfter check blocks the race where a
			// reconnect re-register already overwrote the registry: the new registration's LastSeen is necessarily later than the disconnect time.
			if l.registry != nil && l.registry.RemoveAgentIfStale(handler.agentID, disconnectedAt) {
				l.logger.Info("Removed registry session on disconnect",
					"agent_id", handler.agentID)
			}
			if l.clusterHooks != nil {
				l.clusterHooks.OnAgentDisconnected(context.Background(), handler.agentID)
			}
			// ARCH-014 D3: after the session is truly removed, converge the agent's
			// non-terminal tasks to unknown (execution state is not established, so no
			// automatic retry). Reap failures are logged only: disconnect cleanup must not block session removal.
			if l.agentDisconnectReaper != nil {
				if err := l.agentDisconnectReaper(context.Background(), handler.agentID); err != nil {
					l.logger.Warn("task reap on agent disconnect failed",
						"agent_id", handler.agentID, "error", err)
				}
			}
			// AGENT-002: control plane lost = session plane closed -- close all proxy
			// sessions of the agent (symmetric with the agent-side OnConnClosed; the UI must reopen sessions after reconnect).
			if l.devopsSessions != nil {
				l.devopsSessions.CloseAgentSessions(handler.agentID, "agent disconnected")
			}
		} else {
			l.logger.Debug("Agent session already replaced, skipping removal",
				"agent_id", handler.agentID,
				"session_id", handler.sessionID)
		}
	}
}

// SetClusterHooks injects cluster ownership hooks (called at assembly time).
func (l *TCPListener) SetClusterHooks(h interface {
	OnAgentDisconnected(ctx context.Context, agentID string)
}) {
	l.clusterHooks = h
}

// SetAgentDisconnectReaper injects the agent-disconnect task reaper callback
// (ARCH-014 D3). At assembly time cmd/server binds the task store's
// ReapAgentNonTerminal closure; nil or zero value disables reaping.
func (l *TCPListener) SetAgentDisconnectReaper(reap func(ctx context.Context, agentID string) error) {
	l.agentDisconnectReaper = reap
}

// SetDevopsSessions injects the devops session-relay operations surface (AGENT-002).
// When a session is truly removed (not a reconnect-replacement race), it closes all proxy sessions of that agent.
func (l *TCPListener) SetDevopsSessions(h *devopssessions.Hub) {
	l.devopsSessions = h
}

// Addr returns the bound listener address.
func (l *TCPListener) Addr() string {
	if l.listener == nil {
		return ""
	}
	return l.listener.Addr().String()
}

// SessionStore returns the Agent session store.
func (l *TCPListener) SessionStore() *AgentSessionStore {
	return l.sessionStore
}

// StopAccepting closes the accept loop and waits for Serve to return, without
// waiting for already-accepted connections (ARCH-017). The graceful-shutdown
// path needs exactly this: waiting for active sessions before cancelling the
// root context deadlocks, because sessions only end after the cancel.
//
// Ordering contract: the accept loop is drained before anything may wait on
// wg (its exit implies every wg.Add already happened). Waiting concurrently
// with a first wg.Add (counter at zero) violates the WaitGroup contract and
// is reported by the race detector via the sync.WaitGroup annotations.
func (l *TCPListener) StopAccepting() error {
	var closeErr error
	l.stopOnce.Do(func() {
		close(l.closing)
		closeErr = l.listener.Close()
		select {
		case <-l.serveStarted:
			<-l.serveExited
		default:
			// Serve was never started: no connection goroutines exist.
		}
	})
	return closeErr
}

// WaitConnections waits for already-accepted connection goroutines to finish,
// bounded by ctx (ARCH-017: shutdown cleanup must be bounded, not wait
// forever on a stuck session). The caller must StopAccepting (or Close) first
// so no new connection goroutines can be added while waiting. Returns
// ctx.Err() when the bound expires before the connections drain.
func (l *TCPListener) WaitConnections(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		l.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ActiveConnections reports the number of live connection goroutines
// (observability and tests; shutdown waits on wg, not on this counter).
func (l *TCPListener) ActiveConnections() int64 {
	return l.activeConns.Load()
}

// Close stops accepting new connections and waits for active ones to finish.
// Full-join semantics: StopAccepting followed by an unbounded wg wait. The
// graceful-shutdown orchestration in cmd/server uses the split pair
// (StopAccepting + WaitConnections) so HTTP shutdown and the root cancel are
// not blocked by long-lived sessions; Close remains for callers that want a
// fully drained listener (tests, fixtures).
func (l *TCPListener) Close() error {
	closeErr := l.StopAccepting()
	l.wg.Wait()
	return closeErr
}

// IsClosed reports whether the listener has been closed.
func (l *TCPListener) IsClosed() bool {
	select {
	case <-l.closing:
		return true
	default:
		return false
	}
}

// agentSessionHandler implements transport.Handler for Agent TCP sessions.
// It processes the first frame as RegisterRequest and subsequent frames
// as normal control plane requests (Heartbeat, etc.).
type agentSessionHandler struct {
	listener   *TCPListener
	conn       *tcptr.MuxConn
	mu         sync.Mutex
	registered bool
	agentID    string
	sessionID  string // assigned on successful registration
	// peerIdentity is this connection's TLS-verified client certificate identity
	// (AUD-040): empty = plaintext connection or no CA configured (no mTLS identity).
	// With RequireAuth=true registration requires it to be non-empty (server startup already guarantees the listener is in mTLS; this is a second line of defense at the registration level).
	peerIdentity string
}

func (h *agentSessionHandler) state() (registered bool, agentID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.registered, h.agentID
}

func (h *agentSessionHandler) markRegistered(agentID, sessionID string) {
	h.mu.Lock()
	h.agentID, h.sessionID, h.registered = agentID, sessionID, true
	h.mu.Unlock()
}

// Handle processes inbound requests on an Agent TCP session.
// It enforces a strict handshake state machine:
//   - Before registration: only MsgRegisterRequest is accepted
//   - After registration: MsgRegisterRequest is rejected (duplicate registration)
//   - After registration: Heartbeat must carry the same agent_id as the session
func (h *agentSessionHandler) Handle(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
	registered, agentID := h.state()
	// Enforce handshake state machine:
	// 1. Before registration, only RegisterRequest is allowed.
	if !registered && msgID != protocol.MsgRegisterRequest {
		return nil, fmt.Errorf("protocol violation: must register first before sending %s", protocol.MsgIDString(msgID))
	}

	// 2. After initial registration, allow re-register to update functions.
	// Agent sends a full RegisterRequest on every function change (e.g. 0 then
	// 19 as SDK providers register). Treat same-agent re-register as an
	// idempotent upsert; reject if agent_id changes (anti-spoofing).
	if registered && msgID == protocol.MsgRegisterRequest {
		req := &agentv1.RegisterRequest{}
		if err := proto.Unmarshal(body, req); err != nil {
			return nil, fmt.Errorf("unmarshal RegisterRequest: %w", err)
		}
		if req.AgentId != agentID {
			return nil, fmt.Errorf("protocol violation: re-register agent_id=%q does not match registered %q",
				req.AgentId, agentID)
		}
		// Same agent: allow — fall through to handleRegister via the switch below.
	}

	// 3. After registration, Heartbeat must carry the same agent_id as the
	//    session-bound ID, preventing cross-agent ID spoofing on a live conn.
	if registered && msgID == protocol.MsgHeartbeatRequest {
		if err := h.validateHeartbeatAgentID(body); err != nil {
			return nil, err
		}
	}

	switch msgID {
	case protocol.MsgRegisterRequest:
		return h.handleRegister(ctx, body)
	case protocol.MsgHeartbeatRequest:
		return h.handleHeartbeat(ctx, body)
	default:
		// Delegate to the control service if available
		if h.listener.handler != nil {
			identity := &AgentIdentity{AgentID: agentID}
			if sess, ok := h.listener.sessionStore.Get(agentID); ok {
				identity.GameID = sess.GameID
				identity.Env = sess.Env
			}
			return h.listener.handler.TransportHandler().Handle(withAgentIdentity(ctx, identity), msgID, reqID, body)
		}
		return nil, fmt.Errorf("unsupported message type for Agent session: %s", protocol.MsgIDString(msgID))
	}
}

// validateHeartbeatAgentID ensures a Heartbeat's agent_id matches the
// agent_id bound to this session at registration time.
func (h *agentSessionHandler) validateHeartbeatAgentID(body []byte) error {
	req := &agentv1.HeartbeatRequest{}
	if err := proto.Unmarshal(body, req); err != nil {
		// Let handleHeartbeat surface the unmarshal error; do not block here.
		return nil
	}
	_, agentID := h.state()
	if req.AgentId != agentID {
		return fmt.Errorf("protocol violation: heartbeat agent_id=%q does not match registered agent_id=%q",
			req.AgentId, agentID)
	}
	return nil
}

// validateRegisterAuthorization is the AUD-040 registration credential and scope
// gate (a successful registration binds connection, scope and function table, so the gate must reject before the session is materialized):
//   - RequireAuth=true (explicit hardening after the insecure default was tightened):
//     requires the connection to carry a TLS-verified client certificate identity; plaintext
//     or certificate-less connections are refused. At startup NewTCPListener already
//     guarantees RequireAuth implies an mTLS listener (else it refuses to start), a second
//     line of defense at the registration level.
//   - AllowedGameEnvs non-empty: the declared (game_id, env) must hit the whitelist or be refused (game/env authorization); empty = unrestricted (legacy-compatible).
func (h *agentSessionHandler) validateRegisterAuthorization(agentID, gameID, env string) error {
	cfg := h.listener.config
	if cfg == nil {
		return nil
	}
	if cfg.RequireAuth && h.peerIdentity == "" {
		return fmt.Errorf("registration requires a verified mTLS client identity (agent %q)", agentID)
	}
	if len(cfg.AllowedGameEnvs) > 0 {
		for _, allowed := range cfg.AllowedGameEnvs {
			if allowed.GameID == gameID && allowed.Env == env {
				return nil
			}
		}
		return fmt.Errorf("agent %q is not authorized for game_id=%q env=%q", agentID, gameID, env)
	}
	return nil
}

func (h *agentSessionHandler) handleRegister(ctx context.Context, body []byte) ([]byte, error) {
	req := &agentv1.RegisterRequest{}
	if err := proto.Unmarshal(body, req); err != nil {
		return nil, fmt.Errorf("unmarshal RegisterRequest: %w", err)
	}

	agentID := strings.TrimSpace(req.AgentId)
	gameID := strings.TrimSpace(req.GameId)
	env := strings.TrimSpace(req.Env)
	if agentID == "" || gameID == "" || env == "" {
		return nil, fmt.Errorf("agent_id, game_id and env are required")
	}
	req.AgentId, req.GameId, req.Env = agentID, gameID, env

	// AUD-040: credential and scope authorization gate (a successful registration binds
	// connection, scope and function table, so reject before materializing the session to avoid an unauthorized agent hijacking registration).
	if err := h.validateRegisterAuthorization(agentID, gameID, env); err != nil {
		return nil, err
	}

	// Compute session TTL
	ttl := 5 * time.Minute
	if req.TtlSeconds > 0 {
		ttl = time.Duration(req.TtlSeconds) * time.Second
	}
	expireAt := time.Now().Add(ttl)

	// Create Agent session. RpcAddr is kept only as a legacy compatibility
	// mirror from the register request; the active TCP session is the primary
	// runtime route.
	sess := &AgentSession{
		conn:        h.conn,
		AgentID:     req.AgentId,
		SessionID:   fmt.Sprintf("as-%d", time.Now().UnixNano()),
		GameID:      req.GameId,
		Env:         req.Env,
		Version:     req.Version,
		ConnectedAt: time.Now(),
	}
	sess.UpdateLastSeen()

	// Store session (carries the live MuxConn for request forwarding). Fail
	// closed so a same-ID agent cannot overwrite a live session from another
	// game environment while the control-plane registry is still validating.
	if err := h.listener.sessionStore.Upsert(sess); err != nil {
		return nil, fmt.Errorf("bind agent session: %w", err)
	}
	h.markRegistered(req.AgentId, sess.SessionID)

	// Register declared functions into the dispatcher registry. The session
	// store above carries the live connection; the registry carries the
	// function table that pickAgentWithRouting consults. Without this, the
	// registry's Functions map stays empty and every dispatch fails with
	// "no live agent for function".
	remoteAddr := ""
	if h.conn != nil {
		remoteAddr = h.conn.RemoteAddr()
	}

	var regWarnings []string
	if h.listener.handler != nil {
		if rr, err := h.listener.handler.handleRegisterRequest(ctx, req, remoteAddr); err == nil {
			regWarnings = rr.GetWarnings()
		} else {
			h.listener.logger.Warn("register functions to dispatcher registry failed",
				"agent_id", req.AgentId, "error", err)
			// Registration error black-hole fix: still return success on materialize failure
			// (to avoid agent reconnect storms), but it must be reported explicitly via warnings;
			// otherwise the agent side cannot see it and callers only see "no live agent for function".
			regWarnings = append(regWarnings, "registration_materialize_failed: "+err.Error())
		}
	}

	h.listener.logger.Info("Agent registered via TCP session",
		"agent_id", req.AgentId,
		"game_id", req.GameId,
		"session_id", sess.SessionID,
		"functions", len(req.GetFunctions()),
		"remote", remoteAddr,
	)

	// Build response
	resp := &agentv1.RegisterResponse{
		SessionId: sess.SessionID,
		ExpireAt:  expireAt.Unix(),
		Warnings:  regWarnings,
	}
	return proto.Marshal(resp)
}

func (h *agentSessionHandler) handleHeartbeat(ctx context.Context, body []byte) ([]byte, error) {
	req := &agentv1.HeartbeatRequest{}
	if err := proto.Unmarshal(body, req); err != nil {
		return nil, fmt.Errorf("unmarshal HeartbeatRequest: %w", err)
	}

	// Update session last seen
	if sess, ok := h.listener.sessionStore.Get(req.AgentId); ok {
		sess.UpdateLastSeen()
	}

	// Full heartbeat path must go through ControlService: registry renewal, cluster owner
	// Touch (basis for cross-instance forwarding) and async DB persistence. The old shortcut only
	// updated sessionStore before replying -- owner table expiry after 3 minutes, topology page
	// agentCount dropping to zero and cross-instance owner resolution failures all stem from this.
	if h.listener.handler != nil {
		if _, err := h.listener.handler.handleHeartbeatRequest(ctx, req); err != nil {
			h.listener.logger.Warn("heartbeat full-path handling failed",
				"agent_id", req.AgentId, "error", err)
		}
	}

	resp := &agentv1.HeartbeatResponse{}
	return proto.Marshal(resp)
}

// listenTCP creates a net.Listener based on the config (plain or TLS).
func listenTCP(config *TCPListenerConfig) (net.Listener, error) {
	addr := tcpListenAddress(config)

	if config.Insecure {
		return net.Listen("tcp", addr)
	}

	// AUD-040: the whole handshake is completed in serveConn with a deadline-bound
	// HandshakeContext (tls.Config has no HandshakeTimeout field; the timeout is passed via
	// ctx), so a peer stuck in the handshake phase cannot hang a goroutine.
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}

	if config.CertFile != "" && config.KeyFile != "" {
		cert, err := tls.LoadX509KeyPair(config.CertFile, config.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("load server certificate: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}

	if config.CAFile != "" {
		pemBytes, err := os.ReadFile(config.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read CA file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pemBytes) {
			return nil, fmt.Errorf("append CA certificate")
		}
		tlsConfig.ClientCAs = pool
		tlsConfig.ClientAuth = tls.RequireAndVerifyClientCert
	}

	return tls.Listen("tcp", addr, tlsConfig)
}

// peerIdentityFromConn derives the peer's TLS-verified client certificate identity
// from an established connection (AUD-040). Non-TLS (plaintext) or TLS without mandatory
// client certificates (server-cert-only) return ""; a verified client certificate returns its identity string for the RequireAuth gate and log evidence.
func peerIdentityFromConn(conn net.Conn) string {
	tlsConn, ok := conn.(*tls.Conn)
	if !ok {
		return ""
	}
	state := tlsConn.ConnectionState()
	if len(state.PeerCertificates) == 0 {
		return ""
	}
	return certificateIdentity(state.PeerCertificates[0])
}

// certificateIdentity derives a stable identity string from a client certificate:
// CommonName first, then the first DNS SAN when CN is missing; with neither it cannot be derived (empty, leaving RequireAuth to reject registration).
func certificateIdentity(cert *x509.Certificate) string {
	if cert == nil {
		return ""
	}
	if cn := strings.TrimSpace(cert.Subject.CommonName); cn != "" {
		return cn
	}
	if len(cert.DNSNames) > 0 {
		if san := strings.TrimSpace(cert.DNSNames[0]); san != "" {
			return san
		}
	}
	return ""
}

// tcpListenAddress resolves the configured listener address without opening a
// socket. Keeping this separate lets callers and tests verify the default
// without making a fixed production port part of the test environment.
func tcpListenAddress(config *TCPListenerConfig) string {
	if config == nil || config.Address == "" {
		return ":19090"
	}
	return config.Address
}
