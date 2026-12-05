package retention

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestStore opens an in-memory sqlite store. Single connection is required
// for :memory: (each pooled connection would see its own empty database).
func newTestStore(t *testing.T) *model.RetentionModel {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.RetentionCohort{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return model.NewRetentionModel(db)
}

// matureSample returns the hand-checked 5-user cohort (D1 3/5, D7 1/5, D30
// 0/5) with coverage through 2027-01-04.
func matureSample() Sample {
	return baseCohortSample()
}

func fullyReturnedSample() Sample {
	s := baseCohortSample()
	// u4 and u5 also return on D1: D1 becomes 5/5.
	s.Visits = append(s.Visits,
		Visit{UserID: "u4", At: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)},
		Visit{UserID: "u5", At: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)},
	)
	return s
}

func countRows(t *testing.T, store *model.RetentionModel) []model.RetentionCohort {
	t.Helper()
	cohorts, err := store.ListCohorts(context.Background(), "", "", "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	return cohorts
}

func TestBackfillPersistsHandCheckedRates(t *testing.T) {
	store := newTestStore(t)
	scope := Scope{GameID: "demo", Env: "prod", ServerID: "s1"}

	n, err := Backfill(context.Background(), store, matureSample(), DefaultSpec(),
		time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), scope)
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if n != 1 {
		t.Fatalf("persisted = %d, want 1", n)
	}

	cohorts := countRows(t, store)
	if len(cohorts) != 1 {
		t.Fatalf("rows = %d, want 1", len(cohorts))
	}
	row := cohorts[0]
	if row.Cohort != "2026-12-01" || row.Users != 5 {
		t.Fatalf("row = %+v, want cohort 2026-12-01 users=5", row)
	}
	if row.GameID != "demo" || row.Env != "prod" || row.ServerID != "s1" {
		t.Fatalf("row scope = %s/%s/%s, want demo/prod/s1", row.GameID, row.Env, row.ServerID)
	}
	var rates []float64
	if err := json.Unmarshal(row.Retention, &rates); err != nil {
		t.Fatalf("unmarshal retention %s: %v", string(row.Retention), err)
	}
	want := []float64{0.6, 0.2, 0}
	if len(rates) != len(want) {
		t.Fatalf("rates = %v, want %v", rates, want)
	}
	for i := range want {
		if rates[i] != want[i] {
			t.Fatalf("rates[%d] = %v, want %v", i, rates[i], want[i])
		}
	}
}

func TestBackfillReplacesInsteadOfAccumulating(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	scope := Scope{GameID: "demo", Env: "prod", ServerID: "s1"}
	now := time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC)

	if _, err := Backfill(ctx, store, matureSample(), DefaultSpec(), now, scope); err != nil {
		t.Fatalf("backfill 1: %v", err)
	}
	first := countRows(t, store)
	if len(first) != 1 {
		t.Fatalf("after run 1 rows = %d, want 1", len(first))
	}
	firstID := first[0].ID

	// Same natural key, improved numbers: must refresh the same row.
	if _, err := Backfill(ctx, store, fullyReturnedSample(), DefaultSpec(), now, scope); err != nil {
		t.Fatalf("backfill 2: %v", err)
	}
	second := countRows(t, store)
	if len(second) != 1 {
		t.Fatalf("after run 2 rows = %d, want 1 (replace, not accumulate)", len(second))
	}
	if second[0].ID != firstID {
		t.Fatalf("row id changed %d -> %d, want in-place update", firstID, second[0].ID)
	}
	var rates []float64
	if err := json.Unmarshal(second[0].Retention, &rates); err != nil {
		t.Fatalf("unmarshal retention: %v", err)
	}
	want := []float64{1, 0.2, 0}
	if len(rates) != 3 || rates[0] != want[0] || rates[1] != want[1] || rates[2] != want[2] {
		t.Fatalf("rates = %v, want %v", rates, want)
	}

	// Idempotent: rerunning the same sample rewrites the same values.
	if _, err := Backfill(ctx, store, fullyReturnedSample(), DefaultSpec(), now, scope); err != nil {
		t.Fatalf("backfill 3: %v", err)
	}
	third := countRows(t, store)
	if len(third) != 1 || third[0].ID != firstID {
		t.Fatalf("after idempotent rerun rows = %d (id %d), want 1 (id %d)", len(third), third[0].ID, firstID)
	}
}

