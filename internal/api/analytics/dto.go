package analytics

import (
	"encoding/json"
	"strings"
	"time"
)

// Behavior analytics DTOs

type BehaviorRequest struct {
	GameId    string `json:"gameId" binding:"required"`
	Env       string `json:"env"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

type BehaviorResponse struct {
	TopActions []map[string]interface{} `json:"topActions"`
	UserFlows  map[string]interface{}   `json:"userFlows"`
	HeatMap    map[string]interface{}   `json:"heatMap"`
	// Sample discloses how much of the query window was aggregated: the
	// authoritative matching event count, the scanned count, and whether the
	// result is a bounded partial sample (sampled=true means coverage is
	// "partial" and the figures describe only scannedEvents rows).
	Sample map[string]interface{} `json:"sample"`
}

type BehaviorEventsRequest struct {
	GameId    string `json:"gameId" binding:"required"`
	Env       string `json:"env"`
	EventType string `json:"eventType"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
	Limit     int    `json:"limit"`
}

type BehaviorEvent struct {
	EventType string      `json:"eventType"`
	UserId    string      `json:"userId"`
	Data      interface{} `json:"data"`
	Timestamp string      `json:"timestamp"`
}

type BehaviorEventsResponse struct {
	Items []BehaviorEvent `json:"items"`
	Total int             `json:"total"`
}

type BehaviorAdoptionRequest struct {
	GameId  string `json:"gameId" binding:"required"`
	Env     string `json:"env"`
	Feature string `json:"feature"`
}

type FeatureAdoption struct {
	Feature      string  `json:"feature"`
	Users        int     `json:"users"`
	AdoptionRate float64 `json:"adoptionRate"`
	Frequency    float64 `json:"frequency"`
}

type BehaviorAdoptionResponse struct {
	Features []FeatureAdoption `json:"features"`
}

type BehaviorAdoptionBreakdownRequest struct {
	GameId    string `json:"gameId" binding:"required"`
	Env       string `json:"env"`
	Feature   string `json:"feature" binding:"required"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

type BehaviorAdoptionBreakdownResponse struct {
	BySegment map[string]interface{} `json:"bySegment"`
	ByTime    map[string]interface{} `json:"byTime"`
	Sample    map[string]interface{} `json:"sample"`
}

type BehaviorFunnelRequest struct {
	GameId    string   `json:"gameId" form:"gameId" binding:"required"`
	Env       string   `json:"env" form:"env"`
	StartDate string   `json:"startDate" form:"startDate"`
	EndDate   string   `json:"endDate" form:"endDate"`
	Steps     []string `json:"steps" form:"steps" binding:"omitempty,min=1"`
	// DATA-038: optional quest lifecycle preset ("quest" = quest_start ->
	// quest_progress -> quest_complete grouped by quest_id) and explicit
	// entity grouping + conversion window. Empty fields keep the legacy
	// whole-user funnel semantics.
	Preset        string `json:"preset" form:"preset"`
	EntityProp    string `json:"entityProp" form:"entityProp"`
	WindowMinutes int    `json:"windowMinutes" form:"windowMinutes"`
}

type FunnelStep struct {
	Step  string `json:"step"`
	Users int    `json:"users"`
	// ConversionRate and DropOffRate are null when undefined: the step's
	// event is missing from the window, the upstream step had no users, or
	// no user entered the funnel at all. A null is never a 0% drop-off.
	ConversionRate *float64 `json:"conversionRate"`
	DropOffRate    *float64 `json:"dropOffRate"`
	// State: ok | missing | no_data. "missing" means zero events of this
	// step's name exist in the window (instrumentation gap, not 0% retention).
	State          string `json:"state,omitempty"`
	ObservedEvents int    `json:"observedEvents"`
	MissingReason  string `json:"missingReason,omitempty"`
}

// FunnelEntity summarizes one entity's (e.g. one quest_id's) funnel so a
// sample can be reconciled quest by quest instead of only in aggregate.
type FunnelEntity struct {
	Entity            string   `json:"entity"`
	StartedUsers      int      `json:"startedUsers"`
	CompletedUsers    int      `json:"completedUsers"`
	OverallConversion *float64 `json:"overallConversion,omitempty"`
}

type BehaviorFunnelResponse struct {
	Steps              []FunnelStep           `json:"steps"`
	Sample             map[string]interface{} `json:"sample"`
	EntityProp         string                 `json:"entityProp,omitempty"`
	WindowMinutes      int                    `json:"windowMinutes,omitempty"`
	MissingSteps       []string               `json:"missingSteps,omitempty"`
	UnattributedEvents int                    `json:"unattributedEvents,omitempty"`
	Entities           []FunnelEntity         `json:"entities,omitempty"`
}

type BehaviorPathsRequest struct {
	GameId    string `json:"gameId" binding:"required"`
	Env       string `json:"env"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
	Depth     int    `json:"depth"`
}

