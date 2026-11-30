// Package config loads capture-agent configuration (minimal YAML, read directly
// via gopkg.in/yaml.v3, not through viper: agents/* do not import internal/'s
// config stack). Naming follows the repo's configuration contract
// (lowerCamelCase); `capture.enabled` defaults to off (design §2, C1 convention).
package config

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/cuihairu/croupier/agents/capture/connector"
	"github.com/cuihairu/croupier/agents/capture/gate"
	"github.com/cuihairu/croupier/agents/capture/source"
	"github.com/cuihairu/croupier/core/agentscope"
	"github.com/cuihairu/croupier/core/otelrec"
	"github.com/cuihairu/croupier/pkg/cdc"
	cdcfilter "github.com/cuihairu/croupier/pkg/cdc/filter"
	"gopkg.in/yaml.v3"
)

// OutboundTLS is the TLS for the uplink control channel (aligned with the
// configs/agent.yaml outboundTLS block naming). enabled=false means a plaintext
// (insecure) connection; certFile+keyFile supply the client certificate (mTLS).
type OutboundTLS struct {
	Enabled            bool   `yaml:"enabled" json:"enabled"`
	CertFile           string `yaml:"certFile" json:"certFile"`
	KeyFile            string `yaml:"keyFile" json:"keyFile"`
	CAFile             string `yaml:"caFile" json:"caFile"`
	ServerName         string `yaml:"serverName" json:"serverName"`
	InsecureSkipVerify bool   `yaml:"insecureSkipVerify" json:"insecureSkipVerify"`
}

// Agent holds the process identity and upstream address.
type Agent struct {
	// ID is the unique agent id used at registration (required).
	ID string `yaml:"id" json:"id"`
	// ServerAddr is the upstream control-plane address host:port (required; the
	// tcp:// prefix may be omitted).
	ServerAddr string `yaml:"serverAddr" json:"serverAddr"`
	// GameID is the game-scoped domain tag (required, carried at registration;
	// the dashboard filters by it).
	GameID string `yaml:"gameId" json:"gameId"`
	// Env is the logical environment tag (required).
	Env string `yaml:"env" json:"env"`
	// HeartbeatFile is the supervisable heartbeat marker file path (the supervisor
	// samples mtime).
	HeartbeatFile string `yaml:"heartbeatFile" json:"heartbeatFile"`
}

// Gates is the C2 gate-rule set (pure data; the templates are code, see design
// §4/§5). The Gates rule set is the file-side fallback: after the published
// version under the central config_versions key capture.gates is pulled and
// applied, it wholesale overrides this block; used as a fallback when there is
// no central version or it is unpublished, and matching the JSON the dashboard
// delivers.
type Gates struct {
	// Reconcile holds reconcile-gate rules (item changes matched against business
	// transaction time windows).
	Reconcile struct {
		Rules []gate.ReconcileRule `yaml:"rules" json:"rules"`
	} `yaml:"reconcile" json:"reconcile"`
	// CEP holds the three CEP gate-rule templates (off-hours whitelist / volume
	// burst / sustained probing).
	CEP struct {
		OffHours []gate.OffHoursRule `yaml:"offHours" json:"offHours"`
		Burst    []gate.BurstRule    `yaml:"burst" json:"burst"`
		Probing  []gate.ProbeRule    `yaml:"probing" json:"probing"`
	} `yaml:"cep" json:"cep"`
	// Lineage holds lineage-gate rules (account whitelist; C1 account is always
	// empty → degraded mode).
	Lineage struct {
		Rules []gate.LineageRule `yaml:"rules" json:"rules"`
	} `yaml:"lineage" json:"lineage"`
	// Event is coarse event filtering (EventFilterPolicy v1, an operation-type
	// whitelist; empty by default = allow everything, consistent with existing
	// deployment behavior). Database/table scope belongs to SourceFilter
	// (authorization semantics) and is not configured here — see
	// docs/design/cdc-filter-policy-design.md §1.2.
	Event struct {
		Ops []string `yaml:"ops" json:"ops"`
	} `yaml:"event" json:"event"`
}

