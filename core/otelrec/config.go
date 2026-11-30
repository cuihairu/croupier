package otelrec

// TelemetryConfig is the agent's OTel switch section (embedded in each agent
// config's `telemetry:` section, using the lowerCamelCase contract).
//
// Semantics match server telemetry: with Enabled=false (default), cmd builds no
// exporter or periodic export task; call sites use NoopRecorder (zero-allocation pass-through); with Enabled=true
// in a no_otel trimmed build, cmd fails closed with an error (no silent missing export).
//
// An empty OTLPEndpoint with Enabled=true means "no collector configured": no export to a
// default remote, only a warning (same semantics as server's warnCollectorMissing).
type TelemetryConfig struct {
	// Enabled master switch (default false).
	Enabled bool `yaml:"enabled" json:"enabled"`
	// OTLPEndpoint OTLP HTTP collector (with scheme, e.g. http://collector:4318).
	OTLPEndpoint string `yaml:"otlpEndpoint" json:"otlpEndpoint"`
	// Insecure use http (false=https/grpc secure). Same semantics as server telemetry.useTls.
	Insecure bool `yaml:"insecure" json:"insecure"`
	// ServiceName overrides resource service.name; empty = derived from agent role.
	ServiceName string `yaml:"serviceName" json:"serviceName"`
}
