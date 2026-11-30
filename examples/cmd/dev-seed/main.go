// Command dev-seed seeds representative local dev/test data so every page has
// something to view/filter: games/environments, roles, tickets + FAQ + categories,
// functions + pages + config versions, bugs <-> tickets, schedules, announcements,
// messages and edge/abnormal data; see seed_edges.go.
//
// Writes directly to the DB (entities without a single-create API and orphans /
// dangling refs that REST rejects are exactly the edge states wanted); no server
// needed. Follows e2e-function-seed: flags + idempotent.
//
// Target DB: -dsn goes to internal/db.Open (sqlite file / postgres URL), default
// data/croupier.db; tables created via model.AutoMigrate (single DB, all tables together).
// Existing data is always preserved -- this command only adds, never deletes or modifies.
//
// Usage:
//
//	go run ./examples/cmd/dev-seed                       # data/croupier.db
//	go run ./examples/cmd/dev-seed -dsn test-data/croupier.db
//	go run ./examples/cmd/dev-seed -heavy                # append tens-of-thousands pagination data
//
// Preset accounts: seed-admin / seed-gm / seed-ops, all with password seed-Admin123.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/cuihairu/croupier/internal/db"
	"github.com/cuihairu/croupier/internal/model"
)

// exit is the test injection point for os.Exit (same as e2e-function-seed).
var exit = os.Exit

func main() {
	exit(runMain(os.Args[0], os.Args[1:], os.Stderr))
}

// runMain parses flags, performs seeding, and returns the process exit code:
// 0 = success, 1 = runtime failure (diagnostics written to output), 2 = flag parse error (-h is 0).
func runMain(prog string, args []string, output io.Writer) int {
	fs := flag.NewFlagSet(prog, flag.ContinueOnError)
	fs.SetOutput(output)
	dsn := fs.String("dsn", "", "数据库 DSN（sqlite 文件路径或 postgres:// URL，空=data/croupier.db）")
	heavy := fs.Bool("heavy", false, "追加万级分页数据（1 万玩家 + 1 万工单，较慢）")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	gdb, err := db.Open(*dsn)
	if err != nil {
		fmt.Fprintf(output, "dev-seed: 打开数据库失败: %v\n", err)
		return 1
	}
	// Create tables in single-DB mode (same path in dev/CI); postgres uses AutoMigrate's self-healing loop.
	if err := model.AutoMigrate(gdb); err != nil {
		fmt.Fprintf(output, "dev-seed: 建表失败: %v\n", err)
		return 1
	}

	if err := seedAll(gdb, *heavy); err != nil {
		fmt.Fprintf(output, "dev-seed: %v\n", err)
		return 1
	}
	fmt.Fprintln(output, "dev-seed: 完成（幂等，可重复执行）")
	return 0
}
