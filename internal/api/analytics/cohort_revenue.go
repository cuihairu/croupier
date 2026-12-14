package analytics

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/analytics/contract"
)

// ---------------------------------------------------------------------------
// DATA-035 / DATA-036: registration-cohort monetization (first-purchase
// conversion and realized LTV).
//
// Both metrics share one reader over the ingest warehouse (pipeline A):
//
//   cohort   = first-active business day per (game_id, env, user_id) over the
//              retained D2 allowlisted events — never Player CRUD (D3/D6);
//   payment  = analytics.payments detail, order-deduped by
//              (order_id, canonical_status) keeping the earliest row (D7/A6),
//              refunds booked on their own event time (D7/A7), per currency
//              (DATA-004);
//   window   = N business days starting on the cohort day D, i.e. the half-open
//              UTC interval [D 00:00 local, D+N 00:00 local). N=1 is the cohort
//              day itself, N=7 the first 7 business days, N=30 the first 30.
//   maturity = cohortStart + (N + 3) days at 00:00 local (D6/D8 T+3 slack).
//              Before maturity the row is `immature` and carries NO number;
//              past the event feed's covered business day it is `unavailable`.
//
// LTV here is strictly the realized net revenue of the window divided by the
// cohort's users — no predictive model (predictive LTV stays on the external
// analytics route).
// ---------------------------------------------------------------------------

const (
	defaultCohortRevenueLookbackDays = 30
	maxCohortRevenueLookbackDays     = 180
	maxCohortRevenueWindows          = 12

	maxCohortFirstSeenRows = 200000
	maxCohortPaymentRows   = 200000

	cohortStateComputed    = "computed"
	cohortStateImmature    = "immature"
	cohortStateUnavailable = "unavailable"
	cohortStateNoData      = "no_data"
)

var defaultFirstPurchaseWindows = []int{1, 7, 30}
var defaultLTVWindows = []int{7, 30, 90}

// cohortRevenueNow is swappable for deterministic tests.
var cohortRevenueNow = time.Now

type CohortRevenueRequest struct {
	GameId    string `json:"gameId" form:"gameId" binding:"required"`
	Env       string `json:"env" form:"env"`
	StartDate string `json:"startDate" form:"startDate"`
	EndDate   string `json:"endDate" form:"endDate"`
	Days      int    `json:"days" form:"days"`
	Windows   string `json:"windows" form:"windows"`
	// DetailLimit caps the per-cohort conversion list returned on
	// first-purchase-cohorts (0 = default 100); totals are always exact.
	DetailLimit int `json:"detailLimit" form:"detailLimit"`
}

type CohortRevenueMeta struct {
	Source                 string `json:"source"`
	AuthoritativeTable     string `json:"authoritativeTable"`
	Scope                  string `json:"scope"`
	Timezone               string `json:"timezone"`
	CoveredFrom            string `json:"coveredFrom"`
	CoveredThrough         string `json:"coveredThrough"`
	MaturitySlackDays      int    `json:"maturitySlackDays"`
	Sampled                bool   `json:"sampled"`
	PaymentsWithoutOrderID int    `json:"paymentsWithoutOrderID"`
	Note                   string `json:"note"`
}

type FirstPurchaseDetail struct {
	UserID      string `json:"userId"`
	FirstPaidAt string `json:"firstPaidAt"`
	OrderID     string `json:"orderId"`
	AmountCents uint64 `json:"amountCents"`
	Currency    string `json:"currency"`
	Refunded    bool   `json:"refunded"`
}

type FirstPurchaseCohortRow struct {
	CohortDay                  string                `json:"cohortDay"`
	WindowDays                 int                   `json:"windowDays"`
	State                      string                `json:"state"`
	Users                      int                   `json:"users"`
	ConvertedUsers             int                   `json:"convertedUsers"`
	Rate                       *float64              `json:"rate,omitempty"`
	RefundedAfterFirstPurchase int                   `json:"refundedAfterFirstPurchase"`
	ObservationFrom            string                `json:"observationFrom"`
	ObservationTo              string                `json:"observationTo"`
	Conversions                []FirstPurchaseDetail `json:"conversions,omitempty"`
	ConversionsTruncated       bool                  `json:"conversionsTruncated,omitempty"`
}

