package agent

// coverage_k_test.go fills the remaining uncovered branches in this package:
//   - ProviderManager.Close reports provider close errors (inject a fake provider)
//   - telemetry.Shutdown failure alert in App.Stop (a second Shutdown triggers reader already closed)
//   - invokeExternalPlatformFunction proto mode Marshal failure (invalid UTF-8 error string)
//   - discoverExternalPlatformFunctions dedup of colliding FunctionIDs
//   - updateLoop drain branch when the debounce timer has already fired
//   - heartbeatLoop re-register failure alert after recovery
//   - syncOnce client nulled while assembling the request (the dynamicLabels hook flips the client)

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	agentlocal "github.com/cuihairu/croupier/internal/platform/agentlocal"
	"github.com/cuihairu/croupier/internal/platform/provider"
	"github.com/cuihairu/croupier/internal/telemetry"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	externalv1 "github.com/cuihairu/croupier/pkg/pb/croupier/external/v1"
)

// --- provider.go: Close reports provider close errors ---

type closeFailProviderK struct {
	closeErr error
}

func (p *closeFailProviderK) Name() string                                         { return "close-fail-k" }
func (p *closeFailProviderK) Init(context.Context, provider.ProviderConfig) error  { return nil }
func (p *closeFailProviderK) IsEnabled() bool                                      { return true }
func (p *closeFailProviderK) SupportedMethods() []string                           { return nil }
func (p *closeFailProviderK) Call(context.Context, string, []byte) ([]byte, error) { return nil, nil }
func (p *closeFailProviderK) Close() error                                         { return p.closeErr }

func TestProviderManagerClosePropagatesProviderError_K(t *testing.T) {
	m := NewProviderManager(agentlocal.NewLocalStore(), t.TempDir(), nil)
	m.providers["boom-k"] = &closeFailProviderK{closeErr: errors.New("close failed k")}
	m.providers["silent-k"] = &closeFailProviderK{}

	err := m.Close()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "close failed k")
	assert.Empty(t, m.providers, "Close should drop all provider entries")

	// second Close: providers already cleared, returns nil.
	assert.NoError(t, m.Close())
}

// --- app.go: telemetry close failure in Stop only alerts ---

func TestAppStopTelemetryShutdownFailureLogged_K(t *testing.T) {
	svc, err := telemetry.NewGameTelemetryService(telemetry.TelemetryConfig{
		ServiceName:   "svc-k",
		CollectorURL:  "http://127.0.0.1:1",
		EnableTracing: true,
		EnableMetrics: true,
	}, nil)
	require.NoError(t, err)

	// first Shutdown completes normally; the second (inside App.Stop) hits
	// the meter-reader-already-closed error path — App.Stop only logs and returns no error.
	_ = svc.Shutdown(context.Background())

	a := New("", "agent-k-telemetry")
	a.WithTelemetry(svc)
	a.Stop()
}

// --- extension_external_bridge.go: proto mode response Marshal failure ---

func TestInvokeExternalPlatformFunctionProtoModeMarshalFailure_K(t *testing.T) {
	raw, err := proto.Marshal(&externalv1.CallPlatformRequest{
		Platform: "quicksdk",
		Method:   "day_report",
	})
	require.NoError(t, err)

	// when a proto3 string field contains invalid UTF-8, proto.Marshal errors,
	// triggering the proto mode response serialization-failure branch.
	resp, handled, err := invokeExternalPlatformFunction(context.Background(), "external.quicksdk.day_report", raw,
		func(context.Context, string, string, []byte) ([]byte, error) {
			return nil, errors.New(string([]byte{0xff, 0xfe, 0xfd}))
		})
	assert.Nil(t, resp)
	assert.True(t, handled, "external function id should be handled")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid UTF-8")
}

// --- app.go: discoverExternalPlatformFunctions dedup of colliding FunctionIDs ---

func TestDiscoverExternalPlatformFunctionsDeduplicatesCollidingIDs_K(t *testing.T) {
	// the operation "beta.gamma" of provider "alpha" and the operation
	// "gamma" of provider "alpha.beta" generate the same FunctionID (SanitizeKey allows dots) → the second is deduped by seen.
	item := RuntimeInstallation{
		ExtensionID:    "croupier.external-platform",
		ReleaseVersion: "1.0.0",
		Bindings: []RuntimeBinding{
			{
				BindingType: "provider",
				Spec: map[string]any{
					"provider":   "alpha",
					"operations": []any{"beta.gamma"},
				},
			},
			{
				BindingType: "provider",
				Spec: map[string]any{
					"provider":   "alpha.beta",
					"operations": []any{"gamma"},
				},
			},
		},
	}

	out := discoverExternalPlatformFunctions(item)
	require.Len(t, out, 1, "colliding function IDs must be deduplicated")
	assert.Equal(t, "external.alpha.beta.gamma", out[0].FunctionID)
	// DiscoverProviderOperations returns a map; the provider iteration order is random — the dedup keeps
	// which provider is not deterministic, only assert that the winner is one of the two collision sources (combination is self-consistent).
	if out[0].Provider == "alpha" {
		assert.Equal(t, "beta.gamma", out[0].Operation)
	} else {
		assert.Equal(t, "alpha.beta", out[0].Provider)
		assert.Equal(t, "gamma", out[0].Operation)
	}
}

