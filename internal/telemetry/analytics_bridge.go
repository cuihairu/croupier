package telemetry

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// AnalyticsBridge bridges OpenTelemetry events into the existing Analytics system
type AnalyticsBridge struct {
	redisClient *redis.Client
	logger      *slog.Logger
	gameID      string
	enabled     bool

	// MQ config
	topicPrefix    string
	retentionHours int
	batchSize      int
	flushInterval  time.Duration

	// Batch send buffer
	eventBatch   []AnalyticsEvent
	batchChannel chan AnalyticsEvent

	// stopCh stops batchProcessor; previously this goroutine had no exit
	// path (leak), and Shutdown called flushBatch on the caller goroutine,
	// concurrently reading/writing eventBatch with the processor (-race reports).
	stopCh          chan struct{}
	processorExited chan struct{}
}

// AnalyticsEvent is a normalized game analytics event
type AnalyticsEvent struct {
	EventType  string                 `json:"eventType"`
	GameID     string                 `json:"gameId"`
	UserID     string                 `json:"userId"`
	SessionID  string                 `json:"sessionId"`
	Platform   string                 `json:"platform"`
	Region     string                 `json:"region"`
	Timestamp  int64                  `json:"timestamp"`
	Attributes map[string]interface{} `json:"attributes"`
	TraceID    string                 `json:"traceId,omitempty"`
	SpanID     string                 `json:"spanId,omitempty"`
}

// analyticsEventsStream is the single stream consumed by cmd/analytics-worker.
// The previous per-event-type streams (game:events:<type>) had no consumer.
const analyticsEventsStream = "analytics:events"

// workerPayloadFromEvent converts a bridge AnalyticsEvent into the snake_case
// envelope the analytics worker parses (worker.asString keys). ts uses
// RFC3339 which both worker.parseEventTime (aggregation) and
// worker.normalizeTimestamp (detail insert) accept.
func workerPayloadFromEvent(e AnalyticsEvent) map[string]interface{} {
	// Timestamp is UnixMilli (time.Now().UnixMilli() in SendEvent); restore
	// it as milliseconds -- parsing as seconds puts events 50k years ahead,
	// so worker-side ClickHouse event_time parsing fails into dead letters (T12 prod).
	ts := time.UnixMilli(e.Timestamp).UTC().Format(time.RFC3339)
	payload := map[string]interface{}{
		"event":      e.EventType,
		"game_id":    e.GameID,
		"user_id":    e.UserID,
		"session_id": e.SessionID,
		"platform":   e.Platform,
		"ts":         ts,
	}
	props := map[string]interface{}{}
	for k, v := range e.Attributes {
		props[k] = v
	}
	if e.TraceID != "" {
		props["trace_id"] = e.TraceID
	}
	if e.SpanID != "" {
		props["span_id"] = e.SpanID
	}
	if e.Region != "" {
		payload["country"] = normalizeCountry(e.Region)
	}
	if len(props) > 0 {
		payload["props"] = props
	}
	return payload
}

// normalizeCountry coerces region/country hints into the ISO-2 form the
// ClickHouse FixedString(2) country column expects; unknown values are
// dropped rather than written as an invalid fixed-width string.
func normalizeCountry(region string) string {
	trimmed := strings.TrimSpace(region)
	if len(trimmed) == 2 {
		return strings.ToUpper(trimmed)
	}
	// Common full names seen from platform hints
	switch strings.ToLower(trimmed) {
	case "cn", "china":
		return "CN"
	case "us", "usa", "united states":
		return "US"
	case "jp", "japan":
		return "JP"
	case "kr", "korea":
		return "KR"
	case "de", "germany":
		return "DE"
	case "gb", "uk", "united kingdom":
		return "GB"
	}
	return ""
}

// AnalyticsBridgeConfig configures the Analytics bridge
type AnalyticsBridgeConfig struct {
	Enabled        bool          `yaml:"enabled"`
	RedisAddr      string        `yaml:"redis_addr"`
	RedisPassword  string        `yaml:"redis_password"`
	RedisDB        int           `yaml:"redis_db"`
	TopicPrefix    string        `yaml:"topic_prefix"`
	RetentionHours int           `yaml:"retention_hours"`
	BatchSize      int           `yaml:"batch_size"`
	FlushInterval  time.Duration `yaml:"flush_interval"`
}