// Capture is the CDC feature block.
type Capture struct {
	// Enabled is the master switch, defaulting to false (design §2: off by
	// default).
	Enabled bool `yaml:"enabled" json:"enabled"`
	// BookmarkDir is the bookmark file directory (one file per source:
	// mysql.json).
	BookmarkDir string `yaml:"bookmarkDir" json:"bookmarkDir"`
	// BookmarkFlushIntervalSec is the interval for periodically flushing
	// bookmarks to disk (seconds, default 5).
	BookmarkFlushIntervalSec int `yaml:"bookmarkFlushIntervalSec" json:"bookmarkFlushIntervalSec"`
	// SourceType is the data source type ("mysql" | "postgres"; the closed set
	// grows with Connector implementations). Used together with DSNEnv: when
	// enabled=true and both are present, the Connector contract surface is used.
	SourceType string `yaml:"sourceType" json:"sourceType"`
	// DSNEnv is the environment-variable name holding the connection string
	// (credential red line: the plaintext DSN is taken from the environment only,
	// never from the config file and never written to logs).
	DSNEnv string `yaml:"dsnEnv" json:"dsnEnv"`
	// Options holds non-secret connection parameters
	// (serverId/flavor/tables/slotName/publication…, lowerCamelCase). tables is
	// required (a comma-separated "database.table" whitelist).
	Options map[string]string `yaml:"options" json:"options"`
	// MySQL is the legacy source connection config (host/port/user/password).
	// Only tolerated by the compatibility parsing code; no longer written into
	// any example or documentation: credentials stay inside the source
	// implementation and never enter the contract.
	MySQL *source.MySQLConfig `yaml:"mysql" json:"mysql"`
	// Gates holds gate-layer rules (empty = capture everything without limiting,
	// C1 convention).
	Gates Gates `yaml:"gates" json:"gates"`
	// Journal saves the events selected by the generic filter on demand,
	// disabled by default.
	Journal Journal `yaml:"journal" json:"journal"`
}

// Journal configures the journal. Once capacity reaches MaxBytes it stops
// acknowledging new events to avoid unbounded disk usage.
type Journal struct {
	Enabled    bool                 `yaml:"enabled" json:"enabled"`
	Path       string               `yaml:"path" json:"path"`
	MaxBytes   int64                `yaml:"maxBytes" json:"maxBytes"`
	Operations []string             `yaml:"operations" json:"operations"`
	Exclude    []cdcfilter.Selector `yaml:"exclude" json:"exclude"`
}

// SourceTypes is the closed set of Connector data source types (the source
// of truth for validation; a new type means landing a new Connector).
var SourceTypes = map[string]bool{"mysql": true, "postgres": true, "mongodb": true}

// Tables returns the capture whitelist "database.table" list (canonical:
// the comma-separated options.tables; legacy: capture.mysql.tables; both sorted
// output). Must be non-empty when enabled=true.
func (c Capture) Tables() []string {
	if c.MySQL != nil {
		out := make([]string, 0, len(c.MySQL.Tables))
		for t := range c.MySQL.Tables {
			out = append(out, t)
		}
		sort.Strings(out)
		return out
	}
	var out []string
	for _, t := range strings.Split(c.Options["tables"], ",") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out
}

// SourceConfig returns the contract-surface data source config (the
// connector.Open input). The canonical path carries DSNEnv and Options; the
// legacy path keeps credentials out of the contract (MySQLConfig connects
// directly) and only carries identity and non-secret parameters.
func (c Capture) SourceConfig(sourceID string) connector.SourceConfig {
	if c.MySQL != nil {
		return connector.SourceConfig{SourceID: sourceID, SourceType: "mysql"}
	}
	return connector.SourceConfig{
		SourceID:   sourceID,
		SourceType: c.SourceType,
		DSNEnv:     c.DSNEnv,
		Options:    c.Options,
	}
}

// JournalFilter compiles the business configuration into generic CDC selectors.
// The configured source table allowlist remains the maximum scope; optional
// operation and exclusion selectors can only reduce the persisted event set.
func (c Capture) JournalFilter(sourceID string) (cdcfilter.Filter, error) {
	if !c.Journal.Enabled {
		return cdcfilter.Filter{}, nil
	}
	if c.Journal.MaxBytes <= 0 {
		return cdcfilter.Filter{}, fmt.Errorf("capture.journal.maxBytes must be positive when journal is enabled")
	}
	operations := make([]cdc.Operation, 0, len(c.Journal.Operations))
	for _, raw := range c.Journal.Operations {
		op := cdc.Operation(strings.TrimSpace(raw))
		if !op.Valid() {
			return cdcfilter.Filter{}, fmt.Errorf("capture.journal.operations contains invalid operation %q", raw)
		}
		operations = append(operations, op)
	}
	filter := cdcfilter.Filter{Exclude: append([]cdcfilter.Selector(nil), c.Journal.Exclude...)}
	sourceType := c.SourceType
	if c.MySQL != nil || sourceType == "" {
		sourceType = "mysql"
	}
	for _, qualified := range c.Tables() {
		database, table, ok := strings.Cut(qualified, ".")
		if !ok || database == "" || table == "" || strings.Contains(table, ".") {
			return cdcfilter.Filter{}, fmt.Errorf("capture table %q must be database.table", qualified)
		}
		filter.Include = append(filter.Include, cdcfilter.Selector{
			SourceID: sourceID, SourceType: sourceType, Database: database, Table: table,
			Operations: append([]cdc.Operation(nil), operations...),
		})
	}
	if err := filter.Validate(); err != nil {
		return cdcfilter.Filter{}, fmt.Errorf("capture.journal filter: %w", err)
	}
	return filter, nil
}

