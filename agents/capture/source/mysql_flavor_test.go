package source

import (
	"testing"

	"github.com/go-mysql-org/go-mysql/mysql"
)

// Flavor normalization (todo 4307): empty falls back to mysql; the two known
// values pass through as-is; unknown values are rejected — the failure mode
// of a flavor mismatch is GTID chaos after connecting, so it must surface in
// the pre-Open check.
func TestNormalizeFlavor(t *testing.T) {
	tests := []struct {
		in     string
		want   string
		wantEr bool
	}{
		{in: "", want: "mysql"},
		{in: "mysql", want: "mysql"},
		{in: "mariadb", want: "mariadb"},
		{in: "mysql2", wantEr: true},
		{in: "MySQL", wantEr: true}, // case-sensitive: no lenient normalization on the config surface
	}
	for _, tt := range tests {
		got, err := MySQLConfig{Flavor: tt.in}.normalizeFlavor()
		if tt.wantEr {
			if err == nil {
				t.Fatalf("normalizeFlavor(%q) = %q, want error", tt.in, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("normalizeFlavor(%q): %v", tt.in, err)
		}
		if got != tt.want {
			t.Fatalf("normalizeFlavor(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// Position parsing dispatches by flavor: mysql = UUID sets, mariadb =
// domain-server-seq; neither is interchangeable with the other.
func TestParseGTIDSetPerFlavor(t *testing.T) {
	if _, err := mysql.ParseGTIDSet("mariadb", "0-1-5"); err != nil {
		t.Fatalf("mariadb parse: %v", err)
	}
	if _, err := mysql.ParseGTIDSet("mysql", "3E11FA47-71CA-11E1-9E33-C80AA9429562:1-5"); err != nil {
		t.Fatalf("mysql parse: %v", err)
	}
	// Cross-format must error (surfaces early when the bookmark flavor
	// differs from the source flavor).
	if _, err := mysql.ParseGTIDSet("mariadb", "3E11FA47-71CA-11E1-9E33-C80AA9429562:1-5"); err == nil {
		t.Fatal("mysql-format set accepted by mariadb flavor, want error")
	}
	if _, err := mysql.ParseGTIDSet("mysql", "0-1-5"); err == nil {
		t.Fatal("mariadb-format set accepted by mysql flavor, want error")
	}
}
