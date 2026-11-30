// Package alertrule implements a threshold-based alert rule engine for host metrics.
//
// Evaluation hooks into the Agent metrics reporting path (MetricsStore.Evaluator):
// on each report, extract the current value of the metric path declared by the
// rule, compare it, and once consecutive hits reach forCount outside the
// cooldown, write an Alert (alerts table) and dispatch via notify (in-app
// message/DingTalk/webhook).
//
// Metric paths:
//
//	cpu.usagePercent          CPU usage percent (0-100)
//	memory.usagePercent       memory usage percent (0-100)
//	memory.usedBytes          used memory in bytes
//	disk.<mount>.usedPercent  disk usage percent for the given mount point
//	disk.<mount>.usedBytes    used disk bytes for the given mount point
//	custom.<key>              Agent custom metric
//	probe.<target>.successRate    probe success rate (0-1; checked=0 counts as missing)
//	probe.<target>.failed         failures in this reporting window
//	probe.<target>.checked        checks in this reporting window
//	probe.<target>.latencyP95Ms   P95 latency (approximated by a 5-bucket histogram; the bucket boundary is the value)
package alertrule

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	// Alias avoids an identifier clash with the same-package test helper (func report).
	corereport "github.com/cuihairu/croupier/core/report"
	"github.com/cuihairu/croupier/internal/model"
	notify "github.com/cuihairu/croupier/internal/service/notify"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// Evaluator evaluates rules and fires alerts.
type Evaluator struct {
	rules  *model.AlertRuleModel
	alerts *model.AlertModel
	notify *notify.Service
}

// New creates an evaluator. alerts/notify may be nil (log only).
func New(rules *model.AlertRuleModel, alerts *model.AlertModel, notifySvc *notify.Service) *Evaluator {
	return &Evaluator{rules: rules, alerts: alerts, notify: notifySvc}
}

// EvaluateAgent evaluates all enabled rules against one agent report.
func (e *Evaluator) EvaluateAgent(ctx context.Context, agentID string, report *opsv1.MetricsReport) {
	if e == nil || e.rules == nil || agentID == "" || report == nil {
		return
	}
	rules, err := e.rules.List(ctx, model.ListAlertRulesOptions{Enabled: boolPtr(true)})
	if err != nil {
		slog.WarnContext(ctx, "alertrule: list rules failed", "error", err)
		return
	}
	for i := range rules {
		e.evaluateRule(ctx, &rules[i], agentID, report)
	}
}

func (e *Evaluator) evaluateRule(ctx context.Context, rule *model.AlertRule, agentID string, report *opsv1.MetricsReport) {
	// Filter by agent.
	if rule.AgentFilter != "" && rule.AgentFilter != agentID {
		return
	}
	value, ok := ExtractMetric(rule.Metric, report)
	if !ok {
		return // Missing metric (e.g. mount point absent): treat as no hit
	}
	hit := Compare(value, rule.Operator, rule.Threshold)

	forCount := rule.ForCount
	if forCount < 1 {
		forCount = 1
	}
	if hit {
		rule.HitCount++
		// Consecutive hit counts must persist across reports (evaluation is a stateless walk).
		_ = e.rules.Update(ctx, rule.ID, map[string]interface{}{"hit_count": rule.HitCount})
	} else {
		if rule.HitCount > 0 {
			// Reset the count as soon as a miss occurs.
			e.resetHits(ctx, rule)
		}
		return
	}
	if rule.HitCount < forCount {
		return
	}

	// Cooldown check.
	cooldown := time.Duration(rule.CooldownSeconds) * time.Second
	if cooldown <= 0 {
		cooldown = 5 * time.Minute
	}
	if rule.LastFiredAt != nil && time.Since(*rule.LastFiredAt) < cooldown {
		return
	}

	e.fire(ctx, rule, agentID, value)
}

func (e *Evaluator) resetHits(ctx context.Context, rule *model.AlertRule) {
	rule.HitCount = 0
	_ = e.rules.Update(ctx, rule.ID, map[string]interface{}{"hit_count": 0})
}