// JournalPath returns the configured path or a stable path under bookmarkDir.
func (c Capture) JournalPath() string {
	if strings.TrimSpace(c.Journal.Path) != "" {
		return c.Journal.Path
	}
	dir := c.BookmarkDir
	if dir == "" {
		dir = "data/capture/bookmarks"
	}
	typ := c.SourceType
	if c.MySQL != nil || typ == "" {
		typ = "mysql"
	}
	return fmt.Sprintf("%s/journal-%s.jsonl", dir, typ)
}

// Config is the full capture-agent configuration.
type Config struct {
	Agent       Agent                   `yaml:"agent" json:"agent"`
	OutboundTLS OutboundTLS             `yaml:"outboundTLS" json:"outboundTLS"`
	Capture     Capture                 `yaml:"capture" json:"capture"`
	Telemetry   otelrec.TelemetryConfig `yaml:"telemetry" json:"telemetry"`
}

// Load reads in and validates the YAML configuration.
func Load(path string) (Config, error) {
	var cfg Config
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read config: %w", err)
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// Validate checks required items and value validity (missing
// id/serverAddr/gameId/env errors immediately — better not to start the
// process).
func (c Config) Validate() error {
	// The four registration identity fields go through the common validation rules
	// (core/agentscope: whitespace-only is rejected; declaration order reports errors).
	if err := agentscope.Identity(c.Agent.ID, c.Agent.ServerAddr, c.Agent.GameID, c.Agent.Env); err != nil {
		return err
	}
	if c.Capture.Enabled {
		switch {
		case c.Capture.MySQL != nil:
			// legacy compatibility path (credentials stay in YAML, tolerated by code
			// only; see the SourceType field comment).
			if len(c.Capture.MySQL.Tables) == 0 {
				return fmt.Errorf("capture.mysql.tables must not be empty (whitelist required)")
			}
		case c.Capture.SourceType == "":
			return fmt.Errorf("capture.sourceType is required when capture.enabled is true (or legacy capture.mysql)")
		case !SourceTypes[c.Capture.SourceType]:
			return fmt.Errorf("capture.sourceType %q unknown (want mysql|postgres|mongodb)", c.Capture.SourceType)
		case c.Capture.DSNEnv == "":
			return fmt.Errorf("capture.dsnEnv is required when capture.enabled is true (credential channel)")
		case len(c.Capture.Tables()) == 0:
			return fmt.Errorf("capture.options.tables must not be empty (whitelist required)")
		}
	}
	if c.Capture.Journal.Enabled {
		if !c.Capture.Enabled {
			return fmt.Errorf("capture.journal.enabled requires capture.enabled")
		}
		if _, err := c.Capture.JournalFilter(c.Agent.ID); err != nil {
			return err
		}
	}
	// Gate rules are fully validated at startup (better not to start the
	// process) — including reconcile-gate table/route uniqueness.
	if err := gate.ValidateReconcileRules(c.Capture.Gates.Reconcile.Rules); err != nil {
		return fmt.Errorf("capture.gates: %w", err)
	}
	if err := gate.ValidateCEPRules(c.Capture.Gates.CEP.OffHours, c.Capture.Gates.CEP.Burst, c.Capture.Gates.CEP.Probing); err != nil {
		return fmt.Errorf("capture.gates: %w", err)
	}
	if err := gate.ValidateLineageRules(c.Capture.Gates.Lineage.Rules); err != nil {
		return fmt.Errorf("capture.gates: %w", err)
	}
	return nil
}

// BookmarkPath returns the bookmark file path (<bookmarkDir>/<sourceType>.json).
// Files are split by source type: legacy capture.mysql and canonical
// sourceType=mysql share mysql.json (config-surface migration does not lose
// the resume position), while postgres gets its own file.
func (c Config) BookmarkPath() string {
	dir := c.Capture.BookmarkDir
	if dir == "" {
		dir = "data/capture/bookmarks"
	}
	t := c.Capture.SourceType
	if t == "" {
		t = "mysql" // legacy capture.mysql path (covers the canonical empty-value fallback)
	}
	return fmt.Sprintf("%s/%s.json", dir, t)
}

// AlertSpoolPath returns the persistent file for un-ACKed alerts, in the
// same directory as the bookmark but written atomically on its own.
func (c Config) AlertSpoolPath() string {
	dir := c.Capture.BookmarkDir
	if dir == "" {
		dir = "data/capture/bookmarks"
	}
	return dir + "/alerts.pending.json"
}

// FlushInterval returns the bookmark flush interval (seconds→Duration,
// illegal values fall back to 5s).
func (c Config) FlushInterval() time.Duration {
	if c.Capture.BookmarkFlushIntervalSec > 0 {
		return time.Duration(c.Capture.BookmarkFlushIntervalSec) * time.Second
	}
	return 5 * time.Second
}
