package telemetry

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
)

// --- provider.go seam injection: unreachable error branches ---

// NewGameMetrics uses fixed valid instrument names with a global meter; there is no failing input.
func TestNewProvider_GameMetricsErrorSeam(t *testing.T) {
	orig := providerMetrics
	providerMetrics = func(meter metric.Meter) (*GameMetrics, error) {
		return nil, errors.New("injected game metrics failure")
	}
	t.Cleanup(func() { providerMetrics = orig })

	cfg := TelemetryConfig{ServiceName: "svc"}
	_, err := NewProvider(context.Background(), cfg, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to create game metrics")
	assert.Contains(t, err.Error(), "injected game metrics failure")
}

// --- setMetricField type-mismatch panic ---

// A value not implementing the field interface must panic with a locatable error.
func TestSetMetricFieldValueNotImplementingPanics(t *testing.T) {
	defer func() {
		r := recover()
		require.NotNil(t, r, "non-implementing value must panic")
		msg, ok := r.(string)
		require.True(t, ok)
		assert.Contains(t, msg, "does not implement")
		assert.Contains(t, msg, "SessionCounter")
	}()
	setMetricField(&GameMetrics{}, "SessionCounter", "not-a-counter")
}

// --- Health nil-Bridge fallback ---

// A zero-value Provider constructed directly (not via
// NewGameTelemetryService) has no Bridge; Health must return nil, not panic.
func TestGameTelemetryServiceHealthNilBridge(t *testing.T) {
	svc := &GameTelemetryService{provider: &Provider{}}
	require.NoError(t, svc.Health(context.Background()))
}

// --- ExportPrometheus Collect error branch ---

// (*MetricsRegistry).Collect always returns nil error; inject to reach the error branch.
func TestExportPrometheusCollectErrorSeam(t *testing.T) {
	orig := registryCollect
	registryCollect = func(r *MetricsRegistry, ctx context.Context) ([]Metric, error) {
		return nil, errors.New("injected collect failure")
	}
	t.Cleanup(func() { registryCollect = orig })

	out, err := NewMetricsRegistry().ExportPrometheus()
	require.Error(t, err)
	assert.Empty(t, out)
	assert.Contains(t, err.Error(), "injected collect failure")
}

// --- JSONSpanExporter drops when output channel is full ---

func TestJSONSpanExporterChannelFullDrops(t *testing.T) {
	out := make(chan []byte, 1)
	exporter := NewJSONSpanExporter(out)

	provider := NewTracerProvider()
	spans := make([]*Span, 0, 3)
	for i := 0; i < 3; i++ {
		span, _ := provider.StartSpan(context.Background(), "drop-me")
		spans = append(spans, span)
	}

	require.NoError(t, exporter.ExportSpans(context.Background(), spans))
	assert.Len(t, out, 1, "buffer of 1 must keep first span and drop the rest without blocking")
}

// --- EndUserSession abnormal end (crash) takes the Error status branch ---

// cause=crash must: land the event in the stream (cause_end=crash), not panic,
// and take the codes.Error path (reachable with a noop SpanFromContext span).
func TestGameTracerEndUserSessionCrashCause(t *testing.T) {
	bridge, _, client := newMiniRedisBridge(t, 100, time.Hour)
	meter := metricnoop.NewMeterProvider().Meter("test")
	metrics, err := NewGameMetrics(meter)
	require.NoError(t, err)
	tracer := NewGameTracer(otel.Tracer("test"), metrics, bridge)

	assert.NotPanics(t, func() {
		tracer.EndUserSession(context.Background(), SessionEndRequest{
			UserID:     "u-crash",
			SessionID:  "s-crash",
			DurationMs: 42000,
			CauseOfEnd: "crash",
		})
	})

	require.NoError(t, bridge.Shutdown(context.Background()))
	waitForStreamLength(t, client, analyticsEventsStream, 1)

	msgs, err := client.XRange(context.Background(), analyticsEventsStream, "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	raw, ok := msgs[0].Values["data"].(string)
	require.True(t, ok, "stream entry must carry data field")
	payload := decodeWorkerPayload(t, raw)
	props, ok := payload["props"].(map[string]interface{})
	require.True(t, ok, "props must be an object: %+v", payload)
	assert.Equal(t, "crash", props["cause_end"])
	assert.Equal(t, "u-crash", payload["user_id"])
}

// --- batchProcessor stop-drain branch ---

// Events still in batchChannel during Shutdown drain must be batched, not
// lost. The outer select picks randomly when both (event ready, stopCh ready)
// are ready; repeat rounds hit the stop branch and assert each event lands.
func TestBatchProcessorStopDrainPicksUpBufferedEvent(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	const rounds = 150
	for i := 0; i < rounds; i++ {
		b := &AnalyticsBridge{
			enabled:       true,
			logger:        logger,
			redisClient:   client,
			gameID:        "game-drain",
			batchSize:     10,
			flushInterval: time.Hour,
			batchChannel:  make(chan AnalyticsEvent, 4),
			stopCh:        make(chan struct{}),
		}
		b.batchChannel <- AnalyticsEvent{EventType: "session.end", GameID: "game-drain"}
		close(b.stopCh)

		done := make(chan struct{})
		go func() {
			b.batchProcessor()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d: batchProcessor did not terminate", i)
		}

		assert.Empty(t, b.eventBatch, "round %d: drain must flush buffered event", i)
		n, err := client.XLen(context.Background(), analyticsEventsStream).Result()
		require.NoError(t, err)
		require.EqualValues(t, i+1, n, "round %d: exactly one event must land in stream", i)
	}
}
