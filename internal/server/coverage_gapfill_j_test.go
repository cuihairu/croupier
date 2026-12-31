package server

// Coverage gap-fill: only targets reachable branches not yet covered in agent_session.go / control_handler.go /
// tcp_listener.go. Does not modify product code or existing tests.

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/testdb"
	gsqlite "github.com/glebarez/sqlite"

	transportcore "github.com/cuihairu/croupier/core/transport"
	tcptr "github.com/cuihairu/croupier/core/transport/tcp"
	"github.com/cuihairu/croupier/internal/platform/registry"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
)

// badProto is a payload that is always invalid for protobuf unmarshal.
var badProto = []byte{0xff, 0xff, 0xff, 0xff, 0x7f}

// L311: proto.Unmarshal failure in handleRegister.
func TestHandleRegister_BadProto(t *testing.T) {
	svc := newTestControlService()
	_, err := svc.handleRegister(context.Background(), badProto)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unmarshal RegisterRequest")
}

// L323: proto.Unmarshal failure in handleHeartbeat.
func TestHandleHeartbeat_BadProto(t *testing.T) {
	svc := newTestControlService()
	_, err := svc.handleHeartbeat(context.Background(), badProto)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unmarshal HeartbeatRequest")
}

// L335: proto.Unmarshal failure in handleRegisterCapabilities.
func TestHandleRegisterCapabilities_BadProto(t *testing.T) {
	svc := newTestControlService()
	_, err := svc.handleRegisterCapabilities(context.Background(), badProto)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unmarshal RegisterCapabilitiesRequest")
}

// L425-427: handleMetricEvent writes the report into metricsStore.
func TestHandleMetricEvent_StoresReport(t *testing.T) {
	svc := newTestControlService()
	report, err := proto.Marshal(&opsv1.MetricsReport{
		AgentId: "agent-metrics",
		Cpu:     &opsv1.CpuMetrics{UsagePercent: 42.5},
	})
	require.NoError(t, err)

	_, err = svc.handleMetricEvent(context.Background(), report)
	require.NoError(t, err)
	_, ok := svc.metricsStore.GetLatest("agent-metrics")
	assert.True(t, ok, "metrics report must be stored")
}

// L526-528: ToOpenAPIOperation failure (invalid JSON schema passed through to the converter).
func TestHandleRegisterRequest_OpenAPIConversionFails(t *testing.T) {
	svc := newTestControlService()
	_, err := svc.handleRegisterRequest(context.Background(), &agentv1.RegisterRequest{
		AgentId: "agent-openapi", GameId: "game-1",
		Env: "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{
				Id:          "player.bad",
				Version:     "1.0.0",
				Enabled:     true,
				InputSchema: "{invalid",
			},
		},
	}, "127.0.0.1:1")
	// Registration itself does not fail due to an OpenAPI conversion failure (warning only).
	require.NoError(t, err)
}

// L547: non-breaking schema diff finding is skipped by continue.
func TestHandleRegisterRequest_SchemaDiffNonBreakingFinding(t *testing.T) {
	svc := newTestControlService()
	ctx := context.Background()

	first := &agentv1.RegisterRequest{
		AgentId: "agent-diff", GameId: "game-1",
		Env: "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{
				Id:          "player.list",
				Version:     "1.0.0",
				Enabled:     true,
				InputSchema: `{"type":"object","properties":{"page":{"type":"integer"}}}`,
			},
		},
	}
	_, err := svc.handleRegisterRequest(ctx, first, "")
	require.NoError(t, err)

	// Second registration: input schema adds an optional field (non-breaking) -> finding is not
	// SeverityBreaking -> L547 continue.
	second := &agentv1.RegisterRequest{
		AgentId: "agent-diff", GameId: "game-1",
		Env: "dev",
		Functions: []*agentv1.FunctionDescriptor{
			{
				Id:          "player.list",
				Version:     "1.1.0",
				Enabled:     true,
				InputSchema: `{"type":"object","properties":{"page":{"type":"integer"},"q":{"type":"string"}}}`,
			},
		},
	}
	resp, err := svc.handleRegisterRequest(ctx, second, "")
	require.NoError(t, err)
	for _, warning := range resp.GetWarnings() {
		assert.NotContains(t, warning, "schema_breaking_change",
			"additive optional field must not be flagged as breaking")
	}
}

