package runner

// Supplementary tests for runner.go: all branches of the fetchAllowlist closure
// (no connection / live pull: empty version keeps the status quo, published
// version takes the payload, wire errors pass through), the applyAllowlistCenter
// validation and hot-swap branches, Run's early exit on audit/archive/SSH wiring
// failures (audit-first, no degradation), the successful registration path
// (conn stored + Connected), the Hub handle and session observer counting, both
// sides of tlsFromCfg, and newAllowlistPuller's apply seam with OnApply.

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/agents/controlconn"
	"github.com/cuihairu/croupier/agents/devops/config"
	"github.com/cuihairu/croupier/agents/devops/session"
	"github.com/cuihairu/croupier/core/configsync"
	"github.com/cuihairu/croupier/core/execlog"
	"github.com/cuihairu/croupier/core/transport/tcp"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const validAllowlistJSON = `[{"host":"h1","ports":[22],"protocols":["ssh"]}]`

// runnerServer is a frame-level responder for register/heartbeat/allowlist
// frames; ver() returns the currently published allowlist version ("" =
// unpublished), and once failAllowlist is set the server drops the connection
// upon receiving an allowlist pull.
type allowServerState struct {
	ver           atomic.Value // string
	failAllowlist atomic.Bool
}

func runnerServer(t *testing.T, state *allowServerState) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			frame, err := tcp.ReadFrame(conn)
			if err != nil {
				return
			}
			_, msgID, reqID, _, err := protocol.ParseMessageFromBody(frame)
			if err != nil {
				return
			}
			var resp proto.Message
			respID := msgID
			switch msgID {
			case protocol.MsgRegisterRequest:
				resp, respID = &agentv1.RegisterResponse{SessionId: "sess-runner", ExpireAt: 1}, protocol.MsgRegisterResponse
			case protocol.MsgHeartbeatRequest:
				resp, respID = &agentv1.HeartbeatResponse{}, protocol.MsgHeartbeatResponse
			case protocol.MsgDevopsAllowlistConfigRequest:
				if state.failAllowlist.Load() {
					return // drop the connection to simulate a wire error
				}
				respID = protocol.MsgDevopsAllowlistConfigResponse
				if v, _ := state.ver.Load().(string); v == "" {
					resp = &opsv1.DevopsAllowlistConfigResponse{}
				} else {
					resp = &opsv1.DevopsAllowlistConfigResponse{Version: v, AllowlistJson: validAllowlistJSON}
				}
			default:
				return
			}
			out, err := proto.Marshal(resp)
			if err != nil {
				return
			}
			if err := tcp.WriteFrame(conn, protocol.NewMessageBody(respID, reqID, out)); err != nil {
				return
			}
		}
	}()
	return ln.Addr().String()
}

func TestFetchAllowlistWithoutConn(t *testing.T) {
	r := New(testConfig(false), nil)
	_, err := r.fetchAllowlist(context.Background())
	require.ErrorContains(t, err, "control conn not ready")
}

func TestFetchAllowlistLiveConnBranches(t *testing.T) {
	state := &allowServerState{}
	state.ver.Store("")
	addr := runnerServer(t, state)
	cfg := testConfig(false)
	cfg.Agent.ServerAddr = addr
	r := New(cfg, nil)

	conn, err := controlconn.DialMux(addr, nil, nil)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	r.conn.Store(conn)
	ctx := context.Background()

	// empty version = server unpublished → nil payload, puller keeps the status quo
	got, err := r.fetchAllowlist(ctx)
	require.NoError(t, err)
	require.Nil(t, got)

	// published v7 → take the payload
	state.ver.Store("7")
	got, err = r.fetchAllowlist(ctx)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, "7", got.Version)
	require.Contains(t, string(got.Payload), "h1")

	// wire error (server drops the connection) → pass through
	state.failAllowlist.Store(true)
	_, err = r.fetchAllowlist(ctx)
	require.Error(t, err)
}

