package analytics

import (
	"context"
	"testing"
	"time"

	gsqlite "github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/analytics/contract"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
)

// DATA-007: the payments and retention responses now declare where their
// numbers come from (D9). A client that shows a payments total or a retention
// percentage must be able to say which table it came from, which business
// timezone the day buckets used, and whether the window simply had no rows —
// otherwise "0" and "no data" look identical on the page.

func newSourceMetaTestDB(t *testing.T, models ...interface{}) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatalf("auto migrate failed: %v", err)
	}
	return db
}

func TestRelationalMetaDeclaresSourceAndState(t *testing.T) {
	t.Parallel()

	ok := relationalMeta("payment_transactions", true, "game-a/prod", "UTC", true)
	if ok.Source != contract.SourceRelational {
		t.Fatalf("source = %q, want %q", ok.Source, contract.SourceRelational)
	}
	if ok.AuthoritativeTable != "payment_transactions" {
		t.Fatalf("table = %q", ok.AuthoritativeTable)
	}
	if !ok.Authoritative {
		t.Fatal("expected authoritative=true")
	}
	if ok.Scope != "game-a/prod" || ok.Timezone != "UTC" {
		t.Fatalf("scope/timezone = %q/%q", ok.Scope, ok.Timezone)
	}
	if ok.Approximation != contract.ApproxExact {
		t.Fatalf("approximation = %q", ok.Approximation)
	}
	if ok.State != contract.StateOK {
		t.Fatalf("state = %q, want ok", ok.State)
	}

	// An empty window is no_data, not a zero.
	empty := relationalMeta("payment_transactions", true, "game-a/prod", "UTC", false)
	if empty.State != contract.StateNoData {
		t.Fatalf("state = %q, want no_data", empty.State)
	}
}

func TestPaymentsResponseDeclaresSource(t *testing.T) {
	t.Parallel()

	db := newSourceMetaTestDB(t, &model.PaymentTransaction{})
	now := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	if err := db.Create(&model.PaymentTransaction{
		TransactionID: "tx-1",
		GameID:        "game-a",
		Env:           "prod",
		UserID:        "u1",
		ProductID:     "p1",
		Amount:        999,
		Currency:      "USD",
		Status:        "paid",
		OccurredAt:    now,
	}).Error; err != nil {
		t.Fatalf("seed transaction failed: %v", err)
	}

	resp, err := payments(context.Background(), &svc.ServiceContext{
		PaymentsModel: model.NewPaymentsModel(db),
	}, &PaymentsRequest{
		GameId:    "game-a",
		Env:       "prod",
		StartDate: "2026-09-01",
		EndDate:   "2026-09-05",
	})
	if err != nil {
		t.Fatalf("payments() error = %v", err)
	}

	meta, ok := resp.Sources["payments"]
	if !ok {
		t.Fatalf("missing payments source declaration: %#v", resp.Sources)
	}
	if meta.Source != contract.SourceRelational || meta.AuthoritativeTable != "payment_transactions" {
		t.Fatalf("unexpected payments source: %#v", meta)
	}
	if meta.Scope != "game-a/prod" {
		t.Fatalf("scope = %q", meta.Scope)
	}
	if meta.Timezone == "" {
		t.Fatal("expected a declared business timezone")
	}
	if meta.State != contract.StateOK {
		t.Fatalf("state = %q, want ok (the window has a payment)", meta.State)
	}
}

func TestPaymentsResponseEmptyWindowIsNoData(t *testing.T) {
	t.Parallel()

	db := newSourceMetaTestDB(t, &model.PaymentTransaction{})
	resp, err := payments(context.Background(), &svc.ServiceContext{
		PaymentsModel: model.NewPaymentsModel(db),
	}, &PaymentsRequest{
		GameId:    "game-a",
		Env:       "prod",
		StartDate: "2026-09-01",
		EndDate:   "2026-09-05",
	})
	if err != nil {
		t.Fatalf("payments() error = %v", err)
	}
	if got := resp.Sources["payments"].State; got != contract.StateNoData {
		t.Fatalf("state = %q, want no_data", got)
	}
}

func TestRetentionResponseDeclaresSource(t *testing.T) {
	t.Parallel()

	db := newSourceMetaTestDB(t, &model.RetentionCohort{})
	computedAt := time.Date(2026, 9, 5, 3, 0, 0, 0, time.UTC)
	if err := db.Create(&model.RetentionCohort{
		GameID:      "game-a",
		Env:         "prod",
		Cohort:      "2026-09-01",
		Users:       10,
		Retention:   model.JSON([]byte(`[0.5]`)),
		Timezone:    "Asia/Shanghai",
		ComputedAt:  &computedAt,
		WindowStart: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
		WindowEnd:   time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC),
	}).Error; err != nil {
		t.Fatalf("seed cohort failed: %v", err)
	}

	resp, err := retention(context.Background(), &svc.ServiceContext{
		RetentionModel: model.NewRetentionModel(db),
	}, &RetentionRequest{GameId: "game-a", Env: "prod", StartDate: "2026-09-01", EndDate: "2026-09-05"})
	if err != nil {
		t.Fatalf("retention() error = %v", err)
	}
	if len(resp.Cohorts) != 1 {
		t.Fatalf("cohorts = %d, want 1", len(resp.Cohorts))
	}

	meta, ok := resp.Sources["retention"]
	if !ok {
		t.Fatalf("missing retention source declaration: %#v", resp.Sources)
	}
	if meta.Source != contract.SourceRelational || meta.AuthoritativeTable != "retention_cohorts" {
		t.Fatalf("unexpected retention source: %#v", meta)
	}
	if meta.Scope != "game-a/prod" {
		t.Fatalf("scope = %q", meta.Scope)
	}
	if meta.Timezone == "" {
		t.Fatal("expected a declared business timezone")
	}
	if meta.State != contract.StateOK {
		t.Fatalf("state = %q, want ok", meta.State)
	}
}

func TestRetentionResponseEmptyTableIsNoData(t *testing.T) {
	t.Parallel()

	db := newSourceMetaTestDB(t, &model.RetentionCohort{})
	resp, err := retention(context.Background(), &svc.ServiceContext{
		RetentionModel: model.NewRetentionModel(db),
	}, &RetentionRequest{GameId: "game-a", Env: "prod"})
	if err != nil {
		t.Fatalf("retention() error = %v", err)
	}
	if got := resp.Sources["retention"].State; got != contract.StateNoData {
		t.Fatalf("state = %q, want no_data", got)
	}
}

func TestResolveBusinessTimezoneOverride(t *testing.T) {
	// Not parallel: it mutates the process environment.
	t.Setenv("ANALYTICS_BUSINESS_TIMEZONES", `{"game-a/prod":"Asia/Shanghai"}`)
	if got := resolveBusinessTimezone("game-a", "prod"); got != "Asia/Shanghai" {
		t.Fatalf("timezone = %q, want Asia/Shanghai", got)
	}
	// An unmapped scope falls back to the default zone rather than inventing one.
	t.Setenv("ANALYTICS_DEFAULT_TIMEZONE", "Europe/Berlin")
	if got := resolveBusinessTimezone("game-b", "prod"); got != "Europe/Berlin" {
		t.Fatalf("timezone = %q, want Europe/Berlin", got)
	}
}
