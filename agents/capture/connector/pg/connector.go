package pg

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cuihairu/croupier/agents/capture/connector"
	"github.com/cuihairu/croupier/pkg/cdc/schema"
	"github.com/jackc/pglogrepl"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

// PostgresConnector is the PostgreSQL logical replication implementation of SourceConnector
// (todo 4306 increment 2: pglogrepl handshake + slot management + keepalive ->
// SourceConnector assembly; the decoding source of truth lives in Decoder, this layer only
// wires up the stream).
//
// Dual-connection shape (PG replication protocol constraint): the regular connection carries
// Discover / slot management SQL; START_REPLICATION requires the replication startup parameter,
// so Poll clones a replication connection from the config parsed by Open
// (RuntimeParams replication=database). Slot management uses the SQL
// function pg_create_logical_replication_slot -- the replication-command version
// CREATE_REPLICATION_SLOT reports a syntax error on a regular connection, while the SQL
// function version needs no replication connection.
//
// Prerequisites (missing any one causes Open/Poll to fail):
//   - source has wal_level=logical (otherwise START_REPLICATION is rejected);
//   - publication already pre-created (CREATE PUBLICATION ... FOR TABLE ..., named by
//     Options.publication) -- the connector does not create publications automatically:
//     pgoutput only delivers changes for tables in the publication, and auto-creating
//     FOR ALL TABLES would pull all database changes into the slot, a source-side side
//     effect that requires an explicit operations decision;
//   - the environment variable named by DSNEnv is set (plaintext connection strings never
//     enter contracts/logs; credential red line).
//
// Position semantics: Checkpoint = EndLSN of the most recent committed commit (decimal);
// resuming from that position is at-least-once (the boundary transaction may be replayed),
// consistent with the MySQL source; downstream consumers must be idempotent.
type PostgresConnector struct {
	cfg connector.SourceConfig
	log *slog.Logger

	pcc    *pgconn.Config // connection config parsed by Open (source for cloning the replication connection)
	conn   *pgconn.PgConn // regular connection: Discover / slot management SQL
	repl   *pgconn.PgConn // replication connection: START_REPLICATION (lazily created by Poll; closed when pump exits)
	closed atomic.Bool    // set by Close; shared by pump convergence checks and interface rejection (atomic, no lock)

	pollMu sync.Mutex // Poll mutex (a single connection carries only one stream)

	// Pump lifecycle handles (assigned by Poll under pollMu, consumed by Close under pollMu):
	// pumpCancel unblocks the pump; pumpDone lets Close finish safely only after the pump exits
	// -- pgconn does not allow Close to run concurrently with ReceiveMessage, so the replication
	// connection is closed exclusively by the pump side (close-join pattern, see Close comment).
	pumpCancel context.CancelFunc
	pumpDone   chan struct{}

	cpMu sync.Mutex
	cp   connector.Position // latest committed position (written by pump, read by Checkpoint)

	// Schema evolution history (SchemaHistorySource extension): recorded by the pump session and
	// replaced on rebuild. The history belongs to the current replication session and starts fresh
	// after reconnection (session-level boundary, stated honestly -- persistent cross-session
	// schema history is the recovery platform layer's responsibility).
	schemaMu   sync.RWMutex
	schemaHist *schema.History
}

// NewPostgresConnector builds a PG connector (does not connect immediately; the connection is
// established on Open).
func NewPostgresConnector(cfg connector.SourceConfig, log *slog.Logger) *PostgresConnector {
	if log == nil {
		log = slog.Default()
	}
	return &PostgresConnector{cfg: cfg, log: log}
}

// Closed set of replication identifiers: slot/publication names go into SQL string
// concatenation (replication protocol commands do not support parameter binding), so
// whitelist validation removes the injection surface.
var replicationIdentRe = regexp.MustCompile(`^[a-z0-9_]{1,63}$`)

func validateReplicationIdent(kind, name string) error {
	if !replicationIdentRe.MatchString(name) {
		return fmt.Errorf("pg: %s %q invalid (want [a-z0-9_]{1,63})", kind, name)
	}
	return nil
}

