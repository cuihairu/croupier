package agent

// coverage_v9b_test.go adds uncovered branches in upstream.go: background reconnect loop, updateLoop
// second debounce, heartbeat disconnect reconnect / consecutive-failure recovery, syncOnce labels and owner instance recording,
// reportMetrics lazy initialization, and the extension_sync_puller HTTP fake.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	transportcore "github.com/cuihairu/croupier/core/transport"
	tcptr "github.com/cuihairu/croupier/core/transport/tcp"
	agentlocal "github.com/cuihairu/croupier/internal/platform/agentlocal"
	internaltcp "github.com/cuihairu/croupier/internal/transport/tcp"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// mockControlClientV9 is a programmable fake of controlClient, used to drive syncOnce directly.
type mockControlClientV9 struct {
	mu              sync.Mutex
	connected       bool
	closed          bool
	instanceID      string
	registers       []*agentv1.RegisterRequest
	pullProbePolicy func(context.Context, []byte) ([]byte, error)
	// pullProbeDBTargets is a programmable db-target downstream exit (R4; nil returns an empty response).
	pullProbeDBTargets func(context.Context, []byte) ([]byte, error)
}

func (m *mockControlClientV9) Connected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.connected
}

func (m *mockControlClientV9) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.connected = false
	m.closed = true
	return nil
}

func (m *mockControlClientV9) Register(ctx context.Context, req *agentv1.RegisterRequest) (*agentv1.RegisterResponse, error) {
	m.mu.Lock()
	cp := proto.Clone(req).(*agentv1.RegisterRequest)
	m.registers = append(m.registers, cp)
	m.mu.Unlock()
	return &agentv1.RegisterResponse{SessionId: "sess-v9", InstanceId: m.instanceID}, nil
}

func (m *mockControlClientV9) Heartbeat(ctx context.Context, req *agentv1.HeartbeatRequest) (*agentv1.HeartbeatResponse, error) {
	return &agentv1.HeartbeatResponse{}, nil
}

func (m *mockControlClientV9) RegisterCapabilities(ctx context.Context, req *agentv1.RegisterCapabilitiesRequest) (*agentv1.RegisterCapabilitiesResponse, error) {
	return &agentv1.RegisterCapabilitiesResponse{}, nil
}

func (m *mockControlClientV9) SendTaskEvent(ctx context.Context, body []byte) error { return nil }

func (m *mockControlClientV9) SendMetricEvent(ctx context.Context, body []byte) error { return nil }

func (m *mockControlClientV9) SendAlertEvent(ctx context.Context, body []byte) error { return nil }

// pullProbePolicy is a programmable policy downstream exit (default returns an unpublished empty response).
func (m *mockControlClientV9) PullProbePolicy(ctx context.Context, body []byte) ([]byte, error) {
	if m.pullProbePolicy != nil {
		return m.pullProbePolicy(ctx, body)
	}
	return proto.Marshal(&opsv1.ProbePolicyConfigResponse{})
}

// PullProbeDBTargets is a programmable db-target downstream exit (default returns empty version + empty body = keep current).
func (m *mockControlClientV9) PullProbeDBTargets(ctx context.Context, body []byte) ([]byte, error) {
	if m.pullProbeDBTargets != nil {
		return m.pullProbeDBTargets(ctx, body)
	}
	return proto.Marshal(&opsv1.ProbeDBTargetsConfigResponse{})
}

// heartbeatFlakyServerV9 makes heartbeats inject failures by count: the first failFirst calls return
// non-protobuf garbage responses (the client fails deserialization but the TCP connection stays alive),
// then recovers — this covers the "consecutive heartbeat failures → reconnect" path rather than "disconnect → reconnect".
// when failRegisterFrom > 0, register requests starting from the Nth return an error, covering
// the re-register-failure branch after heartbeat recovery.
type heartbeatFlakyServerV9 struct {
	addrVal          string
	closeFn          func()
	mu               sync.Mutex
	heartbeats       int
	registers        int
	failFirst        int64
	failRegisterFrom int64
}

