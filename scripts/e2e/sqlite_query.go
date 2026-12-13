//go:build ignore

// Command sqlite_query runs a read-only SQL query against a SQLite database
// and prints the result rows as a JSON array. It lets E2E scripts assert
// persisted snapshots using the repository's Go toolchain and modernc.org/sqlite
// driver instead of depending on a platform-specific sqlite3 CLI.
package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	_ "modernc.org/sqlite"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: sqlite_query <db-path> <select-sql>")
		os.Exit(2)
	}
	dbPath, query := os.Args[1], strings.TrimSpace(os.Args[2])
	upper := strings.ToUpper(query)
	if !strings.HasPrefix(upper, "SELECT") && !strings.HasPrefix(upper, "WITH") {
		fmt.Fprintln(os.Stderr, "sqlite_query: only read-only SELECT/WITH queries are allowed")
		os.Exit(2)
	}

	dsn := fmt.Sprintf("file:%s?mode=ro&_pragma=busy_timeout(5000)", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sqlite_query: open: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = db.Close() }()

	rows, err := db.Query(query)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sqlite_query: query: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		fmt.Fprintf(os.Stderr, "sqlite_query: columns: %v\n", err)
		os.Exit(1)
	}

	out := make([]map[string]any, 0)
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			fmt.Fprintf(os.Stderr, "sqlite_query: scan: %v\n", err)
			os.Exit(1)
		}
		row := make(map[string]any, len(cols))
		for i, col := range cols {
			if b, ok := vals[i].([]byte); ok {
				row[col] = string(b)
			} else {
				row[col] = vals[i]
			}
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "sqlite_query: rows: %v\n", err)
		os.Exit(1)
	}

	enc := json.NewEncoder(os.Stdout)
	if err := enc.Encode(out); err != nil {
		fmt.Fprintf(os.Stderr, "sqlite_query: encode: %v\n", err)
		os.Exit(1)
	}
}
