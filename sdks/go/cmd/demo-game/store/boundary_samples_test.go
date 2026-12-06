package store_test

import (
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/store"
)

// DGR-010: the boundary sample dataset for the DATA-005 retention definition.
// The demo only produces the rows (dogfood red line: no internal imports);
// these tests prove the dataset itself is boundary-clean — month/year splits
// land where the business timezones dictate, DST days keep every row in
// exactly one bucket, and collapsing the set into per-zone business days
// neither loses nor duplicates a row.

func parseSampleAt(t *testing.T, s store.VisitSample) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s.At)
	if err != nil {
		t.Fatalf("sample %s: bad RFC3339 %q: %v", s.ID, s.At, err)
	}
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		t.Fatalf("sample %s: unknown zone %q: %v", s.ID, s.Timezone, err)
	}
	// The stored offset must agree with the named zone's offset at that
	// instant — otherwise consumers bucketing by zone get silently shifted
	// days.
	if want := at.In(loc).Format("-07:00"); !strings.HasSuffix(s.At, want) {
		t.Fatalf("sample %s: stored offset disagrees with %s: %q lacks suffix %s", s.ID, s.Timezone, s.At, want)
	}
	return at
}

// bucketByBusinessDay collapses samples into (dayKey → count) for one zone —
// the same collapse the retention definition does with Spec.Location.
func bucketByBusinessDay(t *testing.T, samples []store.VisitSample, tz string) map[string]int {
	t.Helper()
	loc, err := time.LoadLocation(tz)
	if err != nil {
		t.Fatalf("load %s: %v", tz, err)
	}
	buckets := map[string]int{}
	for _, s := range samples {
		at := parseSampleAt(t, s)
		buckets[at.In(loc).Format("2006-01-02")]++
	}
	return buckets
}

func TestBoundarySamplesDeterministicAndShaped(t *testing.T) {
	anchor := store.DefaultSeedAnchor.UnixMilli()
	first := store.BoundaryVisitSamples(anchor)
	second := store.BoundaryVisitSamples(anchor)
	if len(first) == 0 {
		t.Fatal("empty sample set")
	}
	if len(first) != len(second) {
		t.Fatalf("nondeterministic count: %d vs %d", len(first), len(second))
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("row %d differs across runs: %+v vs %+v", i, first[i], second[i])
		}
	}
	if got := store.BoundaryVisitSampleCount(); got != len(first) {
		t.Fatalf("BoundaryVisitSampleCount = %d, set has %d rows", got, len(first))
	}

	ids := map[string]bool{}
	zones := map[string]bool{}
	labels := map[string]bool{}
	for _, s := range first {
		if ids[s.ID] {
			t.Fatalf("duplicate sample id %s (duplication breaks no-dup)", s.ID)
		}
		ids[s.ID] = true
		if !strings.HasPrefix(s.ID, "bvs-") || s.UserID == "" || s.Label == "" {
			t.Fatalf("sample missing identity fields: %+v", s)
		}
		zones[s.Timezone] = true
		labels[s.Label] = true
		parseSampleAt(t, s) // every At must parse and carry the zone offset
	}
	for _, want := range []string{"Asia/Shanghai", "America/New_York", "America/Los_Angeles"} {
		if !zones[want] {
			t.Fatalf("zone %s missing from sample set: %v", want, zones)
		}
	}
	for _, want := range []string{"month-boundary", "cross-year", "dst-fall-back", "dst-spring-forward"} {
		if !labels[want] {
			t.Fatalf("boundary class %s missing: %v", want, labels)
		}
	}

	// A shifted anchor shifts the anchor-relative classes by the same delta
	// (month-boundary, cross-year), keeping ids and shape; the DST rows stay
	// pinned to their rule-day transition instants (same anchor year → same
	// rule day) — that is the parameterization contract.
	shiftedAnchor := store.DefaultSeedAnchor.Add(24 * time.Hour).UnixMilli()
	shifted := store.BoundaryVisitSamples(shiftedAnchor)
	if len(shifted) != len(first) {
		t.Fatalf("shifted anchor changed row count: %d vs %d", len(shifted), len(first))
	}
	for i := range first {
		if shifted[i].ID != first[i].ID || shifted[i].Timezone != first[i].Timezone || shifted[i].Label != first[i].Label {
			t.Fatalf("shifted anchor changed identity of row %d", i)
		}
		delta := parseSampleAt(t, shifted[i]).Sub(parseSampleAt(t, first[i]))
		if strings.HasPrefix(first[i].Label, "dst-") {
			if delta != 0 {
				t.Fatalf("rule-day row %s moved with the anchor: %v", first[i].ID, delta)
			}
			continue
		}
		if delta != 24*time.Hour {
			t.Fatalf("row %s not shifted by 24h: %s vs %s", first[i].ID, shifted[i].At, first[i].At)
		}
	}
}

