package sdkversion

import "testing"

func TestCompare(t *testing.T) {
	cases := []struct {
		name           string
		current, high  string
		want           Verdict
		wantHigherThan string // Higher(current, high) expectation when set
	}{
		// At or above the high watermark: allow
		{"equal", "0.1.4", "0.1.4", VerdictAllow, ""},
		{"same major minor equal diff patch", "0.1.5", "0.1.4", VerdictAllow, "yes"},
		{"higher minor", "0.2.0", "0.1.9", VerdictAllow, "yes"},
		{"higher major", "1.0.0", "0.9.9", VerdictAllow, "yes"},
		{"two segment equal", "0.1", "0.1.0", VerdictAllow, ""},

		// Below but within the tolerated gap (same major, 1 minor behind):
		// allow with warning
		{"behind one minor", "0.1.4", "0.2.0", VerdictAllowWithWarning, "no"},
		{"behind one minor patch lower", "0.2.1", "0.3.9", VerdictAllowWithWarning, "no"},

		// 2 minors behind: reject
		{"behind two minors", "0.1.4", "0.3.0", VerdictReject, "no"},
		{"behind two minors same patch", "0.1.0", "0.3.0", VerdictReject, "no"},
		{"behind many minors", "0.1.0", "0.9.0", VerdictReject, "no"},

		// 1 major behind: reject (even with a 0 minor gap)
		{"behind one major", "0.9.9", "1.0.0", VerdictReject, "no"},
		{"behind one major same minor", "0.3.0", "1.3.0", VerdictReject, "no"},
		{"behind two majors", "0.1.0", "2.0.0", VerdictReject, "no"},

		// Parse failures: always allow, never treated as the high watermark
		{"current unknown", "unknown", "0.3.0", VerdictAllow, "no"},
		{"current empty", "", "0.3.0", VerdictAllow, "no"},
		{"high unknown", "0.1.0", "unknown", VerdictAllow, "no"},
		{"high empty", "0.1.0", "", VerdictAllow, "no"},
		{"both unknown", "unknown", "unknown", VerdictAllow, "no"},
		{"current garbage", "v0.1.0", "0.3.0", VerdictAllow, "no"},
		{"current negative", "-1.2", "0.3.0", VerdictAllow, "no"},

		// pre-release/build suffixes are evaluated by their numeric prefix
		{"prerelease current", "0.3.0-rc1", "0.3.0", VerdictAllow, ""},
		{"prerelease high", "0.1.0", "0.3.0-rc1", VerdictReject, "no"},

		// single-segment versions
		{"single segment equal", "1", "1.0", VerdictAllow, ""},
		{"single segment behind", "0", "1.0", VerdictReject, "no"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Compare(tc.current, tc.high); got != tc.want {
				t.Errorf("Compare(%q, %q) = %v, want %v", tc.current, tc.high, got, tc.want)
			}
			if tc.wantHigherThan != "" {
				want := tc.wantHigherThan == "yes"
				if got := Higher(tc.current, tc.high); got != want {
					t.Errorf("Higher(%q, %q) = %v, want %v", tc.current, tc.high, got, want)
				}
			}
		})
	}
}

func TestHigherUnparseableNeverWins(t *testing.T) {
	if Higher("unknown", "0.1.0") {
		t.Error("unknown version must never compare higher")
	}
	if Higher("9.9.9", "unknown") {
		t.Error("comparison against unknown must never report higher")
	}
}

func TestParseable(t *testing.T) {
	for _, s := range []string{"0.1.4", "1.2", "3", "0.3.0-rc1"} {
		if !Parseable(s) {
			t.Errorf("Parseable(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "unknown", "v1.2", "1.2.3.4", "1..2", "1.2.x"} {
		if Parseable(s) {
			t.Errorf("Parseable(%q) = true, want false", s)
		}
	}
}

func TestBelow(t *testing.T) {
	for _, tc := range []struct {
		current, minimum string
		want             bool
	}{
		{"0.1.0", "0.2.0", true},
		{"0.1.9", "0.1.10", true},
		{"0.9.9", "1.0.0", true},
		{"0.2.0", "0.2.0", false},
		{"0.2.1", "0.2.0", false},
		{"1.0.0", "0.9.9", false},
		{"0.2", "0.2.0", false},
		{"0.1.0-rc1", "0.2.0", true},
	} {
		if got := Below(tc.current, tc.minimum); got != tc.want {
			t.Errorf("Below(%q, %q) = %v, want %v", tc.current, tc.minimum, got, tc.want)
		}
	}
}

func TestBelowUnparseableNeverTrips(t *testing.T) {
	if Below("unknown", "0.2.0") {
		t.Error("unparseable current must never trip the configured minimum")
	}
	if Below("0.1.0", "abc") {
		t.Error("unparseable configured minimum must never trip")
	}
	if Below("", "0.2.0") {
		t.Error("empty current must never trip the configured minimum")
	}
}
