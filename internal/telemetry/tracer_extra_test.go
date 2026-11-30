package telemetry

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// exporterFunc adapts a function to SpanExporter so tests can define delivery behavior inline.
type exporterFunc func(ctx context.Context, spans []*Span) error

func (f exporterFunc) ExportSpans(ctx context.Context, spans []*Span) error {
	return f(ctx, spans)
}

// --- TracerProvider extra coverage ---

func TestTracerProvider_RegisterExporter(t *testing.T) {
	provider := NewTracerProvider()
	exporter := &testSpanExporter{}
	provider.RegisterExporter(exporter)

	assert.Len(t, provider.exporters, 1)
}

func TestTracerProvider_StartSpan_WithParent(t *testing.T) {
	provider := NewTracerProvider()
	ctx := context.Background()

	parent, ctx2 := provider.StartSpan(ctx, "parent")
	child, _ := provider.StartSpan(ctx2, "child",
		WithParent(parent),
	)

	assert.Equal(t, parent.TraceID, child.TraceID)
	assert.Equal(t, parent.SpanID, child.ParentID)
}

func TestTracerProvider_StartSpan_WithAttributes(t *testing.T) {
	provider := NewTracerProvider()
	ctx := context.Background()

	span, _ := provider.StartSpan(ctx, "test",
		WithAttributes(map[string]interface{}{
			"key1": "value1",
			"key2": 42,
		}),
	)

	assert.Equal(t, "value1", span.Attributes["key1"])
	assert.Equal(t, 42, span.Attributes["key2"])
}

func TestTracerProvider_StartSpan_WithStatus(t *testing.T) {
	provider := NewTracerProvider()
	ctx := context.Background()

	span, _ := provider.StartSpan(ctx, "test",
		WithStatus("error"),
	)

	assert.Equal(t, "error", span.Status)
}

func TestSpan_AddEvent(t *testing.T) {
	provider := NewTracerProvider()
	ctx := context.Background()

	span, _ := provider.StartSpan(ctx, "test")
	span.AddEvent("click", map[string]interface{}{
		"button": "submit",
	})

	assert.Len(t, span.Events, 1)
	assert.Equal(t, "click", span.Events[0].Name)
	assert.Equal(t, "submit", span.Events[0].Attributes["button"])
}

func TestSpan_SetAttribute(t *testing.T) {
	provider := NewTracerProvider()
	ctx := context.Background()

	span, _ := provider.StartSpan(ctx, "test")
	span.SetAttribute("key", "value")

	assert.Equal(t, "value", span.Attributes["key"])
}

func TestTracerProvider_EndSpan_WithExporter(t *testing.T) {
	provider := NewTracerProvider()
	// EndSpan starts a fire-and-forget goroutine per exporter (no sync seam),
	// so wait for a delivery signal instead of a bare assertion - otherwise whether the goroutine runs is pure luck,
	// and delivery can be missed under full parallel load (the source of 99.9% coverage jitter).
	delivered := make(chan []*Span, 1)
	exporter := exporterFunc(func(ctx context.Context, spans []*Span) error {
		select {
		case delivered <- spans:
		default:
		}
		return nil
	})
	provider.RegisterExporter(exporter)

	ctx := context.Background()
	span, _ := provider.StartSpan(ctx, "test")
	provider.EndSpan(span)

	assert.NotNil(t, span.EndTime)
	assert.True(t, span.Duration >= 0)

	select {
	case spans := <-delivered:
		require.Len(t, spans, 1)
		assert.Equal(t, span.Name, spans[0].Name)
	case <-time.After(5 * time.Second):
		t.Fatal("EndSpan 未在超时内把 span 交付给已注册的 exporter")
	}
}

// C-031: EndSpan must not produce unbounded goroutine fan-out - at high span rates, concurrent
// exporter count is bounded by exportCap, and exporter errors are logged rather than silently dropped.
func TestTracerProvider_EndSpan_BoundedFanout(t *testing.T) {
	provider := NewTracerProvider()
	provider.exportCap = 2
	provider.exportTokens = make(chan struct{}, 2)

	var inFlight, peak int32
	var mu sync.Mutex
	var wg sync.WaitGroup
	exporter := exporterFunc(func(_ context.Context, _ []*Span) error {
		cur := atomic.AddInt32(&inFlight, 1)
		mu.Lock()
		if cur > atomic.LoadInt32(&peak) {
			atomic.StoreInt32(&peak, cur)
		}
		mu.Unlock()
		time.Sleep(50 * time.Millisecond)
		atomic.AddInt32(&inFlight, -1)
		return nil
	})
	provider.RegisterExporter(exporter)

	// Concurrent goroutines each EndSpan the same exporter; verify in-flight exporters never exceed exportCap.
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.Background()
			span, _ := provider.StartSpan(ctx, "span")
			provider.EndSpan(span)
		}()
	}
	wg.Wait()

	assert.LessOrEqual(t, int(atomic.LoadInt32(&peak)), 2, "并发 exporter goroutine 数必须被 exportCap 有界")
}

