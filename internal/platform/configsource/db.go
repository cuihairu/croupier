package configsource

import (
	"context"
	"encoding/csv"
	"fmt"
	"strings"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// dbSource browses a game database as config: each table is a "file" (laid
// flat at the root), rendered as CSV on read (header row = column names).
// Read-only — writes for a database-managed project still go through its
// existing backend; emergency takeover writes (managed mode) belong to a later
// phase.
//
// Config: {"dsn", "tables": ["activity", ...]} (empty tables = all tables).
type dbSource struct {
	dsn    string
	tables map[string]struct{} // empty = unrestricted

	db     *gorm.DB
	openAt time.Time
}

func newDBSource(cfg map[string]interface{}) (Source, error) {
	dsn := configString(cfg, "dsn", "")
	if dsn == "" {
		return nil, fmt.Errorf("db source requires dsn")
	}
	s := &dbSource{dsn: dsn}
	if list := configStrings(cfg, "tables"); len(list) > 0 {
		s.tables = map[string]struct{}{}
		for _, t := range list {
			s.tables[t] = struct{}{}
		}
	}
	return s, nil
}

func (s *dbSource) Type() string { return "db" }

// openGormConn is the package-level seam around gorm.Open: production always
// uses the real implementation; tests inject success/failure return values to
// drive conn's handshake-success path (a real MySQL protocol handshake needs a
// server, which is unavailable in unit tests).
var openGormConn = gorm.Open

// conn lazily opens the gorm connection.
func (s *dbSource) conn() (*gorm.DB, error) {
	if s.db != nil {
		return s.db, nil
	}
	db, err := openGormConn(mysql.Open(s.dsn), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		return nil, fmt.Errorf("db connect: %w", err)
	}
	s.db, s.openAt = db, time.Now()
	return db, nil
}

func (s *dbSource) List(ctx context.Context, dir string) ([]Entry, error) {
	if _, err := cleanPath(dir); err != nil {
		return nil, err
	}
	if dir != "" {
		return nil, nil // tables are flat at the root; no subdirectories
	}
	db, err := s.conn()
	if err != nil {
		return nil, err
	}
	tables, err := s.showTables(ctx, db)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(tables))
	for _, t := range tables {
		out = append(out, Entry{Name: t + ".csv", Path: t + ".csv"})
	}
	return out, nil
}

// showTables returns the table names allowed by the configured whitelist.
// Table names used in queries must come from this function (the database's
// own SHOW TABLES output), never from user input — this is the taint barrier
// against SQL injection (CodeQL go/sql-injection).
func (s *dbSource) showTables(ctx context.Context, db *gorm.DB) ([]string, error) {
	var all []string
	if err := db.WithContext(ctx).Raw("SHOW TABLES").Scan(&all).Error; err != nil {
		return nil, fmt.Errorf("list tables: %w", err)
	}
	out := make([]string, 0, len(all))
	for _, t := range all {
		if s.tableAllowed(t) {
			out = append(out, t)
		}
	}
	return out, nil
}

// tableAllowed only checks the whitelist; it does not sanitize — safe query
// table names come from an exact match in showTables and never get spliced
// into SQL through this function.
func (s *dbSource) tableAllowed(name string) bool {
	if name == "" {
		return false
	}
	if s.tables == nil {
		return true
	}
	_, ok := s.tables[name]
	return ok
}

// resolveTable matches a user path exactly against a real table name from
// SHOW TABLES output; anything unmatched (including any injection payload)
// returns an error. SQL only ever uses the matched real table name.
func (s *dbSource) resolveTable(ctx context.Context, db *gorm.DB, file string) (string, error) {
	tables, err := s.showTables(ctx, db)
	if err != nil {
		return "", err
	}
	for _, t := range tables {
		if t+".csv" == file || t == file {
			return t, nil
		}
	}
	return "", fmt.Errorf("table not found: %s", file)
}

// Read renders a table as CSV (header row of column names, at most 500 rows).
func (s *dbSource) Read(ctx context.Context, path string) ([]byte, error) {
	file, err := cleanPath(path)
	if err != nil {
		return nil, err
	}
	if file == "" {
		return nil, fmt.Errorf("path required")
	}
	db, err := s.conn()
	if err != nil {
		return nil, err
	}
	// The table name comes from an exact SHOW TABLES match (trusted source); backticks quote it as an identifier.
	table, err := s.resolveTable(ctx, db, file)
	if err != nil {
		return nil, err
	}
	rows, err := db.WithContext(ctx).Raw("SELECT * FROM `" + table + "` LIMIT 500").Rows()
	if err != nil {
		return nil, fmt.Errorf("read table: %w", err)
	}
	defer func() { _ = rows.Close() }()

	// sql.Rows.Columns() only errors once rows is closed; here rows was just
	// opened by Rows() and not yet closed, so it always succeeds in practice and
	// the dead err branch was removed.
	cols, _ := rows.Columns()
	var buf strings.Builder
	// csv.Writer's only error source is the underlying io.Writer;
	// strings.Builder.Write never returns an error, so the err branches of the
	// Write calls and w.Error() below are dead code and were removed.
	w := csv.NewWriter(&buf)
	_ = w.Write(cols)
	vals := make([]interface{}, len(cols))
	ptrs := make([]interface{}, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		record := make([]string, len(cols))
		for i, v := range vals {
			switch tv := v.(type) {
			case []byte:
				record[i] = string(tv)
			case nil:
				record[i] = ""
			default:
				record[i] = fmt.Sprintf("%v", tv)
			}
		}
		_ = w.Write(record)
	}
	w.Flush()
	return []byte(buf.String()), nil
}
