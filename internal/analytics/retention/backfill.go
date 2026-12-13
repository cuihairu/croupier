package retention

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/cuihairu/croupier/internal/model"
)

// Scope identifies the natural key a backfill run writes to: cohorts are
// stored per (game_id, env, server_id, cohort-day), matching the
// retention_cohorts unique dimensions.
type Scope struct {
	GameID   string
	Env      string
	ServerID string
}

// Store is the persistence surface Backfill needs. *model.RetentionModel
// satisfies it; the interface keeps this package free of gorm wiring and
// makes backfill testable against an in-memory database.
type Store interface {
	ListCohorts(ctx context.Context, gameID, env, cohortName string) ([]model.RetentionCohort, error)
	UpsertCohort(ctx context.Context, cohort *model.RetentionCohort) error
}

// WindowState is one persisted cohort-window observation. It is the
// authoritative per-window record (DATA-005 D6): an immature or unavailable
// window carries no rate, so a reader can never mistake "not yet mature" or
// "feed does not cover this day" for a computed 0%.
type WindowState struct {
	Window   int      `json:"window"`
	State    string   `json:"state"`
	Users    int      `json:"users"`
	Retained int      `json:"retained"`
	Rate     *float64 `json:"rate,omitempty"`
}

// Backfill recomputes retention rows from a fixed sample and upserts them
// into the store, replacing any prior rows on the same natural key. It is
// idempotent: rerunning with the same sample rewrites the same rows with the
// same values (UpsertCohort conflicts on the primary key, so a matching
// existing row's ID is reused and UpdateAll refreshes every column in place —
// no accumulation).
//
// Cohorts whose windows are all immature are skipped: they carry no computed
// rate yet and will be persisted by a later run once they mature. Cohorts
// that vanished from the sample are left in place — pruning cohorts the feed
// no longer reports is a policy decision that belongs to the metrics
// definition (DATA-001), not to the mechanism.
//
// Two projections are persisted per row: WindowStates (per-window state, the
// authoritative record) and the legacy Retention []float64 holding the
// computed-window rates in ascending window order (see ComputedRates). The
// legacy column is lossy by construction — immature/unavailable windows are
// not represented — which is exactly why WindowStates exists; readers that
// need to distinguish the two must use WindowStates.
func Backfill(ctx context.Context, store Store, sample Sample, spec Spec, now time.Time, scope Scope) (int, error) {
	spec = spec.withDefaults()
	rows := Compute(sample, spec, now)

	existing, err := store.ListCohorts(ctx, scope.GameID, scope.Env, "")
	if err != nil {
		return 0, err
	}
	byCohort := make(map[string]*model.RetentionCohort, len(existing))
	for i := range existing {
		c := &existing[i]
		if scope.ServerID != "" {
			// Server-scoped runs only replace rows of their own server; a
			// row from another server is a different natural key.
			if c.ServerID == scope.ServerID {
				byCohort[c.Cohort] = c
			}
			continue
		}
		if _, ok := byCohort[c.Cohort]; !ok {
			byCohort[c.Cohort] = c
		}
	}

	type agg struct {
		users  int
		rates  []float64
		states []WindowState
	}
	byDay := map[string]*agg{}
	for _, r := range rows {
		a := byDay[r.CohortDay]
		if a == nil {
			a = &agg{users: r.Users}
			byDay[r.CohortDay] = a
		}
		ws := WindowState{Window: r.Window, State: string(r.State), Users: r.Users}
		if r.State == StateComputed {
			a.rates = append(a.rates, r.Rate)
			ws.Retained = r.Retained
			rate := r.Rate
			ws.Rate = &rate
		}
		a.states = append(a.states, ws)
	}

	loc := spec.Location
	coveredTo := startOfDay(sample.CoveredTo, loc)
	computedAt := now.UTC()
	persisted := 0
	for _, day := range sortedKeys(byDay) {
		a := byDay[day]
		if len(a.rates) == 0 {
			continue
		}
		cohortDay, err := time.ParseInLocation("2006-01-02", day, loc)
		if err != nil {
			continue
		}
		raw, err := json.Marshal(a.rates)
		if err != nil {
			return persisted, err
		}
		rawStates, err := json.Marshal(a.states)
		if err != nil {
			return persisted, err
		}
		row := &model.RetentionCohort{
			GameID:       scope.GameID,
			Env:          scope.Env,
			ServerID:     scope.ServerID,
			Cohort:       day,
			Users:        a.users,
			Retention:    model.JSON(raw),
			WindowStates: model.JSON(rawStates),
			Timezone:     loc.String(),
			ComputedAt:   &computedAt,
			WindowStart:  cohortDay,
			WindowEnd:    coveredTo,
		}
		if old, ok := byCohort[day]; ok {
			// Reuse the primary key so the upsert conflicts and updates
			// in place instead of inserting a duplicate natural-key row.
			row.Model.ID = old.ID
			row.CreatedAt = old.CreatedAt
		}
		if err := store.UpsertCohort(ctx, row); err != nil {
			return persisted, err
		}
		persisted++
	}
	return persisted, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
