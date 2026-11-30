// Package tcp provides a plain TCP transport for the Croupier wire protocol.
package tcp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	transportcore "github.com/cuihairu/croupier/core/transport"
	"github.com/cuihairu/croupier/pkg/protocol"
)

// Config holds plain TCP transport configuration.
type Config struct {
	Address string

	Insecure           bool
	CAFile             string
	CertFile           string
	KeyFile            string
	ServerName         string
	InsecureSkipVerify bool
	// VerifyConnection, when set, is invoked by both the TLS client and the
	// TLS server after the standard verification. It lets role/identity
	// checks run against the verified peer certificate (nil when Insecure).
	VerifyConnection func(state tls.ConnectionState) error

	ConnectTimeout time.Duration
	RecvTimeout    time.Duration
	SendTimeout    time.Duration

	// MuxConn dual-lane dispatch knobs (zero values use defaults).
	// Business lane: DispatchWorkers (default NumCPU, min 2) workers with a
	// BusinessQLen (default workers*4) bounded queue — saturated means an
	// inline busy frame, never unbounded memory. Control lane: ControlQLen
	// (default 64) dedicated queue, never rejects.
	DispatchWorkers int
	BusinessQLen    int
	ControlQLen     int

	// Server-side execution decoupling knobs (CR-FIX-09; zero values use
	// defaults). MaxInflightRequests bounds per-connection concurrent
	// handler executions (queued + running); a saturated business queue
	// answers busy inline instead of stalling the read loop. HandlerWorkers
	// overrides the business worker count (default NumCPU, min 2, capped by
	// MaxInflightRequests-1 so the queue never runs empty). RequestTimeout
	// gives each request's handler context a per-request deadline (0 = no
	// deadline; RecvTimeout still bounds idle reads on the connection).
	MaxInflightRequests int
	HandlerWorkers      int
	RequestTimeout      time.Duration
}

// Client implements a plain TCP request-response transport.
type Client struct {
	config  *Config
	conn    net.Conn
	closing chan struct{}
	once    sync.Once
	mu      sync.Mutex
}

var _ transportcore.Client = (*Client)(nil)

// NewClient creates a new TCP transport client and dials the remote endpoint.
func NewClient(config *Config) (*Client, error) {
	if config == nil {
		config = &Config{}
	}

	conn, err := Dial(config)
	if err != nil {
		return nil, err
	}

	return &Client{
		config:  config,
		conn:    conn,
		closing: make(chan struct{}),
	}, nil
}

// Call sends a request frame and waits for a response frame.
func (c *Client) Call(ctx context.Context, msgID uint32, reqBody []byte) (respMsgID uint32, respBody []byte, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	select {
	case <-c.closing:
		return 0, nil, fmt.Errorf("client is closing")
	default:
	}

	if deadline, ok := ctx.Deadline(); ok {
		if err := c.conn.SetDeadline(deadline); err != nil {
			return 0, nil, fmt.Errorf("set deadline: %w", err)
		}
	} else {
		if c.config.SendTimeout > 0 {
			if err := c.conn.SetWriteDeadline(time.Now().Add(c.config.SendTimeout)); err != nil {
				return 0, nil, fmt.Errorf("set write deadline: %w", err)
			}
		}
		if c.config.RecvTimeout > 0 {
			if err := c.conn.SetReadDeadline(time.Now().Add(c.config.RecvTimeout)); err != nil {
				return 0, nil, fmt.Errorf("set read deadline: %w", err)
			}
		}
	}
	defer func() {
		_ = c.conn.SetDeadline(time.Time{})
	}()

	reqID := uint32(time.Now().UnixNano())
	payload := protocol.NewMessageBody(msgID, reqID, reqBody)
	if err := writeFrame(c.conn, payload); err != nil {
		return 0, nil, fmt.Errorf("write frame: %w", err)
	}

	frame, err := readFrame(c.conn)
	if err != nil {
		return 0, nil, fmt.Errorf("read frame: %w", err)
	}

	_, respMsgID, respReqID, respBody, err := protocol.ParseMessageFromBody(frame)
	if err != nil {
		return 0, nil, fmt.Errorf("parse response: %w", err)
	}
	if respReqID != reqID {
		return 0, nil, fmt.Errorf("request ID mismatch: expected %d, got %d", reqID, respReqID)
	}

	return respMsgID, respBody, nil
}

// Send writes a one-way event frame without waiting for a response.
func (c *Client) Send(ctx context.Context, msgID uint32, body []byte) error {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	if !protocol.IsEvent(msgID) {
		return fmt.Errorf("message %s is not an event", protocol.MsgIDString(msgID))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.closing:
		return fmt.Errorf("client is closing")
	default:
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := c.conn.SetWriteDeadline(deadline); err != nil {
			return fmt.Errorf("set write deadline: %w", err)
		}
	} else if c.config.SendTimeout > 0 {
		if err := c.conn.SetWriteDeadline(time.Now().Add(c.config.SendTimeout)); err != nil {
			return fmt.Errorf("set write deadline: %w", err)
		}
	}
	defer func() { _ = c.conn.SetWriteDeadline(time.Time{}) }()
	return writeFrame(c.conn, protocol.NewMessageBody(msgID, 0, body))
}

// Close closes the client connection.
func (c *Client) Close() error {
	var closeErr error
	c.once.Do(func() {
		close(c.closing)
		closeErr = c.conn.Close()
	})
	return closeErr
}

// IsClosed reports whether the client has been closed.
func (c *Client) IsClosed() bool {
	select {
	case <-c.closing:
		return true
	default:
		return false
	}
}

// Dial creates a raw TCP or TLS connection using Config.
func Dial(config *Config) (net.Conn, error) {
	addr := normalizeAddr(config.Address)
	dialer := &net.Dialer{Timeout: config.ConnectTimeout}
	if config.ConnectTimeout == 0 {
		dialer.Timeout = 5 * time.Second
	}

	if config.Insecure {
		return dialer.Dial("tcp", addr)
	}

	tlsConfig, err := createClientTLSConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create tls config: %w", err)
	}
	return tls.DialWithDialer(dialer, "tcp", addr, tlsConfig)
}

// CreateClientTLSConfig builds a TLS client config from Config (reused on the server side via a shim).
func CreateClientTLSConfig(config *Config) (*tls.Config, error) { return createClientTLSConfig(config) }

func createClientTLSConfig(config *Config) (*tls.Config, error) {
	tlsConfig := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: config.InsecureSkipVerify,
	}
	if config.VerifyConnection != nil {
		tlsConfig.VerifyConnection = config.VerifyConnection
	}

	if config.CAFile != "" {
		caPEM, err := os.ReadFile(config.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read CA file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caPEM) {
			return nil, fmt.Errorf("append CA certificate")
		}
		tlsConfig.RootCAs = pool
	}

	if config.CertFile != "" && config.KeyFile != "" {
		cert, err := tls.LoadX509KeyPair(config.CertFile, config.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("load client certificate: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}

	if config.ServerName != "" {
		tlsConfig.ServerName = config.ServerName
	}

	return tlsConfig, nil
}

// NormalizeAddr trims whitespace and the tcp:// prefix (reused on the server side via a shim).
func NormalizeAddr(addr string) string { return normalizeAddr(addr) }

func normalizeAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	addr = strings.TrimPrefix(addr, "tcp://")
	return addr
}