type FirstPurchaseCohortsResponse struct {
	Cohorts []FirstPurchaseCohortRow `json:"cohorts"`
	Meta    CohortRevenueMeta        `json:"meta"`
}

type LTVCohortRow struct {
	CohortDay       string   `json:"cohortDay"`
	WindowDays      int      `json:"windowDays"`
	Currency        string   `json:"currency"`
	State           string   `json:"state"`
	Users           int      `json:"users"`
	Payers          int      `json:"payers"`
	GrossCents      uint64   `json:"grossCents"`
	RefundsCents    uint64   `json:"refundsCents"`
	NetCents        int64    `json:"netCents"`
	GrossLTVCents   *float64 `json:"grossLtvCents,omitempty"`
	RefundLTVCents  *float64 `json:"refundLtvCents,omitempty"`
	NetLTVCents     *float64 `json:"netLtvCents,omitempty"`
	ObservationFrom string   `json:"observationFrom"`
	ObservationTo   string   `json:"observationTo"`
}

type LTVCohortsResponse struct {
	Cohorts    []LTVCohortRow    `json:"cohorts"`
	Currencies []string          `json:"currencies"`
	Meta       CohortRevenueMeta `json:"meta"`
}

// ---------------------------------------------------------------------------
// Raw inputs
// ---------------------------------------------------------------------------

type cohortFirstSeen struct {
	userID  string
	firstAt time.Time
}

type cohortPayment struct {
	orderID     string
	userID      string
	currency    string
	status      string // canonical paid | refunded | failed
	amountCents uint64
	at          time.Time
}

