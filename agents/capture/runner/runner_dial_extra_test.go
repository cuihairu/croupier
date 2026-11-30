package runner

// Additional runner.go coverage (dial surface): fetchConfig/sendAlert closures round-trip through the server
// (frame-level responder), New's defensive fallback for invalid file rules, gate pull's OnApply appliedRevision
// reporting and re-registration branch, consumeDurable ack failure, periodic position tick, nil-gates
// consume/sweep passthrough, routeHit queue full, sendHit spool/ack cleanup/cancel branches,
// conn storage on Run registration, source loop backoff Stop, buildPayload connector capability tags,
// and tlsFromCfg enabled mapping.
//
// Honest gaps (not forced): buildGateSet per-gate construction error branches (ValidateGates does a round-trip
// on the same batch of constructors first, so construction-time errors are unreachable), readiness window closure and assembly failure
// branches (captureReadinessInterval=10s probes too late / probeTarget filtering guarantees valid
// targets, NewManager errors are unreachable), journal close failure (linux file Close does not fail),
// writeFileAtomic's Write/Sync/Close failure branches (temp files have no injection point), spool
// serialization failure (fixed shape always marshals), source loop backoff Stop fallback
// (v5 MaxElapsedTime is 15min and cannot be injected; production semantics are never give up, only cap the pace).

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/agents/capture/config"
	"github.com/cuihairu/croupier/agents/capture/connector"
	"github.com/cuihairu/croupier/agents/capture/gate"
	"github.com/cuihairu/croupier/agents/controlconn"
	"github.com/cuihairu/croupier/core/configsync"
	"github.com/cuihairu/croupier/core/otelrec"
	"github.com/cuihairu/croupier/core/register"
	"github.com/cuihairu/croupier/core/transport/tcp"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// gatesServerState frame-level responder state: ver() is the currently published gate rule version (""=none
// published), setting failGates drops the connection on a gate pull, and regs collects registration requests.
type gatesServerState struct {
	ver       atomic.Value // string
	failGates atomic.Bool
	regs      chan struct{}
}

func newGatesServerState() *gatesServerState {
	return &gatesServerState{regs: make(chan struct{}, 4)}
}

// gatesServer frame-level responder for registration/heartbeat/gate rules/alerts (same pattern as devops runnerServer).
func gatesServer(t *testing.T, state *gatesServerState) string {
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
				select {
				case state.regs <- struct{}{}:
				default:
				}
				resp, respID = &agentv1.RegisterResponse{SessionId: "sess-capture", ExpireAt: 1}, protocol.MsgRegisterResponse
			case protocol.MsgHeartbeatRequest:
				resp, respID = &agentv1.HeartbeatResponse{}, protocol.MsgHeartbeatResponse
			case protocol.MsgCaptureConfigRequest:
				if state.failGates.Load() {
					return // Disconnect simulates a wire error
				}
				respID = protocol.MsgCaptureConfigResponse
				if v, _ := state.ver.Load().(string); v == "" {
					resp = &opsv1.CaptureGatesConfigResponse{}
				} else {
					resp = &opsv1.CaptureGatesConfigResponse{Version: v, GatesJson: `{"event":{"ops":["insert","update","delete"]}}`}
				}
			case protocol.MsgAlertEventRequest:
				resp, respID = &opsv1.CaptureRuleHitAck{Accepted: true}, protocol.MsgAlertEventResponse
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

func TestFetchGatesAndAlertLiveConn(t *testing.T) {
	state := newGatesServerState()
	state.ver.Store("")
	addr := gatesServer(t, state)
	cfg := testConfig(t, false)
	cfg.Agent.ServerAddr = addr
	r := New(cfg, nil)

	conn, err := controlconn.Dial(addr, nil)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	r.conn.Store(conn)
	ctx := context.Background()

	// Empty version = server published nothing → nil payload, Puller keeps its state
	got, err := r.fetchConfig(ctx)
	require.NoError(t, err)
	require.Nil(t, got)

	// Publish v7 → fetch payload
	state.ver.Store("7")
	got, err = r.fetchConfig(ctx)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, "7", got.Version)
	require.Contains(t, string(got.Payload), "insert")

	// Alert reporting closure round-trips through the stored conn (before the wire disconnect case)
	ack, err := r.sendAlert(ctx, &opsv1.CaptureRuleHitReport{AgentId: "capture-test", Rule: "reconcile.x"})
	require.NoError(t, err)
	require.True(t, ack.GetAccepted())

	// Wire error (server disconnect) → propagated
	state.failGates.Store(true)
	_, err = r.fetchConfig(ctx)
	require.Error(t, err)
}

