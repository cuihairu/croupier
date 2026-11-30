package filter

import (
	"sort"
	"testing"
)

func mustMatcher(t *testing.T, include, exclude []string) *TableMatcher {
	t.Helper()
	m, err := NewTableMatcher(include, exclude)
	if err != nil {
		t.Fatalf("NewTableMatcher(%v, %v): %v", include, exclude, err)
	}
	return m
}

func TestTableMatcherDefaultDeny(t *testing.T) {
	// Default deny: empty include = no table authorized (contract red line,
	// profile §1.1)
	m := mustMatcher(t, nil, nil)
	if m.Authorized("game", "items") {
		t.Fatal("empty include must deny all tables")
	}
	if m.Result("game", "items") != ResultNoMatch {
		t.Fatal("empty include Result should be NoMatch")
	}
}

func TestTableMatcherExactAndWildcard(t *testing.T) {
	m := mustMatcher(t, []string{"game.items", "game.*", "ledger.main"}, nil)

	if !m.Authorized("game", "items") {
		t.Fatal("exact include should authorize")
	}
	if !m.Authorized("game", "anything") {
		t.Fatal("db wildcard should authorize")
	}
	if !m.Authorized("ledger", "main") {
		t.Fatal("second exact include should authorize")
	}
	if m.Authorized("other", "tbl") {
		t.Fatal("unlisted db should be denied")
	}
	if m.Tables()[0] == "" {
		t.Fatal("Tables should echo include keys")
	}
}

// Tables echoes the include authorization set verbatim (publish validation /
// panel echo surface).
func TestTableMatcherTablesEchoesInclude(t *testing.T) {
	m := mustMatcher(t, []string{"game.items", "audit.*"}, nil)
	got := m.Tables()
	sort.Strings(got)
	if len(got) != 2 || got[0] != "audit.*" || got[1] != "game.items" {
		t.Fatalf("Tables = %v, want [audit.* game.items]", got)
	}
}

func TestTableMatcherExcludeWins(t *testing.T) {
	// Exclude wins: an explicit exclude beats a broad include (ops kill-switch)
	m := mustMatcher(t, []string{"game.*"}, []string{"game.secret"})
	if m.Authorized("game", "secret") {
		t.Fatal("exact exclude must win over db wildcard include")
	}
	if !m.Authorized("game", "items") {
		t.Fatal("non-excluded table should stay authorized")
	}

	// Db-level exclude beats every include (shut down the whole db)
	m2 := mustMatcher(t, []string{"game.items", "game.*"}, []string{"game.*"})
	if m2.Authorized("game", "items") {
		t.Fatal("db-level exclude must deny whole db")
	}
}

func TestTableMatcherBuildErrors(t *testing.T) {
	// Same entry in include/exclude = build-time error (conflict detected at
	// publish, profile §3)
	if _, err := NewTableMatcher([]string{"game.items"}, []string{"game.items"}); err == nil {
		t.Fatal("include/exclude conflict should be rejected at build time")
	}
	// Illegal table entries
	for _, bad := range [][]string{
		{"items"},
		{"game.items.extra"},
		{".items"},
		{"game."},
		{""},
	} {
		if _, err := NewTableMatcher(bad, nil); err == nil {
			t.Fatalf("include %v should be rejected", bad)
		}
	}
	if _, err := NewTableMatcher(nil, []string{"no-dot"}); err == nil {
		t.Fatal("bad exclude entry should be rejected")
	}
}

func TestMissingDependencies(t *testing.T) {
	m := mustMatcher(t, []string{"game.items", "game.*"}, nil)

	// Both reconciliation tables in scope = dependencies satisfied
	if got := m.MissingDependencies([]string{"game.items", "game.ledger"}); len(got) != 0 {
		t.Fatalf("dependencies should be satisfied, missing=%v", got)
	}
	// Unauthorized ledger table = named as missing (never drop business ledger
	// tables to save event volume)
	if got := m.MissingDependencies([]string{"game.items", "audit.flow"}); len(got) != 1 || got[0] != "audit.flow" {
		t.Fatalf("missing should name audit.flow, got %v", got)
	}
	// Malformed table shape counts as missing (conservative)
	if got := m.MissingDependencies([]string{"no-dot"}); len(got) != 1 {
		t.Fatalf("malformed dependency should be missing, got %v", got)
	}
	// nil matcher = everything missing (without authorization info, never
	// claim dependencies are satisfied)
	var nilMatcher *TableMatcher
	if got := nilMatcher.MissingDependencies([]string{"game.items"}); len(got) != 1 {
		t.Fatalf("nil matcher should report all missing, got %v", got)
	}
}

func TestResultString(t *testing.T) {
	cases := map[Result]string{
		ResultMatch:       "match",
		ResultNoMatch:     "no_match",
		ResultError:       "error",
		ResultUnsupported: "unsupported",
		Result(99):        "unknown",
	}
	for r, want := range cases {
		if r.String() != want {
			t.Fatalf("Result(%d).String = %q, want %q", r, r.String(), want)
		}
	}
}