// TestBoundarySamplesMonthAndYearSplits: the same UTC instant must land on
// the local calendar day each business zone dictates — UTC+8 flips month/year
// while UTC-5 still sits in the previous day/year.
func TestBoundarySamplesMonthAndYearSplits(t *testing.T) {
	samples := store.BoundaryVisitSamples(store.DefaultSeedAnchor.UnixMilli())
	shanghai := mustLocation(t, "Asia/Shanghai")
	newYork := mustLocation(t, "America/New_York")

	// anchor-8h (Oct 31 16:00Z with the Nov 1 anchor): UTC+8 is already in
	// November, UTC-5 is still in October.
	early := parseSampleAt(t, mustSampleRow(t, samples, "month-boundary", "Asia/Shanghai", 1))
	if got := early.In(shanghai).Format("2006-01-02"); got != "2026-11-01" {
		t.Fatalf("anchor-8h in UTC+8 = %s, want 2026-11-01", got)
	}
	if got := early.In(newYork).Format("2006-01-02"); got != "2026-10-31" {
		t.Fatalf("anchor-8h in UTC-5 = %s, want 2026-10-31", got)
	}

	// Cross-year: anchor+60d+16h = Dec 31 16:00Z — Jan 1 in UTC+8, Dec 31 in
	// UTC-5; anchor+61d = Jan 1 00:00Z — Dec 31 evening in UTC-5.
	c1 := parseSampleAt(t, mustSampleRow(t, samples, "cross-year", "Asia/Shanghai", 0))
	if got := c1.In(shanghai).Format("2006-01-02"); got != "2027-01-01" {
		t.Fatalf("cross-year +16h in UTC+8 = %s, want 2027-01-01", got)
	}
	if got := c1.In(newYork).Format("2006-01-02"); got != "2026-12-31" {
		t.Fatalf("cross-year +16h in UTC-5 = %s, want 2026-12-31", got)
	}
	c2 := parseSampleAt(t, mustSampleRow(t, samples, "cross-year", "America/New_York", 0))
	if got := c2.In(newYork).Format("2006-01-02"); got != "2026-12-31" {
		t.Fatalf("cross-year +24h in UTC-5 = %s, want 2026-12-31", got)
	}
	if got := c2.UTC().Format("2006-01-02"); got != "2027-01-01" {
		t.Fatalf("cross-year +24h in UTC = %s, want 2027-01-01", got)
	}
	c3 := parseSampleAt(t, mustSampleRow(t, samples, "cross-year", "America/New_York", 1))
	if got := c3.In(newYork).Format("2006-01-02 15:04"); got != "2027-01-01 00:00" {
		t.Fatalf("cross-year +29h in UTC-5 = %s, want 2027-01-01 00:00", got)
	}
}