type BehaviorPathsResponse struct {
	Paths map[string]interface{} `json:"paths"`
}

// Overview analytics DTOs

type OverviewRequest struct {
	GameId    string `json:"gameId" binding:"required"`
	Env       string `json:"env"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

// CurrencyAmount is one currency's slice of a money aggregate (DATA-004).
// Raw amounts of different currencies are never summed; windows containing
// several currencies expose this breakdown and set currencyState "mixed"
// instead of a combined number. Currency is the raw recorded code
// ("" = never declared).
type CurrencyAmount struct {
	Currency     string  `json:"currency"`
	Revenue      float64 `json:"revenue"`
	Transactions int     `json:"transactions"`
	Payers       int     `json:"payers"`
}

type OverviewMetrics struct {
	DAU        int     `json:"dau"`
	WAU        int     `json:"wau"`
	MAU        int     `json:"mau"`
	NewUsers   int     `json:"newUsers"`
	Revenue    float64 `json:"revenue"`
	ARPU       float64 `json:"arpu"`
	ARPPU      float64 `json:"arppu"`
	PayingRate float64 `json:"payingRate"`
	// DATA-004 currency split: Revenue/ARPU/ARPPU are only meaningful when
	// CurrencyState is "single" (or 0-valued "none"). For "mixed" they are 0
	// and the per-currency RevenueByCurrency breakdown is the only valid
	// view — a cross-currency sum is never produced.
	CurrencyState     string           `json:"currencyState"`
	Currency          string           `json:"currency,omitempty"`
	RevenueByCurrency []CurrencyAmount `json:"revenueByCurrency,omitempty"`
	// RetentionD1/D7/D30 are computed from behavior events, not the empty
	// cohort table. A nil pointer means the metric was never requested.
	RetentionD1  *RetentionMetric `json:"retentionD1"`
	RetentionD7  *RetentionMetric `json:"retentionD7"`
	RetentionD30 *RetentionMetric `json:"retentionD30"`
}

// RetentionMetric is one N-day retention figure with an explicit computation
// status, so a real zero, a cohort that has not matured yet and an absent
// data source are distinguishable on every client (DATA-027).
type RetentionMetric struct {
	// Value is the pooled retention percentage (0-100). Null unless status
	// is ok; 0 is a real zero.
	Value *float64 `json:"value"`
	// Status: ok | pending | no_source.
	Status string `json:"status"`
	// Cohorts is the number of pooled mature cohort days behind value.
	Cohorts int `json:"cohorts"`
	// Sampled marks a distinct-pair scan truncated at the row cap.
	Sampled bool `json:"sampled"`
}

type OverviewResponse struct {
	Metrics    OverviewMetrics        `json:"metrics"`
	Trends     map[string]interface{} `json:"trends"`
	PeakOnline *PeakOnlineReport      `json:"peakOnline,omitempty"`
	// Sources declares the authoritative origin, scope, timezone, precision
	// and availability of each metric group (DATA-002 / D1-D9).
	Sources map[string]MetricSourceMeta `json:"sources,omitempty"`
}

// MetricSourceMeta describes one metric group's read contract (DATA-002).
// Relational mirrors and the ClickHouse warehouse are never assumed to sync
// automatically; Authoritative=false marks non-authoritative proxies such as
// platform Player CRUD counts (D3).
type MetricSourceMeta struct {
	Source             string `json:"source"`
	AuthoritativeTable string `json:"authoritativeTable"`
	Authoritative      bool   `json:"authoritative"`
	Scope              string `json:"scope"`
	Timezone           string `json:"timezone"`
	Approximation      string `json:"approximation"`
	State              string `json:"state"`
	Freshness          string `json:"freshness,omitempty"`
	Note               string `json:"note,omitempty"`
}

// PeakOnlineReport is the per-day peak of the realtime online series
// (DATA-028): for every observed day, the maximum count of distinct liveness
// users in any bucket of that day, plus a meta object disclosing the sampling
// granularity, the covered time range and the missing-day state, so a real
// zero day (events but no liveness) stays distinguishable from a day that was
// never observed.
type PeakOnlineReport struct {
	Points []PeakOnlinePoint `json:"points"`
	Meta   PeakOnlineMeta    `json:"meta"`
}

type PeakOnlinePoint struct {
	Date  string `json:"date"`
	Value int    `json:"value"`
}

type PeakOnlineMeta struct {
	// Timezone declares the day-boundary zone. The relational overview
	// trends bucket days with DATE(occurred_at) in UTC, so the peak uses the
	// same business day boundary and says so.
	Timezone           string `json:"timezone"`
	GranularitySeconds int    `json:"granularitySeconds"`
	Sampled            bool   `json:"sampled"`
	TotalDays          int    `json:"totalDays"`
	CoveredDays        int    `json:"coveredDays"`
	CoveredFrom        string `json:"coveredFrom,omitempty"`
	CoveredTo          string `json:"coveredTo,omitempty"`
}

type RealtimeRequest struct {
	GameId string `json:"gameId" binding:"required"`
	Env    string `json:"env"`
}

type RealtimeMetrics struct {
	OnlineUsers     int         `json:"onlineUsers"`
	ActiveSessions  int         `json:"activeSessions"`
	EventsPerMinute float64     `json:"eventsPerMinute"`
	QPS             float64     `json:"qps"`
	AvgLatency      float64     `json:"avgLatency"`
	ErrorRate       float64     `json:"errorRate"`
	TopEvents       interface{} `json:"topEvents"`
}

// RealtimeSource discloses where each realtime figure comes from, so consumers
// know onlineUsers is a heartbeat-based liveness proxy rather than a
// concurrent socket count (no player-session table exists yet).
type RealtimeSource struct {
	OnlineUsers     string `json:"onlineUsers"`
	ActiveSessions  string `json:"activeSessions"`
	EventsPerMinute string `json:"eventsPerMinute"`
	WindowSeconds   int    `json:"windowSeconds"`
}

type RealtimeResponse struct {
	RealtimeMetrics RealtimeMetrics `json:"realtimeMetrics"`
	Source          RealtimeSource  `json:"source"`
	Timestamp       string          `json:"timestamp"`
}

type RealtimeSeriesRequest struct {
	GameId   string `json:"gameId" binding:"required"`
	Env      string `json:"env"`
	Interval string `json:"interval"`
	Duration int    `json:"duration"`
}

type RealtimeSeriesResponse struct {
	Series map[string]interface{} `json:"series"`
	Sample map[string]interface{} `json:"sample,omitempty"`
}

type IngestRequest struct {
	GameId    string      `json:"gameId" binding:"required"`
	Env       string      `json:"env"`
	Events    interface{} `json:"events" binding:"required"`
	Timestamp string      `json:"timestamp"`
}

type IngestResponse struct {
	Accepted int    `json:"accepted"`
	Rejected int    `json:"rejected"`
	BatchId  string `json:"batchId"`
}

type FiltersGetRequest struct {
	GameId string `json:"gameId"`
}

type FiltersGetResponse struct {
	Items []AnalyticsFilters `json:"items"`
}

type FiltersUpdateRequest struct {
	GameId  string      `json:"gameId" binding:"required"`
	Filters interface{} `json:"filters" binding:"required"`
}

type AnalyticsFilters struct {
	GameId  string      `json:"gameId"`
	Filters interface{} `json:"filters"`
}

// Payments analytics DTOs

type PaymentsRequest struct {
	GameId    string `json:"gameId" binding:"required"`
	Env       string `json:"env"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

type PaymentsMetrics struct {
	Revenue      float64 `json:"revenue"`
	Transactions int     `json:"transactions"`
	PayingUsers  int     `json:"payingUsers"`
	// DATA-004 currency split: Revenue/ARPPU are only meaningful when
	// CurrencyState is "single" (or 0-valued "none"); for "mixed" they are 0
	// and RevenueByCurrency is the only valid view.
	CurrencyState     string           `json:"currencyState"`
	Currency          string           `json:"currency,omitempty"`
	RevenueByCurrency []CurrencyAmount `json:"revenueByCurrency,omitempty"`
	// DATA-057: ARPU and conversion rate need an active-user denominator.
	// They are null (absent denominator) unless activeSource == "ok"; a
	// fabricated fallback previously turned every no-denominator window
	// into a 100% pay rate with ARPU == ARPPU.
	ARPU  *float64 `json:"arpu"`
	ARPPU float64  `json:"arppu"`
	// ConversionRate is the pay rate (payers / active users).
	ConversionRate *float64 `json:"conversionRate"`
	// ActiveUsers is the denominator sample size, set only when activeSource == "ok".
	ActiveUsers int64 `json:"activeUsers"`
	// ActiveSource distinguishes why ARPU/conversionRate may be absent:
	// "ok" (usable sample), "no_active" (no active users in the window),
	// "query_failed" (the active-user query errored), "source_unconfigured"
	// (no behavior source configured).
	ActiveSource string `json:"activeSource"`
}

type PaymentsResponse struct {
	Metrics PaymentsMetrics        `json:"metrics"`
	Trends  map[string]interface{} `json:"trends"`
	// Sources declares the origin, scope, business timezone and availability
	// of the payments figures (DATA-002 / D9). The relational payments table
	// is not automatically synchronised with the ClickHouse warehouse, so a
	// client must not present the two as interchangeable.
	Sources map[string]MetricSourceMeta `json:"sources,omitempty"`
}

type PaymentsIngestRequest struct {
	GameId       string      `json:"gameId" binding:"required"`
	Env          string      `json:"env"`
	Transactions interface{} `json:"transactions" binding:"required"`
}

type PaymentsIngestResponse struct {
	Accepted int    `json:"accepted"`
	Rejected int    `json:"rejected"`
	BatchId  string `json:"batchId"`
}

type PaymentsProductTrendRequest struct {
	GameId    string `json:"gameId" binding:"required"`
	Env       string `json:"env"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
	Limit     int    `json:"limit"`
}

type ProductTrend struct {
	ProductId   string  `json:"productId"`
	ProductName string  `json:"productName"`
	Revenue     float64 `json:"revenue"`
	Sales       int     `json:"sales"`
	Growth      float64 `json:"growth"`
}

type PaymentsProductTrendResponse struct {
	Items []ProductTrend `json:"items"`
}

type PaymentsSummaryRequest struct {
	GameId    string `json:"gameId" binding:"required"`
	Env       string `json:"env"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
	GroupBy   string `json:"groupBy"`
}

type PaymentsSummary struct {
	Date         string  `json:"date"`
	Currency     string  `json:"currency"`
	Revenue      float64 `json:"revenue"`
	Transactions int     `json:"transactions"`
	Users        int     `json:"users"`
}

// PaymentsSummaryResponse buckets are per (date, currency). CurrencyState
// tells callers whether summing the items' Revenue is legitimate at all:
// "single"/"none" yes, "mixed" no (group by currency instead — a
// cross-currency sum is never produced, DATA-004).
type PaymentsSummaryResponse struct {
	Items         []PaymentsSummary `json:"items"`
	CurrencyState string            `json:"currencyState"`
	Currency      string            `json:"currency,omitempty"`
	// RevenueByCurrency is present on a "mixed" window: the per-currency
	// breakdown the caller must use instead of any combined total (DATA-004).
	RevenueByCurrency []CurrencyAmount `json:"revenueByCurrency,omitempty"`
}

type PaymentsTransactionsRequest struct {
	Page      int    `json:"page"`
	PageSize  int    `json:"pageSize"`
	GameId    string `json:"gameId" binding:"required"`
	Env       string `json:"env"`
	Status    string `json:"status"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

type PaymentTransaction struct {
	Id            string  `json:"id"`
	UserId        string  `json:"userId"`
	ProductId     string  `json:"productId"`
	Amount        float64 `json:"amount"`
	Currency      string  `json:"currency"`
	Status        string  `json:"status"`
	PaymentMethod string  `json:"paymentMethod"`
	CreatedAt     string  `json:"createdAt"`
}

type PaymentsTransactionsResponse struct {
	Items []PaymentTransaction `json:"items"`
	Total int                  `json:"total"`
	Page  int                  `json:"page"`
	Size  int                  `json:"size"`
}

// Retention analytics DTOs

type RetentionRequest struct {
	GameId    string `json:"gameId" binding:"required"`
	Env       string `json:"env"`
	Cohort    string `json:"cohort"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

type RetentionCohort struct {
	Cohort    string    `json:"cohort"`
	Users     int       `json:"users"`
	Retention []float64 `json:"retention"`
	// WindowStates is the per-window state array (DATA-005): each entry names
	// its window offset and whether it is computed / immature / unavailable,
	// so a client never renders "not mature yet" as 0%. Optional: rows written
	// before migration 0071 carry no states and fall back to the legacy
	// computed-only Retention projection.
	WindowStates []RetentionWindowState `json:"windowStates,omitempty"`
	// Timezone is the business timezone the cohort day was bucketed in (D4).
	Timezone string `json:"timezone,omitempty"`
	// ComputedAt is the last successful recompute (RFC3339, UTC).
	ComputedAt string `json:"computedAt,omitempty"`
}

// RetentionWindowState is one persisted cohort-window observation.
type RetentionWindowState struct {
	Window   int      `json:"window"`
	State    string   `json:"state"`
	Users    int      `json:"users"`
	Retained int      `json:"retained"`
	Rate     *float64 `json:"rate,omitempty"`
}

// RetentionRecomputeResponse reports one manual DATA-005 recompute pass.
type RetentionRecomputeResponse struct {
	Scopes    int `json:"scopes"`
	Persisted int `json:"persisted"`
	Failed    int `json:"failed"`
	// Error carries the joined per-scope failure text (empty on full success);
	// failed > 0 with a 200 response means the pass ran but some scopes did
	// not complete.
	Error string `json:"error,omitempty"`
}

type RetentionResponse struct {
	Cohorts []RetentionCohort `json:"cohorts"`
	// Sources declares the cohort table's origin, scope, business timezone and
	// availability (DATA-002 / D9). Rows written before migration 0071 carry no
	// per-row timezone, so this page-level declaration is the only timezone a
	// legacy row can be interpreted with.
	Sources map[string]MetricSourceMeta `json:"sources,omitempty"`
}

type LevelsRequest struct {
	GameId    string `json:"gameId" binding:"required"`
	Env       string `json:"env"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

type LevelMetrics struct {
	LevelId     string `json:"levelId"`
	Attempts    int    `json:"attempts"`
	Completions int    `json:"completions"`
	// DATA-058: completion rate is null when the window cannot support it —
	// completion-only windows (the attempts started the previous day or
	// arrive asynchronously) must not be turned into a fabricated rate via a
	// max(attempts, 1) denominator. Disclosure travels in
	// completionRateStatus ("ok" or "cross_window").
	CompletionRate *float64 `json:"completionRate"`
	// CompletionRateStatus explains the rate: "ok" (computed) or
	// "cross_window" (completions attribute to attempts outside this window;
	// rate unavailable).
	CompletionRateStatus string `json:"completionRateStatus"`
	// UnmatchedCompletions counts completion events whose attempt identity
	// has no in-window attempt (explicit cross-window attribution).
	UnmatchedCompletions int     `json:"unmatchedCompletions"`
	AvgDuration          float64 `json:"avgDuration"`
	AvgRetries           float64 `json:"avgRetries"`
}

type LevelsResponse struct {
	Levels []LevelMetrics         `json:"levels"`
	Sample map[string]interface{} `json:"sample"`
}

type LevelsEpisodesRequest struct {
	GameId    string `json:"gameId" binding:"required"`
	Env       string `json:"env"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

type EpisodeMetrics struct {
	EpisodeId      string  `json:"episodeId"`
	Players        int     `json:"players"`
	CompletionRate float64 `json:"completionRate"`
	AvgProgress    float64 `json:"avgProgress"`
}

type LevelsEpisodesResponse struct {
	Episodes []EpisodeMetrics       `json:"episodes"`
	Sample   map[string]interface{} `json:"sample"`
}

type LevelsMapsRequest struct {
	GameId    string `json:"gameId" binding:"required"`
	Env       string `json:"env"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

type MapMetrics struct {
	MapId      string      `json:"mapId"`
	HeatMap    interface{} `json:"heatMap"`
	DeathSpots interface{} `json:"deathSpots"`
}

type LevelsMapsResponse struct {
	Maps   []MapMetrics           `json:"maps"`
	Sample map[string]interface{} `json:"sample"`
}

// Additional analytics types from types.go

type AnalyticsFiltersQuery struct {
}

// Analytics filters helper functions (moved from logic/utils to avoid import cycle)

type analyticsFiltersDocument struct {
	Items     []AnalyticsFilters `json:"items"`
	UpdatedAt string             `json:"updatedAt,omitempty"`
}

// LoadAnalyticsFilters reads the stored filters from a JSON file
func LoadAnalyticsFilters(data []byte) ([]AnalyticsFilters, error) {
	if len(data) == 0 {
		return []AnalyticsFilters{}, nil
	}
	var doc analyticsFiltersDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	return normalizeAnalyticsFilters(doc.Items), nil
}

// SaveAnalyticsFilters converts filters to JSON for storage
func SaveAnalyticsFiltersJSON(items []AnalyticsFilters) ([]byte, error) {
	doc := analyticsFiltersDocument{
		Items:     normalizeAnalyticsFilters(items),
		UpdatedAt: time.Now().Format(time.RFC3339),
	}
	return json.MarshalIndent(doc, "", "  ")
}

func normalizeAnalyticsFilters(items []AnalyticsFilters) []AnalyticsFilters {
	normalized := make([]AnalyticsFilters, 0, len(items))
	seen := make(map[string]struct{})
	for _, item := range items {
		gameID := strings.TrimSpace(item.GameId)
		if gameID == "" {
			continue
		}
		if _, ok := seen[gameID]; ok {
			continue
		}
		normalized = append(normalized, AnalyticsFilters{
			GameId:  gameID,
			Filters: item.Filters,
		})
		seen[gameID] = struct{}{}
	}
	return normalized
}