func newHeartbeatFlakyServerV9(t *testing.T, failFirst, failRegisterFrom int64) *heartbeatFlakyServerV9 {
	t.Helper()
	f := &heartbeatFlakyServerV9{failFirst: failFirst, failRegisterFrom: failRegisterFrom}
	handler := transportcore.HandlerFunc(func(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
		switch msgID {
		case protocol.MsgRegisterRequest:
			f.mu.Lock()
			f.registers++
			seen := int64(f.registers)
			f.mu.Unlock()
			if f.failRegisterFrom > 0 && seen >= f.failRegisterFrom {
				return nil, fmt.Errorf("register rejected #%d", seen)
			}
			return proto.Marshal(&agentv1.RegisterResponse{SessionId: "sess-v9hb"})
		case protocol.MsgHeartbeatRequest:
			f.mu.Lock()
			f.heartbeats++
			seen := int64(f.heartbeats)
			f.mu.Unlock()
			if seen <= atomic.LoadInt64(&f.failFirst) {
				return []byte("this-is-not-proto-v9"), nil
			}
			return proto.Marshal(&agentv1.HeartbeatResponse{})
		default:
			return proto.Marshal(&agentv1.RegisterCapabilitiesResponse{})
		}
	})
	srv, err := internaltcp.NewServer(&tcptr.Config{
		Address:        "127.0.0.1:0",
		Insecure:       true,
		RecvTimeout:    5 * time.Second,
		SendTimeout:    5 * time.Second,
		ConnectTimeout: time.Second,
	}, handler)
	require.NoError(t, err)
	f.addrVal = srv.Addr()
	f.closeFn = func() { _ = srv.Close() }
	go func() { _ = srv.Serve(context.Background()) }()
	t.Cleanup(f.closeFn)
	return f
}

func (f *heartbeatFlakyServerV9) addr() string { return f.addrVal }

func (f *heartbeatFlakyServerV9) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.registers, f.heartbeats
}

// newSyncAPIV9 returns an extension sync API with a fixed payload; onPull is invoked on every request.
func newSyncAPIV9(t *testing.T, onPull func()) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if onPull != nil {
			onPull()
		}
		_ = r.Body.Close()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"message":"ok","payload":{"agentId":"agent-v9","installations":[]}}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// --- upstream.go: Start / reconnectLoop ---

func TestUpstreamClientStart_DialFailureV9(t *testing.T) {
	client := NewUpstreamClient("127.0.0.1:1", "agent-v9-dial", agentlocal.NewLocalStore(), nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, client.Start(ctx)) // first dial fails, entering background reconnect
	time.Sleep(100 * time.Millisecond)
	client.Stop()
}

func TestUpstreamReconnectLoop_AttemptV9(t *testing.T) {
	client := NewUpstreamClient("127.0.0.1:1", "agent-v9-reconn", agentlocal.NewLocalStore(), nil)
	ctx, cancel := context.WithCancel(context.Background())
	go client.reconnectLoop(ctx, true)
	time.Sleep(200 * time.Millisecond) // covers the first attempt + failure log
	cancel()
}

// --- upstream.go: the second event of updateLoop debounce (timer non-nil path) and sync failure ---

func TestUpstreamUpdateLoop_SecondEventAndSyncFailureV9(t *testing.T) {
	f := newFakeControlServer(t)
	store := agentlocal.NewLocalStore()
	client := NewUpstreamClient(f.addr(), "agent-v9-upd", store, &UpstreamMetadata{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, client.Start(ctx))
	defer client.Stop()

	require.Eventually(t, func() bool { return f.registerCount() >= 1 }, 3*time.Second, 50*time.Millisecond)

	// first update: creates the timer.
	store.Register("s1", "svc", "127.0.0.1:9", "1.0", []*sdkv1.ProviderFunctionDescriptor{
		{Id: "fn-1", Version: "1.0"},
	}, nil)
	time.Sleep(100 * time.Millisecond)

	// second update (timer already exists): takes the timer.Stop/Reset branch.
	store.Register("s2", "svc", "127.0.0.1:9", "1.0", []*sdkv1.ProviderFunctionDescriptor{
		{Id: "fn-2", Version: "1.0"},
	}, nil)
	time.Sleep(100 * time.Millisecond)

	// kill the server before debounce expires: after the timer fires syncWithRetry fails and logs the error.
	f.closeFn()
	time.Sleep(800 * time.Millisecond)
}

// --- upstream.go: heartbeatLoop ---

func TestUpstreamHeartbeatLoop_DisconnectDialFailsV9(t *testing.T) {
	f := newFakeMuxControlServer(t)
	client := NewUpstreamClient(f.addr(), "agent-v9-hbdown", agentlocal.NewLocalStore(), nil)
	client.WithMetadata(UpstreamMetadata{HeartbeatInterval: 50 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, client.Start(ctx))

	require.Eventually(t, func() bool { return f.registerCount() >= 1 }, 3*time.Second, 50*time.Millisecond)

	// server goes offline: after the client detects the disconnect, every tick redial fails.
	f.closeFn()
	time.Sleep(400 * time.Millisecond)
	client.Stop()
}

func TestUpstreamHeartbeatLoop_CloseThenReconnectV9(t *testing.T) {
	f := newFakeMuxControlServer(t)
	client := NewUpstreamClient(f.addr(), "agent-v9-hbreconn", agentlocal.NewLocalStore(), nil)
	client.WithMetadata(UpstreamMetadata{HeartbeatInterval: 50 * time.Millisecond})
	reconnected := make(chan struct{}, 8)
	client.OnConnected(func() { reconnected <- struct{}{} })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, client.Start(ctx))
	defer client.Stop()

	// drain the signals produced by the initial registration (dialServer/syncOnce each call back once).
	<-reconnected
	time.Sleep(100 * time.Millisecond)
	for len(reconnected) > 0 {
		<-reconnected
	}

	// actively close the underlying connection (server still alive): the heartbeat loop detects the disconnect and redials to register successfully.
	require.NoError(t, client.currentClient().Close())
	select {
	case <-reconnected:
	case <-time.After(3 * time.Second):
		t.Fatal("reconnect after explicit close not observed")
	}
	time.Sleep(50 * time.Millisecond) // ensure the reconnect-success branch fully executes
}

func TestUpstreamHeartbeatLoop_ConsecutiveFailuresAndRecoveryV9(t *testing.T) {
	// first 3 heartbeat failures: #1/#2 trigger consecutive-failure reconnect (reconnect succeeds),
	// #3 fails then #4 succeeds → takes the "reregister after recovery" branch;
	// register failures from the 3rd onward → the re-register after recovery logs an alert.
	f := newHeartbeatFlakyServerV9(t, 3, 3)
	client := NewUpstreamClient(f.addr(), "agent-v9-hbflaky", agentlocal.NewLocalStore(), nil)
	client.WithMetadata(UpstreamMetadata{HeartbeatInterval: 60 * time.Millisecond})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, client.Start(ctx))
	defer client.Stop()

	require.Eventually(t, func() bool {
		regs, hbs := f.counts()
		return regs >= 2 && hbs >= 4
	}, 6*time.Second, 50*time.Millisecond)
}

