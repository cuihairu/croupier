package source

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/cuihairu/croupier/agents/capture/connector"

	// go-sql-driver DSN parsing (credential red line: the plaintext connection
	// string is taken only from an environment variable; the contract surface
	// carries only the environment variable name DSNEnv).
	drivermysql "github.com/go-sql-driver/mysql"
)

// MySQLConnector wraps the existing MySQLSource (the Provider shape) into the
// unified SourceConnector contract (todo 4306 increment three: the MySQL
// migration contract — the prerequisite for the runner's multi-Connector
// assembly and the unified switch of the three-gate consumer surface).
//
// Contract mapping semantics (lossless):
//   - Row image: MySQL binlog ROW events are bare value arrays (positional
//     indexes); the contract's ColumnsMapped=false semantics is exactly
//     positional keys — Before/After are keyed as {"0","1",…} and are not
//     promoted to column names (column-name mapping lands on the contract
//     surface via Discover ingestion);
//   - Position: source.GTID → connector.Position{Kind:"gtid"};
//   - Capabilities: Discover emits the same declarations as MySQLCapabilities
//     (afterImage/transactionMetadata/resumableCheckpoint=true; beforeImage
//     stays strictly false because it depends on the source's
//     binlog_row_image=FULL; snapshot/pushdown=false).
//
// Credentials travel only through the contract channel: the environment
// variable DSNEnv points at (a go-sql-driver DSN, from which ParseDSN extracts
// host/port/user/password); Options carries only non-secret parameters such as
// serverId/flavor/tables. Plaintext passwords never enter the contract and
// never reach logs (red line).
type MySQLConnector struct {
	cfg     connector.SourceConfig
	log     *slog.Logger
	bridge  *ProviderConnector // Provider→contract bridge assembled at Open (stream/position share one mapping)
	execSQL func(ctx context.Context, query string) (sql.Result, error)
}

// NewMySQLConnector builds the MySQL contract connector (no immediate
// connection; the config is resolved during Open).
func NewMySQLConnector(cfg connector.SourceConfig, log *slog.Logger) *MySQLConnector {
	if log == nil {
		log = slog.Default()
	}
	return &MySQLConnector{cfg: cfg, log: log, execSQL: defaultConnectorSQLExecutor(cfg.DSNEnv)}
}

// Open resolves DSNEnv → MySQLConfig → builds the MySQLSource (no connection
// is established).
func (c *MySQLConnector) Open(_ context.Context, cfg connector.SourceConfig) error {
	if cfg.DSNEnv == "" {
		return errors.New("mysql connector: dsnEnv missing (credential channel)")
	}
	dsn := os.Getenv(cfg.DSNEnv)
	if dsn == "" {
		return fmt.Errorf("mysql connector: environment variable %s not set (mysql DSN)", cfg.DSNEnv)
	}
	dsnCfg, err := drivermysql.ParseDSN(dsn)
	if err != nil {
		return fmt.Errorf("mysql connector: parse dsn from %s: %w", cfg.DSNEnv, err)
	}
	host, port := dsnCfg.Addr, uint16(3306)
	if i := strings.LastIndex(dsnCfg.Addr, ":"); i >= 0 {
		host = dsnCfg.Addr[:i]
		p, perr := strconv.Atoi(dsnCfg.Addr[i+1:])
		if perr != nil || p <= 0 || p > 65535 {
			return fmt.Errorf("mysql connector: bad port in dsn from %s", cfg.DSNEnv)
		}
		port = uint16(p)
	}
	sid, err := strconv.ParseUint(cfg.Options["serverId"], 10, 32)
	if err != nil || sid == 0 {
		return fmt.Errorf("mysql connector: options.serverId required (source id for binlog subscription)")
	}
	tables := map[string]bool{}
	for _, t := range strings.Split(cfg.Options["tables"], ",") {
		t = strings.TrimSpace(t)
		if t != "" {
			tables[t] = true
		}
	}
	if len(tables) == 0 {
		return errors.New("mysql connector: options.tables required (whitelist, comma-separated db.table)")
	}
	c.cfg = cfg
	mysqlConfig := MySQLConfig{
		Host:     host,
		Port:     port,
		User:     dsnCfg.User,
		Password: dsnCfg.Passwd,
		ServerID: uint32(sid),
		Flavor:   cfg.Options["flavor"],
		Tables:   tables,
	}
	if c.execSQL != nil {
		mysqlConfig.ExecSQL = c.execSQL
	}
	c.bridge = NewProviderConnector(NewMySQLSource(mysqlConfig, c.log), "mysql", c.log)
	return nil
}

