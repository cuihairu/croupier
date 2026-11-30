// Package serverstatus provides the Provider abstraction for server maintenance
// status (a maintenance-window gate, not bound to atlas). The status-source
// Provider, alarm-outlet Provider and vendor Provider share one shape
// (plugin-mechanism design decisions ①/⑦): compile-time registry +
// config-selected implementation + no-op by default as the first principle.
//
// Decision rule (verbatim from the requirement order): agent liveness abnormal
// AND the status source outside its maintenance window → alarm; an unreachable
// status source is treated as unknown — still alarmed, marked source_unknown,
// never silenced.
package serverstatus

import (
	"context"
	"errors"
	"time"
)

// Provider is the source of server maintenance status. Defaults to no-op (no
// maintenance info, the gate passes through); atlas is the first real option,
// and Zabbix/Prometheus/cloud monitoring are implemented against the same
// interface.
type Provider interface {
	// Name returns the registry key ("noop" / "atlas" / …).
	Name() string
	// GetServerStatus queries the target server's maintenance status.
	// Error = status unknown (the gate handles it fail-open: still report, mark
	// source_unknown, never silent).
	GetServerStatus(ctx context.Context, ref ServerRef) (ServerStatus, error)
	// ListServers returns the servers known to the status source (for the
	// settings-page mapping validation / the panel). Not used for gate
	// decisions; implementations may return an empty slice.
	ListServers(ctx context.Context) ([]ServerSummary, error)
}

// ServerRef locates the target server (parsed from the event on the gate side
// and passed in). See Gate for match-key priority (matchBy decides
// agentId / host / ip).
type ServerRef struct {
	AgentID string
	Host    string
	IP      string
	GameID  string
	Env     string
}

// Valid reports whether the ref carries enough to query the status source
// (no usable key at all = the gate is skipped and delivery proceeds).
func (r ServerRef) Valid() bool {
	return r.AgentID != "" || r.Host != "" || r.IP != ""
}

// CacheKey is the stable cache key (agentId/host/ip are interchangeable
// alternates under locating semantics, and the gate side already normalized to
// the preferred key via matchBy).
func (r ServerRef) CacheKey() string {
	switch {
	case r.AgentID != "":
		return "agent:" + r.AgentID
	case r.Host != "":
		return "host:" + r.Host
	default:
		return "ip:" + r.IP
	}
}

// MaintenanceWindow is the current / most recent maintenance window.
type MaintenanceWindow struct {
	Start time.Time
	End   time.Time
	Note  string
}

// ServerStatus is the unified contract (verbatim from the requirement order:
// getServerStatus(server) -> {healthy, in_maintenance, window, source}).
// InMaintenance is the only field the gate adjudicates on; Healthy is the
// server's health from the status source's own perspective (for panel display,
// not part of the decision).
type ServerStatus struct {
	Healthy       bool
	InMaintenance bool
	Window        *MaintenanceWindow
	Source        string
}

// ServerSummary is a server known to the status source (a ListServers entry).
type ServerSummary struct {
	AgentID       string
	Host          string
	Healthy       bool
	InMaintenance bool
}

// Closed error set (the gate side decides via errors.Is, no string matching).
var (
	// ErrNoMapping means the status source has no mapping record for the server
	// (no mapping configured → unknown).
	ErrNoMapping = errors.New("server status: no mapping for server ref")
	// ErrProviderUnavailable means the status source is unreachable / the query
	// failed (unknown → report as usual, with the marker).
	ErrProviderUnavailable = errors.New("server status: provider unavailable")
)