func (e *Evaluator) fire(ctx context.Context, rule *model.AlertRule, agentID string, value float64) {
	now := time.Now().UTC()
	rule.HitCount = 0
	rule.LastFiredAt = &now
	_ = e.rules.Update(ctx, rule.ID, map[string]interface{}{"hit_count": 0, "last_fired_at": now})

	msg := fmt.Sprintf("%s: agent=%s %s %s %.2f（当前 %.2f）",
		rule.Name, agentID, rule.Metric, describeOperator(rule.Operator), rule.Threshold, value)

	alert := &model.Alert{
		AlertID: fmt.Sprintf("rule-%d-%d", rule.ID, now.Unix()),
		Type:    "metric." + rule.Metric,
		Level:   rule.Level,
		Message: msg,
		Source:  "rule:" + rule.Name,
		Status:  "firing",
		Details: map[string]interface{}{
			"ruleId": rule.ID, "agentId": agentID, "metric": rule.Metric,
			"operator": rule.Operator, "threshold": rule.Threshold, "value": value,
		},
		CreatedBy: "alertrule",
		// 4862: alerts inherit the rule's scope (empty = platform-level, globally visible).
		GameID: rule.GameID,
		Env:    rule.Env,
	}
	if e.alerts != nil {
		if err := e.alerts.Create(ctx, alert); err != nil {
			slog.WarnContext(ctx, "alertrule: create alert failed", "error", err)
		}
	}
	if e.notify != nil {
		e.notify.Dispatch(ctx, notify.Event{
			Type:     "alert.fired",
			Title:    "[告警] " + rule.Name,
			Message:  msg,
			Priority: levelToPriority(rule.Level),
			Data: map[string]interface{}{
				"ruleId": rule.ID, "agentId": agentID, "level": rule.Level,
			},
		})
	}
	slog.Warn("alertrule: fired", "rule", rule.Name, "agent", agentID, "value", value)
}

// ExtractMetricFromName validates the shape of a metric path (no report needed).
// Valid forms: cpu.usagePercent / memory.usagePercent / memory.usedBytes /
// disk.<mount>.<usedPercent|usedBytes> / custom.<key> /
// probe.<target>.<successRate|failed|checked|latencyP95Ms>
func ExtractMetricFromName(path string) (string, error) {
	path = strings.TrimSpace(path)
	switch {
	case path == "cpu.usagePercent", path == "memory.usagePercent", path == "memory.usedBytes":
		return path, nil
	case strings.HasPrefix(path, "disk."):
		rest := strings.TrimPrefix(path, "disk.")
		field, mount, ok := splitDiskPath(rest)
		if !ok || mount == "" {
			return "", fmt.Errorf("非法磁盘指标 %q（期望 disk.<挂载点>.usedPercent|usedBytes）", path)
		}
		if field != "usedPercent" && field != "usedBytes" {
			return "", fmt.Errorf("非法磁盘指标字段 %q（仅支持 usedPercent/usedBytes）", field)
		}
		return path, nil
	case strings.HasPrefix(path, "custom."):
		key := strings.TrimPrefix(path, "custom.")
		if key == "" {
			return "", fmt.Errorf("custom 指标缺少 key")
		}
		return path, nil
	case strings.HasPrefix(path, "probe."):
		rest := strings.TrimPrefix(path, "probe.")
		field, target, ok := splitProbePath(rest)
		if !ok || target == "" {
			return "", fmt.Errorf("非法探测指标 %q（期望 probe.<目标>.successRate|failed|checked|latencyP95Ms）", path)
		}
		// Use an explicit closed set for field-name validation (probeStatValue cannot
		// serve here: successRate returns missing when checked=0, confusing it with
		// an unknown field).
		if !slices.Contains(probeStatFields, field) {
			return "", fmt.Errorf("非法探测指标字段 %q（仅支持 successRate/failed/checked/latencyP95Ms）", field)
		}
		return path, nil
	default:
		return "", fmt.Errorf("非法指标路径 %q（支持 cpu.usagePercent / memory.* / disk.* / custom.* / probe.<target>.<field>）", path)
	}
}

// ExtractMetric extracts the current value of a metric path from a report.
func ExtractMetric(path string, report *opsv1.MetricsReport) (float64, bool) {
	path = strings.TrimSpace(path)
	switch {
	case path == "cpu.usagePercent":
		return report.GetCpu().GetUsagePercent(), report.GetCpu() != nil
	case path == "memory.usagePercent":
		m := report.GetMemory()
		if m == nil || m.GetTotalBytes() == 0 {
			return 0, false
		}
		return float64(m.GetUsedBytes()) / float64(m.GetTotalBytes()) * 100, true
	case path == "memory.usedBytes":
		m := report.GetMemory()
		return float64(m.GetUsedBytes()), m != nil
	case strings.HasPrefix(path, "disk."):
		rest := strings.TrimPrefix(path, "disk.")
		field, mount, found := splitDiskPath(rest)
		if !found {
			return 0, false
		}
		for _, d := range report.GetDisks() {
			if d.GetMountPoint() != mount {
				continue
			}
			switch field {
			case "usedPercent":
				return d.GetUsagePercent(), true
			case "usedBytes":
				return float64(d.GetUsedBytes()), true
			}
		}
		return 0, false
	case strings.HasPrefix(path, "custom."):
		key := strings.TrimPrefix(path, "custom.")
		v, ok := report.GetCustom()[key]
		return v, ok
	case strings.HasPrefix(path, "probe."):
		rest := strings.TrimPrefix(path, "probe.")
		field, target, found := splitProbePath(rest)
		if !found {
			return 0, false
		}
		for _, st := range report.GetProbeStats() {
			if st.GetTarget() != target {
				continue
			}
			return probeStatValue(st, field)
		}
		return 0, false
	default:
		return 0, false
	}
}

