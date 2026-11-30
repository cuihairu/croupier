package costcontrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	notify "github.com/cuihairu/croupier/internal/service/notify"
	"gorm.io/gorm"
)

// IdleEvaluator evaluates per-agent idle state (low-load detection).
type IdleEvaluator struct {
	Policy IdlePolicy
	// Metrics queries an agent's recent CPU usage (nil=no data source, all treated as unknown).
	Metrics func(agentID string, since time.Time) ([]float64, bool)
	// Now injects the clock (for tests).
	Now func() time.Time
}

// NewIdleEvaluator builds an idle evaluator (normalizes the policy).
func NewIdleEvaluator(policy IdlePolicy, metrics func(string, time.Time) ([]float64, bool)) *IdleEvaluator {
	policy.Normalize()
	if metrics == nil {
		metrics = func(string, time.Time) ([]float64, bool) { return nil, false }
	}
	return &IdleEvaluator{Policy: policy, Metrics: metrics, Now: time.Now}
}

// IdleState is the per-agent idle verdict.
type IdleState struct {
	AgentID    string  `json:"agentId"`
	Idle       bool    `json:"idle"`
	IdleHours  float64 `json:"idleHours"`
	Reason     string  `json:"reason,omitempty"`
	Actionable bool    `json:"actionable"`
}

// Evaluate judges whether an agent is idle (CPU below threshold for >= IdleHours).
// No data source / no recent samples counts as unknown (Idle=false, no misjudgment).
func (e *IdleEvaluator) Evaluate(agentID string, latestAt time.Time) IdleState {
	if agentID == "" {
		return IdleState{AgentID: agentID}
	}
	if e.Metrics == nil {
		return IdleState{AgentID: agentID, Reason: "metrics unavailable"}
	}
	window := time.Duration(e.Policy.IdleHours * float64(time.Hour))
	cpus, ok := e.Metrics(agentID, latestAt.Add(-window))
	if !ok || len(cpus) == 0 {
		return IdleState{AgentID: agentID, Reason: "no recent samples"}
	}
	// Idle only if every sample in the window is below threshold (conservative: any over-threshold sample cancels).
	low := 0
	for _, v := range cpus {
		if v >= e.Policy.CPUThreshold {
			return IdleState{AgentID: agentID, Idle: false, Reason: "cpu above threshold"}
		}
		low++
	}
	if low == 0 {
		return IdleState{AgentID: agentID, Idle: false, Reason: "cpu above threshold"}
	}
	idleHours := float64(low) * 0.25 // converted at a 15s sample reporting interval (rough estimate)
	if idleHours > e.Policy.IdleHours {
		idleHours = e.Policy.IdleHours
	}
	return IdleState{
		AgentID: agentID, Idle: true, IdleHours: idleHours,
		Actionable: e.Policy.Enabled && e.Policy.AutoDestroy,
		Reason:     fmt.Sprintf("cpu < %.1f%% for %d samples", e.Policy.CPUThreshold, low),
	}
}

// IdleSummary does batch idle evaluation.
func (e *IdleEvaluator) IdleSummary(agentIDs []string, latestAt time.Time) map[string]IdleState {
	out := make(map[string]IdleState, len(agentIDs))
	for _, id := range agentIDs {
		out[id] = e.Evaluate(id, latestAt)
	}
	return out
}

// BudgetAlert is the budget alert payload.
type BudgetAlert struct {
	GameID        string  `json:"gameId"`
	Env           string  `json:"env"`
	MonthlyUSD    float64 `json:"monthlyUsd"`
	SpentUSD      float64 `json:"spentUsd"`
	ThresholdPct  float64 `json:"thresholdPct"`
	OverThreshold bool    `json:"overThreshold"`
}

// BudgetEvaluator evaluates monthly budget usage.
type BudgetEvaluator struct {
	// Store reads budget config (nil=no config).
	Store *model.CostBudgetModel
	// Notify dispatches notifications (nil=skip).
	Notify *notify.Service
	// ThresholdPct is the trigger threshold (default 80).
	ThresholdPct float64
}

// Evaluate evaluates the budget for a given scope (spent is aggregated by game/env and passed in).
// Triggers a notification over threshold; returns nil when no budget is configured (not a failure).
func (e *BudgetEvaluator) Evaluate(ctx context.Context, gameID, env string, spentUSD float64) (*BudgetAlert, error) {
	if e == nil || e.Store == nil {
		return nil, nil
	}
	b, err := e.Store.Get(ctx, gameID, env)
	if err != nil {
		// Only "not configured" returns nil; real DB errors must propagate, or budget alerts fail silently.
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("cost budget get: %w", err)
		}
		return nil, nil
	}
	if b == nil || b.MonthlyUSD <= 0 {
		return nil, nil
	}
	pct := spentUSD / b.MonthlyUSD * 100
	threshold := e.ThresholdPct
	if threshold <= 0 {
		threshold = 80
	}
	alert := &BudgetAlert{
		GameID: gameID, Env: env, MonthlyUSD: b.MonthlyUSD,
		SpentUSD: spentUSD, ThresholdPct: threshold, OverThreshold: pct >= threshold,
	}
	if alert.OverThreshold && e.Notify != nil {
		var channels []string
		_ = json.Unmarshal([]byte(b.NotifyChannelsJSON), &channels)
		e.Notify.Dispatch(ctx, notify.Event{
			Type:     "cost.budget",
			Title:    "[预算告警] " + gameID + "/" + env,
			Message:  fmt.Sprintf("本月已用 $%.2f / 预算 $%.2f (%.0f%%)", spentUSD, b.MonthlyUSD, pct),
			Priority: "warning",
			Channels: channels,
			Data: map[string]interface{}{
				"gameId": gameID, "env": env, "spentUsd": spentUSD,
				"monthlyUsd": b.MonthlyUSD, "pct": pct,
			},
		})
	}
	return alert, nil
}

// AggregateByScope aggregates run costs by (game/env).
func AggregateByScope(runs []model.ProvisionRun, now time.Time) map[string]float64 {
	out := map[string]float64{}
	for i := range runs {
		r := &runs[i]
		var spec struct {
			InstanceType string `json:"instanceType"`
		}
		_ = json.Unmarshal(r.SpecJSON, &spec)
		rate, known := Rate(r.Provider, spec.InstanceType)
		if !known {
			continue
		}
		uptime := now.Sub(r.CreatedAt).Hours()
		if uptime < 0 {
			uptime = 0
		}
		key := r.GameID + "/" + r.Env
		out[key] += rate * uptime
	}
	return out
}
