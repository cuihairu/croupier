// Package register handles registration, heartbeat liveness and reconnect (moved up from the sidecar-agent
// upstream registration chain, agent-core K2). core only owns the generic "connect -> register -> heartbeat -> reconnect"
// loop; registration payload assembly (function/process lists and other business concerns) is supplied by the
// business side via PayloadProvider, and transport construction is injected via Dialer — core does not import internal/,
// and the single source for wire types remains proto (agentv1).
package register

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	corebackoff "github.com/cuihairu/croupier/core/backoff"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
)

// Conn is the minimal upstream control connection surface (register/heartbeat/liveness/close); business-side
// extended sends (task events/metrics, etc.) retrieve the same connection via Client.Conn() and call it directly.
type Conn interface {
	Connected() bool
	Close() error
	Register(ctx context.Context, req *agentv1.RegisterRequest) (*agentv1.RegisterResponse, error)
	Heartbeat(ctx context.Context, req *agentv1.HeartbeatRequest) (*agentv1.HeartbeatResponse, error)
}

// Dialer establishes a new upstream connection (does not register internally; Client drives registration).
type Dialer func(ctx context.Context) (Conn, error)

// PayloadProvider assembles RegisterRequest on every registration (including re-registration after reconnect).
type PayloadProvider func(ctx context.Context) (*agentv1.RegisterRequest, error)

// Config configures the client; zero-value fields use defaults (aligned with the current sidecar).
type Config struct {
	AgentID string
	Dial    Dialer
	Payload PayloadProvider

	HeartbeatInterval    time.Duration // default 3s
	HeartbeatTimeout     time.Duration // per-heartbeat-call timeout, default 3s
	RequestTimeout       time.Duration // per-registration-call timeout, default 10s
	MaxHeartbeatFailures int           // reconnect after this many consecutive heartbeat failures, default 2

	// NewDialBackoff/NewSyncBackoff inject backoffs (fast tiers for tests; defaults are exponential 5s->60s
	// x1.5 / 200ms->2s, see core/backoff).
	NewDialBackoff func() corebackoff.BackOff
	NewSyncBackoff func() corebackoff.BackOff

	OnConnected func() // fires after each successful registration (may fire repeatedly, as in the current sidecar)
	Logger      *slog.Logger
}

// Client is the upstream registration client: Start runs background self-healing (reconnect on disconnect +
// reconnect after heartbeat failures + re-register after recovery) until ctx cancellation or Stop.
type Client struct {
	cfg Config
	log *slog.Logger

	mu   sync.Mutex
	conn Conn
	// published is the business-visible connection snapshot (Conn/Connected): published only after
	// registration confirmation (server ack), revoked on replacement/registration failure/disconnect/Stop. It is separate from conn
	// (the internal working connection for reconnect/heartbeat loops) — a connection that dialed successfully but is not
	// registration-confirmed must not be exposed to extended send surfaces such as task events/metrics (AUD-092).
	published     Conn
	ownerInstance string // cluster instance ID from the latest registration response (carried in heartbeats, three-way reconciliation)

	startMu         sync.Mutex
	lifecycleCtx    context.Context
	lifecycleCancel context.CancelFunc
	lifecycleWG     sync.WaitGroup
	stopOnce        sync.Once
	dialInflight    atomic.Bool
	// stopGuard is the one-shot shutdown gate set before Stop's final sequence (AUD-093, ahead of lifecycleCancel):
	// in-flight dial connection placement and business-side publication of registration acks are rejected under mu based on it —
	// a dial/ack later than Stop's return may only close the connection and exit, never revive a stopped client (no internal
	// working connection, no snapshot publication, no OnConnected, no loop restart). Atomic reads/writes are ordered consistently with
	// Stop's final sequence and business-side observations.
	stopGuard atomic.Bool
}

var ErrClientStopped = errors.New("register client stopped")

var ErrDialInProgress = errors.New("dial in progress")
