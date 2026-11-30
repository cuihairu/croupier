package tcp

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	transportcore "github.com/cuihairu/croupier/core/transport"
	tcptr "github.com/cuihairu/croupier/core/transport/tcp"
	"github.com/cuihairu/croupier/pkg/protocol"
)

// Server implements a plain TCP request-response transport server.
type Server struct {
	config   *Config
	listener net.Listener
	// tcpListener is the underlying TCP listener: on the TLS path listener is a
	// crypto/tls wrapper (no SetDeadline), so the accept deadline must be set on the
	// unwrapped result, or idle TLS Accept blocks forever and ctx cancellation is ignored
	// (AUD-081). May be nil (tests construct Server directly); Serve falls back to plaintext.
	tcpListener *net.TCPListener
	handler     transportcore.Handler
	closing     chan struct{}
	once        sync.Once
	wg          sync.WaitGroup

	// mu/conns tracks active connections: Close or Serve ctx cancellation (AUD-081)
	// proactively disconnects them so wg.Wait / workers are not stuck on handlers
	// blocked reading until RecvTimeout (90s interconnect stalls graceful shutdown).
	mu    sync.Mutex
	conns map[net.Conn]struct{}

	// negotiationWindow, when set (tests only), overrides the per-connection
	// accepted version window so N/N-1 mixes can be rehearsed before
	// Version1 moves (AUD-101). nil in production.
	negotiationWindow func() (uint8, uint8)
}

type connectionSessionContextKey struct{}

// ConnectionHandshakeKey is the per-connection session key used by the
// interconnect hello handshake to mark a connection as authenticated.
const ConnectionHandshakeKey = "interconnect-handshake"

// ConnectionSession carries per-connection state through Handler contexts.
// Transport ownership keeps the state bounded by the accepted connection's
// lifetime; no global registry is required.
type ConnectionSession struct {
	mu       sync.Mutex
	metadata map[string]any
}

// NewConnectionSession creates a fresh per-connection session for tests and
// callers that wire Handler contexts without an accepted net.Conn.
func NewConnectionSession() *ConnectionSession { return &ConnectionSession{} }

// WithConnectionSession attaches a session to a context (test/injection path).
func WithConnectionSession(ctx context.Context, session *ConnectionSession) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, connectionSessionContextKey{}, session)
}

// HandshakeDone reports whether the interconnect hello handshake completed.
func (s *ConnectionSession) HandshakeDone() bool {
	if s == nil {
		return false
	}
	done, _ := s.Get(ConnectionHandshakeKey)
	value, _ := done.(bool)
	return value
}

// Set stores a per-connection value.
func (s *ConnectionSession) Set(key string, value any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.metadata == nil {
		s.metadata = make(map[string]any)
	}
	s.metadata[key] = value
}

// Get loads a per-connection value.
func (s *ConnectionSession) Get(key string) (any, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.metadata[key]
	return value, ok
}

// ConnectionSessionFromContext returns the session attached to a connection.
func ConnectionSessionFromContext(ctx context.Context) *ConnectionSession {
	if ctx == nil {
		return nil
	}
	session, _ := ctx.Value(connectionSessionContextKey{}).(*ConnectionSession)
	return session
}

var _ transportcore.Server = (*Server)(nil)

// NewServer creates a new TCP transport server.
func NewServer(config *Config, handler transportcore.Handler) (*Server, error) {
	if config == nil {
		config = &Config{}
	}
	if handler == nil {
		return nil, fmt.Errorf("handler is required")
	}

	ln, tcpLn, err := listen(config)
	if err != nil {
		return nil, err
	}

	return &Server{
		config:      config,
		listener:    ln,
		tcpListener: tcpLn,
		handler:     handler,
		closing:     make(chan struct{}),
	}, nil
}