type stubOwnerLookup struct {
	gameID string
	env    string
	owns   bool
}

func (l *stubOwnerLookup) SelfOwnerScope(ctx context.Context, agentID string) (string, string, bool) {
	return l.gameID, l.env, l.owns
}

type recordingHooks struct {
	registered atomic.Bool
}

func (h *recordingHooks) OnAgentRegistered(context.Context, string, string, string, map[string]string) {
	h.registered.Store(true)
}
func (h *recordingHooks) OnAgentHeartbeat(context.Context, string)    {}
func (h *recordingHooks) OnAgentDisconnected(context.Context, string) {}

// L665-667/L685/L688: unknown-agent heartbeat self-heal: TTL<=0 uses the default, reseeds the
// session and fires the OnAgentRegistered hook.
func TestHandleHeartbeatRequest_SelfHealDefaultTTLAndHooks(t *testing.T) {
	svc := newTestControlService()
	svc.SetDefaultSessionTTL(0)
	svc.SetHeartbeatOwnerLookup(&stubOwnerLookup{gameID: "game-1", env: "dev", owns: true})
	hooks := &recordingHooks{}
	svc.SetClusterHooks(hooks)

	resp, err := svc.handleHeartbeatRequest(context.Background(), &agentv1.HeartbeatRequest{AgentId: "agent-gone"})
	require.NoError(t, err)
	assert.NotNil(t, resp)

	// Session is reseeded (with a reseeded marker, ExpireAt uses the default TTL).
	svc.registry.Mu().RLock()
	agent := svc.registry.AgentsUnsafe()["agent-gone"]
	svc.registry.Mu().RUnlock()
	require.NotNil(t, agent, "self-heal must reseed the session")
	assert.Equal(t, "true", agent.Labels["reseeded"])
	assert.True(t, agent.ExpireAt.After(time.Now().Add(23*time.Hour)), "default 24h TTL applies")
	assert.True(t, hooks.registered.Load(), "OnAgentRegistered hook must fire for reseed")
}

// L642-646: create the Labels map when an existing agent heartbeat self-reports an owner.
func TestHandleHeartbeatRequest_EnsureLabelsMap(t *testing.T) {
	svc := newTestControlService()
	_ = svc.registry.UpsertAgent(&registry.AgentSession{AgentID: "agent-lb", GameID: "game-1"})

	_, err := svc.handleHeartbeatRequest(context.Background(), &agentv1.HeartbeatRequest{
		AgentId:         "agent-lb",
		OwnerInstanceId: "inst-7",
	})
	require.NoError(t, err)

	svc.registry.Mu().RLock()
	agent := svc.registry.AgentsUnsafe()["agent-lb"]
	svc.registry.Mu().RUnlock()
	require.NotNil(t, agent)
	assert.Equal(t, "inst-7", agent.Labels["reportedOwner"])
}

// L706-708: Upsert error branch in the async heartbeat persistence goroutine.
func TestHandleHeartbeatRequest_AsyncPersistError(t *testing.T) {
	loader := newMockAgentSessionLoader()
	loader.upsertErr = errors.New("db down")
	svc := newTestControlServiceWithLoader(loader)
	_ = svc.registry.UpsertAgent(&registry.AgentSession{AgentID: "agent-persist", GameID: "game-1"})

	_, err := svc.handleHeartbeatRequest(context.Background(), &agentv1.HeartbeatRequest{AgentId: "agent-persist"})
	require.NoError(t, err)

	select {
	case <-loader.upsertDone:
	case <-time.After(2 * time.Second):
		t.Fatal("async persist goroutine did not run")
	}
}

