package serverstatus

import "context"

// NoopProvider is a real no-op: it always returns "no maintenance info"
// (InMaintenance=false, Source=noop, no error). Zero configuration means zero
// maintenance info and a pass-through gate — everything is reported as-is,
// consistent with not wiring a status source at all. The no-op is a real
// registered implementation, not scattered if-checks (plugin mechanism decision 1).
type NoopProvider struct{}

// NewNoopProvider creates a no-op status source.
func NewNoopProvider() *NoopProvider { return &NoopProvider{} }

// Name is the registry key.
func (p *NoopProvider) Name() string { return ProviderNoop }

// GetServerStatus always returns no maintenance info.
func (p *NoopProvider) GetServerStatus(_ context.Context, _ ServerRef) (ServerStatus, error) {
	return ServerStatus{Source: ProviderNoop}, nil
}

// ListServers returns an empty server list for the no-op.
func (p *NoopProvider) ListServers(_ context.Context) ([]ServerSummary, error) {
	return []ServerSummary{}, nil
}
