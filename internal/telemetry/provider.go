package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

// TelemetryConfig is the OpenTelemetry config
type TelemetryConfig struct {
	Enabled        bool    `yaml:"enabled"`
	ServiceName    string  `yaml:"service_name"`
	ServiceVersion string  `yaml:"service_version"`
	Environment    string  `yaml:"environment"`
	CollectorURL   string  `yaml:"collector_url"`
	GameID         string  `yaml:"game_id"`
	EnableTracing  bool    `yaml:"enable_tracing"`
	EnableMetrics  bool    `yaml:"enable_metrics"`
	SamplingRatio  float64 `yaml:"sampling_ratio"`

	// TLS config
	UseTLS  bool   `yaml:"use_tls"` // whether to use TLS to connect to the Collector
	Headers string `yaml:"headers"` // custom HTTP headers (e.g. Authorization)

	// Analytics bridge config
	Analytics AnalyticsBridgeConfig `yaml:"analytics"`
}

// shutdowner is the minimal surface of the OTel SDK tracer/meter provider held by Provider
// (both expose Shutdown(context.Context) error). Fields stay as interface types so the
// no_otel trimmed build can compile this file without importing SDK types.
type shutdowner interface {
	Shutdown(context.Context) error
}

// Provider is the OpenTelemetry provider
type Provider struct {
	TracerProvider shutdowner
	MeterProvider  shutdowner
	GameMetrics    *GameMetrics
	GameTracer     *GameTracer
	Bridge         *AnalyticsBridge
	config         TelemetryConfig
}

// Injectable seam: the error branch of NewGameMetrics (the global noop meter creates a fixed valid
// metric name, so there is no failing input) can only be reached via test injection. The OTel SDK-side
// injection seams (resource.New / OTLP exporter construction) moved to provider_sdk_default.go with assembly.
var providerMetrics = NewGameMetrics

// NewProvider creates an OpenTelemetry provider
func NewProvider(ctx context.Context, config TelemetryConfig, logger *slog.Logger) (*Provider, error) {
	normalizeConfig(&config)

	provider := &Provider{config: config}

	// Master switch gating (todo.md:31, same policy as go-plugin): when Enabled=false, the tracing/metrics
	// sub-switches are all disabled -- no exporter, no periodic export task, no global SDK provider
	// registration; only the lightweight API surface remains (W3C TraceContext propagation,
	// noop tracer/meter, self-gated Analytics bridge). Sub-switches must not override the master switch.
	if !config.Enabled {
		return provider.assembleLightweight(logger)
	}

	// Disablable build is fail-closed (no_otel build tag): when the binary lacks OTel
	// SDK/exporter assembly, config-enabled explicitly errors instead of silently degrading to export-less
	// runs (config says on but the artifact cannot do it -- an error the operator must see).
	if otelAssemblyTrimmed {
		return nil, fmt.Errorf("telemetry enabled but this binary was built without OTel support (no_otel build tag); disable telemetry or rebuild without the tag")
	}

	tracerProvider, meterProvider, err := assembleSDK(ctx, config, logger)
	if err != nil {
		return nil, err
	}
	provider.TracerProvider = tracerProvider
	provider.MeterProvider = meterProvider

	return provider.assembleLightweight(logger)
}

// assembleLightweight fills in the always-present lightweight API surface: propagator, business
// metrics (global meter, noop under master-off/trimmed build), Analytics bridge (self-gated), and game tracer.
func (p *Provider) assembleLightweight(logger *slog.Logger) (*Provider, error) {
	// Set up the text map propagator (trace-context is retained: still present in trimmed builds and with
	// the master switch off, for cross-process trace correlation).
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	// Initialize game metrics (the global meter is a noop implementation under master-off/trimmed build)
	meter := otel.Meter("croupier.game")
	gameMetrics, err := providerMetrics(meter)
	if err != nil {
		return nil, fmt.Errorf("failed to create game metrics: %w", err)
	}
	p.GameMetrics = gameMetrics

	// Initialize the Analytics bridge
	p.Bridge = NewAnalyticsBridge(p.config.Analytics, p.config.GameID, logger)

	// Initialize the game tracer
	p.GameTracer = NewGameTracer(otel.Tracer("croupier.game"), p.GameMetrics, p.Bridge)

	return p, nil
}

// Shutdown gracefully shuts down
func (p *Provider) Shutdown(ctx context.Context) error {
	var err error

	// Shut down the Analytics bridge
	if p.Bridge != nil {
		if shutdownErr := p.Bridge.Shutdown(ctx); shutdownErr != nil {
			err = fmt.Errorf("failed to shutdown Analytics bridge: %w", shutdownErr)
		}
	}

	if p.TracerProvider != nil {
		if shutdownErr := p.TracerProvider.Shutdown(ctx); shutdownErr != nil {
			if err != nil {
				err = fmt.Errorf("%v; failed to shutdown TracerProvider: %w", err, shutdownErr)
			} else {
				err = fmt.Errorf("failed to shutdown TracerProvider: %w", shutdownErr)
			}
		}
	}

	if p.MeterProvider != nil {
		if shutdownErr := p.MeterProvider.Shutdown(ctx); shutdownErr != nil {
			if err != nil {
				err = fmt.Errorf("%v; failed to shutdown MeterProvider: %w", err, shutdownErr)
			} else {
				err = fmt.Errorf("failed to shutdown MeterProvider: %w", shutdownErr)
			}
		}
	}

	return err
}