// splitProbePath parses "<target>.<field>" (target may contain : and .; split
// with LastIndex the same way as splitDiskPath).
func splitProbePath(rest string) (field, target string, ok bool) {
	idx := strings.LastIndex(rest, ".")
	if idx <= 0 || idx == len(rest)-1 {
		return "", "", false
	}
	return rest[idx+1:], rest[:idx], true
}

// probeStatFields is the closed set of probe metric fields (shared by name
// validation and probeStatValue; changes must be kept in sync).
var probeStatFields = []string{"successRate", "failed", "checked", "latencyP95Ms"}

// probeStatValue extracts a probe statistics field. checked=0 (no samples in
// this window) counts as a missing metric (evaluation skips it) — "not measured"
// is not "all successful". With st nil, only field-name recognition is performed
// (exception: successRate treats nil like checked=0 as missing; use
// probeStatFields for name validation).
func probeStatValue(st *opsv1.ProbeStats, field string) (float64, bool) {
	switch field {
	case "successRate":
		if st == nil || st.GetChecked() == 0 {
			return 0, false
		}
		return st.GetSuccessRate(), true
	case "failed":
		if st == nil {
			return 0, true
		}
		return float64(st.GetFailed()), true
	case "checked":
		if st == nil {
			return 0, true
		}
		return float64(st.GetChecked()), true
	case "latencyP95Ms":
		if st == nil {
			return 0, true
		}
		return latencyP95Ms(st.GetLatencyBuckets())
	default:
		return 0, false
	}
}

// latencyP95Ms estimates P95 from a 5-bucket histogram (bucket-granularity
// approximation): buckets hold the sample count in each interval (not cumulative;
// boundaries [50,200,1000,5000]ms plus an overflow bucket, matching
// core/report.LatencyBucketBoundaries). Returns the bucket boundary where the
// cumulative share first reaches 95%; if all samples fall in the overflow bucket
// (>5s), returns 5000 (a lower bound — the true >5s value cannot be recovered
// from the buckets). With no samples, ok=false.
func latencyP95Ms(buckets []int64) (float64, bool) {
	var total int64
	for _, b := range buckets {
		total += b
	}
	if total == 0 {
		return 0, false
	}
	reach := float64(total) * 0.95
	var cum int64
	for i, b := range buckets {
		cum += b
		if float64(cum) >= reach {
			if i < len(corereport.LatencyBucketBoundaries) {
				return float64(corereport.LatencyBucketBoundaries[i]), true
			}
			return float64(corereport.LatencyBucketBoundaries[len(corereport.LatencyBucketBoundaries)-1]), true
		}
	}
	return 0, false
}

// splitDiskPath parses "<mount>.<field>" (mount may contain / and -).
func splitDiskPath(rest string) (field, mount string, ok bool) {
	idx := strings.LastIndex(rest, ".")
	if idx <= 0 || idx == len(rest)-1 {
		return "", "", false
	}
	return rest[idx+1:], rest[:idx], true
}

// Compare compares value with threshold.
func Compare(value float64, operator string, threshold float64) bool {
	switch operator {
	case "gt":
		return value > threshold
	case "gte":
		return value >= threshold
	case "lt":
		return value < threshold
	case "lte":
		return value <= threshold
	default:
		return false
	}
}

func describeOperator(op string) string {
	switch op {
	case "gt":
		return ">"
	case "gte":
		return ">="
	case "lt":
		return "<"
	case "lte":
		return "<="
	}
	return op
}

func levelToPriority(level string) string {
	switch level {
	case model.AlertRuleLevelCritical:
		return "urgent"
	case model.AlertRuleLevelWarning:
		return "high"
	default:
		return "normal"
	}
}

func boolPtr(b bool) *bool { return &b }
