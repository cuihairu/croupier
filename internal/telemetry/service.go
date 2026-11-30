package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// GameTelemetryService is the game telemetry service.
// It provides a high-level API integrated into the Croupier Server/Agent architecture.
type GameTelemetryService struct {
	provider *Provider
	logger   *slog.Logger
}

// NewGameTelemetryService creates a game telemetry service.
func NewGameTelemetryService(config TelemetryConfig, logger *slog.Logger) (*GameTelemetryService, error) {
	ctx := context.Background()

	provider, err := NewProvider(ctx, config, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to create telemetry provider: %w", err)
	}

	return &GameTelemetryService{
		provider: provider,
		logger:   logger,
	}, nil
}

// StartSpan creates a service span with common attributes.
func (s *GameTelemetryService) StartSpan(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	if s == nil || s.provider == nil || s.provider.GameTracer == nil {
		return ctx, trace.SpanFromContext(ctx)
	}
	return s.provider.GameTracer.tracer.Start(ctx, name, trace.WithAttributes(attrs...))
}

// EndSpan marks span success/failure and records duration.
func (s *GameTelemetryService) EndSpan(span trace.Span, startedAt time.Time, err error, attrs ...attribute.KeyValue) {
	if span == nil {
		return
	}
	if !startedAt.IsZero() {
		attrs = append(attrs, attribute.Int64("duration_ms", time.Since(startedAt).Milliseconds()))
	}
	if len(attrs) > 0 {
		span.SetAttributes(attrs...)
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	} else {
		span.SetStatus(codes.Ok, "")
	}
	span.End()
}

func (s *GameTelemetryService) TraceID(ctx context.Context) string {
	return TraceIDFromContext(ctx)
}

// === Croupier function call tracing ===

// TrackFunctionCall traces a Croupier function call.
func (s *GameTelemetryService) TrackFunctionCall(ctx context.Context, req FunctionCallRequest) (context.Context, trace.Span) {
	tracer := s.provider.GameTracer.tracer

	ctx, span := tracer.Start(ctx, "function.call",
		trace.WithAttributes(
			attribute.String("function.id", req.FunctionID),
			attribute.String("function.version", req.Version),
			GameUserIDKey.String(req.UserID),
			GameSessionIDKey.String(req.SessionID),
			GameIDKey.String(req.GameID),
			attribute.String("function.env", req.Environment),
			attribute.String("function.agent_id", req.AgentID),
		),
	)

	// Send analytics event.
	if s.provider.Bridge != nil {
		s.provider.Bridge.SendEvent(ctx, "function.call", span, []attribute.KeyValue{
			attribute.String("function.id", req.FunctionID),
			attribute.String("function.version", req.Version),
			GameUserIDKey.String(req.UserID),
			GameSessionIDKey.String(req.SessionID),
			GameIDKey.String(req.GameID),
			attribute.String("function.env", req.Environment),
			attribute.String("function.agent_id", req.AgentID),
		})
	}

	return ctx, span
}

// CompleteFunctionCall completes function call tracing.
func (s *GameTelemetryService) CompleteFunctionCall(ctx context.Context, result FunctionCallResult) {
	span := trace.SpanFromContext(ctx)
	if span != nil {
		span.SetAttributes(
			attribute.Int64("function.duration_ms", result.DurationMs),
			attribute.Bool("function.success", result.Success),
			attribute.String("function.result", result.ResultType),
		)

		if result.Success {
			span.SetName("function.call.success")
		} else {
			span.SetName("function.call.error")
			span.SetAttributes(
				attribute.String("error.message", result.ErrorMessage),
				attribute.String("error.code", result.ErrorCode),
			)
		}

		// Send analytics event.
		if s.provider.Bridge != nil {
			eventType := "function.call.success"
			if !result.Success {
				eventType = "function.call.error"
			}

			attrs := []attribute.KeyValue{
				attribute.Int64("function.duration_ms", result.DurationMs),
				attribute.Bool("function.success", result.Success),
				attribute.String("function.result", result.ResultType),
			}

			if !result.Success {
				attrs = append(attrs,
					attribute.String("error.message", result.ErrorMessage),
					attribute.String("error.code", result.ErrorCode),
				)
			}

			s.provider.Bridge.SendEvent(ctx, eventType, span, attrs)
		}

		span.End()
	}
}

// BridgeFunctionCall streams a platform function call into the analytics
// bridge (eventType e.g. function.call / function.call.success / .error);
// trace correlation is added when a span is active, safe without one.
func (s *GameTelemetryService) BridgeFunctionCall(ctx context.Context, eventType string, attrs ...attribute.KeyValue) {
	if s == nil || s.provider == nil || s.provider.Bridge == nil {
		return
	}
	s.provider.Bridge.SendEvent(ctx, eventType, trace.SpanFromContext(ctx), attrs)
}

