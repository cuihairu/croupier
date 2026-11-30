package filter

import (
	"fmt"
	"strings"
)

// Result is the four-way classification of policy execution results (filter profile §5 semantic red line: never drop everything):
//   - SourceFilter semantics: Match = table is within the authorized scope; NoMatch = unauthorized (default deny);
//     Error = rule cannot execute (parse failure / invalid shape); Unsupported = capability not supported.
//   - Detection semantics (applies when wired in phase two): NoMatch = condition not met (normal),
//     Error = rule execution error (prefer retaining the event + counting, never silently swallow).
type Result int

const (
	ResultMatch Result = iota
	ResultNoMatch
	ResultError
	ResultUnsupported
)

// String is the observable/log form (Stats category counting uses this string directly as a label).
func (r Result) String() string {
	switch r {
	case ResultMatch:
		return "match"
	case ResultNoMatch:
		return "no_match"
	case ResultError:
		return "error"
	case ResultUnsupported:
		return "unsupported"
	}
	return "unknown"
}

// isQualifiedTable checks the "db.table" shape (same standard as the gate package: one segment = missing db prefix,
// three or more segments = table name contains a dot; both are rejected).
func isQualifiedTable(s string) bool {
	parts := strings.Split(s, ".")
	return len(parts) == 2 && parts[0] != "" && parts[1] != ""
}

// parseTableEntry parses an authorized table entry: exact "db.table" or database-level wildcard "db.*".
// Returns (db, table, ok); a table segment of "*" means a database-level wildcard.
func parseTableEntry(entry string) (db, table string, ok bool) {
	if !isQualifiedTable(entry) {
		return "", "", false
	}
	i := strings.IndexByte(entry, '.')
	return entry[:i], entry[i+1:], true
}

// TableMatcher matches database/table authorization (the SourceFilter contract surface).
//
// Semantics (profile §1.1/§3 red lines; the implementation is the contract):
//   - Default deny: empty include = no table is authorized (authorization must be explicit; the current source package's
//     "empty allowlist = subscribe to all" is C1 file-config fallback semantics; when policy wiring happens this contract
//     governs — see todo phase three for the migration).
//   - Conflict detected at publish time: the same table entry in both include and exclude = a construction error
//     (not left to each Agent to interpret; profile §3).
//   - Exclude wins: when several include patterns jointly cover a table that intersects an exclude entry, exclusion wins
//     (an explicit exclude is the operator's gate-closing tool and must not be drowned out by broad includes).
type TableMatcher struct {
	include map[string]tableEntry // verbatim "db.table" or "db.*" keys
	exclude map[string]tableEntry
}

type tableEntry struct {
	db    string
	table string // "*" = database-level wildcard
}

// NewTableMatcher constructs and validates (include/exclude conflicts surface here, as do invalid entries —
// a construction failure is a publish-validation failure and never reaches runtime).
func NewTableMatcher(include, exclude []string) (*TableMatcher, error) {
	m := &TableMatcher{
		include: make(map[string]tableEntry, len(include)),
		exclude: make(map[string]tableEntry, len(exclude)),
	}
	for _, entry := range include {
		db, tbl, ok := parseTableEntry(entry)
		if !ok {
			return nil, fmt.Errorf("filter: include entry %q must be \"db.table\" or \"db.*\"", entry)
		}
		m.include[entry] = tableEntry{db: db, table: tbl}
	}
	for _, entry := range exclude {
		db, tbl, ok := parseTableEntry(entry)
		if !ok {
			return nil, fmt.Errorf("filter: exclude entry %q must be \"db.table\" or \"db.*\"", entry)
		}
		// Conflicts are only recognized for exact entries on both sides: a database-level exclude overriding an include is the legitimate
		// "close the whole database" gesture (exclusion deterministically wins, no ambiguity); an exact table both granted and excluded
		// is the ambiguity that must be blocked at publish time.
		if tbl != "*" {
			if _, dup := m.include[entry]; dup {
				return nil, fmt.Errorf("filter: table %q listed in both include and exclude", entry)
			}
		}
		m.exclude[entry] = tableEntry{db: db, table: tbl}
	}
	return m, nil
}

// Authorized reports whether a table is within the authorized collection scope (the SourceFilter execution surface).
// Exclude wins: a hit on either an exact exclude or a database-level exclude rejects (an explicit exclude is the operator's
// gate-closing tool and must not be drowned out by broad includes); authorization matches exact entries or database-level wildcards.
// Empty include = reject all (default deny).
func (m *TableMatcher) Authorized(db, table string) bool {
	if len(m.include) == 0 {
		return false
	}
	qualified := db + "." + table
	if _, excluded := m.exclude[qualified]; excluded {
		return false
	}
	if _, excluded := m.exclude[db+".*"]; excluded {
		return false
	}
	if _, ok := m.include[qualified]; ok {
		return true
	}
	_, ok := m.include[db+".*"]
	return ok
}

// Result is the event-level authorization decision (Result four-way classification: authorized = Match, unauthorized = NoMatch).
func (m *TableMatcher) Result(db, table string) Result {
	if m.Authorized(db, table) {
		return ResultMatch
	}
	return ResultNoMatch
}

// Tables returns the verbatim keys of the include authorization set (for publish validation / dashboard echo; a read-only iteration surface).
func (m *TableMatcher) Tables() []string {
	out := make([]string, 0, len(m.include))
	for k := range m.include {
		out = append(out, k)
	}
	return out
}

// MissingDependencies checks rule dependencies (the publish-validation contract: both reconcile tables must be within the
// collection scope — the execution surface of filter profile §1.1 "do not skip business ledger tables to save event volume").
// Returns the list of unauthorized tables; empty = dependencies satisfied. A nil matcher (no SourceFilter configured) returns
// all dependencies — conservative at the contract layer: without authorization information it cannot claim dependencies are met.
func (m *TableMatcher) MissingDependencies(needed []string) []string {
	var missing []string
	for _, table := range needed {
		if !isQualifiedTable(table) {
			missing = append(missing, table)
			continue
		}
		authorized := false
		if m != nil {
			i := strings.IndexByte(table, '.')
			authorized = m.Authorized(table[:i], table[i+1:])
		}
		if !authorized {
			missing = append(missing, table)
		}
	}
	return missing
}