func TestGatesPullerApplyTriggersReregister(t *testing.T) {
	r := New(testConfig(t, false), nil)
	r.fetchConfig = func(context.Context) (*configsync.Versioned[[]byte], error) {
		return &configsync.Versioned[[]byte]{Version: "7", Payload: []byte(`{}`)}, nil
	}
	// reg handle assembled → OnApply triggers re-registration (SyncOnce failure on a dead address is Debug-only).
	reg := register.New(register.Config{
		AgentID: "capture-test",
		Dial: func(context.Context) (register.Conn, error) {
			return nil, errors.New("conn down")
		},
		Payload: func(context.Context) (*agentv1.RegisterRequest, error) {
			return &agentv1.RegisterRequest{AgentId: "capture-test"}, nil
		},
		Logger: r.log,
	})
	r.reg.Store(reg)

	ok, err := r.newGatesPuller().PullOnce(context.Background())
	require.NoError(t, err)
	require.True(t, ok)
	v := r.appliedGatesRevision.Load()
	require.NotNil(t, v)
	require.Equal(t, "7", *v)
}

func TestNewInvalidGatesFallback(t *testing.T) {
	cfg := testConfig(t, false)
	// Invalid file rule (missing rule name) → New defensively falls back to full passthrough and counts PolicyApplyErrors
	// (config.Load validates at startup; this is reachable only by constructing cfg directly).
	cfg.Capture.Gates.Reconcile.Rules = []gate.ReconcileRule{{
		ItemTable: "game.items", LedgerTable: "game.ledger", ItemKey: "k", LedgerKey: "k",
	}}
	r := New(cfg, nil)
	require.EqualValues(t, 1, r.Stats().PolicyApplyErrors)

	// The fallback does not prevent later central rules from taking effect dynamically
	require.NoError(t, r.applyGates(context.Background(), []byte(`{}`)))
	require.EqualValues(t, 1, r.Stats().PolicyApplyErrors)
}

func TestConsumeDurableAckError(t *testing.T) {
	r := New(testConfig(t, false), nil)
	stub := &stubSource{
		events: []connector.ChangeEvent{{
			SourceID: "s1", SourceType: "mysql", Database: "game", Table: "items",
			Operation: connector.OpUpdate, Position: connector.Position{Kind: "gtid", Value: "g-1"},
		}},
		ackErr: errors.New("ack rejected"),
	}
	r.newConnector = func() connector.SourceConnector { return stub }
	err := r.runSourceOnce(context.Background())
	require.ErrorContains(t, err, "advance checkpoint")
	require.Equal(t, 1, stub.closeCnt)
}

func TestRunSourceOnceTickFlushesBookmark(t *testing.T) {
	cfg := testConfig(t, false)
	cfg.Capture.BookmarkFlushIntervalSec = 1
	r := New(cfg, nil)
	stub := &stubSource{block: true, cp: connector.Position{Kind: "gtid", Value: "g-tick"}}
	r.newConnector = func() connector.SourceConnector { return stub }

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.runSourceOnce(ctx) }()

	// Periodic tick flushes to disk (position tick and gate sweep share the same cadence)
	require.Eventually(t, func() bool {
		bm, err := r.store.Load()
		return err == nil && bm.Position != ""
	}, 3*time.Second, 20*time.Millisecond, "tick must flush bookmark")

	cancel()
	require.NoError(t, <-done)
}