// NewAnalyticsBridge creates an Analytics bridge
func NewAnalyticsBridge(config AnalyticsBridgeConfig, gameID string, logger *slog.Logger) *AnalyticsBridge {
	if !config.Enabled {
		return &AnalyticsBridge{enabled: false}
	}

	// Create the Redis client
	rdb := redis.NewClient(&redis.Options{
		Addr:     config.RedisAddr,
		Password: config.RedisPassword,
		DB:       config.RedisDB,
	})

	if logger == nil {
		logger = slog.Default()
	}

	// Defensive defaults: the YAML config path (MergeEnv only overrides when the env
	// var exists) can carry zero FlushInterval/BatchSize -- NewTicker(0) panics and
	// crashes the server (prod: deploy stack restart loop after enabling the bridge).
	if config.FlushInterval <= 0 {
		config.FlushInterval = 30 * time.Second
	}
	if config.BatchSize <= 0 {
		config.BatchSize = 100
	}

	bridge := &AnalyticsBridge{
		redisClient:     rdb,
		logger:          logger,
		gameID:          gameID,
		enabled:         true,
		topicPrefix:     config.TopicPrefix,
		retentionHours:  config.RetentionHours,
		batchSize:       config.BatchSize,
		flushInterval:   config.FlushInterval,
		batchChannel:    make(chan AnalyticsEvent, config.BatchSize*2),
		stopCh:          make(chan struct{}),
		processorExited: make(chan struct{}),
	}

	// Start the batch processor goroutine
	go func() {
		defer close(bridge.processorExited)
		bridge.batchProcessor()
	}()

	return bridge
}

// batchProcessor processes events in batches
func (b *AnalyticsBridge) batchProcessor() {
	if !b.enabled {
		return
	}

	ticker := time.NewTicker(b.flushInterval)
	defer ticker.Stop()

	for {
		select {
		case event := <-b.batchChannel:
			b.eventBatch = append(b.eventBatch, event)
			if len(b.eventBatch) >= b.batchSize {
				b.flushBatch()
			}

		case <-ticker.C:
			if len(b.eventBatch) > 0 {
				b.flushBatch()
			}

		case <-b.stopCh:
			// Drain the buffer and batch before exit so no events are lost
			for {
				select {
				case event := <-b.batchChannel:
					b.eventBatch = append(b.eventBatch, event)
				default:
					b.flushBatch()
					return
				}
			}
		}
	}
}

// flushBatch flushes the batch of events to Redis
func (b *AnalyticsBridge) flushBatch() {
	if len(b.eventBatch) == 0 {
		return
	}

	ctx := context.Background()
	pipe := b.redisClient.Pipeline()

	// All bridge events are behavioral: they flow into the single stream the
	// analytics worker consumes (analytics:events). The worker normalizes
	// dotted OTel event names (session.start etc.) via its alias table, so
	// the bridge keeps OTel semantic naming untouched.
	for _, event := range b.eventBatch {
		data, err := json.Marshal(workerPayloadFromEvent(event))
		if err != nil {
			b.logger.Error("Failed to marshal analytics event",
				"error", err, "event_type", event.EventType)
			continue
		}

		pipe.XAdd(ctx, &redis.XAddArgs{
			Stream: analyticsEventsStream,
			Values: map[string]interface{}{
				"data": string(data),
			},
		})
	}

	// The consumer (cmd/analytics-worker) owns stream trimming via
	// ANALYTICS_REDIS_MAXLEN on its publisher side; retention here only
	// guards against an idle worker leaving the stream to grow.
	if b.retentionHours > 0 {
		pipe.Expire(ctx, analyticsEventsStream, time.Duration(b.retentionHours)*time.Hour)
	}

	// Execute the batch operation
	if _, err := pipe.Exec(ctx); err != nil {
		b.logger.Error("Failed to send analytics events to Redis",
			"error", err, "batch_size", len(b.eventBatch))
	} else {
		b.logger.Debug("Analytics events sent to Redis",
			"stream", analyticsEventsStream, "batch_size", len(b.eventBatch))
	}

	// Clear the batch
	b.eventBatch = b.eventBatch[:0]
}

