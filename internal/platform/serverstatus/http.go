package serverstatus

import (
	"context"
)

// HTTPProvider is the generic HTTP status source (the second implementation
// registered in batch S4): GET a URL that returns status JSON — baseUrl is
// the endpoint (statusPath is an optional sub-path), and the response is
// mapped to the unified contract via Fields (default = read the contract key
// names directly); the goal is that any simple service able to return status
// JSON can be integrated. The mapping engine is shared with atlas via
// restSource; transport/parse failures follow the same rule: error = status
// unknown, the gate reports fail-open with annotation, never silently.
type HTTPProvider struct {
	rest *restSource
}

// httpDefaultInMaintenanceStatus is the default form for the http source's
// inMaintenance string enum: the most common non-bool shape of simple sources
// is a literal "true"/"false" string; the bool shape ignores this config and
// reads directly (the engine's generic rule). Enum-style services should
// configure inMaintenanceStatus explicitly.
const httpDefaultInMaintenanceStatus = "true"

// NewHTTPProvider creates the generic HTTP status source. Differences from
// the atlas defaults:
//   - StatusPath defaults to empty: baseUrl is the endpoint, query-parameter
//     matching (atlas defaults to /v1/discovery/servers/{id} path parameters);
//   - Fields defaults to empty: contract key names read directly (healthy /
//     inMaintenance / windowStart / windowEnd / windowNote; atlas defaults to
//     agentId→id / inMaintenance→status);
//   - InMaintenanceStatus defaults to "true" (see above);
//   - a single-object response without the match-key field is accepted
//     wholesale (the URL is the identity — a single-server status endpoint
//     need not echo its own id; only a present-but-mismatched value counts as
//     unmapped).
//
// Empty baseURL = unconfigured (queries always return
// ErrProviderUnavailable, the gate reports fail-open as usual; the svc
// assembly layer bypasses the gate entirely when a non-noop source lacks a
// baseUrl).
func NewHTTPProvider(opts Options) *HTTPProvider {
	a := opts.Atlas
	a.MatchKey = atOr(a.MatchKey, DefaultAtlasOptions().MatchKey)
	a.InMaintenanceStatus = atOr(a.InMaintenanceStatus, httpDefaultInMaintenanceStatus)
	rs := newRestSource(opts, a, ProviderHTTP)
	rs.acceptUnmatchedSingle = true
	return &HTTPProvider{rest: rs}
}

// Name returns the registry key.
func (p *HTTPProvider) Name() string { return ProviderHTTP }

// GetServerStatus queries the status (shared engine rule: error = status
// unknown, gate fail-open).
func (p *HTTPProvider) GetServerStatus(ctx context.Context, ref ServerRef) (ServerStatus, error) {
	return p.rest.getServerStatus(ctx, ref)
}

// ListServers fetches the list of servers known to the status source (an
// array or a {servers|items} wrapper both work; a single-server status object
// carries no list semantics and decodes to an empty list without error).
func (p *HTTPProvider) ListServers(ctx context.Context) ([]ServerSummary, error) {
	return p.rest.listServers(ctx)
}
