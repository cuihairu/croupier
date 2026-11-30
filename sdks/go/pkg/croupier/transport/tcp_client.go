// Package transport provides TCP transport layer for Croupier SDK.
package transport

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/cuihairu/croupier/sdks/go/pkg/croupier/protocol"
	sdkv1 "github.com/cuihairu/croupier/sdks/go/pkg/pb/croupier/sdk/v1"
	"google.golang.org/protobuf/proto"
)

const (
	frameHeaderBytes = 4
	maxFrameBytes    = 32 * 1024 * 1024 // 32 MB
)

// TCPClient represents a TCP transport client.
// It uses a single TCP connection with multiplexed request/response communication.
type TCPClient struct {
	conn       net.Conn
	config     *Config
	mu         sync.RWMutex
	pending    map[uint32]chan responseTuple
	nextReqID  uint32
	closing    chan struct{}
	once       sync.Once
	readLoopWg sync.WaitGroup
	onClose    func(err error)
	inbound    InboundHandler
	writeMu    sync.Mutex
	// negotiation locks the per-connection frame version (AUD-101): the
	// first supported inbound frame wins, outbound frames carry it.
	negotiation *protocol.Negotiation
	// dead is set once receiveLoop exits (connection dead); Calls arriving
	// after failAllPending rely on it to fail immediately, otherwise they
	// can only wait on ctx/deadline.
	dead bool

	// inbound queue and fixed worker pool: the read loop never runs business
	// logic (serial processing would cause head-of-line blocking — one slow
	// handler stalls every request on the connection).
	inbox   chan inboundTask
	inboxWg sync.WaitGroup

	// system lane (dual-lane dispatch): a dedicated queue and worker for
	// control requests (heartbeat/register/drain), capacity-isolated from the
	// business queue — the session stays alive under business overload.
	ctrlInbox chan inboundTask
	ctrlWg    sync.WaitGroup
}

// inboundTask is a pending inbound request from the Agent.
type inboundTask struct {
	msgID uint32
	reqID uint32
	body  []byte
}

type responseTuple struct {
	msgID uint32
	body  []byte
	// err non-nil means the connection is dead and the response can never
	// arrive (injected by failAllPending).
	err error
}

var errConnectionClosed = errors.New("connection closed")

// NewTCPClient creates a new TCP client with the given configuration.
func NewTCPClient(config *Config) (*TCPClient, error) {
	// Parse host and port from address if not set
	host := config.Host
	port := config.Port
	if host == "" || port == 0 {
		// Parse from Address (expected format: "host:port" or "tcp://host:port")
		addr := config.Address
		// Prefix stripping: the length must match the literal ("tls+tcp://" is
		// 10 bytes; an earlier 9-byte comparison made the condition always
		// false, so the prefix was never stripped and dialing always failed).
		if strings.HasPrefix(addr, "tcp://") {
			addr = strings.TrimPrefix(addr, "tcp://")
		} else if strings.HasPrefix(addr, "tls+tcp://") {
			addr = strings.TrimPrefix(addr, "tls+tcp://")
		}

		// Validate address is not empty after stripping protocol prefix
		if addr == "" {
			return nil, errors.New("address cannot be empty")
		}

		// Parse host:port
		var err error
		host, port, err = parseHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("parse address %s: %w", config.Address, err)
		}
	}

	// Validate host is not empty
	if host == "" {
		return nil, errors.New("host cannot be empty")
	}

	// Use JoinHostPort to properly handle IPv6 addresses
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))

	// Create connection with timeout
	dialer := &net.Dialer{
		Timeout: config.DialTimeout,
	}

	// Try to connect
	conn, err := dialer.Dial("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", addr, err)
	}

	client := &TCPClient{
		conn:        conn,
		config:      config,
		pending:     make(map[uint32]chan responseTuple),
		nextReqID:   1,
		closing:     make(chan struct{}),
		inbound:     config.InboundHandler,
		negotiation: protocol.NewNegotiation(),
	}

	// Inbound worker pool: the read loop only enqueues; business handling runs
	// concurrently on fixed workers. When the bounded queue is full, an error
	// frame is returned immediately (Agent-side failover takes over) and no
	// memory accumulates.
	if config.InboundHandler != nil {
		workers := config.InboundWorkers
		if workers <= 0 {
			workers = runtime.NumCPU()
			if workers < 2 {
				workers = 2
			}
		}
		qlen := config.InboundQLen
		if qlen <= 0 {
			// Queue capacity scales with worker count: absorbs bursts worth 4 rounds of full workers
			qlen = workers * 4
		}
		client.inbox = make(chan inboundTask, qlen)
		client.inboxWg.Add(workers)
		for i := 0; i < workers; i++ {
			go client.inboundWorker()
		}

		// System lane: small dedicated queue + single worker for control
		// requests (control handlers are cheap); never rejected — heartbeat
		// and drain remain reachable even when the business queue is full.
		client.ctrlInbox = make(chan inboundTask, 64)
		client.ctrlWg.Add(1)
		go client.ctrlWorker()
	}

	// Start receive loop
	client.readLoopWg.Add(1)
	go client.receiveLoop()

	return client, nil
}