// loadCohortFirstSeen reads every retained allowlisted first-active instant
// for the scope (unbounded by the display window so a user who first played
// before `startDate` is never misclassified as a new user inside it).
func loadCohortFirstSeen(ctx context.Context, gameID, env string) ([]cohortFirstSeen, bool, error) {
	events := contract.PlayerEventVariants()
	args := make([]any, 0, len(events)+2)
	args = append(args, gameID, env)
	for _, e := range events {
		args = append(args, e)
	}
	rows, err := warehouseQuery(ctx, fmt.Sprintf(`
SELECT user_id, min(event_time) AS first_at
FROM analytics.events
WHERE game_id = ? AND env = ? AND user_id != ''
  AND event IN (%s)
GROUP BY user_id
LIMIT %d`, placeholders(len(events)), maxCohortFirstSeenRows+1), args...)
	if err != nil {
		return nil, false, fmt.Errorf("cohort first-seen: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []cohortFirstSeen
	sampled := false
	for rows.Next() {
		var fs cohortFirstSeen
		if err := rows.Scan(&fs.userID, &fs.firstAt); err != nil {
			return nil, false, fmt.Errorf("scan cohort first-seen: %w", err)
		}
		fs.userID = strings.TrimSpace(fs.userID)
		if fs.userID == "" {
			continue
		}
		if len(out) >= maxCohortFirstSeenRows {
			sampled = true
			continue
		}
		out = append(out, fs)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("iterate cohort first-seen: %w", err)
	}
	return out, sampled, nil
}

// loadCohortEventCoverage returns the real first/last event instants of the
// scope (across ALL event names, because a player could also have emitted
// non-allowlisted events later; coverage measures the feed, not the metric).
func loadCohortEventCoverage(ctx context.Context, gameID, env string) (time.Time, time.Time, error) {
	rows, err := warehouseQuery(ctx, `
SELECT min(event_time), max(event_time)
FROM analytics.events
WHERE game_id = ? AND env = ?`, gameID, env)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("cohort event coverage: %w", err)
	}
	defer func() { _ = rows.Close() }()

	// Non-Nullable DateTime min/max on an empty set yields ClickHouse's zero
	// timestamp (1970-01-01), not SQL NULL — treat the epoch as "no coverage".
	var from, to time.Time
	if rows.Next() {
		if err := rows.Scan(&from, &to); err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("scan cohort coverage: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("iterate cohort coverage: %w", err)
	}
	if from.Year() <= 1970 || to.Year() <= 1970 {
		return time.Time{}, time.Time{}, nil
	}
	return from.UTC(), to.UTC(), nil
}

// loadCohortPayments reads the scope's retained payment detail ordered by
// time, then collapses replays onto the earliest row per (order_id,
// canonical_status). Rows without an order_id are kept individually (legacy
// payload limitation, disclosed in meta.paymentsWithoutOrderID).
func loadCohortPayments(ctx context.Context, gameID, env string) ([]cohortPayment, int, bool, error) {
	rows, err := warehouseQuery(ctx, `
SELECT order_id, user_id, currency, status, amount_cents, time
FROM analytics.payments
WHERE game_id = ? AND env = ? AND user_id != ''
  AND status IN ('paid', 'success', 'refunded', 'failed')
ORDER BY time ASC
LIMIT ?`, gameID, env, maxCohortPaymentRows+1)
	if err != nil {
		return nil, 0, false, fmt.Errorf("cohort payments: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []cohortPayment
	seenOrders := map[string]bool{}
	withoutOrderID := 0
	sampled := false
	for rows.Next() {
		var p cohortPayment
		var rawStatus string
		if err := rows.Scan(&p.orderID, &p.userID, &p.currency, &rawStatus, &p.amountCents, &p.at); err != nil {
			return nil, 0, false, fmt.Errorf("scan cohort payment: %w", err)
		}
		canonical, ok := contract.NormalizePaymentStatus(rawStatus)
		if !ok {
			continue
		}
		p.status = canonical
		p.orderID = strings.TrimSpace(p.orderID)
		p.userID = strings.TrimSpace(p.userID)
		p.currency = strings.TrimSpace(p.currency)
		if p.userID == "" {
			continue
		}
		if p.orderID == "" {
			withoutOrderID++
		} else {
			key := p.orderID + "\x00" + p.status
			if seenOrders[key] {
				continue
			}
			seenOrders[key] = true
		}
		if len(out) >= maxCohortPaymentRows {
			sampled = true
			continue
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, false, fmt.Errorf("iterate cohort payments: %w", err)
	}
	return out, withoutOrderID, sampled, nil
}

// ---------------------------------------------------------------------------
// Shared model
// ---------------------------------------------------------------------------

type cohortUser struct {
	userID    string
	cohortDay string // YYYY-MM-DD in loc
}

type userFirstPurchase struct {
	at          time.Time
	orderID     string
	currency    string
	amountCents uint64
	refunded    bool
}

type cohortMoney struct {
	gross   uint64
	refunds uint64
	payers  map[string]bool
}

// cohortRevenueInput is the reduced, query-ready view of the three scans.
type cohortRevenueInput struct {
	loc            *time.Location
	users          []cohortUser
	cohortOfUser   map[string]string
	byCohort       map[string][]string
	firstPaid      map[string]userFirstPurchase
	money          []cohortPayment
	currencies     []string
	coveredFrom    time.Time
	coveredTo      time.Time
	sampled        bool
	withoutOrderID int
}

func buildCohortRevenueInput(
	firstSeen []cohortFirstSeen,
	payments []cohortPayment,
	coveredFrom, coveredTo time.Time,
	loc *time.Location,
	sampled bool,
	withoutOrderID int,
) cohortRevenueInput {
	if loc == nil {
		loc = time.UTC
	}
	in := cohortRevenueInput{
		loc:            loc,
		cohortOfUser:   map[string]string{},
		byCohort:       map[string][]string{},
		firstPaid:      map[string]userFirstPurchase{},
		sampled:        sampled,
		withoutOrderID: withoutOrderID,
	}

	sort.Slice(firstSeen, func(i, j int) bool { return firstSeen[i].firstAt.Before(firstSeen[j].firstAt) })
	for _, fs := range firstSeen {
		if _, exists := in.cohortOfUser[fs.userID]; exists {
			continue
		}
		day := contract.BusinessDay(fs.firstAt, loc)
		in.cohortOfUser[fs.userID] = day
		in.users = append(in.users, cohortUser{userID: fs.userID, cohortDay: day})
		in.byCohort[day] = append(in.byCohort[day], fs.userID)
	}

	currencySet := map[string]bool{}
	for _, p := range payments {
		if p.currency != "" {
			currencySet[p.currency] = true
		}
		if p.status == contract.PaymentStatusPaid {
			fp, exists := in.firstPaid[p.userID]
			if !exists || p.at.Before(fp.at) {
				in.firstPaid[p.userID] = userFirstPurchase{
					at:          p.at,
					orderID:     p.orderID,
					currency:    p.currency,
					amountCents: p.amountCents,
				}
			}
		}
	}
	// Second pass: a refund marks the user's first purchase only when it
	// refunds that first order (or the legacy row carried no order id), even
	// if a clock skew placed the refund row before the purchase row.
	for _, p := range payments {
		if p.status != contract.PaymentStatusRefunded {
			continue
		}
		if fp, exists := in.firstPaid[p.userID]; exists && (fp.orderID == "" || p.orderID == fp.orderID) {
			fp.refunded = true
			in.firstPaid[p.userID] = fp
		}
	}
	in.currencies = make([]string, 0, len(currencySet))
	for c := range currencySet {
		in.currencies = append(in.currencies, c)
	}
	sort.Strings(in.currencies)
	in.coveredFrom = coveredFrom.UTC()
	in.coveredTo = coveredTo.UTC()
	in.money = payments
	return in
}

// windowState applies the D6/D8 maturity rule and D9 coverage rule for one
// cohort day + observation window.
//
// Observation interval: [D 00:00 local, D+N 00:00 local) — N full business
// days. Its last included business day is D+(N-1). Maturity requires
// nowDay >= D+(N+3) 00:00 local (the observation window ended plus T+3).
func (in cohortRevenueInput) windowState(cohortDay string, windowDays int, now time.Time) (string, time.Time, time.Time, string) {
	start, err := time.ParseInLocation("2006-01-02", cohortDay, in.loc)
	if err != nil {
		return cohortStateNoData, time.Time{}, time.Time{}, ""
	}
	end := start.AddDate(0, 0, windowDays)
	lastObsDay := end.AddDate(0, 0, -1)
	matureAt := start.AddDate(0, 0, windowDays+contract.MaturitySlackDays)

	if startOfLocalDay(now, in.loc).Before(matureAt) {
		return cohortStateImmature, start.UTC(), end.UTC(), lastObsDay.Format("2006-01-02")
	}
	// Coverage is measured on business days (same granularity as retention).
	coveredFirstDay := startOfLocalDay(in.coveredFrom, in.loc)
	coveredLastDay := startOfLocalDay(in.coveredTo, in.loc)
	if in.coveredFrom.IsZero() || in.coveredTo.IsZero() ||
		start.Before(coveredFirstDay) || lastObsDay.After(coveredLastDay) {
		return cohortStateUnavailable, start.UTC(), end.UTC(), lastObsDay.Format("2006-01-02")
	}
	return cohortStateComputed, start.UTC(), end.UTC(), lastObsDay.Format("2006-01-02")
}

func startOfLocalDay(t time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	l := t.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
}

func (in cohortRevenueInput) meta(gameID, env string) CohortRevenueMeta {
	coveredFrom := ""
	coveredThrough := ""
	if !in.coveredFrom.IsZero() {
		coveredFrom = contract.BusinessDay(in.coveredFrom, in.loc)
	}
	if !in.coveredTo.IsZero() {
		coveredThrough = contract.BusinessDay(in.coveredTo, in.loc)
	}
	return CohortRevenueMeta{
		Source:                 contract.SourceClickHouse,
		AuthoritativeTable:     "analytics.events + analytics.payments",
		Scope:                  gameID + "/" + env,
		Timezone:               in.loc.String(),
		CoveredFrom:            coveredFrom,
		CoveredThrough:         coveredThrough,
		MaturitySlackDays:      contract.MaturitySlackDays,
		Sampled:                in.sampled,
		PaymentsWithoutOrderID: in.withoutOrderID,
		Note:                   "Registration cohort = first-active business day (D3); realized net revenue only, per currency, no cross-currency sum or predictive model",
	}
}

// ---------------------------------------------------------------------------
// DATA-035: first-purchase conversion
// ---------------------------------------------------------------------------

func (in cohortRevenueInput) firstPurchaseCohorts(gameID, env string, cohortDays []string, windows []int, now time.Time, detailLimit int) FirstPurchaseCohortsResponse {
	out := FirstPurchaseCohortsResponse{
		Cohorts: []FirstPurchaseCohortRow{},
		Meta:    in.meta(gameID, env),
	}
	if len(in.users) == 0 {
		out.Meta.Note = "No allowlisted player events in scope: cohort denominator unavailable (not 0%)"
		return out
	}
	if detailLimit <= 0 {
		detailLimit = 100
	}

	for _, day := range cohortDays {
		users := in.byCohort[day]
		if len(users) == 0 {
			continue
		}
		for _, w := range windows {
			state, startUTC, endUTC, lastDay := in.windowState(day, w, now)
			row := FirstPurchaseCohortRow{
				CohortDay:       day,
				WindowDays:      w,
				State:           state,
				Users:           len(users),
				ObservationFrom: startUTC.Format(time.RFC3339),
				ObservationTo:   lastDay,
			}
			if state != cohortStateComputed {
				out.Cohorts = append(out.Cohorts, row)
				continue
			}
			for _, uid := range users {
				fp, paid := in.firstPaid[uid]
				if !paid || fp.at.Before(startUTC) || !fp.at.Before(endUTC) {
					continue
				}
				// A paid order strictly before the cohort day (possible across
				// the 6m/12m TTL skew) belongs to the past, never to this
				// cohort's conversion.
				row.ConvertedUsers++
				if fp.refunded {
					row.RefundedAfterFirstPurchase++
				}
				if len(row.Conversions) < detailLimit {
					row.Conversions = append(row.Conversions, FirstPurchaseDetail{
						UserID:      uid,
						FirstPaidAt: fp.at.UTC().Format(time.RFC3339),
						OrderID:     fp.orderID,
						AmountCents: fp.amountCents,
						Currency:    fp.currency,
						Refunded:    fp.refunded,
					})
				}
			}
			if row.ConvertedUsers > len(row.Conversions) {
				row.ConversionsTruncated = true
			}
			rate := float64(row.ConvertedUsers) / float64(row.Users)
			row.Rate = &rate
			out.Cohorts = append(out.Cohorts, row)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// DATA-036: realized LTV by cohort, window and currency
// ---------------------------------------------------------------------------

func (in cohortRevenueInput) ltvCohorts(gameID, env string, cohortDays []string, windows []int, now time.Time) LTVCohortsResponse {
	out := LTVCohortsResponse{
		Cohorts:    []LTVCohortRow{},
		Currencies: in.currencies,
		Meta:       in.meta(gameID, env),
	}
	if len(in.users) == 0 || len(in.currencies) == 0 {
		out.Meta.Note = "No cohort users or no recorded payment currency: LTV unavailable (not 0)"
		return out
	}

	// Pre-index payments by (cohortDay, currency) so every window of a cohort
	// reuses the same per-currency accumulator without rescanning all rows.
	byCohortCurrency := map[string]map[string][]cohortPayment{}
	for _, p := range in.money {
		if p.status == contract.PaymentStatusFailed {
			continue
		}
		day, ok := in.cohortOfUser[p.userID]
		if !ok {
			continue
		}
		m := byCohortCurrency[day]
		if m == nil {
			m = map[string][]cohortPayment{}
			byCohortCurrency[day] = m
		}
		m[p.currency] = append(m[p.currency], p)
	}

	for _, day := range cohortDays {
		users := in.byCohort[day]
		if len(users) == 0 {
			continue
		}
		for _, w := range windows {
			state, startUTC, endUTC, lastDay := in.windowState(day, w, now)
			for _, currency := range in.currencies {
				row := LTVCohortRow{
					CohortDay:       day,
					WindowDays:      w,
					Currency:        currency,
					State:           state,
					Users:           len(users),
					ObservationFrom: startUTC.Format(time.RFC3339),
					ObservationTo:   lastDay,
				}
				if state != cohortStateComputed {
					out.Cohorts = append(out.Cohorts, row)
					continue
				}
				payers := map[string]bool{}
				for _, p := range byCohortCurrency[day][currency] {
					if p.at.Before(startUTC) || !p.at.Before(endUTC) {
						continue
					}
					switch p.status {
					case contract.PaymentStatusPaid:
						row.GrossCents += p.amountCents
						payers[p.userID] = true
					case contract.PaymentStatusRefunded:
						row.RefundsCents += p.amountCents
					}
				}
				row.Payers = len(payers)
				// Refunds can exceed gross in a later window (a refund booked
				// today for a cohort-day purchase). Net is signed so a negative
				// net LTV is never silently clamped to zero.
				row.NetCents = int64(row.GrossCents) - int64(row.RefundsCents)
				n := float64(row.Users)
				grossLTV := float64(row.GrossCents) / n
				refundLTV := float64(row.RefundsCents) / n
				netLTV := float64(row.NetCents) / n
				row.GrossLTVCents = &grossLTV
				row.RefundLTVCents = &refundLTV
				row.NetLTVCents = &netLTV
				out.Cohorts = append(out.Cohorts, row)
			}
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Request resolution + service entry points
// ---------------------------------------------------------------------------

func parseCohortWindows(raw string, defaults []int) ([]int, error) {
	if strings.TrimSpace(raw) == "" {
		return defaults, nil
	}
	seen := map[int]bool{}
	var out []int
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 1 || n > 365 {
			return nil, fmt.Errorf("invalid observation window %q (want 1..365 days)", part)
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return defaults, nil
	}
	if len(out) > maxCohortRevenueWindows {
		return nil, fmt.Errorf("too many observation windows (max %d)", maxCohortRevenueWindows)
	}
	sort.Ints(out)
	return out, nil
}

func parseOptionalCohortRange(startRaw, endRaw string, loc *time.Location, defaultEnd time.Time) (time.Time, time.Time, error) {
	end := defaultEnd
	if strings.TrimSpace(endRaw) != "" {
		t, err := parseCohortDayBound(endRaw, loc, true)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		end = t
	}
	start := end.AddDate(0, 0, -(defaultCohortRevenueLookbackDays - 1))
	if strings.TrimSpace(startRaw) != "" {
		t, err := parseCohortDayBound(startRaw, loc, false)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		start = t
	}
	if end.Before(start) {
		return time.Time{}, time.Time{}, fmt.Errorf("endDate 不能早于 startDate")
	}
	return start, end, nil
}

func parseCohortDayBound(raw string, loc *time.Location, isEnd bool) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	if d, err := time.ParseInLocation("2006-01-02", raw, loc); err == nil {
		return startOfLocalDay(d, loc), nil
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		// An inclusive end timestamp (e.g. 23:59:59Z) belongs to that local day.
		return startOfLocalDay(ts.UTC(), loc), nil
	}
	return time.Time{}, fmt.Errorf("invalid date %q (want YYYY-MM-DD or RFC3339)", raw)
}

func loadCohortRevenueInput(ctx context.Context, req *CohortRevenueRequest, defaultWindows []int) (*cohortRevenueInput, []string, []int, time.Time, error) {
	if req == nil {
		return nil, nil, nil, time.Time{}, fmt.Errorf("请求参数不能为空")
	}
	gameID, env, err := warehouseScope(ctx, req.GameId, req.Env)
	if err != nil {
		return nil, nil, nil, time.Time{}, err
	}
	windows, err := parseCohortWindows(req.Windows, defaultWindows)
	if err != nil {
		return nil, nil, nil, time.Time{}, err
	}

	now := cohortRevenueNow().UTC()
	overrides, _ := contract.ParseScopeTimezones(os.Getenv("ANALYTICS_BUSINESS_TIMEZONES"))
	loc := contract.ScopeLocation(overrides, os.Getenv("ANALYTICS_DEFAULT_TIMEZONE"), gameID, env)
	endDay := startOfLocalDay(now, loc)
	startDay := endDay.AddDate(0, 0, -(clampDays(req.Days, defaultCohortRevenueLookbackDays, maxCohortRevenueLookbackDays) - 1))
	if strings.TrimSpace(req.StartDate) != "" || strings.TrimSpace(req.EndDate) != "" {
		startDay, endDay, err = parseOptionalCohortRange(req.StartDate, req.EndDate, loc, endDay)
		if err != nil {
			return nil, nil, nil, time.Time{}, err
		}
	}

	firstSeen, sampledFirst, err := loadCohortFirstSeen(ctx, gameID, env)
	if err != nil {
		return nil, nil, nil, time.Time{}, err
	}
	coveredFrom, coveredTo, err := loadCohortEventCoverage(ctx, gameID, env)
	if err != nil {
		return nil, nil, nil, time.Time{}, err
	}
	payments, withoutOrderID, sampledPay, err := loadCohortPayments(ctx, gameID, env)
	if err != nil {
		return nil, nil, nil, time.Time{}, err
	}

	in := buildCohortRevenueInput(firstSeen, payments, coveredFrom, coveredTo, loc, sampledFirst || sampledPay, withoutOrderID)
	var cohortDays []string
	for day := range in.byCohort {
		d, _ := time.ParseInLocation("2006-01-02", day, loc)
		// Both bounds are inclusive business days.
		if d.Before(startDay) || d.After(endDay) {
			continue
		}
		cohortDays = append(cohortDays, day)
	}
	sort.Strings(cohortDays)
	return &in, cohortDays, windows, now, nil
}

func firstPurchaseCohorts(ctx context.Context, req *CohortRevenueRequest) (*FirstPurchaseCohortsResponse, error) {
	in, cohortDays, windows, now, err := loadCohortRevenueInput(ctx, req, defaultFirstPurchaseWindows)
	if err != nil {
		return nil, err
	}
	gameID, env, _ := warehouseScope(ctx, req.GameId, req.Env)
	resp := in.firstPurchaseCohorts(gameID, env, cohortDays, windows, now, req.DetailLimit)
	return &resp, nil
}

func ltvCohorts(ctx context.Context, req *CohortRevenueRequest) (*LTVCohortsResponse, error) {
	in, cohortDays, windows, now, err := loadCohortRevenueInput(ctx, req, defaultLTVWindows)
	if err != nil {
		return nil, err
	}
	gameID, env, _ := warehouseScope(ctx, req.GameId, req.Env)
	resp := in.ltvCohorts(gameID, env, cohortDays, windows, now)
	return &resp, nil
}

// FirstPurchaseCohorts handles GET /analytics/payments/first-purchase-cohorts
// (DATA-035).
func (s *Service) FirstPurchaseCohorts(ctx context.Context, req *CohortRevenueRequest) (*FirstPurchaseCohortsResponse, error) {
	return firstPurchaseCohorts(ctx, req)
}

// LTVCohorts handles GET /analytics/payments/ltv-cohorts (DATA-036).
func (s *Service) LTVCohorts(ctx context.Context, req *CohortRevenueRequest) (*LTVCohortsResponse, error) {
	return ltvCohorts(ctx, req)
}