func TestBackfillSkipsImmatureCohorts(t *testing.T) {
	store := newTestStore(t)
	scope := Scope{GameID: "demo", Env: "prod", ServerID: "s1"}

	// now = T+2: every window of the cohort is immature; nothing to persist.
	n, err := Backfill(context.Background(), store, matureSample(), DefaultSpec(),
		time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC), scope)
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if n != 0 {
		t.Fatalf("persisted = %d, want 0 (all windows immature)", n)
	}
	if rows := countRows(t, store); len(rows) != 0 {
		t.Fatalf("rows = %d, want 0", len(rows))
	}
}

func TestBackfillMultiCohortDays(t *testing.T) {
	store := newTestStore(t)
	scope := Scope{GameID: "demo", Env: "prod", ServerID: "s1"}

	// u6 first active 12-02, returns on its D7 (12-09).
	sample := matureSample()
	sample.Visits = append(sample.Visits,
		Visit{UserID: "u6", At: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)},
		Visit{UserID: "u6", At: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)},
	)
	n, err := Backfill(context.Background(), store, sample, DefaultSpec(),
		time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), scope)
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if n != 2 {
		t.Fatalf("persisted = %d, want 2", n)
	}
	cohorts, err := store.ListCohorts(context.Background(), "demo", "prod", "2026-12-02")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(cohorts) != 1 || cohorts[0].Users != 1 {
		t.Fatalf("12-02 rows = %+v, want single row users=1", cohorts)
	}
	var rates []float64
	if err := json.Unmarshal(cohorts[0].Retention, &rates); err != nil {
		t.Fatalf("unmarshal retention: %v", err)
	}
	// u6: D1 absent (0/1), D7 present (1/1), D30 absent (0/1).
	if len(rates) != 3 || rates[0] != 0 || rates[1] != 1 || rates[2] != 0 {
		t.Fatalf("12-02 rates = %v, want [0, 1, 0]", rates)
	}
}

func TestBackfillServerScopesAreIndependent(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	now := time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC)

	if _, err := Backfill(ctx, store, matureSample(), DefaultSpec(), now,
		Scope{GameID: "demo", Env: "prod", ServerID: "s1"}); err != nil {
		t.Fatalf("backfill s1: %v", err)
	}
	// Server s2 gets different data for the same cohort day; it must write
	// its own row, not overwrite s1's.
	if _, err := Backfill(ctx, store, fullyReturnedSample(), DefaultSpec(), now,
		Scope{GameID: "demo", Env: "prod", ServerID: "s2"}); err != nil {
		t.Fatalf("backfill s2: %v", err)
	}

	rows := countRows(t, store)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2 (one per server)", len(rows))
	}
	byServer := map[string]model.RetentionCohort{}
	for _, r := range rows {
		byServer[r.ServerID] = r
	}
	if len(byServer) != 2 {
		t.Fatalf("servers = %v, want s1+s2", byServer)
	}
	var s1Rates []float64
	if err := json.Unmarshal(byServer["s1"].Retention, &s1Rates); err != nil || len(s1Rates) != 3 || s1Rates[0] != 0.6 {
		t.Fatalf("s1 rates = %v (err %v), want [0.6, ...] untouched", s1Rates, err)
	}
	var s2Rates []float64
	if err := json.Unmarshal(byServer["s2"].Retention, &s2Rates); err != nil || len(s2Rates) != 3 || s2Rates[0] != 1 {
		t.Fatalf("s2 rates = %v (err %v), want [1, ...]", s2Rates, err)
	}
}