// inboundWorker consumes the inbound queue: runs the handler and writes back
// the response frame. Handler errors still get an error response (same
// semantics as the original synchronous version; errors are not swallowed).
func (c *TCPClient) inboundWorker() {
	defer c.inboxWg.Done()
	for task := range c.inbox {
		respBody, err := c.inbound(context.Background(), task.msgID, task.reqID, task.body)
		if err != nil {
			// Even on failure the Agent must be answered: otherwise the peer blocks until timeout with no diagnostics.
			if task.msgID == protocol.MsgInvokeRequest {
				errResp := &sdkv1.InvokeResponse{
					Payload: []byte(`{"error":` + strconv.Quote(err.Error()) + `}`),
				}
				if marshaled, marshalErr := proto.Marshal(errResp); marshalErr == nil {
					respBody = marshaled
				} else {
					respBody = nil
				}
			} else {
				respBody = nil
			}
		}
		if werr := c.writeResponseFrame(task.msgID, task.reqID, respBody); werr != nil {
			slog.Warn("write response frame failed", "msg_id", protocol.MsgIDString(task.msgID), "error", werr)
		}
	}
}

// writeResponseFrame guards response frame writes with the write lock (safe
// under worker concurrency).
// C-013: write errors are no longer discarded — a write failure means the
// peer has disconnected; failAllPending immediately fails in-flight Calls
// with errConnectionClosed (the read-loop side would trigger this sooner or
// later anyway; here it happens earlier), and the error is returned to the
// caller for logging.
func (c *TCPClient) writeResponseFrame(msgID uint32, reqID uint32, respBody []byte) error {
	return c.writeResponseFrameVersion(msgID, reqID, respBody, c.negotiation.Version())
}

// writeResponseFrameVersion stamps an explicit frame version (AUD-101):
// normal responses carry the negotiated version; pre-lock rejection replies
// carry the peer's own offered version so an older peer can still read them.
func (c *TCPClient) writeResponseFrameVersion(msgID uint32, reqID uint32, respBody []byte, version uint8) error {
	frameBody := protocol.NewMessageBodyWithVersion(version, protocol.GetResponseMsgID(msgID), reqID, respBody)
	frame := make([]byte, frameHeaderBytes+len(frameBody))
	binary.BigEndian.PutUint32(frame[:frameHeaderBytes], uint32(len(frameBody)))
	copy(frame[frameHeaderBytes:], frameBody)
	c.writeMu.Lock()
	_, err := c.conn.Write(frame)
	c.writeMu.Unlock()
	if err != nil {
		c.failAllPending()
		return fmt.Errorf("write response frame: %w", err)
	}
	return nil
}

func supportedVersionsJSON() string {
	versions := protocol.SupportedVersions()
	values := make([]string, len(versions))
	for i, version := range versions {
		values[i] = strconv.Itoa(version)
	}
	return "[" + strings.Join(values, ",") + "]"
}

// parseHostPort parses a host:port string.
func parseHostPort(addr string) (string, int, error) {
	// Simple parsing for "host:port" format
	host := addr
	port := 19090 // default

	// Split by last colon
	for i := len(addr) - 1; i >= 0; i-- {
		if addr[i] == ':' {
			host = addr[:i]
			portStr := addr[i+1:]
			p := 0
			_, err := fmt.Sscanf(portStr, "%d", &p)
			if err != nil {
				return "", 0, fmt.Errorf("parse port: %w", err)
			}
			port = p
			break
		}
	}

	// Handle IPv6 addresses (remove brackets if present)
	if len(host) > 0 && host[0] == '[' && host[len(host)-1] == ']' {
		host = host[1 : len(host)-1]
	}

	return host, port, nil
}