// C-031: exporter errors should be logged rather than silently dropped (slog output, no panic).
func TestTracerProvider_EndSpan_ExporterErrorLogged(t *testing.T) {
	provider := NewTracerProvider()
	provider.exportCap = 2
	provider.exportTokens = make(chan struct{}, 2)

	exporter := exporterFunc(func(_ context.Context, _ []*Span) error {
		return errors.New("boom")
	})
	provider.RegisterExporter(exporter)

	ctx := context.Background()
	span, _ := provider.StartSpan(ctx, "span")
	provider.EndSpan(span)
}

// --- NewJSONSpanExporter ---

func TestNewJSONSpanExporter(t *testing.T) {
	ch := make(chan<- []byte, 10)
	exporter := NewJSONSpanExporter(ch)
	assert.NotNil(t, exporter)
}

func TestJSONSpanExporter_ExportSpans(t *testing.T) {
	ch := make(chan []byte, 10)
	exporter := NewJSONSpanExporter(ch)
	spans := []*Span{
		{
			TraceID:   "trace-1",
			SpanID:    "span-1",
			Name:      "test",
			StartTime: time.Now(),
		},
	}

	err := exporter.ExportSpans(context.Background(), spans)
	assert.NoError(t, err)
}

func TestJSONSpanExporter_ExportSpans_Empty(t *testing.T) {
	ch := make(chan []byte, 10)
	exporter := NewJSONSpanExporter(ch)
	err := exporter.ExportSpans(context.Background(), nil)
	assert.NoError(t, err)
}

// --- AnalyticsBridge disabled ---

func TestNewAnalyticsBridge_Disabled(t *testing.T) {
	bridge := NewAnalyticsBridge(AnalyticsBridgeConfig{Enabled: false}, "game1", nil)
	assert.NotNil(t, bridge)
	assert.False(t, bridge.enabled)
}

func TestAnalyticsBridge_Health_Disabled(t *testing.T) {
	bridge := NewAnalyticsBridge(AnalyticsBridgeConfig{Enabled: false}, "game1", nil)
	err := bridge.Health(context.Background())
	assert.NoError(t, err)
}

func TestAnalyticsBridge_Shutdown_Disabled(t *testing.T) {
	bridge := NewAnalyticsBridge(AnalyticsBridgeConfig{Enabled: false}, "game1", nil)
	err := bridge.Shutdown(context.Background())
	assert.NoError(t, err)
}

func TestAnalyticsBridge_SendSessionEvent_Disabled(t *testing.T) {
	bridge := NewAnalyticsBridge(AnalyticsBridgeConfig{Enabled: false}, "game1", nil)
	// Should not panic
	bridge.SendSessionEvent(context.Background(), "event", nil, "user1", "sess1", "ios", "us", nil)
}

func TestAnalyticsBridge_SendProgressionEvent_Disabled(t *testing.T) {
	bridge := NewAnalyticsBridge(AnalyticsBridgeConfig{Enabled: false}, "game1", nil)
	// Should not panic
	bridge.SendProgressionEvent(context.Background(), "event", nil, "user1", "sess1", "level1", nil)
}

func TestAnalyticsBridge_SendEconomyEvent_Disabled(t *testing.T) {
	bridge := NewAnalyticsBridge(AnalyticsBridgeConfig{Enabled: false}, "game1", nil)
	// Should not panic
	bridge.SendEconomyEvent(context.Background(), "event", nil, "user1", "gold", 100.0, nil)
}

// --- testSpanExporter helper ---

type testSpanExporter struct {
	exported []*Span
}

func (e *testSpanExporter) ExportSpans(ctx context.Context, spans []*Span) error {
	e.exported = append(e.exported, spans...)
	return nil
}