// LoadConfigFromEnv loads config from environment variables.
// The master switch only honors OTEL_ENABLED / CROUPIER_TELEMETRY_ENABLED; the tracing/metrics/
// analytics sub-switches must not turn the master switch back on (todo.md:31).
func LoadConfigFromEnv() TelemetryConfig {
	enabled := envBool("OTEL_ENABLED", false) || envBool("CROUPIER_TELEMETRY_ENABLED", false)
	tracing := envBool("OTEL_ENABLE_TRACING", false)
	metrics := envBool("OTEL_ENABLE_METRICS", false)
	analytics := envBool("ANALYTICS_BRIDGE_ENABLED", false)
	return TelemetryConfig{
		Enabled:        enabled,
		ServiceName:    getEnvOrDefault("OTEL_SERVICE_NAME", "croupier-server"),
		ServiceVersion: getEnvOrDefault("OTEL_SERVICE_VERSION", "1.0.0"),
		Environment:    getEnvOrDefault("OTEL_ENVIRONMENT", "development"),
		// No default remote when no collector is configured (todo.md:31): leave empty = skip the
		// exporter/periodic export task during assembly, never export to a default address on our own.
		CollectorURL:  os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"),
		GameID:        getEnvOrDefault("GAME_ID", "default"),
		EnableTracing: tracing,
		EnableMetrics: metrics,
		SamplingRatio: parseFloatOrDefault(getEnvOrDefault("OTEL_SAMPLING_RATIO", "1.0")),
		Analytics: AnalyticsBridgeConfig{
			Enabled:        analytics,
			RedisAddr:      getEnvOrDefault("ANALYTICS_REDIS_ADDR", "localhost:6379"),
			RedisPassword:  getEnvOrDefault("ANALYTICS_REDIS_PASSWORD", ""),
			RedisDB:        parseIntOrDefault(getEnvOrDefault("ANALYTICS_REDIS_DB", "0")),
			TopicPrefix:    getEnvOrDefault("ANALYTICS_TOPIC_PREFIX", "game:events"),
			RetentionHours: parseIntOrDefault(getEnvOrDefault("ANALYTICS_RETENTION_HOURS", "168")), // 7 days
			BatchSize:      parseIntOrDefault(getEnvOrDefault("ANALYTICS_BATCH_SIZE", "100")),
			FlushInterval:  parseDurationOrDefault(getEnvOrDefault("ANALYTICS_FLUSH_INTERVAL", "30s")),
		},
	}
}

func getEnvOrDefault(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func envBool(key string, defaultValue bool) bool {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return defaultValue
	}
	return strings.EqualFold(value, "true") || value == "1" || strings.EqualFold(value, "yes") || strings.EqualFold(value, "on")
}

func normalizeConfig(config *TelemetryConfig) {
	if config == nil {
		return
	}
	if strings.TrimSpace(config.ServiceName) == "" {
		config.ServiceName = "croupier-server"
	}
	if strings.TrimSpace(config.ServiceVersion) == "" {
		config.ServiceVersion = "1.0.0"
	}
	if strings.TrimSpace(config.Environment) == "" {
		config.Environment = "development"
	}
	// CollectorURL no longer backfills a default remote (todo.md:31): no configured collector = leave empty,
	// skip that signal's exporter/periodic export task during assembly.
	if strings.TrimSpace(config.GameID) == "" {
		config.GameID = "default"
	}
	if config.SamplingRatio <= 0 || config.SamplingRatio > 1 {
		config.SamplingRatio = 1.0
	}
}

func trimOTLPEndpoint(endpoint string, defaultPath string) string {
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	endpoint = strings.TrimSuffix(endpoint, "/v1/traces")
	endpoint = strings.TrimSuffix(endpoint, "/v1/metrics")
	return endpoint + defaultPath
}

func parseFloatOrDefault(s string) float64 {
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		if f >= 0 && f <= 1 {
			return f
		}
	}
	return 1.0 // default 100% sampling
}

// parseIntOrDefault parses an integer, returning the default on failure
func parseIntOrDefault(s string) int {
	if i, err := strconv.Atoi(s); err == nil && i >= 0 {
		return i
	}
	return 0
}

// parseDurationOrDefault parses a duration, returning the default on failure
func parseDurationOrDefault(s string) time.Duration {
	if d, err := time.ParseDuration(s); err == nil {
		return d
	}
	return 30 * time.Second // default 30 seconds
}