// stubRunnerTarget/stubRunnerAudit are minimal stand-ins for broker wiring
// (SwapAllowlist never touches Open or the audit surface).
type stubRunnerTarget struct{}

func (stubRunnerTarget) Name() string { return "stub" }
func (stubRunnerTarget) Open(context.Context, session.SessionRequest) (session.Session, error) {
	return nil, errors.New("stub target")
}

type stubRunnerAudit struct{}

func (stubRunnerAudit) Admit(*execlog.Record) error  { return nil }
func (stubRunnerAudit) Record(*execlog.Record) error { return nil }

func TestApplyAllowlistCenterBranches(t *testing.T) {
	r := New(testConfig(false), nil)
	ctx := context.Background()

	// bad JSON
	require.ErrorContains(t, r.applyAllowlistCenter(ctx, []byte("{bad")), "parse allowlist json")
	// empty list
	require.ErrorContains(t, r.applyAllowlistCenter(ctx, []byte("[]")), "must not be empty")
	// missing host
	require.ErrorContains(t, r.applyAllowlistCenter(ctx,
		[]byte(`[{"host":"","ports":[22],"protocols":["ssh"]}]`)), "host is required")

	// broker not wired
	require.ErrorContains(t, r.applyAllowlistCenter(ctx, []byte(validAllowlistJSON)), "broker not wired")

	// after wiring, hot-swap as a whole
	allow := session.NewAllowlist(testConfig(false).Devops.Allowlist)
	r.broker = session.NewBroker(allow, stubRunnerAudit{}, stubRunnerTarget{}, nil,
		"devops", "d1", "demo", "prod")
	require.NoError(t, r.applyAllowlistCenter(ctx, []byte(validAllowlistJSON)))
}

func TestNewAllowlistPullerKeepsInjectedApplyAndFiresOnApply(t *testing.T) {
	r := New(testConfig(false), nil)
	r.fetchAllowlist = func(context.Context) (*configsync.Versioned[[]byte], error) {
		return &configsync.Versioned[[]byte]{Version: "7", Payload: []byte(validAllowlistJSON)}, nil
	}
	applied := make(chan []byte, 1)
	r.applyAllowlist = func(_ context.Context, payload []byte) error {
		applied <- payload
		return nil
	}

	puller := r.newAllowlistPuller() // the injected apply is not overwritten by the central implementation
	ok, err := puller.PullOnce(context.Background())
	require.NoError(t, err)
	require.True(t, ok)
	select {
	case payload := <-applied:
		require.Contains(t, string(payload), "h1")
	case <-time.After(2 * time.Second):
		t.Fatal("apply hook not invoked")
	}
}

func TestRunAssemblyFailuresExitWithError(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o644))

	// audit channel cannot open → return an error for the supervisor, never degrade to unaudited passthrough
	cfg := testConfig(true)
	cfg.Devops.SessionDir = t.TempDir()
	cfg.Devops.ExeclogDir = filepath.Join(blocker, "exec")
	require.Error(t, New(cfg, nil).Run(context.Background()))

	// archive directory cannot open
	cfg = testConfig(true)
	cfg.Devops.SessionDir = filepath.Join(blocker, "sessions")
	cfg.Devops.ExeclogDir = t.TempDir()
	cfg.Devops.SSH = config.SSH{User: "ops", PasswordFile: mkPasswordFile(t), InsecureHostKey: true}
	require.Error(t, New(cfg, nil).Run(context.Background()))

	// SSH credentials missing → no session surface comes up
	cfg = testConfig(true)
	cfg.Devops.SessionDir = t.TempDir()
	cfg.Devops.ExeclogDir = t.TempDir()
	require.ErrorContains(t, New(cfg, nil).Run(context.Background()), "devops ssh channel")
}