// resolveStartLSN decides the starting LSN (pure logic, covered by unit tests):
//   - From is a valid lsn position -> resume from there;
//   - From is empty -> the slot's confirmed_flush_lsn (existing slot) / the slot creation
//     consistent point (new slot), queried by the caller and passed in as confirmed; the
//     contract requires the starting point to be logged explicitly.
func resolveStartLSN(from connector.Position, confirmed string) (pglogrepl.LSN, error) {
	switch from.Kind {
	case "":
		if confirmed == "" {
			return 0, errors.New("pg: empty start: slot confirmed position unknown")
		}
		lsn, err := pglogrepl.ParseLSN(confirmed)
		if err != nil {
			return 0, fmt.Errorf("pg: parse slot confirmed position %q: %w", confirmed, err)
		}
		return lsn, nil
	case "lsn":
		// The position value is the decimal string produced by Decoder; ParseLSN accepts both
		// forms (decimal / X-Y hex).
		lsn, err := ParseLSN(from.Value)
		if err != nil {
			return 0, fmt.Errorf("pg: parse checkpoint lsn %q: %w", from.Value, err)
		}
		return pglogrepl.LSN(lsn), nil
	default:
		return 0, fmt.Errorf("pg: position kind %q not applicable to postgres source", from.Kind)
	}
}

// Open establishes the replication connection (system detection does not happen here -- the
// server only requires replication form at START_REPLICATION; a regular connection suffices for
// Discover / slot management). The DSN is resolved from the environment variable named by
// DSNEnv; error messages mention only the variable name, never its value.
func (c *PostgresConnector) Open(_ context.Context, cfg connector.SourceConfig) error {
	c.pollMu.Lock()
	defer c.pollMu.Unlock()
	if c.closed.Load() {
		return errors.New("pg: connector closed")
	}
	if c.conn != nil {
		return errors.New("pg: connector already open")
	}
	if cfg.DSNEnv == "" {
		return errors.New("pg: dsnEnv missing (source config must reference a DSN environment variable)")
	}
	dsn := os.Getenv(cfg.DSNEnv)
	if dsn == "" {
		return fmt.Errorf("pg: environment variable %s not set (postgres DSN)", cfg.DSNEnv)
	}
	pcc, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("pg: parse dsn from %s: %w", cfg.DSNEnv, err)
	}
	conn, err := pgconn.ConnectConfig(context.Background(), pcc)
	if err != nil {
		return fmt.Errorf("pg: connect via %s: %w", cfg.DSNEnv, err)
	}
	c.cfg = cfg
	c.pcc = pcc
	c.conn = conn
	return nil
}

// Discover ingests table/column/PK metadata from information_schema (the data source for the
// ColumnsMapped contract). The Tables filter uses full "schema.table" names; capability
// declarations are produced from the same metadata source.
func (c *PostgresConnector) Discover(ctx context.Context, req connector.DiscoveryRequest) (*connector.DiscoveryResult, error) {
	c.pollMu.Lock()
	defer c.pollMu.Unlock()
	if c.closed.Load() || c.conn == nil {
		return nil, errors.New("pg: connector not open")
	}
	filter := make(map[string]bool, len(req.Tables))
	for _, t := range req.Tables {
		filter[t] = true
	}
	const colsSQL = `SELECT table_schema, table_name, column_name, data_type
FROM information_schema.columns
WHERE table_schema NOT IN ('pg_catalog','information_schema')
ORDER BY table_schema, table_name, ordinal_position`
	colRows, err := c.conn.Exec(ctx, colsSQL).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("pg: discover columns: %w", err)
	}
	const pkSQL = `SELECT tc.table_schema, tc.table_name, kcu.column_name
FROM information_schema.table_constraints tc
JOIN information_schema.key_column_usage kcu
  ON tc.constraint_name = kcu.constraint_name AND tc.table_schema = kcu.table_schema
WHERE tc.constraint_type = 'PRIMARY KEY'`
	pkRows, err := c.conn.Exec(ctx, pkSQL).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("pg: discover primary keys: %w", err)
	}

	pk := map[string][]string{}
	for _, r := range pkRows {
		for _, row := range r.Rows {
			if len(row) != 3 {
				continue
			}
			full := string(row[0]) + "." + string(row[1])
			pk[full] = append(pk[full], string(row[2]))
		}
	}
	byTable := map[string]*connector.TableMeta{}
	var order []string
	for _, r := range colRows {
		for _, row := range r.Rows {
			if len(row) != 4 {
				continue
			}
			full := string(row[0]) + "." + string(row[1])
			if len(filter) > 0 && !filter[full] {
				continue
			}
			tm, ok := byTable[full]
			if !ok {
				tm = &connector.TableMeta{Name: full}
				byTable[full] = tm
				order = append(order, full)
			}
			tm.Columns = append(tm.Columns, connector.ColumnMeta{
				Name: string(row[2]),
				Type: string(row[3]),
			})
			if keys, ok := pk[full]; ok {
				tm.PrimaryKey = keys
			}
		}
	}
	result := &connector.DiscoveryResult{Capabilities: PostgresCapabilities()}
	for _, name := range order {
		result.Tables = append(result.Tables, *byTable[name])
	}
	return result, nil
}