// TestBoundarySamplesDSTTransitions: the fall-back day renders the repeated
// wall hour with both offsets; the spring-forward day jumps 1:59→3:00 and no
// 2:xx wall time exists.
func TestBoundarySamplesDSTTransitions(t *testing.T) {
	samples := store.BoundaryVisitSamples(store.DefaultSeedAnchor.UnixMilli())

	f0 := parseSampleAt(t, mustSampleRow(t, samples, "dst-fall-back", "America/New_York", 0))
	f1 := parseSampleAt(t, mustSampleRow(t, samples, "dst-fall-back", "America/New_York", 1))
	f2 := parseSampleAt(t, mustSampleRow(t, samples, "dst-fall-back", "America/New_York", 2))
	if got := f0.Format("15:04-07:00"); got != "01:59-04:00" {
		t.Fatalf("fall-back NY pre = %s, want 01:59-04:00", got)
	}
	if got := f1.Format("15:04-07:00"); got != "01:00-05:00" {
		t.Fatalf("fall-back NY post = %s, want 01:00-05:00", got)
	}
	if got := f2.Format("15:04-07:00"); got != "01:30-05:00" {
		t.Fatalf("fall-back NY repeat = %s, want 01:30-05:00", got)
	}
	// Adjacent in absolute time (1 min / 30 min apart) yet the wall hour
	// repeats - the ambiguity the definition must collapse into ONE business day.
	if f1.Sub(f0) != time.Minute || f2.Sub(f1) != 30*time.Minute {
		t.Fatalf("fall-back NY rows not adjacent: %v / %v", f1.Sub(f0), f2.Sub(f1))
	}
	for _, at := range []time.Time{f0, f1, f2} {
		if got := at.Format("2006-01-02"); got != "2026-11-01" {
			t.Fatalf("fall-back NY row on wrong local day: %s", got)
		}
	}

	l0 := parseSampleAt(t, mustSampleRow(t, samples, "dst-fall-back", "America/Los_Angeles", 0))
	l1 := parseSampleAt(t, mustSampleRow(t, samples, "dst-fall-back", "America/Los_Angeles", 1))
	if got := l0.Format("15:04-07:00"); got != "01:59-07:00" {
		t.Fatalf("fall-back LA pre = %s, want 01:59-07:00", got)
	}
	if got := l1.Format("15:04-07:00"); got != "01:00-08:00" {
		t.Fatalf("fall-back LA post = %s, want 01:00-08:00", got)
	}

	s0 := parseSampleAt(t, mustSampleRow(t, samples, "dst-spring-forward", "America/New_York", 0))
	s1 := parseSampleAt(t, mustSampleRow(t, samples, "dst-spring-forward", "America/New_York", 1))
	if got := s0.Format("15:04-07:00"); got != "01:59-05:00" {
		t.Fatalf("spring-forward NY pre = %s, want 01:59-05:00", got)
	}
	if got := s1.Format("15:04-07:00"); got != "03:00-04:00" {
		t.Fatalf("spring-forward NY post = %s, want 03:00-04:00", got)
	}
	// One absolute minute apart, wall clock jumps a full hour — the
	// nonexistent 2:00-2:59 span the definition must not fabricate rows for.
	if s1.Sub(s0) != time.Minute {
		t.Fatalf("spring-forward NY rows not adjacent: %v", s1.Sub(s0))
	}
	lSprint := parseSampleAt(t, mustSampleRow(t, samples, "dst-spring-forward", "America/Los_Angeles", 1))
	if got := lSprint.Format("15:04-07:00"); got != "03:00-07:00" {
		t.Fatalf("spring-forward LA post = %s, want 03:00-07:00", got)
	}
}