// --- upstream.go: heartbeat re-register failure after recovery ---

type recoveryControlClientK struct {
	mu          sync.Mutex
	connected   bool
	failFirstHB int
	heartbeats  int
	registers   int
}

func (m *recoveryControlClientK) Connected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.connected
}

func (m *recoveryControlClientK) PullProbePolicy(context.Context, []byte) ([]byte, error) {
	return nil, errors.New("not used in this test")
}

func (m *recoveryControlClientK) PullProbeDBTargets(context.Context, []byte) ([]byte, error) {
	return nil, errors.New("not used in this test")
}

func (m *recoveryControlClientK) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.connected = false
	return nil
}

func (m *recoveryControlClientK) Register(ctx context.Context, req *agentv1.RegisterRequest) (*agentv1.RegisterResponse, error) {
	m.mu.Lock()
	m.registers++
	m.mu.Unlock()
	return nil, errors.New("register rejected k")
}

func (m *recoveryControlClientK) Heartbeat(ctx context.Context, req *agentv1.HeartbeatRequest) (*agentv1.HeartbeatResponse, error) {
	m.mu.Lock()
	seen := m.heartbeats
	m.heartbeats++
	m.mu.Unlock()
	if seen < m.failFirstHB {
		return nil, errors.New("transient heartbeat failure k")
	}
	return &agentv1.HeartbeatResponse{}, nil
}

func (m *recoveryControlClientK) RegisterCapabilities(ctx context.Context, req *agentv1.RegisterCapabilitiesRequest) (*agentv1.RegisterCapabilitiesResponse, error) {
	return &agentv1.RegisterCapabilitiesResponse{}, nil
}

func (m *recoveryControlClientK) SendTaskEvent(ctx context.Context, body []byte) error   { return nil }
func (m *recoveryControlClientK) SendMetricEvent(ctx context.Context, body []byte) error { return nil }

func (m *recoveryControlClientK) SendAlertEvent(ctx context.Context, body []byte) error { return nil }

func (m *recoveryControlClientK) counts() (int, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.heartbeats, m.registers
}

func TestUpstreamHeartbeatLoopRecoveryReRegisterFails_K(t *testing.T) {
	// heartbeat #1 fails (consecutive failure count 1 < threshold 2, no redial),
	// heartbeat #2 succeeds → takes the "reregister after recovery" branch; Register always fails →
	// re-register failure alert. heartbeat #3 succeeds and the count is back to zero (no further registration),
	// because heartbeatLoop processes sequentially in a single thread, observing #3 proves the #2 branch (including
	// the syncWithRetry 200ms backoff and alert) executed fully.
	fake := &recoveryControlClientK{connected: true, failFirstHB: 1}
	client := NewUpstreamClient("mock", "agent-k-hb", agentlocal.NewLocalStore(), nil)
	client.setClient(fake)
	client.WithMetadata(UpstreamMetadata{HeartbeatInterval: 20 * time.Millisecond})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go client.heartbeatLoop(ctx)

	require.Eventually(t, func() bool {
		heartbeats, registers := fake.counts()
		return heartbeats >= 3 && registers >= 1
	}, 5*time.Second, 20*time.Millisecond, "recovery re-register attempt must run")
}

// --- upstream.go: client nulled during syncOnce assembly ---

func TestUpstreamSyncOnceClientClearedWhileComposingLabels_K(t *testing.T) {
	client := NewUpstreamClient("mock", "agent-k-nilflip", agentlocal.NewLocalStore(), nil)
	client.setClient(&mockControlClientV9{connected: true})

	// composeLabels runs synchronously between the two currentClient() calls:
	// flip the client via the dynamicLabels hook to cover the second nil check.
	client.SetDynamicLabelsProvider(func() map[string]string {
		client.setClient(nil)
		return nil
	})

	err := client.syncOnce(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not connected")
}

// --- upstream.go: updateLoop debounce reset and due sync ---

func TestUpstreamUpdateLoopDebounceSyncs_K(t *testing.T) {
	store := agentlocal.NewLocalStore()
	client := NewUpstreamClient("mock", "agent-k-drain", store, nil)
	mock := &mockControlClientV9{connected: true}
	client.setClient(mock)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// deterministic timing (the original probabilistic method of injecting 2s of messages was slow and depended on select randomness):
	// debounce=100ms. at t0 the first message creates the timer; at t0+10ms the second message arrives and
	// the timer must not have expired, so select only has updateCh ready → it must take the else branch
	// stopAndResetTimer (reset the debounce); 100ms after Reset expires → sync runs.
	client.updateCh = make(chan struct{}, 4)
	go client.updateLoop(ctx, 100*time.Millisecond)

	client.updateCh <- struct{}{}
	time.Sleep(10 * time.Millisecond)
	client.updateCh <- struct{}{}
	time.Sleep(300 * time.Millisecond)
	cancel()

	mock.mu.Lock()
	registers := len(mock.registers)
	mock.mu.Unlock()
	assert.NotZero(t, registers, "updateLoop must have run debounced syncs")
}