// Discover ingests column metadata and primary keys from information_schema
// (the MySQL data source of the ColumnsMapped contract; produced from the same
// source as the capability declarations).
func (c *MySQLConnector) Discover(ctx context.Context, req connector.DiscoveryRequest) (*connector.DiscoveryResult, error) {
	if c.bridge == nil {
		return nil, errors.New("mysql connector: not open")
	}
	dsn := os.Getenv(c.cfg.DSNEnv)
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("mysql connector: discover open: %w", err)
	}
	defer func() { _ = db.Close() }()

	filter := map[string]bool{}
	for _, t := range req.Tables {
		filter[t] = true
	}
	const colsSQL = `SELECT TABLE_SCHEMA, TABLE_NAME, COLUMN_NAME, DATA_TYPE
FROM information_schema.COLUMNS
ORDER BY TABLE_SCHEMA, TABLE_NAME, ORDINAL_POSITION`
	rows, err := db.QueryContext(ctx, colsSQL)
	if err != nil {
		return nil, fmt.Errorf("mysql connector: discover columns: %w", err)
	}
	type colRow struct{ schema, table, name, typ string }
	var cols []colRow
	for rows.Next() {
		var r colRow
		if err := rows.Scan(&r.schema, &r.table, &r.name, &r.typ); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("mysql connector: scan columns: %w", err)
		}
		cols = append(cols, r)
	}
	_ = rows.Close()
	const pkSQL = `SELECT tc.TABLE_SCHEMA, tc.TABLE_NAME, kcu.COLUMN_NAME
FROM information_schema.TABLE_CONSTRAINTS tc
JOIN information_schema.KEY_COLUMN_USAGE kcu
  ON tc.CONSTRAINT_NAME = kcu.CONSTRAINT_NAME AND tc.TABLE_SCHEMA = kcu.TABLE_SCHEMA
WHERE tc.CONSTRAINT_TYPE = 'PRIMARY KEY'`
	pkRows, err := db.QueryContext(ctx, pkSQL)
	if err != nil {
		return nil, fmt.Errorf("mysql connector: discover primary keys: %w", err)
	}
	type pkRow struct{ schema, table, column string }
	var pks []pkRow
	for pkRows.Next() {
		var r pkRow
		if err := pkRows.Scan(&r.schema, &r.table, &r.column); err != nil {
			_ = pkRows.Close()
			return nil, fmt.Errorf("mysql connector: scan primary keys: %w", err)
		}
		pks = append(pks, r)
	}
	_ = pkRows.Close()

	pk := map[string][]string{}
	for _, r := range pks {
		pk[r.schema+"."+r.table] = append(pk[r.schema+"."+r.table], r.column)
	}
	byTable := map[string]*connector.TableMeta{}
	var order []string
	for _, r := range cols {
		full := r.schema + "." + r.table
		if len(filter) > 0 && !filter[full] {
			continue
		}
		tm, ok := byTable[full]
		if !ok {
			tm = &connector.TableMeta{Name: full}
			byTable[full] = tm
			order = append(order, full)
		}
		tm.Columns = append(tm.Columns, connector.ColumnMeta{Name: r.name, Type: r.typ})
		if keys := pk[full]; len(keys) > 0 {
			tm.PrimaryKey = keys
		}
	}
	result := &connector.DiscoveryResult{Capabilities: MySQLCapabilities()}
	for _, name := range order {
		result.Tables = append(result.Tables, *byTable[name])
	}
	return result, nil
}

// Snapshot remains explicitly unsupported because the public Connector
// contract has no consistency probe. SnapshotWithProbe is the guarded source
// recovery extension and must not be exposed as a generic snapshot source.
func (c *MySQLConnector) Snapshot(_ context.Context, _ connector.SnapshotRequest) (<-chan connector.ChangeEvent, error) {
	return nil, connector.ErrUnsupportedSnapshot
}