// Serve accepts and handles connections until ctx is done or the server closes.
//
// Cancellation semantics (AUD-081): plaintext and TLS behave the same -- the accept deadline is
// set on the underlying *net.TCPListener, so idle Accept unblocks within <=1s and checks ctx;
// in-flight connections are closed by the ctx watcher, so a readFrame-blocked serveConn returns
// immediately and joins its per-conn workers in the deferred teardown: bounded, no goroutine leaks.
func (s *Server) Serve(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	// The deadline must be set on the underlying TCP listener: the crypto/tls wrapper does not
	// forward SetDeadline, so asserting only s.listener misses the TLS path.
	deadlineListener := s.tcpListener
	if deadlineListener == nil {
		if tcpln, ok := s.listener.(*net.TCPListener); ok {
			deadlineListener = tcpln
		}
	}

	// ctx cancellation -> close all in-flight connections (listener exit follows the
	// Accept deadline cycle; closing/listener belongs to Close). The watcher exits with
	// Serve so no goroutine lingers for Background ctx.
	serveDone := make(chan struct{})
	defer close(serveDone)
	go func() {
		select {
		case <-ctx.Done():
			s.closeConns()
		case <-serveDone:
		}
	}()

	for {
		if deadlineListener != nil {
			_ = deadlineListener.SetDeadline(time.Now().Add(time.Second))
		}

		conn, err := s.listener.Accept()
		if err != nil {
			select {
			case <-s.closing:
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

		s.trackConn(conn)
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer s.untrackConn(conn)
			s.serveConn(ctx, conn)
		}()
	}
}

// inboundTask is a parsed request waiting for execution.
type inboundTask struct {
	msgID uint32
	reqID uint32
	body  []byte
	ctx   context.Context
	// cancel is non-nil only when RequestTimeout is set; it releases the timer after the response is written.
	cancel context.CancelFunc
}

// connWriter serializes response frame writes on one connection (read loop's inline busy
// replies and workers share a connection-level lock); frames carry the negotiated version (AUD-101).
type connWriter struct {
	mu          sync.Mutex
	conn        net.Conn
	timeout     time.Duration
	negotiation *protocol.Negotiation
}

func (w *connWriter) writeResponse(msgID uint32, reqID uint32, body []byte) error {
	frame := protocol.NewMessageBodyWithVersion(w.negotiation.Version(), protocol.GetResponseMsgID(msgID), reqID, body)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.timeout > 0 {
		_ = w.conn.SetWriteDeadline(time.Now().Add(w.timeout))
	}
	return writeFrame(w.conn, frame)
}

// writeResponseVersion stamps an explicit frame version (AUD-101): pre-lock
// rejection replies carry the peer's own offered version so an older peer
// can still read them.
func (w *connWriter) writeResponseVersion(msgID uint32, reqID uint32, body []byte, version uint8) error {
	frame := protocol.NewMessageBodyWithVersion(version, protocol.GetResponseMsgID(msgID), reqID, body)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.timeout > 0 {
		_ = w.conn.SetWriteDeadline(time.Now().Add(w.timeout))
	}
	return writeFrame(w.conn, frame)
}

const (
	// defaultMaxInflightRequests caps the per-connection business pipeline (queued + running).
	defaultMaxInflightRequests = 64
	// controlQueueLen is the control lane queue capacity (control handlers are cheap, never
	// rejected; same as the SDK client ctrlInbox).
	controlQueueLen = 64
)

// dispatchLanes derives the business lane worker count and queue capacity: queue+workers <=
// maxInflight (the max_inflight_requests cap), and queue capacity >= 1 -- otherwise the first
// requests depend on worker goroutine scheduling and can report spurious busy under low load.
func (s *Server) dispatchLanes() (workers, queueLen int) {
	maxInflight := s.config.MaxInflightRequests
	if maxInflight <= 0 {
		maxInflight = defaultMaxInflightRequests
	}
	workers = s.config.HandlerWorkers
	if workers <= 0 {
		workers = runtime.NumCPU()
		if workers < 2 {
			workers = 2
		}
	}
	if workers > maxInflight-1 {
		workers = maxInflight - 1
	}
	if workers < 1 {
		workers = 1
	}
	return workers, maxInflight - workers
}

func (s *Server) serveConn(ctx context.Context, conn net.Conn) {
	session := &ConnectionSession{}
	connCtx, cancelConn := context.WithCancel(context.WithValue(ctx, connectionSessionContextKey{}, session))

	// AUD-101: each connection negotiates its frame version independently; tests can inject a
	// future window via negotiationWindow (N/N-1 mixed-version drills); production uses the default.
	negotiation := protocol.NewNegotiation()
	if s.negotiationWindow != nil {
		minV, maxV := s.negotiationWindow()
		negotiation = protocol.NewNegotiationWindow(minV, maxV)
	}
	writer := &connWriter{conn: conn, timeout: s.config.SendTimeout, negotiation: negotiation}
	workers, queueLen := s.dispatchLanes()
	business := make(chan inboundTask, queueLen)
	control := make(chan inboundTask, controlQueueLen)
	var execWg sync.WaitGroup
	execWg.Add(workers + 1)
	for i := 0; i < workers; i++ {
		go func() {
			defer execWg.Done()
			s.executionWorker(writer, business)
		}()
	}
	go func() {
		defer execWg.Done()
		s.executionWorker(writer, control)
	}()

	// Teardown order is what makes exit safe: close the connection first (unblocking
	// write-blocked workers), then cancel queued/in-flight ctxs (ctx-aware handlers return
	// fast), and finally close the queues so workers drain, exit, and are joined.
	defer func() {
		_ = conn.Close()
		cancelConn()
		close(business)
		close(control)
		execWg.Wait()
	}()

	for {
		select {
		case <-connCtx.Done():
			return
		case <-s.closing:
			return
		default:
		}

		if s.config.RecvTimeout > 0 {
			_ = conn.SetReadDeadline(time.Now().Add(s.config.RecvTimeout))
		}

		frame, err := readFrame(conn)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}

		version, msgID, reqID, body, err := protocol.ParseMessageFromBody(frame)
		if err != nil {
			return
		}
		if !negotiation.Accepts(version) {
			// Reject request frames only (same rule as core mux/SDK clients): replying to a
			// response frame fakes a response to an unsent request; replying to a one-way event could start a response loop.
			if protocol.IsRequest(msgID) {
				// Central encoding (AUD-002): the version-rejection document is produced by the
				// standard encoder in an InvokeResponse (SDK reads payload and reports the range);
				// use the peer's offered version (AUD-101) so old peers can read it.
				rejection := tcptr.InvokeVersionRejectedBody(int(version), protocol.SupportedVersions())
				_ = writer.writeResponseVersion(msgID, reqID, rejection, version)
			}
			slog.Warn("rejected unsupported protocol version", "version", version, "msg_id", protocol.MsgIDString(msgID))
			continue
		}

		// AUD-101: the first supported frame locks the negotiated version; later frames deviating
		// from it are rejected the same way (sticky), so mid-session switches cannot break pairing.
		if _, err := negotiation.Offer(version); err != nil {
			if protocol.IsRequest(msgID) {
				rejection := tcptr.InvokeVersionRejectedBody(int(version), protocol.SupportedVersions())
				_ = writer.writeResponseVersion(msgID, reqID, rejection, version)
			}
			slog.Warn("rejected conflicting frame version", "version", version,
				"negotiated", negotiation.Version(), "msg_id", protocol.MsgIDString(msgID))
			continue
		}

		// Execution decoupled (CR-FIX-09): the read loop never runs handlers -- a synchronous
		// Handle would let a slow handler stall the whole connection (starving control frames
		// such as heartbeat/cancel). Two lanes (same rule as core mux/SDK clients): control
		// requests use a dedicated lane, never rejected; a full business queue gets busy
		// immediately, so the read loop never blocks, memory does not grow, in-flight stays <= queue+workers.
		task := inboundTask{msgID: msgID, reqID: reqID, body: body}
		if s.config.RequestTimeout > 0 {
			task.ctx, task.cancel = context.WithTimeout(connCtx, s.config.RequestTimeout)
		} else {
			task.ctx = connCtx
		}
		if protocol.IsControlRequest(msgID) {
			select {
			case control <- task:
			case <-connCtx.Done():
				if task.cancel != nil {
					task.cancel()
				}
				return
			}
			continue
		}
		select {
		case business <- task:
		default:
			if task.cancel != nil {
				task.cancel()
			}
			slog.Warn("inbound queue full, answering busy", "msg_id", protocol.MsgIDString(msgID), "req_id", reqID, "max_inflight", queueLen+workers)
			_ = writer.writeResponse(msgID, reqID, busyResponseBody(msgID))
		}
	}
}

