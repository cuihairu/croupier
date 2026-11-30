// Package controlconn provides the shared upstream control connection used by
// core-tier agents (a core/register.Conn adapter backed by
// core/transport/tcp.Client). Semantics mirror the tcpControlClient in
// internal/app/agent (Register/Heartbeat go over the agentv1 wire), but the
// dependency surface stays inside the agents/*→core/*→proto invariant: no
// import of internal/.
package controlconn

import (
	"context"
	"fmt"
	"sync"
	"time"

	transportcore "github.com/cuihairu/croupier/core/transport"
	"github.com/cuihairu/croupier/core/transport/tcp"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"google.golang.org/protobuf/proto"
)

// TLS configures the upstream-channel TLS (semantics match the outboundTLS
// block in configs/agent.yaml).
// nil / Enabled=false → plain insecure connection.
type TLS struct {
	Enabled            bool   `yaml:"enabled" json:"enabled"`
	CertFile           string `yaml:"certFile" json:"certFile"`
	KeyFile            string `yaml:"keyFile" json:"keyFile"`
	CAFile             string `yaml:"caFile" json:"caFile"`
	ServerName         string `yaml:"serverName" json:"serverName"`
	InsecureSkipVerify bool   `yaml:"insecureSkipVerify" json:"insecureSkipVerify"`
}

// Conn is the upstream control connection; it implements core/register.Conn.
type Conn struct {
	client *tcp.Client
}

// Dial establishes the upstream control connection (unregistered; registration
// is driven by core/register.Client).
func Dial(addr string, tlsCfg *TLS) (*Conn, error) {
	cfg := &tcp.Config{
		Address:        normalizeAddr(addr),
		Insecure:       tlsCfg == nil || !tlsCfg.Enabled,
		ConnectTimeout: 5 * time.Second,
		RecvTimeout:    30 * time.Second,
		SendTimeout:    10 * time.Second,
	}
	if tlsCfg != nil && tlsCfg.Enabled {
		cfg.CertFile = tlsCfg.CertFile
		cfg.KeyFile = tlsCfg.KeyFile
		cfg.CAFile = tlsCfg.CAFile
		cfg.ServerName = tlsCfg.ServerName
		cfg.InsecureSkipVerify = tlsCfg.InsecureSkipVerify
	}
	client, err := tcp.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("dial control %s: %w", addr, err)
	}
	return &Conn{client: client}, nil
}

// Connected reports whether the connection is alive.
func (c *Conn) Connected() bool { return c != nil && c.client != nil && !c.client.IsClosed() }

// Close closes the connection (idempotent).
func (c *Conn) Close() error {
	if c == nil || c.client == nil {
		return nil
	}
	return c.client.Close()
}

