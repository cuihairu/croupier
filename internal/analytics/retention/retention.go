// Package retention implements the cohort retention computation and backfill
// mechanism (DATA-005) driven by fixed samples: a replay of activity visits
// collapsed to first-active business days plus a daily presence feed.
//
// Semantics follow the DATA-001 review draft
// (docs/design/builtin-metrics-definitions-review.md): cohort = first-active
// day, business day = calendar day in Spec.Location (UTC default), observation
// windows D1/D7/D30, and a maturity slack after a window ends before it is
// computed (draft D6: T+3). The draft is NOT user-approved — every
// draft-derived constant lives in Spec so callers can override it without
// touching this package when the definition is signed.
//
// Missing data never masquerades as zero: every row carries an explicit State
// (computed / immature / unavailable) and only computed rows carry a rate.
// A window is immature until cohort+window+MaturitySlack has passed; a mature
// window whose observation day falls outside the feed's coverage bound is
// unavailable; a mature window inside the coverage bound with zero returning
// users is a genuine computed zero.
//
// This package is mechanism-only. Production wiring (event mapping from the
// ingest pipeline, a scheduled backfill task) belongs to DATA-002 and the
// the approved half of DATA-005; nothing here is called from live paths.
package retention

import (
	"fmt"
	"sort"
	"time"
)

// Default windows and maturity slack mirror the DATA-001 review draft. They
// are defaults, not decisions — override via Spec.
const (
	DefaultMaturitySlack = 3
)

// DefaultSpec returns the draft-aligned specification: D1/D7/D30 windows,
// T+3 maturity slack, UTC business days.
func DefaultSpec() Spec {
	return Spec{
		Windows:       []int{1, 7, 30},
		MaturitySlack: DefaultMaturitySlack,
		Location:      time.UTC,
	}
}

// Spec parameterizes the computation. All fields have safe defaults via
// DefaultSpec; a zero Spec is also valid and behaves like DefaultSpec.
type Spec struct {
	// Windows are observation offsets in days, ascending (1 = D1).
	Windows []int
	// MaturitySlack is the number of calendar days after a window ends
	// before the window is considered mature (late events settle).
	MaturitySlack int
	// Location is the business timezone used to collapse timestamps into
	// days. Nil means UTC.
	Location *time.Location
}

func (s Spec) withDefaults() Spec {
	if len(s.Windows) == 0 {
		s.Windows = []int{1, 7, 30}
	}
	if s.Location == nil {
		s.Location = time.UTC
	}
	windows := append([]int(nil), s.Windows...)
	sort.Ints(windows)
	s.Windows = windows
	return s
}

// Visit is one activity observation from the replay feed.
type Visit struct {
	UserID string
	At     time.Time
}

// Sample is a fixed replay input. Visits collapse into (user, business day)
// presence; a user's earliest day assigns their cohort. CoveredFrom/
// CoveredTo bound the days the feed actually covers — observation days
// outside the bound are unavailable rather than zero, because an absent user
// inside uncovered days cannot be distinguished from missing data.
type Sample struct {
	Visits      []Visit
	CoveredFrom time.Time
	CoveredTo   time.Time
}

// State explains how a row's numbers were produced.
type State string

const (
	// StateComputed means the window is mature, the feed covers the
	// observation day, and the numbers are authoritative (a zero is real).
	StateComputed State = "computed"
	// StateImmature means cohort+window+slack has not elapsed; no rate is
	// emitted and the numbers must not be read as zero.
	StateImmature State = "immature"
	// StateUnavailable means the window is mature but the feed does not
	// cover the observation day; data is missing, not zero.
	StateUnavailable State = "unavailable"
)

// Row is one cohort-window observation.
type Row struct {
	CohortDay string  // YYYY-MM-DD in the business location
	Window    int     // observation offset in days (1 = D1)
	Users     int     // denominator: users whose first active day is CohortDay
	Retained  int     // numerator: users present on CohortDay+Window
	Rate      float64 // Retained/Users; meaningful only when State == StateComputed
	State     State
}

// dayKey renders a time as YYYY-MM-DD in loc.
func dayKey(t time.Time, loc *time.Location) string {
	return t.In(loc).Format("2006-01-02")
}

// startOfDay truncates to midnight in loc.
func startOfDay(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// Compute collapses the sample and produces one row per (cohort day, window)
// present in the feed, cohort days ascending then windows ascending.
func Compute(sample Sample, spec Spec, now time.Time) []Row {
	spec = spec.withDefaults()
	loc := spec.Location

	firstActive := map[string]time.Time{}
	presence := map[string]map[string]bool{}
	for _, v := range sample.Visits {
		if v.UserID == "" {
			continue
		}
		day := startOfDay(v.At, loc)
		if cur, ok := firstActive[v.UserID]; !ok || day.Before(cur) {
			firstActive[v.UserID] = day
		}
		set := presence[v.UserID]
		if set == nil {
			set = map[string]bool{}
			presence[v.UserID] = set
		}
		set[dayKey(v.At, loc)] = true
	}

	byCohort := map[string][]string{} // cohort day key -> user ids
	for uid, day := range firstActive {
		k := dayKey(day, loc)
		byCohort[k] = append(byCohort[k], uid)
	}

	cohortDays := make([]string, 0, len(byCohort))
	for k := range byCohort {
		cohortDays = append(cohortDays, k)
	}
	sort.Strings(cohortDays)

	coveredFrom := startOfDay(sample.CoveredFrom, loc)
	coveredTo := startOfDay(sample.CoveredTo, loc)
	nowDay := startOfDay(now, loc)

	rows := make([]Row, 0, len(cohortDays)*len(spec.Windows))
	for _, ck := range cohortDays {
		users := byCohort[ck]
		cohortStart, err := time.ParseInLocation("2006-01-02", ck, loc)
		if err != nil {
			// dayKey output always parses; defensive only.
			continue
		}
		for _, w := range spec.Windows {
			if w < 0 {
				continue
			}
			obsDay := cohortStart.AddDate(0, 0, w)
			row := Row{
				CohortDay: ck,
				Window:    w,
				Users:     len(users),
			}
			matureAt := startOfDay(cohortStart.AddDate(0, 0, w+spec.MaturitySlack), loc)
			switch {
			case nowDay.Before(matureAt):
				row.State = StateImmature
			case obsDay.Before(coveredFrom) || obsDay.After(coveredTo):
				row.State = StateUnavailable
			default:
				retained := 0
				for _, uid := range users {
					if presence[uid][dayKey(obsDay, loc)] {
						retained++
					}
				}
				row.State = StateComputed
				row.Retained = retained
				row.Rate = float64(retained) / float64(len(users))
			}
			rows = append(rows, row)
		}
	}
	return rows
}

// ComputedRates extracts the rates of computed rows in row order, for
// projection into the legacy []float64 retention JSON. Rows must already be
// a single cohort day's windows (Compute emits windows ascending per cohort).
func ComputedRates(rows []Row) []float64 {
	rates := make([]float64, 0, len(rows))
	for _, r := range rows {
		if r.State == StateComputed {
			rates = append(rates, r.Rate)
		}
	}
	return rates
}

// String renders a row for logs and test failures.
func (r Row) String() string {
	return fmt.Sprintf("%s D%d users=%d retained=%d rate=%.4f state=%s",
		r.CohortDay, r.Window, r.Users, r.Retained, r.Rate, r.State)
}
