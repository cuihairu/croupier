package retention

import (
	"reflect"
	"testing"
	"time"
)

// Fixed-sample cohort fixtures. All expectations are hand-checked against the
// DATA-001 draft semantics (first-active cohort day, D1/D7/D30 windows, T+3
// maturity slack, business-day presence dedup).

// baseCohortSample: u1..u5 first active 2026-12-01; u1 returns D1+D7, u2/u3
// return D1 only, u4/u5 never return; u1's day-1 visits repeat (dedup probe).
func baseCohortSample() Sample {
	day := func(d int, h int) time.Time {
		return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC)
	}
	visits := []Visit{}
	for _, h := range []int{8, 12, 20} {
		visits = append(visits, Visit{UserID: "u1", At: day(1, h)})
	}
	visits = append(visits,
		Visit{UserID: "u2", At: day(1, 12)},
		Visit{UserID: "u3", At: day(1, 12)},
		Visit{UserID: "u4", At: day(1, 12)},
		Visit{UserID: "u5", At: day(1, 12)},
		// D1 (2026-12-02): u1, u2, u3 return.
		Visit{UserID: "u1", At: day(2, 10)},
		Visit{UserID: "u2", At: day(2, 10)},
		Visit{UserID: "u3", At: day(2, 10)},
		// D7 (2026-12-08): only u1 returns.
		Visit{UserID: "u1", At: day(8, 10)},
	)
	return Sample{
		Visits:      visits,
		CoveredFrom: day(1, 0),
		CoveredTo:   time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC),
	}
}

func findRow(t *testing.T, rows []Row, cohortDay string, window int) Row {
	t.Helper()
	for _, r := range rows {
		if r.CohortDay == cohortDay && r.Window == window {
			return r
		}
	}
	t.Fatalf("no row for cohort %s D%d; got %v", cohortDay, window, rows)
	return Row{}
}

func TestComputeFixedSampleHandChecked(t *testing.T) {
	now := time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)
	rows := Compute(baseCohortSample(), DefaultSpec(), now)

	if len(rows) != 3 {
		t.Fatalf("len(rows) = %d, want 3 (single cohort day x 3 windows)", len(rows))
	}
	d1 := findRow(t, rows, "2026-12-01", 1)
	if d1.Users != 5 || d1.Retained != 3 || d1.State != StateComputed {
		t.Fatalf("D1 = %s, want users=5 retained=3 computed", d1)
	}
	if d1.Rate != 0.6 {
		t.Fatalf("D1 rate = %v, want 0.6", d1.Rate)
	}
	d7 := findRow(t, rows, "2026-12-01", 7)
	if d7.Users != 5 || d7.Retained != 1 || d7.Rate != 0.2 || d7.State != StateComputed {
		t.Fatalf("D7 = %s, want users=5 retained=1 rate=0.2 computed", d7)
	}
	d30 := findRow(t, rows, "2026-12-01", 30)
	// u4/u5 never return: a genuine computed zero, not missing data.
	if d30.Users != 5 || d30.Retained != 0 || d30.Rate != 0 || d30.State != StateComputed {
		t.Fatalf("D30 = %s, want users=5 retained=0 rate=0 computed", d30)
	}
}

func TestComputeMaturityBoundary(t *testing.T) {
	sample := baseCohortSample()

	// now before cohort+window+slack: immature, and the row must not be
	// readable as a zero rate.
	rows := Compute(sample, DefaultSpec(), time.Date(2026, 12, 4, 23, 0, 0, 0, time.UTC))
	for _, w := range []int{1, 7, 30} {
		r := findRow(t, rows, "2026-12-01", w)
		if r.State != StateImmature || r.Rate != 0 || r.Retained != 0 {
			t.Fatalf("D%d at T+2 = %s, want immature with no rate", w, r)
		}
		if r.Users != 5 {
			t.Fatalf("D%d immature Users = %d, want 5 (denominator still known)", w, r.Users)
		}
	}

	// exactly cohort+window+slack days later: mature (T+3 boundary is
	// inclusive), D1 becomes computed with the hand-checked rate.
	rows = Compute(sample, DefaultSpec(), time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC))
	d1 := findRow(t, rows, "2026-12-01", 1)
	if d1.State != StateComputed || d1.Rate != 0.6 {
		t.Fatalf("D1 at T+3 = %s, want computed 0.6", d1)
	}
	d7 := findRow(t, rows, "2026-12-01", 7)
	if d7.State != StateImmature {
		t.Fatalf("D7 at T+3 = %s, want still immature", d7)
	}
}