// TestBoundarySamplesBucketNoLossNoDuplication: collapsing the whole set into
// per-zone business-day buckets - the retention definition day-key step - must
// preserve the exact total per zone and split the boundary days exactly as
// the zones dictate.
//
// Golden bucket layout with the default Nov 1 2026 anchor (17 instants,
// derived by hand; "wall" = local wall clock in that zone; spring rows
// follow the anchor-year rule day 2026-03-08):
//
//	instant (UTC)             UTC+8 wall     NY wall       LA wall
//	10-31 15:00Z (a-9h)       10-31 23:00    10-31 11:00   10-31 08:00
//	10-31 16:00Z (a-8h)       11-01 00:00 ←month flip
//	11-01 00:00Z (anchor)     11-01 08:00    10-31 20:00   10-31 17:00
//	11-01 04:00Z (a+4h)       11-01 12:00    11-01 00:00   10-31 21:00
//	11-01 05:59Z (NY fall-1m) 11-01 13:59    11-01 01:59d  10-31 22:59
//	11-01 06:00Z (NY fall)    11-01 14:00    11-01 01:00d  10-31 23:00
//	11-01 06:30Z (NY fall+30) 11-01 14:30    11-01 01:30d  10-31 23:30
//	11-01 08:59Z (LA fall-1m) 11-01 16:59    11-01 04:59   11-01 01:59d
//	11-01 09:00Z (LA fall)    11-01 17:00    11-01 05:00   11-01 01:00d
//	11-01 09:30Z (LA fall+30) 11-01 17:30    11-01 05:30   11-01 01:30d
//	12-31 16:00Z (year +16h)  01-01 00:00 ←year flip
//	01-01 00:00Z (year +24h)  01-01 08:00    12-31 19:00   12-31 16:00
//	01-01 05:00Z (year +29h)  01-01 13:00    01-01 00:00   12-31 21:00
//	03-08 06:59Z (NY spr-1m)  03-08 14:59    03-08 01:59   03-07 22:59
//	03-08 07:00Z (NY spr)     03-08 15:00    03-08 03:00   03-07 23:00 ←LA not yet sprung
//	03-08 09:59Z (LA spr-1m)  03-08 17:59    03-08 05:59   03-08 01:59d
//	03-08 10:00Z (LA spr)     03-08 18:00    03-08 06:00   03-08 03:00
//
// (d marks the DST-ambiguous repeated wall hour.)
func TestBoundarySamplesBucketNoLossNoDuplication(t *testing.T) {
	samples := store.BoundaryVisitSamples(store.DefaultSeedAnchor.UnixMilli())
	total := len(samples)
	if total != 17 {
		t.Fatalf("golden sample count drifted: %d rows, want 17", total)
	}

	for _, tz := range []string{"UTC", "Asia/Shanghai", "America/New_York", "America/Los_Angeles"} {
		buckets := bucketByBusinessDay(t, samples, tz)
		sum := 0
		for _, n := range buckets {
			sum += n
		}
		if sum != total {
			t.Fatalf("%s: bucketed %d rows, want %d (loss or duplication)", tz, sum, total)
		}
	}

	// Exact per-day splits (from the table above): the same instant lands in
	// a different month/year bucket per zone, and the DST days keep their
	// repeated-hour rows inside one bucket.
	assertBuckets(t, "UTC", bucketByBusinessDay(t, samples, "UTC"), map[string]int{
		"2026-10-31": 2, // a-9h, a-8h
		"2026-11-01": 8, // anchor, a+4h, NY fall trio, LA fall trio
		"2026-12-31": 1, // year +16h
		"2027-01-01": 2, // year +24h/+29h
		"2026-03-08": 4, // all spring instants
	})
	assertBuckets(t, "Asia/Shanghai", bucketByBusinessDay(t, samples, "Asia/Shanghai"), map[string]int{
		"2026-10-31": 1, // only a-9h: UTC+8 flips to November at 16:00Z
		"2026-11-01": 9, // a-8h (local midnight flip) + anchor + a+4h + all six fall instants
		"2027-01-01": 3, // all cross-year instants flip at 16:00Z
		"2026-03-08": 4, // all spring instants
	})
	assertBuckets(t, "America/New_York", bucketByBusinessDay(t, samples, "America/New_York"), map[string]int{
		"2026-10-31": 3, // a-9h, a-8h, anchor (20:00 EDT)
		"2026-11-01": 7, // a+4h + NY fall trio (repeated hour) + LA fall trio
		"2026-12-31": 2, // year +16h/+24h
		"2027-01-01": 1, // year +29h (local midnight)
		"2026-03-08": 4, // all spring instants
	})
	assertBuckets(t, "America/Los_Angeles", bucketByBusinessDay(t, samples, "America/Los_Angeles"), map[string]int{
		"2026-10-31": 7, // a-9h/-8h/anchor/+4h + NY fall trio (still Oct 31 Pacific)
		"2026-11-01": 3, // LA fall trio — offset flip stays in one bucket
		"2026-12-31": 3, // all cross-year instants
		"2026-03-07": 2, // NY spring pre+post instants — LA has not sprung yet (07:00Z < 10:00Z)
		"2026-03-08": 2, // LA spring pair
	})
}

func assertBuckets(t *testing.T, tz string, got, want map[string]int) {
	t.Helper()
	for day, wantN := range want {
		if got[day] != wantN {
			t.Fatalf("%s bucket %s = %d, want %d (full: %v)", tz, day, got[day], wantN, got)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("%s has unexpected buckets: %v (want %v)", tz, got, want)
	}
}

func mustLocation(t *testing.T, tz string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(tz)
	if err != nil {
		t.Fatalf("load %s: %v", tz, err)
	}
	return loc
}

func mustSampleRow(t *testing.T, samples []store.VisitSample, label, tz string, index int) store.VisitSample {
	t.Helper()
	n := -1
	for _, s := range samples {
		if s.Label == label && s.Timezone == tz {
			n++
			if n == index {
				return s
			}
		}
	}
	t.Fatalf("no sample %s/%s@%d", label, tz, index)
	return store.VisitSample{}
}
