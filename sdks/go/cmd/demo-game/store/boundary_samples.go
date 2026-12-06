package store

import (
	"time"
	_ "time/tzdata" // hermetic zone rules: demo containers may lack /usr/share/zoneinfo
)

// Boundary visit samples (DGR-010): a deterministic, anchor-derived event
// sample set with deliberate month / year / DST-boundary timestamps, so the
// DATA-005 retention definition (cohort day = business day in a Spec.Location) can
// be validated for split-no-loss-no-duplication across month boundaries,
// business timezones (UTC+8 / UTC-5) and DST transition days.
//
// The samples are independent of the seeded dataset on purpose: buildSeed's
// structure is drift-locked (row counts and fixture IDs that executor
// scenarios depend on), while these rows are a pull-on-demand sandbox dataset -
// the platform half of DATA-005 maps them onto its replay feed, the demo
// never imports internal packages (dogfood red line).
//
// Timestamps are RFC3339 strings carrying the zone offset that was in force
// at that instant in the row's business timezone, so consumers can bucket by
// local wall clock without re-deriving offsets.

// VisitSample is one boundary-straddling activity observation (retention
// Visit shape plus demo-side metadata).
type VisitSample struct {
	// ID is the stable fixture id ("bvs-NNN") — no-loss/no-duplication
	// assertions key on it.
	ID string
	// UserID is the retention user identity (a small 3-user cohort).
	UserID string
	// At is the event instant, RFC3339 with the business-timezone offset.
	At string
	// Timezone is the IANA business timezone the row was rendered in.
	Timezone string
	// Label names the boundary class the row exercises.
	Label string
}

// boundaryLocation resolves one of the boundary business timezones. The
// embedded tzdata database makes failure unreachable for the IANA names used
// here; UTC keeps the builder total.
func boundaryLocation(tz string) *time.Location {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}
	return loc
}

// usDSTTransition returns the true transition instant (2:00 local on the
// rule day) for the US DST rule (2007+): spring = second Sunday of March,
// fall = first Sunday of November. time.Date alone cannot do this — the
// fall-back 2:00 wall time exists twice and Go resolves it to the
// post-transition offset, an hour late. Instead: pin the rule day (via noon
// UTC weekday stepping), read the zone offset at noon local (unambiguous,
// post-transition), then reconstruct 2:00 with the offset that was actually
// in force at the transition (daylight for fall, standard for spring).
func usDSTTransition(year int, month time.Month, loc *time.Location) time.Time {
	day := time.Date(year, month, 1, 12, 0, 0, 0, time.UTC)
	for day.Weekday() != time.Sunday {
		day = day.AddDate(0, 0, 1)
	}
	if month == time.March {
		day = day.AddDate(0, 0, 7) // second Sunday
	}
	noon := time.Date(year, month, day.Day(), 12, 0, 0, 0, loc)
	_, off := noon.Zone()
	if month == time.November {
		off += 3600 // fall-back 2:00 still runs on daylight time
	} else {
		off -= 3600 // spring-forward 2:00 still runs on standard time
	}
	return time.Date(year, month, day.Day(), 2, 0, 0, 0, time.FixedZone("transition", off))
}

// BoundaryVisitSamples builds the fixed boundary sample set for an anchor.
//
// Month-boundary and cross-year rows are anchor-relative (offsets around the
// anchor and around anchor+60d); DST rows follow the US transition rule for
// the anchor's calendar year, so they straddle a real transition for any
// anchor in 2007+. Same anchor → byte-identical output (the DATA-008
// golden-numbers discipline).
func BoundaryVisitSamples(anchorMS int64) []VisitSample {
	shanghai := boundaryLocation("Asia/Shanghai")
	newYork := boundaryLocation("America/New_York")
	la := boundaryLocation("America/Los_Angeles")
	anchor := time.UnixMilli(anchorMS).UTC()

	type at struct {
		instant time.Time
		tz      *time.Location
		label   string
	}
	// month boundary around the anchor (anchor-relative offsets): the same
	// instant is a different local month/day in UTC+8 vs UTC-5.
	// Month boundary around the anchor (anchor-relative offsets): with the
	// default Nov 1 anchor, anchor-8h lands on Oct 31 16:00 UTC — which is
	// already Nov 1 00:00 wall clock in UTC+8, while UTC-5 still sits in
	// October.
	rows := []at{
		{anchor.Add(-9 * time.Hour), shanghai, "month-boundary"},
		{anchor.Add(-8 * time.Hour), shanghai, "month-boundary"},
		{anchor, newYork, "month-boundary"},               // anchor midnight UTC = Oct 31 20:00 in UTC-5 (EDT)
		{anchor.Add(4 * time.Hour), la, "month-boundary"}, // still Oct 31 on the US west coast
	}

	// DST fall-back day (first Sunday of November): wall clock 1:00-1:59
	// happens twice. Both zones transition at 2:00 local.
	fallNY := usDSTTransition(anchor.Year(), time.November, newYork)
	fallLA := usDSTTransition(anchor.Year(), time.November, la)
	for _, d := range []struct {
		t time.Time
		z *time.Location
	}{
		{fallNY.Add(-time.Minute), newYork},
		{fallNY, newYork},
		{fallNY.Add(30 * time.Minute), newYork},
		{fallLA.Add(-time.Minute), la},
		{fallLA, la},
		{fallLA.Add(30 * time.Minute), la},
	} {
		rows = append(rows, at{d.t, d.z, "dst-fall-back"})
	}

	// cross-year around anchor+60d (Dec 31 when the anchor is Nov 1): the
	// same instant flips to the next year in UTC+8 while UTC-5 still sits in
	// the old year, and vice versa.
	dec31 := anchor.AddDate(0, 0, 60)
	rows = append(rows,
		at{dec31.Add(16 * time.Hour), shanghai, "cross-year"},
		at{dec31.Add(24 * time.Hour), newYork, "cross-year"}, // Jan 1 00:00Z = Dec 31 19:00 in UTC-5
		at{dec31.Add(29 * time.Hour), newYork, "cross-year"}, // Jan 1 00:00 in UTC-5
	)

	// DST spring-forward day (second Sunday of March): the 2:00-2:59 wall
	// hour does not exist. Rule-based on the anchor year.
	springNY := usDSTTransition(anchor.Year(), time.March, newYork)
	springLA := usDSTTransition(anchor.Year(), time.March, la)
	for _, d := range []struct {
		t time.Time
		z *time.Location
	}{
		{springNY.Add(-time.Minute), newYork},
		{springNY, newYork},
		{springLA.Add(-time.Minute), la},
		{springLA, la},
	} {
		rows = append(rows, at{d.t, d.z, "dst-spring-forward"})
	}

	out := make([]VisitSample, 0, len(rows))
	for i, r := range rows {
		out = append(out, VisitSample{
			ID:       "bvs-" + padLeft(intStr(i+1), 3, '0'),
			UserID:   "boundary-user-" + intStr(1+i%3),
			At:       r.instant.In(r.tz).Format(time.RFC3339),
			Timezone: r.tz.String(),
			Label:    r.label,
		})
	}
	return out
}

// BoundaryVisitSampleCount is the golden row count of the boundary sample
// set (validated by the store tests; referenced by consumers that size their
// buffers).
func BoundaryVisitSampleCount() int { return len(BoundaryVisitSamples(DefaultSeedAnchor.UnixMilli())) }