func TestComputeCoverageCutoffIsUnavailable(t *testing.T) {
	sample := baseCohortSample()
	sample.CoveredTo = time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	now := time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC)

	rows := Compute(sample, DefaultSpec(), now)
	d1 := findRow(t, rows, "2026-12-01", 1)
	if d1.State != StateComputed || d1.Rate != 0.6 {
		t.Fatalf("D1 = %s, want computed 0.6 (obs day inside coverage)", d1)
	}
	for _, w := range []int{7, 30} {
		r := findRow(t, rows, "2026-12-01", w)
		if r.State != StateUnavailable {
			t.Fatalf("D%d = %s, want unavailable (obs day beyond CoveredTo)", w, r)
		}
	}
}

func TestComputeCoverageStartCutoff(t *testing.T) {
	sample := baseCohortSample()
	// Coverage starts after the D1 observation day: that window's data is
	// missing, not zero.
	sample.CoveredFrom = time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	now := time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC)

	rows := Compute(sample, DefaultSpec(), now)
	d1 := findRow(t, rows, "2026-12-01", 1)
	if d1.State != StateUnavailable {
		t.Fatalf("D1 = %s, want unavailable (obs day before CoveredFrom)", d1)
	}
}

func TestComputeBusinessDayTimezone(t *testing.T) {
	cst := time.FixedZone("UTC+8", 8*3600)
	// Both timestamps fall on 2026-12-01 in UTC+8 but straddle midnight UTC.
	visits := []Visit{
		{UserID: "u1", At: time.Date(2026, 11, 30, 20, 0, 0, 0, time.UTC)},
		{UserID: "u1", At: time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC)},
		// UTC 2026-12-01 18:00 = UTC+8 2026-12-02 02:00: a D1 return in CST
		// days, not in UTC days.
		{UserID: "u1", At: time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)},
	}
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	covered := Sample{Visits: visits, CoveredFrom: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), CoveredTo: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)}

	rows := Compute(covered, Spec{Location: cst}, now)
	d1 := findRow(t, rows, "2026-12-01", 1)
	if d1.CohortDay != "2026-12-01" || d1.Users != 1 || d1.Retained != 1 || d1.Rate != 1 {
		t.Fatalf("CST D1 = %s, want cohort 2026-12-01 users=1 retained=1 (2026-12-02 CST return)", d1)
	}

	rowsUTC := Compute(covered, Spec{Location: time.UTC}, now)
	d1UTC := findRow(t, rowsUTC, "2026-11-30", 1)
	if d1UTC.CohortDay != "2026-11-30" || d1UTC.Users != 1 || d1UTC.Retained != 1 {
		t.Fatalf("UTC D1 = %s, want cohort 2026-11-30 users=1 retained=1 (12-01 UTC return)", d1UTC)
	}
}

func TestComputeZeroSpecUsesDefaults(t *testing.T) {
	now := time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC)
	got := Compute(baseCohortSample(), Spec{}, now)
	want := Compute(baseCohortSample(), DefaultSpec(), now)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("zero Spec != DefaultSpec: got %v, want %v", got, want)
	}
}

func TestComputeRowOrdering(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 12, d, 12, 0, 0, 0, time.UTC) }
	sample := Sample{
		Visits: []Visit{
			{UserID: "b", At: day(3)},
			{UserID: "a", At: day(2)},
		},
		CoveredFrom: day(2),
		CoveredTo:   time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC),
	}
	rows := Compute(sample, DefaultSpec(), time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC))
	wantOrder := []struct {
		cohort string
		w      int
	}{
		{"2026-12-02", 1}, {"2026-12-02", 7}, {"2026-12-02", 30},
		{"2026-12-03", 1}, {"2026-12-03", 7}, {"2026-12-03", 30},
	}
	if len(rows) != len(wantOrder) {
		t.Fatalf("len(rows) = %d, want %d", len(rows), len(wantOrder))
	}
	for i, w := range wantOrder {
		if rows[i].CohortDay != w.cohort || rows[i].Window != w.w {
			t.Fatalf("rows[%d] = %s, want %s D%d", i, rows[i], w.cohort, w.w)
		}
	}
}

func TestComputeEmptySample(t *testing.T) {
	rows := Compute(Sample{}, DefaultSpec(), time.Now())
	if len(rows) != 0 {
		t.Fatalf("empty sample produced %d rows, want 0", len(rows))
	}
}

func TestComputedRatesSingleCohortDay(t *testing.T) {
	now := time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC)
	rates := ComputedRates(Compute(baseCohortSample(), DefaultSpec(), now))
	want := []float64{0.6, 0.2, 0}
	if !reflect.DeepEqual(rates, want) {
		t.Fatalf("ComputedRates = %v, want %v", rates, want)
	}
}