// Call sends a request and waits for the response.
func (c *TCPClient) Call(ctx context.Context, msgID uint32, reqBody []byte) (respMsgID uint32, respBody []byte, err error) {
	// Fail immediately when the connection is dead (receiveLoop has exited);
	// without this check the call would register its pending entry after
	// failAllPending and never be woken up.
	c.mu.Lock()
	if c.dead {
		c.mu.Unlock()
		return 0, nil, errConnectionClosed
	}
	// Allocate request ID
	reqID := c.nextReqID
	c.nextReqID++

	// Create response channel
	respCh := make(chan responseTuple, 1)
	c.pending[reqID] = respCh
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, reqID)
		c.mu.Unlock()
	}()

	// Check payload size
	payloadSize := protocol.HeaderSize + len(reqBody)
	if payloadSize > maxFrameBytes {
		return 0, nil, fmt.Errorf("payload size %d exceeds maximum frame size %d", payloadSize, maxFrameBytes)
	}

	// Create frame with protocol header
	frame := make([]byte, frameHeaderBytes+payloadSize)

	// Frame length prefix (big-endian)
	binary.BigEndian.PutUint32(frame[0:4], uint32(payloadSize))

	// Protocol header — negotiated connection version (AUD-101); unlocked
	// connections stamp the local maximum (the initiator's offer).
	frame[4] = c.negotiation.Version()
	protocol.PutMsgID(frame[5:8], msgID)
	binary.BigEndian.PutUint32(frame[8:12], reqID)

	// Request body
	copy(frame[12:], reqBody)

	// Send frame
	c.writeMu.Lock()
	_, err = c.conn.Write(frame)
	c.writeMu.Unlock()
	if err != nil {
		return 0, nil, fmt.Errorf("send: %w", err)
	}

	// Wait for response
	select {
	case resp := <-respCh:
		if resp.err != nil {
			return 0, nil, resp.err
		}
		return resp.msgID, resp.body, nil
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	case <-c.closing:
		return 0, nil, errors.New("client is closing")
	}
}

