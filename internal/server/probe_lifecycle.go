package server

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/cuihairu/croupier/internal/model"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// Window -> Alert lifecycle (review §12 R3 / §13.1).
//
// Consumes probe.window events to maintain Alert rows: unavailable -> firing (idempotent upsert),
// recovered -> resolved (updates the existing row). alertID is derived stably (agent+target),
// open/close land on the same row -- structurally the same dedup semantics as the inbound webhook's
// alertID unique key, but a transition needs "update even if present", so it skips UpsertByAlertID (which dedups without updating).
//
// The failure detail sequence (probe.detail diagnostic ring) is persisted permanently with the Alert
// details when the window opens (§13.1 "the most recent N sequences at window open are persisted with
// Alert details"): the detail view is the in-memory diagnostic ring (30min retention), long-term retention
// is the Alert row details (dual-channel semantics, same approach as the existing FileTimeline).
const (
	// probeAlertKind probe alert type (Alert.Type, a grep-able closed-set identifier).
	probeAlertKind = "probe"
	// probeAlertSource probe alert source (Alert.Source).
	probeAlertSource = "probe"
	// probeWindowRecentFailures number of recent failure details persisted permanently with details
	// (§13.1: the most recent N=5 sequence).
	probeWindowRecentFailures = 5
)

// probeAlertID derives the alertID for a probe alert (review §12 R3): unique per agent+target,
// window open/close reuse the same id -- lifecycle transitions land on the same row.
func probeAlertID(agentID, target string) string {
	return "probe:" + agentID + ":" + target
}

// probeLifecycle is the Alert lifecycle consumer for probe window events.
type probeLifecycle struct {
	alerts *model.AlertModel
	sink   *probeEventSink
	logger *slog.Logger
}

func newProbeLifecycle(alerts *model.AlertModel, sink *probeEventSink, logger *slog.Logger) *probeLifecycle {
	if logger == nil {
		logger = slog.Default()
	}
	return &probeLifecycle{alerts: alerts, sink: sink, logger: logger}
}

// onWindow handles one probe.window event. When alerts is nil (not wired), it skips silently --
// the diagnostic ring already captured the evidence; a missing lifecycle wiring is not an error (consumer, not receiver).
func (l *probeLifecycle) onWindow(ctx context.Context, agentID string, ev *opsv1.AlertEvent) {
	if l == nil || l.alerts == nil || l.logger == nil {
		return
	}
	w := ev.GetWindow()
	if w == nil {
		l.logger.Warn("probe lifecycle: nil window payload", "agent_id", agentID)
		return
	}
	target := strings.TrimSpace(w.GetTarget())
	if target == "" {
		l.logger.Warn("probe lifecycle: window target required", "agent_id", agentID)
		return
	}
	details := l.buildDetails(agentID, ev)
	alertID := probeAlertID(agentID, target)

	switch strings.TrimSpace(w.GetWindowKind()) {
	case "unavailable":
		if err := l.transitionFiring(ctx, alertID, ev, w, details); err != nil {
			l.logger.Warn("probe lifecycle: firing transition failed",
				"agent_id", agentID, "target", target, "error", err)
		}
	case "recovered":
		if err := l.transitionResolved(ctx, alertID, ev, w, details); err != nil {
			l.logger.Warn("probe lifecycle: resolved transition failed",
				"agent_id", agentID, "target", target, "error", err)
		}
	default:
		l.logger.Warn("probe lifecycle: unsupported window_kind",
			"agent_id", agentID, "target", target, "window_kind", w.GetWindowKind())
	}
}

// transitionFiring unavailable -> firing: create if absent; revive as a new event if already resolved
// (status + message + details refreshed to the latest window); replay while firing -> idempotent no-op
// (reconnect replays do not produce duplicate rows).
func (l *probeLifecycle) transitionFiring(ctx context.Context, alertID string, ev *opsv1.AlertEvent, w *opsv1.ProbeWindow, details map[string]interface{}) error {
	row, err := l.alerts.FindByAlertID(ctx, alertID)
	if err != nil {
		alert := newProbeWindowAlert(alertID, ev, w, details, "firing")
		return l.alerts.Create(ctx, alert)
	}
	if row.Status == "firing" {
		return nil
	}
	return l.alerts.UpdateLifecycle(ctx, row.AlertID, "firing", probeWindowMessage(w, "firing"), details)
}

