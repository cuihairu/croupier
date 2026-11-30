package cdc

import (
	"context"

	"github.com/cuihairu/croupier/pkg/cdc/schema"
)

// SourceConfig is the data-source connection config (contract surface). Credential red line: it carries only
// an environment variable name reference (DSNEnv); plaintext connection strings never enter the contract, logs,
// or reports -- the implementation resolves the real value from the secret surface in Open.
type SourceConfig struct {
	SourceID   string            `json:"sourceId"`
	SourceType string            `json:"sourceType"` // "mysql" | "postgres" | ...
	DSNEnv     string            `json:"dsnEnv"`     // Environment variable containing the connection string.
	Options    map[string]string `json:"options,omitempty"`
}

// ColumnMeta is column metadata (produced by Discover; the contract carrier for column-name mapping captured from
// information_schema -- once implemented, ColumnsMapped can be driven by Discover results).
type ColumnMeta struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

// TableMeta is table metadata.
type TableMeta struct {
	Name       string       `json:"name"` // Full "db.table" name
	PrimaryKey []string     `json:"primaryKey,omitempty"`
	Columns    []ColumnMeta `json:"columns,omitempty"`
}

// DiscoveryRequest is a metadata discovery request (empty Tables = whole database).
type DiscoveryRequest struct {
	Tables []string `json:"tables,omitempty"` // Full "db.table" names
}

// DiscoveryResult is the discovery result: table metadata plus the source's capability declaration
// (produced together so capabilities and metadata share one origin).
type DiscoveryResult struct {
	Tables       []TableMeta  `json:"tables"`
	Capabilities Capabilities `json:"capabilities"`
}

// SnapshotRequest is a table-level snapshot request (backfill / new-table starting point; when the snapshot
// capability is absent, implementations must explicitly return an UnsupportedSnapshot error and must not silently return an empty stream).
type SnapshotRequest struct {
	Tables []string `json:"tables,omitempty"` // Full "db.table" names
}

// PollRequest is an incremental change-stream request that resumes from a position (empty From = the
// implementation-defined earliest available start point, which must be logged explicitly).
type PollRequest struct {
	From   Position `json:"from"`
	Tables []string `json:"tables,omitempty"` // Empty = whole database (source-side filtering when SourceFilter pushdown is supported)
}

// TableSchema alias: pkg/cdc/schema's column-type mapping (contract surface for the source-side schema-evolution history).
type TableSchema = schema.TableSchema

// SchemaHistorySource is an optional extension surface: source connectors declaring the schemaHistory capability should implement it
// (discovered via type assertion, not required methods -- old connectors are unaffected). The recovery planning layer fills
// Snapshot.SchemaVersions from it; the recovery execution layer uses it to validate event column sets at transaction positions.
// When history is not covered (before the first version / table not recorded / no active stream), return an error -- no guessing, no fabrication.
type SchemaHistorySource interface {
	// SchemaAt returns the column-type mapping version in effect for a table at the given position.
	SchemaAt(ctx context.Context, table string, pos Position) (TableSchema, error)
	// CurrentSchemaVersions returns the currently effective version number per table ("db.table" -> revision).
	CurrentSchemaVersions(ctx context.Context) (map[string]int64, error)
}

// ErrUnsupportedSnapshot is the standard error for a missing Snapshot capability (checked via errors.Is).
var ErrUnsupportedSnapshot = errUnsupportedSnapshot{}

type errUnsupportedSnapshot struct{}

func (errUnsupportedSnapshot) Error() string {
	return "connector: source does not support snapshot"
}

func (errUnsupportedSnapshot) Is(target error) bool { return target == ErrUnsupportedSnapshot }

// SourceConnector is the contract implemented by database change-stream adapters.
//
// Concurrency contract (implementations must comply): after Open, Discover/Snapshot/Poll/Checkpoint may be
// called by different goroutines (Poll is a long-lived stream, the others are short requests); Snapshot and Poll
// on the same Connector are not required to be concurrency-safe -- runtime schedules them serially; after Close,
// all streams must wind down and subsequent calls must return errors.
type SourceConnector interface {
	// Open establishes the source connection. Credentials are resolved from the environment variable named by
	// SourceConfig.DSNEnv; failures return an error (the caller decides retry / exit).
	Open(ctx context.Context, cfg SourceConfig) error
	// Discover returns table/column metadata and capability declarations.
	Discover(ctx context.Context, req DiscoveryRequest) (*DiscoveryResult, error)
	// Snapshot is a table-level snapshot stream (on-demand backfill / new-table starting point); a missing capability returns
	// ErrUnsupportedSnapshot. Closing the event channel marks the snapshot complete.
	Snapshot(ctx context.Context, req SnapshotRequest) (<-chan ChangeEvent, error)
	// Poll is an incremental change stream (binlog/WAL/oplog) resuming from req.From; the stream is consumed
	// indefinitely until ctx is cancelled or Close. Events must carry a position (Position.Valid).
	Poll(ctx context.Context, req PollRequest) (<-chan ChangeEvent, error)
	// Checkpoint returns the current consumption position (persistence + resumability; when the
	// resumableCheckpoint capability is absent, return a zero position plus an explanatory error).
	Checkpoint(ctx context.Context) (Position, error)
	// AckCheckpoint marks a consumer-delivered position as resumable. It is
	// only called after the event has been handed to the runtime.
	AckCheckpoint(ctx context.Context, position Position) error
	// Close releases connections and streams (idempotent; interface methods return errors after Close).
	Close(ctx context.Context) error
}