// L728-729: heartbeat persistence throttling (second attempt within the interval returns false).
func TestShouldPersistSession_Throttled(t *testing.T) {
	svc := newTestControlService()
	assert.True(t, svc.shouldPersistSession("agent-x"), "first persist allowed")
	assert.False(t, svc.shouldPersistSession("agent-x"), "second persist within interval throttled")
}

// L858-859: LoadFromDB failure inside LoadAgentSessions.
func TestLoadAgentSessions_LoadError(t *testing.T) {
	loader := newMockAgentSessionLoader()
	loader.loadErr = errors.New("load failed")
	svc := newTestControlServiceWithLoader(loader)

	err := svc.LoadAgentSessions()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to load agent sessions")
}

// L158: RemoveSession on a non-existent agent.
func TestAgentSessionStore_RemoveSession_Missing(t *testing.T) {
	store := NewAgentSessionStore()
	assert.False(t, store.RemoveSession("nope", ""))
}

// agent_session.go L57/L218/L230: session Addr/Resolve paths with a live conn.
func TestAgentSessionStore_WithMuxConn(t *testing.T) {
	serverEnd, clientEnd := net.Pipe()
	defer func() { _ = clientEnd.Close() }()
	defer func() { _ = serverEnd.Close() }()

	handler := transportcore.HandlerFunc(func(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
		return nil, nil
	})
	mux := tcptr.NewMuxConn(serverEnd, &tcptr.Config{}, handler)
	store := NewAgentSessionStore()
	sess := &AgentSession{AgentID: "agent-conn", conn: mux}
	store.Upsert(sess)

	assert.False(t, sess.Addr() == "", "Addr must resolve through the live conn")

	conn, ok := store.ResolveAgentConn("agent-conn")
	require.True(t, ok)
	assert.NotNil(t, conn)

	caller, ok := store.ResolveSessionCaller("agent-conn")
	require.True(t, ok)
	assert.NotNil(t, caller)
}

// tcp_listener.go L121: non-timeout Accept error while the listener is not marked closed.
func TestTCPListener_Serve_AcceptError(t *testing.T) {
	listener, err := NewTCPListener(&TCPListenerConfig{Address: "127.0.0.1:0", Insecure: true}, NewAgentSessionStore(), nil, nil)
	require.NoError(t, err)

	// Close the underlying listener directly (not via TCPListener.Close(), so closing stays open)
	// -> Serve receives a non-timeout accept error -> wrapped and returned.
	require.NoError(t, listener.listener.Close())

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err = listener.Serve(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "accept:")
}