// SendEvent sends an analytics event
func (b *AnalyticsBridge) SendEvent(ctx context.Context, eventType string, span trace.Span, attrs []attribute.KeyValue) {
	if !b.enabled {
		return
	}

	// Build the normalized event
	event := AnalyticsEvent{
		EventType:  eventType,
		GameID:     b.gameID,
		Timestamp:  time.Now().UnixMilli(),
		Attributes: make(map[string]interface{}),
	}

	// Extract the span context
	if span != nil {
		spanCtx := span.SpanContext()
		if spanCtx.HasTraceID() {
			event.TraceID = spanCtx.TraceID().String()
		}
		if spanCtx.HasSpanID() {
			event.SpanID = spanCtx.SpanID().String()
		}
	}

	// Convert attributes
	for _, attr := range attrs {
		key := string(attr.Key)
		value := attr.Value.AsInterface()

		switch key {
		case "game.user_id":
			event.UserID = value.(string)
		case "game.session_id":
			event.SessionID = value.(string)
		case "game.platform":
			event.Platform = value.(string)
		case "game.region":
			event.Region = value.(string)
		default:
			event.Attributes[key] = value
		}
	}

	// Send the event asynchronously
	select {
	case b.batchChannel <- event:
	default:
		b.logger.Warn("Analytics event channel full, dropping event",
			"event_type", eventType, "user_id", event.UserID)
	}
}

// SendSessionEvent sends session-related events
func (b *AnalyticsBridge) SendSessionEvent(ctx context.Context, eventType string, span trace.Span, userID, sessionID, platform, region string, extra map[string]interface{}) {
	attrs := []attribute.KeyValue{
		GameUserIDKey.String(userID),
		GameSessionIDKey.String(sessionID),
		GamePlatformKey.String(platform),
		GameRegionKey.String(region),
	}

	// Add extra attributes
	for k, v := range extra {
		switch value := v.(type) {
		case string:
			attrs = append(attrs, attribute.String(k, value))
		case int:
			attrs = append(attrs, attribute.Int(k, value))
		case int64:
			attrs = append(attrs, attribute.Int64(k, value))
		case float64:
			attrs = append(attrs, attribute.Float64(k, value))
		case bool:
			attrs = append(attrs, attribute.Bool(k, value))
		}
	}

	b.SendEvent(ctx, eventType, span, attrs)
}

// SendProgressionEvent sends progression-related events
func (b *AnalyticsBridge) SendProgressionEvent(ctx context.Context, eventType string, span trace.Span, userID, sessionID, levelID string, extra map[string]interface{}) {
	attrs := []attribute.KeyValue{
		GameUserIDKey.String(userID),
		GameSessionIDKey.String(sessionID),
		ProgressionLevelIDKey.String(levelID),
	}

	for k, v := range extra {
		switch value := v.(type) {
		case string:
			attrs = append(attrs, attribute.String(k, value))
		case int:
			attrs = append(attrs, attribute.Int(k, value))
		case int64:
			attrs = append(attrs, attribute.Int64(k, value))
		case float64:
			attrs = append(attrs, attribute.Float64(k, value))
		case bool:
			attrs = append(attrs, attribute.Bool(k, value))
		}
	}

	b.SendEvent(ctx, eventType, span, attrs)
}

// SendEconomyEvent sends economy-related events
func (b *AnalyticsBridge) SendEconomyEvent(ctx context.Context, eventType string, span trace.Span, userID, currency string, amount float64, extra map[string]interface{}) {
	attrs := []attribute.KeyValue{
		GameUserIDKey.String(userID),
		EconomyCurrencyKey.String(currency),
		EconomyAmountKey.Float64(amount),
	}

	for k, v := range extra {
		switch value := v.(type) {
		case string:
			attrs = append(attrs, attribute.String(k, value))
		case int:
			attrs = append(attrs, attribute.Int(k, value))
		case int64:
			attrs = append(attrs, attribute.Int64(k, value))
		case float64:
			attrs = append(attrs, attribute.Float64(k, value))
		case bool:
			attrs = append(attrs, attribute.Bool(k, value))
		}
	}

	b.SendEvent(ctx, eventType, span, attrs)
}

// Shutdown gracefully stops the batch goroutine (its exit path flushes) then closes
// Redis. Previously it flushed on the caller goroutine, racing on eventBatch.
func (b *AnalyticsBridge) Shutdown(ctx context.Context) error {
	if !b.enabled {
		return nil
	}
	// Hand-built instances (tests) may have no goroutine; select on a nil
	// channel blocks forever, so guard uninitialized fields idempotently.
	if b.stopCh != nil {
		select {
		case <-b.stopCh:
		default:
			close(b.stopCh)
		}
	}
	if b.processorExited != nil {
		<-b.processorExited
	}
	// The processor exit path already flushed; this is a fallback for hand-built instances (no goroutine).
	b.flushBatch()

	if b.redisClient != nil {
		return b.redisClient.Close()
	}
	return nil
}

// Health checks the bridge's health
func (b *AnalyticsBridge) Health(ctx context.Context) error {
	if !b.enabled {
		return nil
	}

	return b.redisClient.Ping(ctx).Err()
}