func mkPasswordFile(t *testing.T) string {
	t.Helper()
	pw := filepath.Join(t.TempDir(), "pw")
	require.NoError(t, os.WriteFile(pw, []byte("testpass\n"), 0o600))
	return pw
}

func TestRunRegistrationStoresConnAndFetches(t *testing.T) {
	state := &allowServerState{}
	state.ver.Store("")
	cfg := testConfig(false)
	cfg.Agent.ServerAddr = runnerServer(t, state)
	r := New(cfg, nil)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()

	waitFor(t, "conn registered", func() bool {
		c := r.conn.Load()
		return c != nil && c.Connected()
	})
	// the conn stored on successful registration can pull the allowlist directly (empty version keeps the status quo)
	got, err := r.fetchAllowlist(context.Background())
	require.NoError(t, err)
	require.Nil(t, got)

	cancel()
	require.NoError(t, <-done)
}

func TestRunEnabledWiresHubAndObserver(t *testing.T) {
	cfg := testConfig(true)
	cfg.Devops.SessionDir = t.TempDir()
	cfg.Devops.ExeclogDir = t.TempDir()
	cfg.Devops.SSH = config.SSH{User: "ops", PasswordFile: mkPasswordFile(t), InsecureHostKey: true}
	r := New(cfg, nil)
	counts := newCaptureCounts()
	r.SetRecorder(counts)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()

	// allowlist_apply/ready are emitted after the Hub is wired — use them as the sync point to read the Hub
	waitForCount(t, counts, "allowlist_apply", "ready")
	require.NotNil(t, r.Hub(), "hub not wired when enabled")

	// opening a host outside the allowlist is rejected → observer emits session/fail
	_, err := r.Broker().OpenSession(ctx, session.SessionRequest{
		Protocol: session.ProtocolSSH, Host: "not-allowed", Port: 22, Operator: "ops",
	})
	require.Error(t, err)
	waitForCount(t, counts, "session", "fail")

	cancel()
	require.NoError(t, <-done)
}

func TestTLSFromCfg(t *testing.T) {
	require.Nil(t, tlsFromCfg(testConfig(false)))

	cfg := testConfig(false)
	cfg.OutboundTLS = config.OutboundTLS{
		Enabled:            true,
		CertFile:           "c.crt",
		KeyFile:            "c.key",
		CAFile:             "ca.crt",
		ServerName:         "control.internal",
		InsecureSkipVerify: true,
	}
	got := tlsFromCfg(cfg)
	require.NotNil(t, got)
	require.True(t, got.Enabled)
	require.Equal(t, "c.crt", got.CertFile)
	require.Equal(t, "c.key", got.KeyFile)
	require.Equal(t, "ca.crt", got.CAFile)
	require.Equal(t, "control.internal", got.ServerName)
	require.True(t, got.InsecureSkipVerify)
}

// captureCounts is a recorder for Count events (values travel through a channel, so no cross-goroutine races).
type captureCounts struct {
	counts chan countHit
}

type countHit struct {
	name string
	tags map[string]string
}

func newCaptureCounts() *captureCounts { return &captureCounts{counts: make(chan countHit, 16)} }

func (c *captureCounts) Start(context.Context, map[string]string)                    {}
func (c *captureCounts) Stop(context.Context, error)                                 {}
func (c *captureCounts) Connected(context.Context)                                   {}
func (c *captureCounts) Disconnected(context.Context, error)                         {}
func (c *captureCounts) Observe(context.Context, string, float64, map[string]string) {}

func (c *captureCounts) Count(_ context.Context, name string, _ int64, tags map[string]string) {
	select {
	case c.counts <- countHit{name: name, tags: tags}:
	default:
	}
}

func waitForCount(t *testing.T, c *captureCounts, name, outcome string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case hit := <-c.counts:
			if hit.name == name && hit.tags["outcome"] == outcome {
				return
			}
		case <-deadline:
			t.Fatalf("timeout waiting for count %s(outcome=%s)", name, outcome)
		}
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}