// executionWorker consumes one lane: it runs handlers and writes response frames (out of
// order is fine; the protocol pairs them by reqID). Handler errors still yield an error
// response (original synchronous semantics): errors are not swallowed, and the real error is logged for diagnosis.
func (s *Server) executionWorker(w *connWriter, queue <-chan inboundTask) {
	for task := range queue {
		respBody, handleErr := s.handler.Handle(task.ctx, task.msgID, task.reqID, task.body)
		if handleErr != nil {
			// Log the real error so it is diagnosable. The failure response is
			// encoded centrally (AUD-002): error text goes through the standard
			// JSON encoder and the response carries the failure channel of the
			// RPC's own wire type, so a client never reads a zero-value success.
			slog.Error("rpc handler error", "msg_id", protocol.MsgIDString(task.msgID), "error", handleErr)
			respBody = tcptr.RPCFailureBody(task.msgID, handleErr.Error())
		}
		_ = w.writeResponse(task.msgID, task.reqID, respBody)
		if task.cancel != nil {
			task.cancel()
		}
	}
}

// busyResponseBody is the immediate rejection body when the business queue is full.
// Central encoding (AUD-002): RPCs with a failure channel return a typed `Success:false`
// response clients recognize; those without return nil (empty body; boundary in core/transport/tcp/rpc_error.go).
func busyResponseBody(msgID uint32) []byte {
	return tcptr.RPCFailureBody(msgID, "inbound queue full, retry on another instance")
}