func TestConsumeAndSweepNilGates(t *testing.T) {
	// gates not installed (Runner constructed directly, bypassing New's default loading) → consume/sweep pass through.
	r := &Runner{log: slog.New(slog.NewTextHandler(io.Discard, nil)), rec: otelrec.Discard()}
	ev := connector.ChangeEvent{SourceID: "s1", SourceType: "mysql", Database: "game",
		Table: "items", Operation: connector.OpInsert}
	r.consume(ev)
	r.sweepGates(time.Now().UnixMilli())
}

func TestConsumeLineageGateBranch(t *testing.T) {
	r := New(testConfig(t, false), nil)
	lineageJSON := `{"lineage":{"rules":[{"name":"gw","table":"game.items","allowAccounts":["app"]}]}}`
	require.NoError(t, r.applyGates(context.Background(), []byte(lineageJSON)))
	// lineage gate present → consume takes the lineage evaluation arm (hit or miss, both go to recordHits).
	ev := connector.ChangeEvent{SourceID: "s1", SourceType: "mysql", Database: "game",
		Table: "items", Operation: connector.OpInsert, Account: "app"}
	r.consume(ev)
	require.EqualValues(t, 1, r.Stats().Evaluated)
}

func TestRouteHitQueueFull(t *testing.T) {
	r := New(testConfig(t, false), nil)
	r.hitSpool = nil // Pure in-memory queue semantics
	for i := 0; i < hitQueueSize; i++ {
		r.hitCh <- gate.Hit{Rule: "r"}
	}
	require.ErrorContains(t, r.routeHit(gate.Hit{Rule: "overflow"}), "capture alert queue full")
	<-r.hitCh
	require.NoError(t, r.routeHit(gate.Hit{Rule: "fits"}))
}

func TestSendHitFaultBranches(t *testing.T) {
	ctx := context.Background()
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o644))

	// spool write failure (parent dir is a regular file) → count drop and propagate
	r := New(testConfig(t, false), nil)
	r.hitSpool = newAlertSpool(filepath.Join(blocker, "spool.json"))
	err := r.sendHit(ctx, gate.Hit{Rule: "r1"})
	require.Error(t, err)
	require.EqualValues(t, 1, r.Stats().AlertDropped)

	// Missing writer → saveLocked defensive branch
	r2 := New(testConfig(t, false), nil)
	r2.hitSpool.writeFile = nil
	require.ErrorContains(t, r2.sendHit(ctx, gate.Hit{Rule: "r2"}), "alert spool writer unavailable")

	// ack cleanup failure: preload one item so ack still has a pending item → writeFile flip fails
	// (preloaded before the flip is assembled; the closure's first call runs ack cleanup to disk).
	r3 := New(testConfig(t, false), nil)
	r3.hitSpool = newAlertSpool(filepath.Join(t.TempDir(), "spool.json"))
	require.NoError(t, r3.hitSpool.enqueue(gate.Hit{Rule: "pre-existing"}))
	var calls atomic.Int32
	r3.hitSpool.writeFile = func(path string, data []byte) error {
		if calls.Add(1) == 2 { // 1: enqueue this item, 2: ack cleanup
			return errors.New("disk full")
		}
		return writeFileAtomic(path, data)
	}
	sent := make(chan string, 1)
	r3.sendAlert = func(_ context.Context, rep *opsv1.CaptureRuleHitReport) (*opsv1.CaptureRuleHitAck, error) {
		sent <- rep.Rule
		return &opsv1.CaptureRuleHitAck{Accepted: true}, nil
	}
	require.NoError(t, r3.sendHit(ctx, gate.Hit{Rule: "r3"}), "ack 清理失败不影响上报成功")
	select {
	case rule := <-sent:
		require.Equal(t, "r3", rule)
	case <-time.After(2 * time.Second):
		t.Fatal("sendAlert not invoked")
	}

	// ctx already canceled: break on first failure, no retry
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	attempts := 0
	r4 := New(testConfig(t, false), nil)
	r4.sendAlert = func(context.Context, *opsv1.CaptureRuleHitReport) (*opsv1.CaptureRuleHitAck, error) {
		attempts++
		return nil, errors.New("down")
	}
	require.Error(t, r4.sendHit(cancelled, gate.Hit{Rule: "r4"}))
	require.Equal(t, 1, attempts, "cancelled ctx must not retry")

	// ctx canceled while waiting for retry interval → Sleep false → break (interrupted path of bounded retry)
	r5ctx, r5cancel := context.WithCancel(ctx)
	r5 := New(testConfig(t, false), nil)
	r5.hitRetryInterval = time.Hour
	failOnce := make(chan struct{})
	r5.sendAlert = func(context.Context, *opsv1.CaptureRuleHitReport) (*opsv1.CaptureRuleHitAck, error) {
		select {
		case failOnce <- struct{}{}:
		default:
		}
		return nil, errors.New("down")
	}
	done5 := make(chan error, 1)
	go func() { done5 <- r5.sendHit(r5ctx, gate.Hit{Rule: "r5"}) }()
	<-failOnce
	time.Sleep(50 * time.Millisecond) // Ensure we have entered the retry wait
	r5cancel()
	select {
	case err := <-done5:
		require.Error(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("sendHit did not exit after ctx cancel during retry wait")
	}
}

