// Package contract is the single source of truth for the DATA-001 approved
// core-metrics definitions (D1-D9): player-event allowlist, online heartbeat
// set, payment status closed set, business-timezone day bucketing, and metric
// source metadata shared by ingest, the analytics worker, and the query API.
package contract

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// DefaultTimezone is the business timezone when a scope has no override (D4).
const DefaultTimezone = "UTC"

// HeartbeatWindow is the trailing window for near-real-time online users (D5).
const HeartbeatWindow = 90 * time.Second

// MaturitySlackDays is the T+3 business-day restatement window (D8).
const MaturitySlackDays = 3

// eventAliases maps OTel dotted semantic names onto canonical snake_case.
var eventAliases = map[string]string{
	"session.start": "session_start",
	"session.end":   "session_end",
	"user.login":    "login",
	"user.register": "register",
}

// playerEvents is the explicit D2 allowlist of player-generated events that
// count toward DAU/WAU/MAU and first-active-day cohorts. System/ops events
// (e.g. server_heartbeat, config_sync, worker_flush) are deliberately absent.
var playerEvents = map[string]bool{
	"login":           true,
	"register":        true,
	"session_start":   true,
	"heartbeat":       true,
	"first_active":    true,
	"level_up":        true,
	"stage_complete":  true,
	"quest_start":     true,
	"quest_progress":  true,
	"quest_complete":  true,
	"item_gain":       true,
	"item_consume":    true,
	"activity_join":   true,
	"activity_reward": true,
	"mail_claim":      true,
	"social_interact": true,
}

// Quest task lifecycle (DATA-038): the three canonical player events of one
// quest's funnel. quest_id in props identifies which quest the event belongs
// to (the entity dimension); attemptId/attempt_id optionally groups retries.
const (
	QuestEventStart    = "quest_start"
	QuestEventProgress = "quest_progress"
	QuestEventComplete = "quest_complete"
	QuestEntityProp    = "quest_id"
)

// QuestFunnelSteps returns the ordered lifecycle steps of the quest funnel.
func QuestFunnelSteps() []string {
	return []string{QuestEventStart, QuestEventProgress, QuestEventComplete}
}

// onlineEvents is the D5 heartbeat/session-start set.
var onlineEvents = map[string]bool{
	"heartbeat":     true,
	"session_start": true,
}

// Payment status closed set (D7 v1).
const (
	PaymentStatusPaid     = "paid"
	PaymentStatusRefunded = "refunded"
	PaymentStatusFailed   = "failed"
)

// Metric source kinds (D9): every aggregate response declares its origin.
const (
	SourceClickHouse   = "clickhouse"
	SourceRelational   = "relational"
	SourcePlayerReg    = "player_registry"
	ApproxExact        = "exact"
	ApproxHLL          = "hll"
	StateOK            = "ok"
	StateNoData        = "no_data"
	StateUnavailable   = "unavailable"
	StateDisabled      = "disabled"
	StatePendingSource = "pending_data_source"
)

// NormalizeEvent canonicalizes a wire event name (case/space + OTel aliases).
func NormalizeEvent(raw string) string {
	evt := strings.ToLower(strings.TrimSpace(raw))
	if canonical, ok := eventAliases[evt]; ok {
		return canonical
	}
	return evt
}

// IsPlayerEvent reports whether the event belongs to the D2 activity set.
func IsPlayerEvent(raw string) bool {
	return playerEvents[NormalizeEvent(raw)]
}

// IsOnlineEvent reports whether the event drives the D5 online set.
func IsOnlineEvent(raw string) bool {
	return onlineEvents[NormalizeEvent(raw)]
}

// EventVariants returns every raw spelling that normalizes to canonical
// (canonical first, then sorted aliases) for raw-table rebuild queries.
func EventVariants(canonical string) []string {
	canonical = NormalizeEvent(canonical)
	out := []string{canonical}
	for alias, target := range eventAliases {
		if target == canonical {
			out = append(out, alias)
		}
	}
	return out
}

// PlayerEventVariants returns every raw spelling in the D2 allowlist.
func PlayerEventVariants() []string {
	seen := map[string]bool{}
	var out []string
	for evt := range playerEvents {
		for _, v := range EventVariants(evt) {
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}

// OnlineEventVariants returns every raw spelling in the D5 online set.
func OnlineEventVariants() []string {
	seen := map[string]bool{}
	var out []string
	for evt := range onlineEvents {
		for _, v := range EventVariants(evt) {
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}

// NormalizePaymentStatus maps a wire payment status onto the D7 closed set.
// "success" is the legacy spelling of "paid" and normalizes to it.
func NormalizePaymentStatus(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case PaymentStatusPaid, "success":
		return PaymentStatusPaid, true
	case PaymentStatusRefunded:
		return PaymentStatusRefunded, true
	case PaymentStatusFailed:
		return PaymentStatusFailed, true
	default:
		return "", false
	}
}

// ResolveLocation loads an IANA timezone; empty resolves to UTC (D4).
func ResolveLocation(tz string) (*time.Location, error) {
	tz = strings.TrimSpace(tz)
	if tz == "" || strings.EqualFold(tz, DefaultTimezone) {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("invalid business timezone %q: %w", tz, err)
	}
	return loc, nil
}

// ParseScopeTimezones parses the ANALYTICS_BUSINESS_TIMEZONES JSON document
// ({"game/env":"Asia/Shanghai", "game/*":"UTC"}). An empty document yields nil
// (every scope uses the default timezone); malformed JSON yields nil and the
// caller is expected to warn and continue with the default.
func ParseScopeTimezones(raw string) (map[string]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ScopeLocation resolves the D4 business timezone for (game, env): an exact
// game/env override wins, then a game/* wildcard, then the deployment default,
// finally UTC. Invalid override values are skipped (the caller may warn).
func ScopeLocation(overrides map[string]string, defaultTZ, game, env string) *time.Location {
	for _, key := range []string{game + "/" + env, game + "/*"} {
		if tz, ok := overrides[key]; ok && strings.TrimSpace(tz) != "" {
			if loc, err := ResolveLocation(tz); err == nil {
				return loc
			}
		}
	}
	if loc, err := ResolveLocation(defaultTZ); err == nil {
		return loc
	}
	return time.UTC
}

// BusinessDay returns the business-local calendar date YYYY-MM-DD of t (D4).
func BusinessDay(t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	return t.In(loc).Format("2006-01-02")
}

// DayBoundsUTC returns the half-open UTC instant range [start, end) covering
// the business-local calendar date day in loc (D4; handles DST transitions).
func DayBoundsUTC(day string, loc *time.Location) (time.Time, time.Time, error) {
	if loc == nil {
		loc = time.UTC
	}
	d, err := time.ParseInLocation("2006-01-02", day, loc)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return d.UTC(), d.AddDate(0, 0, 1).UTC(), nil
}
