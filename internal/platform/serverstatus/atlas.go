package serverstatus

import (
	"context"
)

// AtlasOptions holds atlas-adapter-specific options (the atlas repo was
// aligned locally on 2026-10-11; path template + response field mapping are
// configurable, unmapped fields fall back to zero values). Since batch S4 it
// also serves as the generic mapping-option carrier for REST status sources —
// the http source shares the same fields (the svc assembly layer maps
// config→Options.Atlas uniformly for both source kinds).
type AtlasOptions struct {
	// StatusPath is the status query path template. A {id} placeholder means
	// path-parameter substitution (the real atlas endpoint is
	// /v1/discovery/servers/{id}, no auth required); otherwise query
	// parameters ?{matchKey}={match} are appended (the generic configurable
	// form).
	StatusPath string
	// MatchKey is the match parameter name (contract key, default "agentId";
	// switchable to host/ip via matchBy).
	MatchKey string
	// Fields is the response field mapping (config-driven, no hardcoded
	// vendor field names — same precedent as alertInbound LabelMapping).
	// Key = contract field name (healthy / inMaintenance / windowStart /
	// windowEnd / windowNote), value = status-source response JSON key.
	Fields map[string]string
	// InMaintenanceStatus is the status-enum convention: when the mapped
	// inMaintenance field is not a bool (the atlas status field is a string
	// enum), equality against this value decides. Default "maintenance".
	InMaintenanceStatus string
}

// DefaultAtlasOptions returns the default atlas adapter options (aligned with
// the real atlas API: /v1/discovery/servers/{id} returns a single object with
// a string-enum status field, located by id).
func DefaultAtlasOptions() AtlasOptions {
	return AtlasOptions{
		StatusPath:          "/v1/discovery/servers/{id}",
		MatchKey:            "agentId",
		InMaintenanceStatus: "maintenance",
		Fields: map[string]string{
			"agentId":       "id",
			"inMaintenance": "status",
		},
	}
}

// AtlasProvider is the atlas REST adapter (user-owned server status /
// maintenance-window management). Its mapping engine is shared with the
// generic http source via restSource (extracted in batch S4); the only
// differences are the defaults: the real atlas form of path parameters on
// /v1/discovery/servers/{id} + status string-enum equality + agentId→id
// field mapping.
type AtlasProvider struct {
	rest *restSource
}

// NewAtlasProvider creates the atlas adapter. Empty baseURL = unconfigured
// (queries always return ErrProviderUnavailable; the gate reports as-is,
// fail-open). The configured field mapping is a partial override (only the
// keys to change are written), so it is merged with the default mapping here —
// otherwise configuring only inMaintenance would drop the agentId→id default
// and matching would always fail.
func NewAtlasProvider(opts Options) *AtlasProvider {
	def := DefaultAtlasOptions()
	fields := make(map[string]string, len(def.Fields))
	for k, v := range def.Fields {
		fields[k] = v
	}
	for k, v := range opts.Atlas.Fields {
		if v != "" {
			fields[k] = v
		}
	}
	a := opts.Atlas
	a.StatusPath = atOr(a.StatusPath, def.StatusPath)
	a.MatchKey = atOr(a.MatchKey, def.MatchKey)
	a.InMaintenanceStatus = atOr(a.InMaintenanceStatus, def.InMaintenanceStatus)
	a.Fields = fields
	return &AtlasProvider{rest: newRestSource(opts, a, ProviderAtlas)}
}

// Name returns the registry key.
func (p *AtlasProvider) Name() string { return ProviderAtlas }

// GetServerStatus queries the atlas maintenance status (shared engine rule:
// GET {baseURL} {statusPath}?{matchKey}={match}; error = status unknown, the
// gate reports fail-open as usual).
func (p *AtlasProvider) GetServerStatus(ctx context.Context, ref ServerRef) (ServerStatus, error) {
	return p.rest.getServerStatus(ctx, ref)
}

// ListServers fetches the list of servers known to the status source (no
// match filtering; failures return an error and are not swallowed).
func (p *AtlasProvider) ListServers(ctx context.Context) ([]ServerSummary, error) {
	return p.rest.listServers(ctx)
}