// Snapshot returns a consistent snapshot stream from a temporary logical slot. The exported
// slot snapshot is bound to the slot creation consistent point: first create a temporary slot
// via the replication protocol to obtain the snapshot and LSN, then import the same snapshot
// in a separate read-only REPEATABLE READ transaction and scan table by table. This guarantees
// no gaps or overlaps between row images and the WAL incremental boundary. Snapshot row groups
// share a synthetic transaction boundary, all use the slot consistent point as their position,
// and the last row is marked End.
func (c *PostgresConnector) Snapshot(ctx context.Context, req connector.SnapshotRequest) (<-chan connector.ChangeEvent, error) {
	c.pollMu.Lock()
	defer c.pollMu.Unlock()
	if c.closed.Load() || c.conn == nil {
		return nil, errors.New("pg: connector not open")
	}
	if c.pumpCancel != nil {
		return nil, errors.New("pg: snapshot is not allowed while poll is active")
	}
	tables := make([]string, 0, len(req.Tables))
	seen := make(map[string]bool, len(req.Tables))
	for _, table := range req.Tables {
		if table == "" || seen[table] {
			return nil, fmt.Errorf("pg: snapshot table %q invalid", table)
		}
		if schema, name, err := splitQualifiedTable(table); err != nil {
			return nil, err
		} else if !replicationIdentRe.MatchString(schema) || !replicationIdentRe.MatchString(name) {
			return nil, fmt.Errorf("pg: snapshot table %q invalid identifier", table)
		}
		tables = append(tables, table)
		seen[table] = true
	}
	if len(tables) == 0 {
		return nil, errors.New("pg: snapshot requires explicit table list")
	}

	var randomSuffix [8]byte
	if _, err := rand.Read(randomSuffix[:]); err != nil {
		return nil, fmt.Errorf("pg: random snapshot slot: %w", err)
	}
	slot := "croupier_snapshot_" + strconv.FormatInt(time.Now().UnixNano(), 36) + strconv.FormatUint(uint64(binary.BigEndian.Uint64(randomSuffix[:])), 36)
	if err := validateReplicationIdent("snapshot slot", slot); err != nil {
		return nil, err
	}
	repl, err := c.ensureReplConn()
	if err != nil {
		return nil, err
	}
	result, err := pglogrepl.CreateReplicationSlot(ctx, repl, slot, "pgoutput", pglogrepl.CreateReplicationSlotOptions{
		Temporary:      true,
		SnapshotAction: "EXPORT_SNAPSHOT",
	})
	if err != nil {
		if c.repl == repl {
			_ = repl.Close(context.Background())
			c.repl = nil
		}
		return nil, fmt.Errorf("pg: create snapshot slot: %w", err)
	}
	defer func() {
		if err := pglogrepl.DropReplicationSlot(context.Background(), repl, slot, pglogrepl.DropReplicationSlotOptions{}); err != nil {
			c.log.Warn("postgres snapshot: drop temporary slot", "slot", slot, "error", err)
		}
	}()
	if result.SnapshotName == "" || result.ConsistentPoint == "" {
		return nil, errors.New("pg: snapshot slot did not export snapshot")
	}
	lsn, err := ParseLSN(result.ConsistentPoint)
	if err != nil {
		return nil, fmt.Errorf("pg: parse snapshot consistent point %q: %w", result.ConsistentPoint, err)
	}
	position := connector.Position{Kind: "lsn", Value: lsn.Decimal()}

	rows := make([]snapshotRow, 0)
	snapshotConn, err := pgconn.ConnectConfig(context.Background(), c.pcc)
	if err != nil {
		return nil, fmt.Errorf("pg: connect snapshot reader: %w", err)
	}
	defer snapshotConn.Close(context.Background())
	for _, table := range tables {
		tableRows, err := c.snapshotTable(ctx, snapshotConn, result.SnapshotName, table)
		if err != nil {
			return nil, err
		}
		rows = append(rows, tableRows...)
	}

	out := make(chan connector.ChangeEvent, 64)
	go func() {
		defer close(out)
		now := time.Now().UnixMilli()
		for i, row := range rows {
			event := connector.ChangeEvent{
				SourceID:      c.cfg.SourceID,
				SourceType:    "postgres",
				Database:      row.schema,
				Table:         row.name,
				Operation:     connector.OpInsert,
				After:         row.image,
				Key:           row.keys,
				SchemaVersion: 1,
				ColumnsMapped: true,
				TsUnixMs:      now,
			}
			event.Position = position
			event.Tx = connector.TxInfo{Seq: int64(i + 1), End: i == len(rows)-1}
			if err := event.Validate(); err != nil {
				c.log.Error("postgres snapshot: row validation failed", "error", err)
				return
			}
			select {
			case out <- event:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

func splitQualifiedTable(table string) (schema, name string, err error) {
	schema, name, ok := strings.Cut(table, ".")
	if !ok || schema == "" || name == "" || strings.Contains(name, ".") {
		return "", "", fmt.Errorf("pg: table %q must use schema.name form", table)
	}
	return schema, name, nil
}

func (c *PostgresConnector) snapshotTable(ctx context.Context, conn *pgconn.PgConn, snapshot, table string) ([]snapshotRow, error) {
	schema, name, err := splitQualifiedTable(table)
	if err != nil {
		return nil, err
	}
	quotedSchema := quoteIdent(schema)
	quotedName := quoteIdent(name)
	if err := c.beginSnapshotTransaction(ctx, conn, snapshot); err != nil {
		return nil, err
	}
	metadata, err := c.tableMetadata(ctx, conn, schema, name)
	if err != nil {
		return nil, err
	}
	dataRows, err := conn.Exec(ctx,
		`SELECT `+strings.Join(metadata.selectNames(), ", ")+` FROM `+quotedSchema+"."+quotedName).ReadAll()
	if err != nil {
		_ = conn.Exec(context.Background(), "ROLLBACK").Close()
		return nil, fmt.Errorf("pg: snapshot table %s: %w", table, err)
	}
	if err := conn.Exec(context.Background(), "ROLLBACK").Close(); err != nil {
		return nil, fmt.Errorf("pg: snapshot table %s rollback: %w", table, err)
	}
	rows := make([]snapshotRow, 0, len(dataRows))
	for _, result := range dataRows {
		for _, row := range result.Rows {
			image, err := metadata.rowImage(row)
			if err != nil {
				return nil, fmt.Errorf("pg: snapshot table %s: %w", table, err)
			}
			rows = append(rows, snapshotRow{schema: schema, name: name, keys: metadata.keys, image: image})
		}
	}
	return rows, nil
}

type snapshotMetadata struct {
	columns []connector.ColumnMeta
	keys    []string
}

type snapshotRow struct {
	schema string
	name   string
	keys   []string
	image  map[string]json.RawMessage
}

func (m snapshotMetadata) selectNames() []string {
	names := make([]string, 0, len(m.columns))
	for _, column := range m.columns {
		names = append(names, quoteIdent(column.Name))
	}
	return names
}

func (m snapshotMetadata) rowImage(values [][]byte) (map[string]json.RawMessage, error) {
	if len(values) != len(m.columns) {
		return nil, fmt.Errorf("row has %d values, want %d", len(values), len(m.columns))
	}
	image := make(map[string]json.RawMessage, len(values))
	for i, column := range m.columns {
		if values[i] == nil {
			image[column.Name] = json.RawMessage("null")
			continue
		}
		encoded, err := snapshotDatumJSON(column.Type, values[i])
		if err != nil {
			return nil, fmt.Errorf("column %s: %w", column.Name, err)
		}
		image[column.Name] = encoded
	}
	return image, nil
}

func (c *PostgresConnector) tableMetadata(ctx context.Context, conn *pgconn.PgConn, schema, name string) (snapshotMetadata, error) {
	columnRows, err := conn.Exec(ctx,
		`SELECT column_name, data_type FROM information_schema.columns
WHERE table_schema='`+schema+`' AND table_name='`+name+`'
ORDER BY ordinal_position`).ReadAll()
	if err != nil {
		return snapshotMetadata{}, fmt.Errorf("pg: query table %s.%s columns: %w", schema, name, err)
	}
	keyRows, err := conn.Exec(ctx,
		`SELECT kcu.column_name FROM information_schema.table_constraints tc
JOIN information_schema.key_column_usage kcu
  ON tc.constraint_name=kcu.constraint_name AND tc.table_schema=kcu.table_schema AND tc.table_name=kcu.table_name
WHERE tc.constraint_type='PRIMARY KEY' AND tc.table_schema='`+schema+`' AND tc.table_name='`+name+`'
ORDER BY kcu.ordinal_position`).ReadAll()
	if err != nil {
		return snapshotMetadata{}, fmt.Errorf("pg: query table %s.%s keys: %w", schema, name, err)
	}
	metadata := snapshotMetadata{columns: make([]connector.ColumnMeta, 0), keys: make([]string, 0)}
	for _, result := range columnRows {
		for _, row := range result.Rows {
			if len(row) != 2 {
				return snapshotMetadata{}, fmt.Errorf("pg: table %s.%s returned invalid column row", schema, name)
			}
			metadata.columns = append(metadata.columns, connector.ColumnMeta{Name: string(row[0]), Type: string(row[1])})
		}
	}
	for _, result := range keyRows {
		for _, row := range result.Rows {
			if len(row) != 1 {
				return snapshotMetadata{}, fmt.Errorf("pg: table %s.%s returned invalid key row", schema, name)
			}
			metadata.keys = append(metadata.keys, string(row[0]))
		}
	}
	if len(metadata.columns) == 0 {
		return snapshotMetadata{}, fmt.Errorf("pg: table %s.%s not found", schema, name)
	}
	return metadata, nil
}

func (c *PostgresConnector) beginSnapshotTransaction(ctx context.Context, conn *pgconn.PgConn, snapshot string) error {
	if err := conn.Exec(ctx, "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY").Close(); err != nil {
		return fmt.Errorf("pg: begin snapshot: %w", err)
	}
	if err := conn.Exec(ctx, "SET TRANSACTION SNAPSHOT '"+snapshot+"'").Close(); err != nil {
		_ = conn.Exec(context.Background(), "ROLLBACK").Close()
		return fmt.Errorf("pg: import snapshot: %w", err)
	}
	return nil
}

func quoteIdent(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
}

func snapshotDatumJSON(dataType string, value []byte) (json.RawMessage, error) {
	switch dataType {
	case "boolean":
		switch string(value) {
		case "t", "true":
			return json.RawMessage("true"), nil
		case "f", "false":
			return json.RawMessage("false"), nil
		}
	case "smallint", "integer", "bigint", "real", "double precision", "numeric":
		text := string(value)
		switch text {
		case "NaN", "Infinity", "-Infinity":
		default:
			if json.Valid(value) {
				return json.RawMessage(append([]byte(nil), value...)), nil
			}
		}
	}
	encoded, err := json.Marshal(string(value))
	if err != nil {
		return nil, err
	}
	return encoded, nil
}

// Poll is the incremental change stream: replication connection (lazily created, cloned from
// the DSN with the replication=database startup parameter) -> ensure the logical slot exists ->
// START_REPLICATION (pgoutput v1, named publication) -> receive loop (XLogData -> Decoder ->
// whitelist filter -> event channel; keepalives and periodic standby status updates prevent
// the server from dropping an idle connection). Cancelling ctx closes the stream.
func (c *PostgresConnector) Poll(ctx context.Context, req connector.PollRequest) (<-chan connector.ChangeEvent, error) {
	c.pollMu.Lock()
	defer c.pollMu.Unlock()
	if c.closed.Load() || c.conn == nil {
		return nil, errors.New("pg: connector not open")
	}
	slotName, pub, err := c.replicationOptions()
	if err != nil {
		return nil, err
	}
	repl, err := c.ensureReplConn()
	if err != nil {
		return nil, err
	}
	// Discard the connection on startup failure: any error before START_REPLICATION
	// (start position parsing, slot in use 55006, etc.) must close repl and reset the cache --
	// a failed connection lingers on the PG side as a startup walsender occupying a
	// max_wal_senders slot, so each retry leaks one until the quota is exhausted
	// (55006 cascades to everyone being unable to reconnect). This call holds pollMu and can
	// modify the cache directly.
	abort := func(cause error) error {
		if c.repl == repl {
			c.repl = nil
		}
		_ = repl.Close(context.Background())
		return cause
	}
	startLSN, err := c.resolveStart(ctx, slotName, req.From)
	if err != nil {
		return nil, abort(err)
	}
	c.log.Info("postgres poll: starting replication",
		"sourceId", c.cfg.SourceID, "slot", slotName, "publication", pub,
		"startLsn", pglogrepl.LSN(startLSN).String())

	err = pglogrepl.StartReplication(ctx, repl, slotName, startLSN, pglogrepl.StartReplicationOptions{
		// Each plugin argument is a complete "name 'value'" pair (repl_gram syntax: option name
		// and value separated by a space, value single-quoted; commas only separate distinct
		// options). pub has passed whitelist validation, so there is no quote injection surface.
		PluginArgs: []string{"proto_version '1'", "publication_names '" + pub + "'"},
	})
	if err != nil {
		return nil, abort(fmt.Errorf("pg: start replication slot %s: %w", slotName, err))
	}

	out := make(chan connector.ChangeEvent, 64)
	whitelist := make(map[string]bool, len(req.Tables))
	for _, t := range req.Tables {
		whitelist[t] = true
	}
	// Pump wrapper: ownership of closing the replication connection belongs to the pump side
	// (concurrent pgconn.Close and ReceiveMessage race on pgconn internal data) -- this wrapper
	// closes repl once the pump exits; Close only cancels and joins, never touches repl directly.
	pumpCtx, cancel := context.WithCancel(ctx)
	c.pumpCancel = cancel
	c.pumpDone = make(chan struct{})
	go func() {
		defer close(c.pumpDone)
		defer func() { _ = repl.Close(context.Background()) }()
		c.pump(pumpCtx, repl, out, whitelist)
	}()
	return out, nil
}

// publicationPrematureHint recognizes the "slot restart position predates publication creation"
// in-stream error and supplies a remediation hint. pgoutput's change callback resolves publication
// membership against the **historic catalog snapshot at the slot position**: when the slot position
// (confirmed_flush/restart_lsn) sits on WAL from before the publication was created,
// START_REPLICATION still succeeds (startup validation reads only the current catalog), but decoding
// changes at that point immediately reports publication "X" does not exist, and every reconnect
// rereads the same stale position = permanent reconnect loop. Detection surface: a message of the
// form publication "name" does not exist. On a match, return a remediation hint (advance the slot
// past that point / recreate the slot).
func publicationPrematureHint(message string) (string, bool) {
	const marker = "publication \""
	if !strings.HasPrefix(message, marker) {
		return "", false
	}
	rest := message[len(marker):]
	if !strings.HasSuffix(rest, `" does not exist`) {
		return "", false
	}
	name := rest[:len(rest)-len(`" does not exist`)]
	if name == "" || strings.ContainsAny(name, "\n\r\t\"") {
		return "", false
	}
	return fmt.Sprintf(
		"slot restart position predates publication %q creation; "+
			"decode cannot see it in the historic catalog snapshot. "+
			"Remediate once: SELECT pg_replication_slot_advance('<slot>', pg_current_wal_lsn()) "+
			"or drop and recreate the slot (position advances past the stale change, then the stream resumes)",
		name), true
}

// ensureReplConn gets the replication connection (idempotent): a clone of the config parsed by
// Open plus the replication=database startup parameter (logical replication must be attached to
// a database; replication=true is physical replication semantics and does not apply).
func (c *PostgresConnector) ensureReplConn() (*pgconn.PgConn, error) {
	if c.repl != nil {
		return c.repl, nil
	}
	rc := *c.pcc
	rc.RuntimeParams = make(map[string]string, len(c.pcc.RuntimeParams)+1)
	for k, v := range c.pcc.RuntimeParams {
		rc.RuntimeParams[k] = v
	}
	rc.RuntimeParams["replication"] = "database"
	conn, err := pgconn.ConnectConfig(context.Background(), &rc)
	if err != nil {
		return nil, fmt.Errorf("pg: connect replication connection: %w", err)
	}
	c.repl = conn
	return conn, nil
}

// replicationOptions reads and validates the slot/publication names (Options contract surface:
// slotName and publication are required).
func (c *PostgresConnector) replicationOptions() (slot, pub string, err error) {
	slot = c.cfg.Options["slotName"]
	pub = c.cfg.Options["publication"]
	if slot == "" {
		return "", "", errors.New("pg: options.slotName required (logical slot name)")
	}
	if pub == "" {
		return "", "", errors.New("pg: options.publication required (pre-created publication name)")
	}
	if err := validateReplicationIdent("slot name", slot); err != nil {
		return "", "", err
	}
	if err := validateReplicationIdent("publication name", pub); err != nil {
		return "", "", err
	}
	return slot, pub, nil
}

// resolveStart determines the start LSN: the From position takes priority; when From is empty,
// query the slot's confirmed_flush_lsn (create the slot first if absent, using the consistent
// point returned by slot creation).
func (c *PostgresConnector) resolveStart(ctx context.Context, slot string, from connector.Position) (pglogrepl.LSN, error) {
	if from.Kind != "" || from.Value != "" {
		return resolveStartLSN(from, "")
	}
	confirmed, err := c.slotConfirmedLSN(ctx, slot)
	if err != nil {
		return 0, err
	}
	lsn, err := resolveStartLSN(connector.Position{}, confirmed)
	if err != nil {
		return 0, err
	}
	return lsn, nil
}

// slotConfirmedLSN queries the slot position; if the slot does not exist, create it via the SQL
// function (pgoutput, persistent slot -- position recovery relies on the server retaining
// unconsumed WAL for the slot).
func (c *PostgresConnector) slotConfirmedLSN(ctx context.Context, slot string) (string, error) {
	rows, err := c.conn.Exec(ctx,
		`SELECT confirmed_flush_lsn FROM pg_replication_slots WHERE slot_name = '`+slot+`'`).ReadAll()
	if err != nil {
		return "", fmt.Errorf("pg: query slot %s: %w", slot, err)
	}
	if len(rows) > 0 && len(rows[0].Rows) > 0 {
		return string(rows[0].Rows[0][0]), nil
	}
	createRows, err := c.conn.Exec(ctx,
		`SELECT lsn FROM pg_create_logical_replication_slot('`+slot+`', 'pgoutput')`).ReadAll()
	if err != nil {
		return "", fmt.Errorf("pg: create slot %s: %w", slot, err)
	}
	if len(createRows) == 0 || len(createRows[0].Rows) == 0 {
		return "", fmt.Errorf("pg: create slot %s: empty result", slot)
	}
	lsn := string(createRows[0].Rows[0][0])
	c.log.Info("postgres poll: created logical slot", "slot", slot, "consistentPoint", lsn)
	return lsn, nil
}

// pump is the receive loop (Poll owns the replication connection exclusively; ctx cancellation /
// stream error -> event channel closes and converges). The standby heartbeat follows the official
// pglogrepl demo pattern: ReceiveMessage has a 10s deadline, and on timeout one status update is
// sent (the server's wal_sender_timeout defaults to 60s, giving the 10s updates 4x margin).
func (c *PostgresConnector) pump(ctx context.Context, repl *pgconn.PgConn, out chan<- connector.ChangeEvent, whitelist map[string]bool) {
	defer close(out)
	dec := NewDecoder(c.cfg.SourceID)
	c.schemaMu.Lock()
	c.schemaHist = dec.SchemaHistory()
	c.schemaMu.Unlock()
	clientXLogPos := pglogrepl.LSN(0)
	nextStandbyDeadline := time.Now().Add(10 * time.Second)
	for {
		if time.Now().After(nextStandbyDeadline) {
			err := pglogrepl.SendStandbyStatusUpdate(ctx, repl, pglogrepl.StandbyStatusUpdate{
				WALWritePosition: clientXLogPos,
			})
			if err != nil {
				c.log.Error("postgres poll: standby status update failed", "error", err)
				return
			}
			nextStandbyDeadline = time.Now().Add(10 * time.Second)
		}
		recvCtx, cancel := context.WithDeadline(ctx, nextStandbyDeadline)
		rawMsg, err := repl.ReceiveMessage(recvCtx)
		cancel()
		if err != nil {
			if ctx.Err() != nil || c.closed.Load() {
				return // caller cancelled / Close cut the stream: normal convergence, not an error
			}
			if pgconn.Timeout(err) {
				continue // heartbeat deadline reached, loop back to send status
			}
			c.log.Error("postgres poll: receive failed", "error", err)
			return
		}
		if errMsg, ok := rawMsg.(*pgproto3.ErrorResponse); ok {
			args := []any{"severity", errMsg.Severity, "message", errMsg.Message}
			if hint, ok := publicationPrematureHint(errMsg.Message); ok {
				// An ErrorResponse arriving after the stream is established is a historic
				// snapshot decode failure in the change callback, distinct from startup
				// validation; give operations an actionable remediation hint.
				args = append(args, "hint", hint)
			}
			c.log.Error("postgres poll: server error response", args...)
			return
		}
		msg, ok := rawMsg.(*pgproto3.CopyData)
		if !ok {
			continue
		}
		switch msg.Data[0] {
		case pglogrepl.PrimaryKeepaliveMessageByteID:
			pkm, err := pglogrepl.ParsePrimaryKeepaliveMessage(msg.Data[1:])
			if err != nil {
				c.log.Error("postgres poll: parse keepalive", "error", err)
				return
			}
			if pkm.ServerWALEnd > clientXLogPos {
				clientXLogPos = pkm.ServerWALEnd
			}
			if pkm.ReplyRequested {
				nextStandbyDeadline = time.Time{} // report status immediately
			}
		case pglogrepl.XLogDataByteID:
			xld, err := pglogrepl.ParseXLogData(msg.Data[1:])
			if err != nil {
				c.log.Error("postgres poll: parse xlog data", "error", err)
				return
			}
			events, err := dec.Feed(xld.WALData, LSN(xld.WALStart).Decimal())
			if err != nil {
				c.log.Error("postgres poll: decode", "error", err)
				return
			}
			if xld.WALStart > clientXLogPos {
				clientXLogPos = xld.WALStart
			}
			for i := range events {
				if len(whitelist) > 0 && !whitelist[events[i].QualifiedTable()] {
					continue
				}
				select {
				case out <- events[i]:
				case <-ctx.Done():
					return
				}
			}
		}
	}
}

func (c *PostgresConnector) storeCheckpoint(p connector.Position) {
	c.cpMu.Lock()
	c.cp = p
	c.cpMu.Unlock()
}

// Checkpoint is the latest committed position (concurrently read/written by the pump loop,
// read under lock).
func (c *PostgresConnector) Checkpoint(_ context.Context) (connector.Position, error) {
	c.cpMu.Lock()
	defer c.cpMu.Unlock()
	return c.cp, nil
}

// SchemaAt implements connector.SchemaHistorySource: the column-type mapping in effect for a
// table at the given position. If the history has no coverage (no active stream / table not
// recorded / position predates the first version), return an error -- fail-closed; recovery
// validation rejects on that basis rather than guessing.
func (c *PostgresConnector) SchemaAt(_ context.Context, table string, pos connector.Position) (connector.TableSchema, error) {
	h := c.schemaHistorySnapshot()
	if h == nil {
		return connector.TableSchema{}, errors.New("pg: schema history not available (no active poll session)")
	}
	if pos.Kind != "lsn" || pos.Value == "" {
		return connector.TableSchema{}, fmt.Errorf("pg: schema lookup needs an lsn position, got %s", pos.String())
	}
	ts, _, found := h.At(table, pos.Value)
	if !found {
		return connector.TableSchema{}, fmt.Errorf("pg: no schema version recorded for %s at %s", table, pos.String())
	}
	return ts, nil
}

// CurrentSchemaVersions implements connector.SchemaHistorySource: the currently effective
// version number for each table.
func (c *PostgresConnector) CurrentSchemaVersions(_ context.Context) (map[string]int64, error) {
	h := c.schemaHistorySnapshot()
	if h == nil {
		return nil, errors.New("pg: schema history not available (no active poll session)")
	}
	out := make(map[string]int64)
	for _, table := range h.Tables() {
		if vers := h.Versions(table); len(vers) > 0 {
			out[table] = vers[len(vers)-1].Revision
		}
	}
	return out, nil
}

func (c *PostgresConnector) schemaHistorySnapshot() *schema.History {
	c.schemaMu.RLock()
	defer c.schemaMu.RUnlock()
	if c.schemaHist == nil {
		return nil
	}
	return c.schemaHist.Clone()
}

// AckCheckpoint marks a consumer-delivered commit position as resumable.
func (c *PostgresConnector) AckCheckpoint(_ context.Context, position connector.Position) error {
	if c.closed.Load() {
		return errors.New("pg: connector closed")
	}
	if position.Kind != "lsn" || !position.Valid() {
		return errors.New("pg: invalid lsn checkpoint")
	}
	c.storeCheckpoint(position)
	return nil
}

// Close disconnects (idempotent; the slot is persistent and is not deleted with the connection
// -- position recovery depends on it).
//
// Close-join pattern: set closed -> cancel pumpCtx (unblocking ReceiveMessage) -> wait for the pump
// to exit (repl is closed by the pump's wrapper goroutine) -> finally close the regular connection.
// Do not close repl directly here: closing the same pgconn concurrently with the pump's in-flight
// ReceiveMessage is a data race (proven by -race), and ReceiveMessage can only be unblocked by
// ctx cancellation or the peer dropping the connection -- the former belongs to pumpCancel, the
// latter to the pump's own repl.Close.
func (c *PostgresConnector) Close(_ context.Context) error {
	c.pollMu.Lock()
	defer c.pollMu.Unlock()
	if c.closed.Load() {
		return nil
	}
	c.closed.Store(true)
	if c.pumpCancel != nil {
		c.pumpCancel()
		select {
		case <-c.pumpDone:
		case <-time.After(5 * time.Second):
			// Guard: do not let Close hang forever if the pump is stuck; leave repl to be
			// closed when the pump exits.
			c.log.Error("pg: close timed out waiting for pump exit")
		}
		c.pumpCancel = nil
		c.pumpDone = nil
		// The stream was already closed by the pump wrapper; only reset the cache here (do not
		// touch the closed connection).
		c.repl = nil
	} else if c.repl != nil {
		// Fallback for the case where the pump never started (left over after a failed Poll
		// startup sequence): nobody else owns closing it, so Close finishes the job. Holding
		// pollMu excludes Poll's discard path, so there is no double-close race.
		_ = c.repl.Close(context.Background())
		c.repl = nil
	}
	var err error
	if c.conn != nil {
		err = c.conn.Close(context.Background())
		c.conn = nil
	}
	return err
}