// trackConn registers an accepted connection for Close-time shutdown.
func (s *Server) trackConn(conn net.Conn) {
	s.mu.Lock()
	if s.conns == nil {
		s.conns = map[net.Conn]struct{}{}
	}
	s.conns[conn] = struct{}{}
	s.mu.Unlock()
}

func (s *Server) untrackConn(conn net.Conn) {
	s.mu.Lock()
	delete(s.conns, conn)
	s.mu.Unlock()
}

// closeConns closes all tracked in-flight connections. Blocking readFrame
// calls fail immediately, and serveConn's deferred teardown closes both
// dispatch queues and joins its workers -- this is what bounds shutdown for
// both ctx cancellation and Close (without it, an idle connection with no
// RecvTimeout pins serveConn + worker goroutines until process exit).
func (s *Server) closeConns() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for conn := range s.conns {
		_ = conn.Close()
	}
}

// Close stops accepting new connections and unblocks active handlers by
// closing their connections -- wg.Wait otherwise waits out the full
// RecvTimeout on idle connections.
func (s *Server) Close() error {
	var closeErr error
	s.once.Do(func() {
		close(s.closing)
		closeErr = s.listener.Close()
		s.closeConns()
		s.wg.Wait()
	})
	return closeErr
}

// IsClosed reports whether the server has been closed.
func (s *Server) IsClosed() bool {
	select {
	case <-s.closing:
		return true
	default:
		return false
	}
}

// Addr returns the bound server address.
func (s *Server) Addr() string {
	if s.listener == nil {
		return ""
	}
	return s.listener.Addr().String()
}

// listen opens the listener and returns (wrapped listener, underlying *net.TCPListener,
// error). On the TLS path tls.NewListener wraps the self-built TCP listener; the second
// return is the unwrapped listener -- the crypto/tls wrapper does not forward SetDeadline,
// so Serve's accept deadline can only be set there; on the plaintext path both are the same.
func listen(config *Config) (net.Listener, *net.TCPListener, error) {
	addr := normalizeAddr(config.Address)
	if addr == "" {
		addr = defaultAddress()
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	// net.Listen("tcp") always returns *net.TCPListener; the assertion only obtains the concrete
	// type. On failure tcpLn is nil and Serve falls back to a plaintext assertion on listener.
	tcpLn, _ := ln.(*net.TCPListener)

	if config.Insecure {
		return ln, tcpLn, nil
	}

	tlsConfig, err := tcptr.ServerTLSConfig(config)
	if err != nil {
		_ = ln.Close()
		return nil, nil, fmt.Errorf("create tls config: %w", err)
	}
	return tls.NewListener(ln, tlsConfig), tcpLn, nil
}

// createServerTLSConfig preserves the package-local entry point for the
// shared TLS listener configuration in core/transport/tcp.
func createServerTLSConfig(config *Config) (*tls.Config, error) { return tcptr.ServerTLSConfig(config) }

// BuildServerTLSConfig forwards to the shared TLS listener configuration.
func BuildServerTLSConfig(certFile, keyFile, caFile string, insecureSkipVerify bool) (*tls.Config, error) {
	return tcptr.BuildServerTLSConfig(certFile, keyFile, caFile, insecureSkipVerify)
}

// defaultAddress returns the listen address used when Config.Address is
// empty. Defaults to 127.0.0.1:19090; CROUPIER_TCP_ADDR overrides it so
// tests (and constrained environments) can pick a free port.
func defaultAddress() string {
	if addr := strings.TrimSpace(os.Getenv("CROUPIER_TCP_ADDR")); addr != "" {
		return addr
	}
	return "127.0.0.1:19090"
}
