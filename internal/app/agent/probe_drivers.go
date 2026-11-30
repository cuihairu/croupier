package agent

// The driver of a DB probe target is resolved by name via sql.Open, so driver registration must be
// explicitly declared in the agent binary (core/healthprobe stays free of external dependencies;
// see core/healthprobe/db.go). Server-derived db targets map the logical driver to a sql driver name
// (postgres → pgx); db targets declared by local probe.targets go through the same path.
//
// Historical pitfall: the agent dependency graph previously registered only mysql, transitively via the
// gorm mysql driver, so postgres targets failed at sql.Open("pgx", ...) — wire the postgres driver in
// before the derived channel ships, or periodic probes for a postgres source always report unavailable.
import (
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
)