// SetOnClose sets a callback that is invoked when the connection is lost.
// The callback receives the error that caused the connection to close.
func (c *TCPClient) SetOnClose(fn func(err error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onClose = fn
}

// receiveLoop receives frames from the connection and routes them to pending requests.
func (c *TCPClient) receiveLoop() {
	defer c.readLoopWg.Done()
	// When the connection dies, responses for all in-flight Calls never
	// arrive; they must be failed explicitly, otherwise waiters block until
	// their ctx deadline (callers using context.Background(), such as
	// RegisterWithAgent, would hang forever).
	defer c.failAllPending()
	defer c.notifyClose()

	frameHeader := make([]byte, frameHeaderBytes)

	for {
		select {
		case <-c.closing:
			return
		default:
		}

		// Read frame header
		_, err := io.ReadFull(c.conn, frameHeader)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				// Connection error — will be notified via onClose
			}
			return
		}

		// Parse frame size
		frameSize := binary.BigEndian.Uint32(frameHeader)
		if frameSize == 0 {
			continue
		}
		if frameSize > maxFrameBytes {
			return
		}

		// Read frame payload
		payload := make([]byte, frameSize)
		_, err = io.ReadFull(c.conn, payload)
		if err != nil {
			return
		}

		// Parse protocol header from payload
		if len(payload) < protocol.HeaderSize {
			continue
		}

		version := payload[0]
		if !c.negotiation.Accepts(version) {
			// N-1 compatibility: reject the request on an incompatible version
			// and keep the session instead of hard-disconnecting.
			// Only request frames get an error response; response/event frames cannot be replied to.
			msgID := protocol.GetMsgID(payload[1:4])
			reqID := binary.BigEndian.Uint32(payload[4:8])
			if protocol.IsRequest(msgID) {
				errResp := &sdkv1.InvokeResponse{
					Payload: []byte(fmt.Sprintf(`{"error":"unsupported protocol version: %d","supportedVersions":%s}`, version, supportedVersionsJSON())),
				}
				if marshaled, marshalErr := proto.Marshal(errResp); marshalErr == nil {
					// Rejection frames are written back with the version the peer offered (AUD-101) so the older peer can read them.
					if werr := c.writeResponseFrameVersion(msgID, reqID, marshaled, version); werr != nil {
						slog.Warn("write unsupported-version rejection failed", "version", version, "msg_id", protocol.MsgIDString(msgID), "error", werr)
					}
				}
			} else if protocol.IsResponse(msgID) {
				// Response frames with an incompatible version must not be silently
				// dropped — otherwise the waiting Call can only sit out the context
				// timeout, never learning about the version problem. Wake the waiter
				// explicitly with a version error.
				c.mu.RLock()
				ch, ok := c.pending[reqID]
				c.mu.RUnlock()
				if ok {
					vErr := fmt.Errorf("peer sent unsupported protocol version %d (supported: %s)", version, supportedVersionsJSON())
					select {
					case ch <- responseTuple{err: vErr}:
					case <-c.closing:
						return
					default:
						// Waiter already cancelled/timed out (channel full, no reader):
						// drop instead of blocking. Otherwise interleaved duplicate
						// responses and call cancellations can wedge the receive loop,
						// and later requests on the same connection never get responses.
					}
				}
			}
			slog.Warn("rejected unsupported protocol version", "version", version, "msg_id", protocol.MsgIDString(msgID))
			continue
		}

		// AUD-101: the first supported frame locks the negotiated connection
		// version; afterwards, frames deviating from the locked version are
		// handled by the same rule as unsupported (sticky) — switching versions
		// mid-connection breaks reqID pairing semantics.
		if _, nerr := c.negotiation.Offer(version); nerr != nil {
			msgID := protocol.GetMsgID(payload[1:4])
			reqID := binary.BigEndian.Uint32(payload[4:8])
			if protocol.IsRequest(msgID) {
				errResp := &sdkv1.InvokeResponse{
					Payload: []byte(fmt.Sprintf(`{"error":"conflicting frame version %d (negotiated %d)","supportedVersions":%s}`, version, c.negotiation.Version(), supportedVersionsJSON())),
				}
				if marshaled, marshalErr := proto.Marshal(errResp); marshalErr == nil {
					if werr := c.writeResponseFrameVersion(msgID, reqID, marshaled, version); werr != nil {
						slog.Warn("write conflicting-version rejection failed", "version", version, "msg_id", protocol.MsgIDString(msgID), "error", werr)
					}
				}
			} else if protocol.IsResponse(msgID) {
				// Symmetric with the unsupported branch: response frames deviating
				// from the negotiated version wake the waiter explicitly with a
				// version conflict instead of leaving the caller to sit out the
				// context timeout.
				c.mu.RLock()
				ch, ok := c.pending[reqID]
				c.mu.RUnlock()
				if ok {
					vErr := fmt.Errorf("peer sent conflicting frame version %d (negotiated %d)", version, c.negotiation.Version())
					select {
					case ch <- responseTuple{err: vErr}:
					case <-c.closing:
						return
					default:
					}
				}
			}
			slog.Warn("rejected conflicting frame version", "version", version,
				"negotiated", c.negotiation.Version(), "msg_id", protocol.MsgIDString(msgID))
			continue
		}

		msgID := protocol.GetMsgID(payload[1:4])
		reqID := binary.BigEndian.Uint32(payload[4:8])
		body := payload[8:]

		if !protocol.IsResponse(msgID) {
			c.handleInboundRequest(msgID, reqID, body)
			continue
		}

		// Route to pending request
		c.mu.RLock()
		ch, ok := c.pending[reqID]
		c.mu.RUnlock()

		if ok {
			select {
			case ch <- responseTuple{msgID: msgID, body: body}:
				// Delivered to waiting goroutine
			case <-c.closing:
				return
			default:
				// Waiter already cancelled/timed out (channel full, no reader):
				// drop instead of blocking. Blocking when duplicate responses and
				// call cancellations interleave would wedge the receive loop
				// permanently; every later request on the same connection would
				// never receive a response.
			}
		}
	}
}