// --- upstream.go: syncOnce / owner instance / reportMetrics ---

func TestUpstreamSyncOnce_TagsAndOwnerInstanceV9(t *testing.T) {
	store := agentlocal.NewLocalStore()
	store.Register("sess-1", "svc-1", "127.0.0.1:1", "1.0", []*sdkv1.ProviderFunctionDescriptor{
		{Id: "fn-tags", Version: "1.0", Tags: []string{"core"}},
	}, nil)
	client := NewUpstreamClient("mock", "agent-v9-sync", store, nil)
	mock := &mockControlClientV9{connected: true, instanceID: "inst-v9"}
	client.setClient(mock)

	require.NoError(t, client.syncOnce(context.Background()))

	mock.mu.Lock()
	require.Len(t, mock.registers, 1)
	reg := mock.registers[0]
	mock.mu.Unlock()
	require.Len(t, reg.Functions, 1)
	assert.Equal(t, []string{"core"}, reg.Functions[0].Tags)

	// the cluster instance ID from the registration response is recorded.
	assert.Equal(t, "inst-v9", client.ownerInstance())
}

// deprecated disconnect regression: agentlocal already retains fn.Deprecated, syncOnce assembles
// agentv1.FunctionDescriptor must copy it (previously missed → server contract deprecated is always false).
func TestUpstreamSyncOnceCopiesDeprecatedV9(t *testing.T) {
	store := agentlocal.NewLocalStore()
	store.Register("sess-1", "svc-1", "127.0.0.1:1", "1.0", []*sdkv1.ProviderFunctionDescriptor{
		{Id: "fn-deprecated", Version: "1.0", Deprecated: true},
		{Id: "fn-active", Version: "1.0"},
	}, nil)

	client := NewUpstreamClient("mock", "agent-v9-dep", store, nil)
	mock := &mockControlClientV9{connected: true}
	client.setClient(mock)

	require.NoError(t, client.syncOnce(context.Background()))

	mock.mu.Lock()
	require.Len(t, mock.registers, 1)
	reg := mock.registers[0]
	mock.mu.Unlock()
	byID := map[string]bool{}
	for _, f := range reg.Functions {
		byID[f.Id] = f.Deprecated
	}
	require.Len(t, reg.Functions, 2)
	assert.True(t, byID["fn-deprecated"], "deprecated 必须透传到 agentv1.FunctionDescriptor")
	assert.False(t, byID["fn-active"])
}

func TestUpstreamSetOwnerInstanceV9(t *testing.T) {
	client := NewUpstreamClient("127.0.0.1:1", "agent-v9-owner", agentlocal.NewLocalStore(), nil)
	client.setOwnerInstance("inst-42")
	assert.Equal(t, "inst-42", client.ownerInstance())
}

func TestUpstreamReportMetrics_CollectorInitV9(t *testing.T) {
	client := NewUpstreamClient("127.0.0.1:1", "agent-v9-metrics", agentlocal.NewLocalStore(), nil)
	client.reportMetrics(context.Background()) // lazily create the collector; send failures only log
	require.NotNil(t, client.metricsCollector)
}