// transitionResolved recovered -> resolved: when absent (the server restarted and missed the window-open
// event) a resolved row is still written -- facts win, the window-close fact is not lost; firing -> resolved also refreshes
// message + details (the resolved row carries the full window + detail sequence, making troubleshooting self-contained).
func (l *probeLifecycle) transitionResolved(ctx context.Context, alertID string, ev *opsv1.AlertEvent, w *opsv1.ProbeWindow, details map[string]interface{}) error {
	row, err := l.alerts.FindByAlertID(ctx, alertID)
	if err != nil {
		alert := newProbeWindowAlert(alertID, ev, w, details, "resolved")
		return l.alerts.Create(ctx, alert)
	}
	if row.Status == "resolved" {
		return nil
	}
	return l.alerts.UpdateLifecycle(ctx, row.AlertID, "resolved", probeWindowMessage(w, "resolved"), details)
}

// newProbeWindowAlert assembles a probe window alert row. Scope stamping takes the event payload
// (same approach as capture alerts: the payload carries game/env; empty = platform level).
func newProbeWindowAlert(alertID string, ev *opsv1.AlertEvent, w *opsv1.ProbeWindow, details map[string]interface{}, status string) *model.Alert {
	return &model.Alert{
		AlertID:   alertID,
		Type:      probeAlertKind,
		Level:     "warning",
		Message:   probeWindowMessage(w, status),
		Source:    probeAlertSource,
		Status:    status,
		Details:   details,
		CreatedBy: "probe",
		// 4862: scope stamping comes from the event payload (the agent-side registered session matches the payload).
		// Empty = platform-level alert (globally visible).
		GameID: ev.GetGameId(),
		Env:    ev.GetEnv(),
	}
}

// probeWindowMessage builds the window alert text: Chinese (same language convention as
// evaluator/notify server-generated alerts); status and duration go into the text, details go into details.
func probeWindowMessage(w *opsv1.ProbeWindow, status string) string {
	target := w.GetTarget()
	switch status {
	case "resolved":
		return fmt.Sprintf("探针目标 %s 恢复可用（故障持续 %dms）", target, w.GetDurationMs())
	default:
		return fmt.Sprintf("探针目标 %s 探测不可用（%s）", target, w.GetSemantics())
	}
}

// buildDetails assembles the Alert details: the window's own fields plus the most recent N failure details.
func (l *probeLifecycle) buildDetails(agentID string, ev *opsv1.AlertEvent) map[string]interface{} {
	w := ev.GetWindow()
	details := map[string]interface{}{
		"kind":           "probe.window",
		"agentId":        agentID,
		"gameId":         ev.GetGameId(),
		"env":            ev.GetEnv(),
		"target":         w.GetTarget(),
		"semantics":      w.GetSemantics(),
		"targetCategory": ev.GetTargetCategory(),
		"windowKind":     w.GetWindowKind(),
		"startTsUnixMs":  w.GetStartTsUnixMs(),
		"endTsUnixMs":    w.GetEndTsUnixMs(),
		"durationMs":     w.GetDurationMs(),
		"lastReason":     w.GetLastReason(),
	}
	if l != nil && l.sink != nil {
		details["recentFailures"] = l.recentFailures(agentID, w.GetTarget(), w.GetStartTsUnixMs())
	}
	return details
}

// recentFailures returns the most recent N failure details within this window (in time order). Filter criteria:
// kind=probe.detail + matching target + at >= window start (only this window; details from
// historical windows do not leak in).
func (l *probeLifecycle) recentFailures(agentID, target string, startTs int64) []map[string]interface{} {
	if l == nil || l.sink == nil {
		return nil
	}
	var out []map[string]interface{}
	for _, ev := range l.sink.recent(agentID, 0) {
		if ev == nil || ev.GetKind() != "probe.detail" || ev.GetDetail() == nil {
			continue
		}
		d := ev.GetDetail()
		if d.GetTarget() != target || d.GetAtTsUnixMs() < startTs {
			continue
		}
		out = append(out, map[string]interface{}{
			"target":              d.GetTarget(),
			"err":                 d.GetErr(),
			"atTsUnixMs":          d.GetAtTsUnixMs(),
			"latencyMs":           d.GetLatencyMs(),
			"consecutiveFailures": d.GetConsecutiveFailures(),
			"windowOpen":          d.GetWindowOpen(),
			"targetCategory":      d.GetTargetCategory(),
			"details":             d.GetDetails(),
		})
	}
	if len(out) > probeWindowRecentFailures {
		out = out[len(out)-probeWindowRecentFailures:]
	}
	return out
}