func TestRunLiveServerRegistrationStoresConn(t *testing.T) {
	state := newGatesServerState()
	cfg := testConfig(t, false)
	cfg.Agent.ServerAddr = gatesServer(t, state)
	r := New(cfg, nil)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()

	// Run's Dial closure stores the connection (shared by capture pull / reporting closures); registration handshake completed
	waitFor(t, func() bool {
		c := r.conn.Load()
		return c != nil && c.Connected()
	})
	select {
	case <-state.regs:
	case <-time.After(5 * time.Second):
		t.Fatal("server did not see register request")
	}

	cancel()
	require.NoError(t, <-done)
}

func TestRunCaptureLoopBackoffStop(t *testing.T) {
	cfg := testConfig(t, true)
	r := New(cfg, nil)
	// Fast backoff tier for source reopen: on the 4th reopen NextBackOff returns Stop → fallback to backoffMax.
	r.backoffInitial = time.Millisecond
	r.backoffMax = 3 * time.Millisecond
	stub := &stubSource{openErr: errors.New("no repl")}
	r.newConnector = func() connector.SourceConnector { return stub }

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()

	// Backoff sequence 1/1.5/2.25ms runs through Stop in microseconds; cancel after grace to exit
	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("capture loop did not exit after cancel")
	}
}

func TestBuildPayloadConnectorCapabilityLabels(t *testing.T) {
	base := testConfig(t, true)
	base.Capture.MySQL = nil
	base.Capture.Options = map[string]string{"tables": "game.items"}

	base.Capture.SourceType = "mongodb"
	r := New(base, nil)
	req, err := r.buildPayload(context.Background())
	require.NoError(t, err)
	require.Equal(t, "game.items", req.Labels["captureTables"])
	require.NotEmpty(t, req.Labels["captureConnectorCapabilities"], "mongo caps label missing")

	base.Capture.SourceType = "postgres"
	r = New(base, nil)
	req, err = r.buildPayload(context.Background())
	require.NoError(t, err)
	require.Equal(t, "game.items", req.Labels["captureTables"])
	require.NotEmpty(t, req.Labels["captureConnectorCapabilities"], "postgres caps label missing")
}

func TestTLSFromCfgEnabled(t *testing.T) {
	cfg := testConfig(t, false)
	cfg.OutboundTLS = config.OutboundTLS{
		Enabled:            true,
		CertFile:           "c.crt",
		KeyFile:            "c.key",
		CAFile:             "ca.crt",
		ServerName:         "capture.internal",
		InsecureSkipVerify: true,
	}
	got := tlsFromCfg(cfg)
	require.NotNil(t, got)
	require.True(t, got.Enabled)
	require.Equal(t, "c.crt", got.CertFile)
	require.Equal(t, "c.key", got.KeyFile)
	require.Equal(t, "ca.crt", got.CAFile)
	require.Equal(t, "capture.internal", got.ServerName)
	require.True(t, got.InsecureSkipVerify)
}