// === permission check tracing ===

// TrackPermissionCheck traces a permission check.
func (s *GameTelemetryService) TrackPermissionCheck(ctx context.Context, req PermissionCheckRequest) (context.Context, trace.Span) {
	tracer := s.provider.GameTracer.tracer

	ctx, span := tracer.Start(ctx, "permission.check",
		trace.WithAttributes(
			GameUserIDKey.String(req.UserID),
			attribute.String("permission.resource", req.Resource),
			attribute.String("permission.action", req.Action),
			attribute.String("permission.scope", req.Scope),
		),
	)

	return ctx, span
}

// CompletePermissionCheck completes permission check tracing.
func (s *GameTelemetryService) CompletePermissionCheck(ctx context.Context, result PermissionCheckResult) {
	span := trace.SpanFromContext(ctx)
	if span != nil {
		span.SetAttributes(
			attribute.Bool("permission.granted", result.Granted),
			attribute.String("permission.reason", result.Reason),
			attribute.Int64("permission.duration_ms", result.DurationMs),
		)

		if result.Granted {
			span.SetName("permission.check.granted")
		} else {
			span.SetName("permission.check.denied")
		}

		// Send analytics event.
		if s.provider.Bridge != nil {
			eventType := "permission.check.granted"
			if !result.Granted {
				eventType = "permission.check.denied"
			}

			s.provider.Bridge.SendEvent(ctx, eventType, span, []attribute.KeyValue{
				attribute.Bool("permission.granted", result.Granted),
				attribute.String("permission.reason", result.Reason),
				attribute.Int64("permission.duration_ms", result.DurationMs),
			})
		}

		span.End()
	}
}

// === HTTP middleware integration ===

// HTTPMiddleware returns standard HTTP middleware for request tracing.
func (s *GameTelemetryService) HTTPMiddleware(handler http.Handler) http.Handler {
	return otelhttp.NewHandler(handler, "croupier-http")
}

// === Game event proxy methods ===

// StartUserSession proxies to GameTracer.
func (s *GameTelemetryService) StartUserSession(ctx context.Context, req SessionStartRequest) (context.Context, trace.Span) {
	return s.provider.GameTracer.StartUserSession(ctx, req)
}

// EndUserSession proxies to GameTracer.
func (s *GameTelemetryService) EndUserSession(ctx context.Context, req SessionEndRequest) {
	s.provider.GameTracer.EndUserSession(ctx, req)
}

// StartLevelPlaythrough proxies to GameTracer.
func (s *GameTelemetryService) StartLevelPlaythrough(ctx context.Context, req LevelStartRequest) (context.Context, trace.Span) {
	return s.provider.GameTracer.StartLevelPlaythrough(ctx, req)
}

// CompleteLevelPlaythrough proxies to GameTracer.
func (s *GameTelemetryService) CompleteLevelPlaythrough(ctx context.Context, result LevelCompleteRequest) {
	s.provider.GameTracer.CompleteLevelPlaythrough(ctx, result)
}

// TrackEconomyTransaction proxies to GameTracer.
func (s *GameTelemetryService) TrackEconomyTransaction(ctx context.Context, transaction EconomyTransaction) {
	s.provider.GameTracer.TrackEconomyTransaction(ctx, transaction)
}

// === Health checks ===

// Health checks the telemetry service.
func (s *GameTelemetryService) Health(ctx context.Context) error {
	if s.provider.Bridge != nil {
		return s.provider.Bridge.Health(ctx)
	}
	return nil
}

// === Lifecycle management ===

// Shutdown gracefully shuts down the service.
func (s *GameTelemetryService) Shutdown(ctx context.Context) error {
	return s.provider.Shutdown(ctx)
}

// === Request/response structs ===

// FunctionCallRequest is a function call request.
type FunctionCallRequest struct {
	FunctionID  string
	Version     string
	UserID      string
	SessionID   string
	GameID      string
	Environment string
	AgentID     string
	Parameters  map[string]interface{}
}

// FunctionCallResult is a function call result.
type FunctionCallResult struct {
	Success      bool
	DurationMs   int64
	ResultType   string
	ErrorMessage string
	ErrorCode    string
}

// PermissionCheckRequest is a permission check request.
type PermissionCheckRequest struct {
	UserID   string
	Resource string
	Action   string
	Scope    string
}

// PermissionCheckResult is a permission check result.
type PermissionCheckResult struct {
	Granted    bool
	Reason     string
	DurationMs int64
}