// tcp_listener.go L353: registration path handleRegisterRequest failure (upstream returns an error).
func TestServeConn_RegisterRequestErrorWarn(t *testing.T) {
	config := &TCPListenerConfig{Address: "127.0.0.1:0", Insecure: true}
	listener, err := NewTCPListener(config, NewAgentSessionStore(), nil, nil)
	require.NoError(t, err)

	svc := newTestControlService()
	svc.SetUpstreamHandler(&mockHandler{registerErr: errors.New("upstream down")})
	listener.SetHandler(svc)

	serverEnd, clientEnd := net.Pipe()
	defer func() { _ = clientEnd.Close() }()
	go func() { // drain: mux response frames written to the pipe synchronously
		buf := make([]byte, 4096)
		for {
			if _, err := clientEnd.Read(buf); err != nil {
				return
			}
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go listener.serveConn(ctx, serverEnd)

	frame := protocol.NewMessageBody(protocol.MsgRegisterRequest, 1,
		mustProto(t, &agentv1.RegisterRequest{AgentId: "agent-upstream", GameId: "g"}))
	wrapped := make([]byte, 4+len(frame))
	wrapped[0] = byte(len(frame) >> 24)
	wrapped[1] = byte(len(frame) >> 16)
	wrapped[2] = byte(len(frame) >> 8)
	wrapped[3] = byte(len(frame))
	copy(wrapped[4:], frame)
	_, werr := clientEnd.Write(wrapped)
	require.NoError(t, werr)
	time.Sleep(150 * time.Millisecond)
	_ = clientEnd.Close()
}

// tcp_listener.go L392: heartbeat full-path handleHeartbeatRequest failure (upstream error).
func TestServeConn_HeartbeatRequestErrorWarn(t *testing.T) {
	config := &TCPListenerConfig{Address: "127.0.0.1:0", Insecure: true}
	listener, err := NewTCPListener(config, NewAgentSessionStore(), nil, nil)
	require.NoError(t, err)

	svc := newTestControlService()
	svc.SetUpstreamHandler(&mockHandler{heartbeatErr: errors.New("upstream down")})
	listener.SetHandler(svc)

	serverEnd, clientEnd := net.Pipe()
	defer func() { _ = clientEnd.Close() }()
	go func() { // drain
		buf := make([]byte, 4096)
		for {
			if _, err := clientEnd.Read(buf); err != nil {
				return
			}
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go listener.serveConn(ctx, serverEnd)

	// Register first (upstream register success path), then heartbeat (failure warning).
	regFrame := protocol.NewMessageBody(protocol.MsgRegisterRequest, 1,
		mustProto(t, &agentv1.RegisterRequest{AgentId: "agent-hb", GameId: "g"}))
	hbFrame := protocol.NewMessageBody(protocol.MsgHeartbeatRequest, 2,
		mustProto(t, &agentv1.HeartbeatRequest{AgentId: "agent-hb"}))
	for _, frame := range [][]byte{regFrame, hbFrame} {
		wrapped := make([]byte, 4+len(frame))
		wrapped[0] = byte(len(frame) >> 24)
		wrapped[1] = byte(len(frame) >> 16)
		wrapped[2] = byte(len(frame) >> 8)
		wrapped[3] = byte(len(frame))
		copy(wrapped[4:], frame)
		_, werr := clientEnd.Write(wrapped)
		require.NoError(t, werr)
		time.Sleep(80 * time.Millisecond)
	}
	_ = clientEnd.Close()
}

// L311/L323/L335: error propagation of downstream request handling failures in
// handleRegister/handleHeartbeat/handleRegisterCapabilities (upstream returns errors).
func TestHandleMessage_UpstreamErrorPropagation(t *testing.T) {
	svc := newTestControlService()
	svc.SetUpstreamHandler(&mockHandler{
		registerErr:     errors.New("upstream register down"),
		heartbeatErr:    errors.New("upstream heartbeat down"),
		capabilitiesErr: errors.New("upstream capabilities down"),
	})

	body, err := proto.Marshal(&agentv1.RegisterRequest{AgentId: "a", GameId: "g"})
	require.NoError(t, err)
	_, err = svc.handleRegister(context.Background(), body)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "upstream register down")

	hb, err := proto.Marshal(&agentv1.HeartbeatRequest{AgentId: "a"})
	require.NoError(t, err)
	_, err = svc.handleHeartbeat(context.Background(), hb)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "upstream heartbeat down")

	caps, err := proto.Marshal(&agentv1.RegisterCapabilitiesRequest{Provider: &agentv1.ProviderMeta{Id: "p1"}})
	require.NoError(t, err)
	_, err = svc.handleRegisterCapabilities(context.Background(), caps)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "upstream capabilities down")
}

// L860: LoadAgentSessions success path (registry with a DB).
func TestLoadAgentSessions_Success(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/sessions.db"), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, registry.MigrateAgentSessions(db))

	store := registry.NewStoreWithDB(db)
	svc := NewControlService(store, newMockAgentSessionLoader())
	svc.SetLogger(slog.Default())
	require.NoError(t, svc.LoadAgentSessions())
}