// SnapshotWithProbe captures a consistent row snapshot. It requires MySQL 8
// backup-lock support. GTID is read on the same locked transaction so the
// returned position cannot advance past rows observed by the snapshot; the
// probe callback stays available for a caller that needs its own same-session
// position source.
func (c *MySQLConnector) SnapshotWithProbe(ctx context.Context, req connector.SnapshotRequest, probe GTIDProbe) (<-chan connector.ChangeEvent, error) {
	if c.bridge == nil {
		return nil, errors.New("mysql connector: not open")
	}
	if probe == nil {
		return nil, errors.New("mysql connector: snapshot consistency probe is required")
	}
	for _, table := range req.Tables {
		db, name, ok := strings.Cut(table, ".")
		if !ok || db == "" || name == "" {
			return nil, fmt.Errorf("mysql connector: snapshot table %q must be database.table", table)
		}
	}
	dsn := os.Getenv(c.cfg.DSNEnv)
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("mysql connector: snapshot open: %w", err)
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("mysql connector: snapshot begin: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "LOCK INSTANCE FOR BACKUP"); err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		return nil, fmt.Errorf("mysql connector: snapshot requires backup lock: %w", err)
	}
	position, err := probe(ctx)
	if err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		return nil, fmt.Errorf("mysql connector: snapshot probe: %w", err)
	}
	// Unlock only after the GTID set is captured. A callback that needs a
	// separate writer for deterministic fault injection runs before this
	// same-transaction probe.
	if c.execSQL != nil {
		if _, err := c.execSQL(ctx, "UNLOCK INSTANCE"); err != nil {
			_ = tx.Rollback()
			_ = db.Close()
			return nil, fmt.Errorf("mysql connector: snapshot consistency injection: %w", err)
		}
	}
	discovery, err := c.Discover(ctx, connector.DiscoveryRequest{Tables: req.Tables})
	if err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		return nil, err
	}
	out := make(chan connector.ChangeEvent)
	go func() {
		defer close(out)
		defer func() { _ = tx.Rollback() }()
		defer func() { _ = db.Close() }()
		for _, table := range discovery.Tables {
			if ctx.Err() != nil {
				return
			}
			qualifiedName, err := quoteSnapshotTable(table.Name)
			if err != nil {
				c.log.Error("mysql snapshot table invalid", "table", table.Name, "error", err)
				return
			}
			rows, err := tx.QueryContext(ctx, "SELECT * FROM "+qualifiedName)
			if err != nil {
				c.log.Error("mysql snapshot scan failed", "table", table.Name, "error", err)
				return
			}
			columns, err := rows.Columns()
			if err != nil {
				_ = rows.Close()
				c.log.Error("mysql snapshot columns failed", "table", table.Name, "error", err)
				return
			}
			for rows.Next() {
				values := make([]any, len(columns))
				scans := make([]any, len(columns))
				for i := range values {
					scans[i] = &values[i]
				}
				if err := rows.Scan(scans...); err != nil {
					_ = rows.Close()
					c.log.Error("mysql snapshot row failed", "table", table.Name, "error", err)
					return
				}
				image, err := snapshotImage(values)
				if err != nil {
					_ = rows.Close()
					c.log.Error("mysql snapshot encode failed", "table", table.Name, "error", err)
					return
				}
				event := connector.ChangeEvent{
					SourceID: c.cfg.SourceID, SourceType: "mysql", Database: strings.SplitN(table.Name, ".", 2)[0],
					Table: strings.SplitN(table.Name, ".", 2)[1], Operation: connector.OpInsert,
					After: image, ColumnsMapped: true, Key: table.PrimaryKey,
					Position: connector.Position{Kind: "gtid", Value: position},
					Tx:       connector.TxInfo{ID: "snapshot:" + position, Seq: 1, End: true}, TsUnixMs: time.Now().UnixMilli(),
				}
				select {
				case out <- event:
				case <-ctx.Done():
					return
				}
			}
			if err := rows.Err(); err != nil {
				c.log.Error("mysql snapshot rows failed", "table", table.Name, "error", err)
				return
			}
			_ = rows.Close()
		}
	}()
	return out, nil
}

func quoteSnapshotIdentifier(value string) string {
	return "`" + strings.ReplaceAll(value, "`", "``") + "`"
}

func quoteSnapshotTable(value string) (string, error) {
	schema, table, ok := strings.Cut(value, ".")
	if !ok || schema == "" || table == "" || strings.Contains(table, ".") {
		return "", fmt.Errorf("mysql connector: invalid snapshot table %q", value)
	}
	return quoteSnapshotIdentifier(schema) + "." + quoteSnapshotIdentifier(table), nil
}

func snapshotImage(values []any) (map[string]json.RawMessage, error) {
	image := make(map[string]json.RawMessage, len(values))
	for i, value := range values {
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("column %d: %w", i, err)
		}
		image[strconv.Itoa(i)] = encoded
	}
	return image, nil
}

// Poll resumes reading from req.From (an empty position probes the current
// start point) and bridges events into unified ChangeEvents; when req.Tables
// is non-empty it acts as a runtime allowlist applied as a second filter.
// Stream and bridge reuse ProviderConnector (the Provider shape is confined to
// this boundary, with a single implementation of the mapping).
func (c *MySQLConnector) Poll(ctx context.Context, req connector.PollRequest) (<-chan connector.ChangeEvent, error) {
	if c.bridge == nil {
		return nil, errors.New("mysql connector: not open")
	}
	return c.bridge.Poll(ctx, req)
}

// Checkpoint returns a snapshot of the current GTID position (the data source
// for the runner's periodic persistence).
func (c *MySQLConnector) Checkpoint(ctx context.Context) (connector.Position, error) {
	if c.bridge == nil {
		return connector.Position{}, errors.New("mysql connector: not open")
	}
	return c.bridge.Checkpoint(ctx)
}

// AckCheckpoint confirms the GTID position after the runner has consumed it.
func (c *MySQLConnector) AckCheckpoint(ctx context.Context, position connector.Position) error {
	if c.bridge == nil {
		return errors.New("mysql connector: not open")
	}
	return c.bridge.AckCheckpoint(ctx, position)
}

// Close disconnects the replication stream (idempotent).
func (c *MySQLConnector) Close(ctx context.Context) error {
	if c.bridge == nil {
		return nil
	}
	return c.bridge.Close(ctx)
}