// handleInboundRequest dispatches inbound requests to the proper lane (the
// read loop never runs business logic — serial processing would let one slow
// handler stall every request on the connection).
// Dual lanes: control requests (heartbeat/register/session control/drain) go
// through the system lane (dedicated queue, never rejected — the session
// stays alive and drain stays reachable when the business queue is full);
// when the business request queue is full, a busy error frame is returned
// immediately so Agent-side failover takes over instead of requests piling
// up in memory.
func (c *TCPClient) handleInboundRequest(msgID uint32, reqID uint32, body []byte) {
	if c.inbound == nil || !protocol.IsRequest(msgID) {
		return
	}
	task := inboundTask{msgID: msgID, reqID: reqID, body: body}
	if protocol.IsControlRequest(msgID) {
		// System lane: consumed by a dedicated worker. Control handlers are
		// cheap (heartbeat bookkeeping/state flips) and must not run inline in
		// the read loop (if they call back, response reads would stall).
		select {
		case c.ctrlInbox <- task:
		case <-c.closing:
		}
		return
	}
	select {
	case c.inbox <- task:
	default:
		// Queue full: reply with a busy error response (same format as handler
		// errors). busy is a terminal state handed back to the caller as-is —
		// the dispatch layer does not automatically retry on another instance
		// because of busy (preventing implicit duplicate execution of
		// non-idempotent commands); whether to retry is up to the caller
		// (CR-FIX-10).
		var respBody []byte
		if msgID == protocol.MsgInvokeRequest {
			errResp := &sdkv1.InvokeResponse{
				Payload: []byte(`{"error":"inbound queue full, retry on another instance"}`),
			}
			if marshaled, marshalErr := proto.Marshal(errResp); marshalErr == nil {
				respBody = marshaled
			}
		}
		if werr := c.writeResponseFrame(msgID, reqID, respBody); werr != nil {
			slog.Warn("write response frame failed", "msg_id", protocol.MsgIDString(msgID), "error", werr)
		}
	}
}

// ctrlWorker consumes the system lane: runs the control handler and writes
// back the response frame. Same range-based exit semantics as the business
// workers — Close closes the queue after the read loop exits.
func (c *TCPClient) ctrlWorker() {
	defer c.ctrlWg.Done()
	for task := range c.ctrlInbox {
		respBody, err := c.inbound(context.Background(), task.msgID, task.reqID, task.body)
		if err != nil {
			// Even on failure the peer must be answered: otherwise the Agent's heartbeat is judged timed out with no diagnostics.
			slog.Warn("control handler error", "msg_id", protocol.MsgIDString(task.msgID), "error", err)
		}
		if werr := c.writeResponseFrame(task.msgID, task.reqID, respBody); werr != nil {
			slog.Warn("write response frame failed", "msg_id", protocol.MsgIDString(task.msgID), "error", werr)
		}
	}
}

// failAllPending wakes every in-flight Call with a connection-dead error.
func (c *TCPClient) failAllPending() {
	c.mu.Lock()
	c.dead = true
	pending := c.pending
	c.pending = make(map[uint32]chan responseTuple)
	c.mu.Unlock()
	for _, ch := range pending {
		select {
		case ch <- responseTuple{msgID: 0, body: nil, err: errConnectionClosed}:
		default:
		}
	}
}

// Close closes the client connection.
func (c *TCPClient) Close() error {
	var closeErr error
	c.once.Do(func() {
		close(c.closing)
		closeErr = c.conn.Close()
		c.readLoopWg.Wait()
		// Reap inbound workers: close the queues (there may already be buffered
		// tasks; workers fail fast — the connection is dead and nothing can be
		// written out) and wait for all of them to exit to avoid goroutine leaks.
		if c.inbox != nil {
			close(c.inbox)
			c.inboxWg.Wait()
		}
		// The system lane is reaped the same way (the read loop has exited, no concurrent senders, close is safe).
		if c.ctrlInbox != nil {
			close(c.ctrlInbox)
			c.ctrlWg.Wait()
		}
	})
	return closeErr
}

// IsClosed returns true if the client has been closed.
func (c *TCPClient) IsClosed() bool {
	select {
	case <-c.closing:
		return true
	default:
		return false
	}
}

// notifyClose calls the onClose callback if set and the client was not
// intentionally closed. It is called as a deferred function in receiveLoop.
//
// The callback runs in its own goroutine because the caller (receiveLoop)
// is still alive when this runs — invoking Close() synchronously from the
// callback would deadlock on readLoopWg.Wait() since readLoopWg.Done()
// hasn't executed yet.
func (c *TCPClient) notifyClose() {
	// Skip notification if client was intentionally closed
	if c.IsClosed() {
		return
	}
	c.mu.RLock()
	fn := c.onClose
	c.mu.RUnlock()
	if fn != nil {
		go fn(errors.New("connection lost"))
	}
}