// Register performs the online registration.
func (c *Conn) Register(ctx context.Context, req *agentv1.RegisterRequest) (*agentv1.RegisterResponse, error) {
	resp := &agentv1.RegisterResponse{}
	if err := c.call(ctx, protocol.MsgRegisterRequest, req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// Heartbeat sends a liveness heartbeat.
func (c *Conn) Heartbeat(ctx context.Context, req *agentv1.HeartbeatRequest) (*agentv1.HeartbeatResponse, error) {
	resp := &agentv1.HeartbeatResponse{}
	if err := c.call(ctx, protocol.MsgHeartbeatRequest, req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// SendAlertReport reports a capture rule-hit alert (stored idempotently in
// the server-side alerts table).
func (c *Conn) SendAlertReport(ctx context.Context, req *opsv1.CaptureRuleHitReport) (*opsv1.CaptureRuleHitAck, error) {
	resp := &opsv1.CaptureRuleHitAck{}
	if err := c.call(ctx, protocol.MsgAlertEventRequest, req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// SendProbeEvent sends a probe result through the shared Agent session's existing AlertEvent wire.
func (c *Conn) SendProbeEvent(ctx context.Context, req *opsv1.AlertEvent) error {
	return c.notify(ctx, protocol.MsgAlertEvent, req)
}

// PullProbePolicy pulls the latest game/env-scoped probe sampling policy.
func (c *Conn) PullProbePolicy(ctx context.Context, req *opsv1.ProbePolicyConfigRequest) (*opsv1.ProbePolicyConfigResponse, error) {
	resp := &opsv1.ProbePolicyConfigResponse{}
	if err := c.call(ctx, protocol.MsgProbePolicyRequest, req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// PullSyntheticsTargets pulls the latest game/env-scoped synthetics
// target list (config_versions synthetics.targets; configsync pull).
func (c *Conn) PullSyntheticsTargets(ctx context.Context, req *opsv1.SyntheticsTargetsConfigRequest) (*opsv1.SyntheticsTargetsConfigResponse, error) {
	resp := &opsv1.SyntheticsTargetsConfigResponse{}
	if err := c.call(ctx, protocol.MsgSyntheticsTargetsConfigRequest, req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// PullCaptureGates pulls the downstream capture gate-rule configuration (the
// server reads capture.gates from config_versions; an empty version string =
// nothing published, the agent keeps its current state).
func (c *Conn) PullCaptureGates(ctx context.Context, req *opsv1.CaptureGatesConfigRequest) (*opsv1.CaptureGatesConfigResponse, error) {
	resp := &opsv1.CaptureGatesConfigResponse{}
	if err := c.call(ctx, protocol.MsgCaptureConfigRequest, req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// PullDevopsAllowlist pulls the downstream devops session allowlist
// configuration (the server reads devops.allowlist from config_versions; an
// empty version string = nothing published, the agent keeps its current
// state).
func (c *Conn) PullDevopsAllowlist(ctx context.Context, req *opsv1.DevopsAllowlistConfigRequest) (*opsv1.DevopsAllowlistConfigResponse, error) {
	resp := &opsv1.DevopsAllowlistConfigResponse{}
	if err := c.call(ctx, protocol.MsgDevopsAllowlistConfigRequest, req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Conn) notify(ctx context.Context, msgID uint32, req proto.Message) error {
	if c == nil || c.client == nil {
		return fmt.Errorf("control conn not initialized")
	}
	data, err := proto.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}
	return c.client.Send(ctx, msgID, data)
}

func (c *Conn) call(ctx context.Context, msgID uint32, req proto.Message, resp proto.Message) error {
	if c == nil || c.client == nil {
		return fmt.Errorf("control conn not initialized")
	}
	data, err := proto.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}
	_, respData, err := c.client.Call(ctx, msgID, data)
	if err != nil {
		return err
	}
	if err := proto.Unmarshal(respData, resp); err != nil {
		return fmt.Errorf("unmarshal response: %w", err)
	}
	return nil
}

// normalizeAddr strips the tcp:// prefix (matching the sidecar config
// leniency).
func normalizeAddr(addr string) string {
	for _, p := range []string{"tcp://", "tcp:"} {
		if len(addr) >= len(p) && addr[:len(p)] == p {
			addr = addr[len(p):]
		}
	}
	return addr
}

// MuxSession is the bidirectional control connection (the AGENT-002 devops
// session relay surface): a register.Conn adapter on top of MuxConn. The read
// loop runs in the background — server-pushed session requests are handled by
// the handler and answered with frames, while agent upstream traffic goes
// through Call (pull/register/heartbeat) and Send (session event stream).
type MuxSession struct {
	mux    *tcp.MuxConn
	cancel context.CancelFunc
	// onClosed is the callback fired exactly once when the connection read
	// loop exits (disconnect); nil = ignore. The devops runner uses it to
	// tear down the session surface (control plane lost = session surface
	// closed, the safe default for bastion hosts).
	onClosedMu sync.Mutex
	onClosed   func()
	closedOnce sync.Once
}

// DialMux establishes the bidirectional control connection. The handler
// processes server-pushed requests/events (it may be nil: downstream requests
// are then rejected with a protocol error — agents that only pull upstream
// can simply use Dial).
func DialMux(addr string, tlsCfg *TLS, handler transportcore.Handler) (*MuxSession, error) {
	cfg := &tcp.Config{
		Address:        normalizeAddr(addr),
		Insecure:       tlsCfg == nil || !tlsCfg.Enabled,
		ConnectTimeout: 5 * time.Second,
		RecvTimeout:    30 * time.Second,
		SendTimeout:    10 * time.Second,
	}
	if tlsCfg != nil && tlsCfg.Enabled {
		cfg.CertFile = tlsCfg.CertFile
		cfg.KeyFile = tlsCfg.KeyFile
		cfg.CAFile = tlsCfg.CAFile
		cfg.ServerName = tlsCfg.ServerName
		cfg.InsecureSkipVerify = tlsCfg.InsecureSkipVerify
	}
	conn, err := tcp.Dial(cfg)
	if err != nil {
		return nil, fmt.Errorf("dial control %s: %w", addr, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	mux := tcp.NewMuxConn(conn, cfg, handler)
	s := &MuxSession{mux: mux, cancel: cancel}
	go func() {
		_ = mux.Run(ctx)
		s.closedOnce.Do(func() {
			s.onClosedMu.Lock()
			fn := s.onClosed
			s.onClosedMu.Unlock()
			if fn != nil {
				fn()
			}
		})
	}()
	return s, nil
}

// SetOnClosed installs the disconnect callback (fired exactly once when the
// read loop exits; call it as early as possible after DialMux — dropping a
// very early disconnect is an acceptable race, since the register reconnect
// chain dials again afterwards).
func (c *MuxSession) SetOnClosed(fn func()) {
	c.onClosedMu.Lock()
	c.onClosed = fn
	c.onClosedMu.Unlock()
}

// Connected reports whether the connection is alive.
func (c *MuxSession) Connected() bool { return c != nil && c.mux != nil && !c.mux.IsClosed() }

// Close closes the connection (idempotent).
func (c *MuxSession) Close() error {
	if c == nil || c.mux == nil {
		return nil
	}
	c.cancel()
	return c.mux.Close()
}

// Register performs the online registration.
func (c *MuxSession) Register(ctx context.Context, req *agentv1.RegisterRequest) (*agentv1.RegisterResponse, error) {
	resp := &agentv1.RegisterResponse{}
	if err := c.call(ctx, protocol.MsgRegisterRequest, req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// Heartbeat sends a liveness heartbeat.
func (c *MuxSession) Heartbeat(ctx context.Context, req *agentv1.HeartbeatRequest) (*agentv1.HeartbeatResponse, error) {
	resp := &agentv1.HeartbeatResponse{}
	if err := c.call(ctx, protocol.MsgHeartbeatRequest, req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// Call is the invocation surface for downstream requests (the devops allowlist
// pull uses the same wire; session events go through Send).
func (c *MuxSession) Call(ctx context.Context, msgID uint32, req proto.Message, resp proto.Message) error {
	return c.call(ctx, msgID, req, resp)
}

// Send emits a single upstream event frame (the devops session output/end
// event stream).
func (c *MuxSession) Send(ctx context.Context, msgID uint32, msg proto.Message) error {
	if c == nil || c.mux == nil {
		return fmt.Errorf("control conn not initialized")
	}
	data, err := proto.Marshal(msg)
	if err != nil {
		return fmt.Errorf("marshal event: %w", err)
	}
	return c.mux.Send(ctx, msgID, data)
}

// PullDevopsAllowlist pulls the downstream devops session allowlist
// configuration (the server reads devops.allowlist from config_versions; an
// empty version string = nothing published, the agent keeps its current
// state).
func (c *MuxSession) PullDevopsAllowlist(ctx context.Context, req *opsv1.DevopsAllowlistConfigRequest) (*opsv1.DevopsAllowlistConfigResponse, error) {
	resp := &opsv1.DevopsAllowlistConfigResponse{}
	if err := c.call(ctx, protocol.MsgDevopsAllowlistConfigRequest, req, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *MuxSession) call(ctx context.Context, msgID uint32, req proto.Message, resp proto.Message) error {
	if c == nil || c.mux == nil {
		return fmt.Errorf("control conn not initialized")
	}
	data, err := proto.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}
	_, respData, err := c.mux.Call(ctx, msgID, data)
	if err != nil {
		return err
	}
	if err := proto.Unmarshal(respData, resp); err != nil {
		return fmt.Errorf("unmarshal response: %w", err)
	}
	return nil
}
