package model

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// AlertRule is a host metric alert rule (threshold evaluation).
//
// Evaluation semantics: on a report, extract the current value at the metric path and compare it with
// threshold using operator; an optional duration window (only fire after N consecutive hits within
// durationSeconds, where N = durationSeconds / report interval, simplified in engineering to consecutive
// hit count >= forCount). After firing, enter cooldown (cooldownSeconds) to avoid flooding on every 30s report.
type AlertRule struct {
	gorm.Model
	Name        string `gorm:"size:128"`
	Description string `gorm:"size:255"`
	// Metric is the metric path: cpu.usagePercent / memory.usagePercent /
	// memory.usedPercent / disk.<mountpoint>.usedPercent / custom.<key>
	Metric string `gorm:"size:128;index;not null"`
	// Operator: gt | gte | lt | lte
	Operator string `gorm:"size:8;not null"`
	// Threshold is the threshold (0-100 for percentage rules, byte count for byte rules).
	Threshold float64 `gorm:"not null"`
	// ForCount is the consecutive hit count (default 1; >=2 implements the duration window semantics).
	ForCount int `gorm:"default:1"`
	// CooldownSeconds is the cooldown window after firing, suppressing duplicate alerts (default 300).
	CooldownSeconds int `gorm:"default:300"`
	// Level: info | warning | critical
	Level   string `gorm:"size:16;default:warning"`
	Enabled bool   `gorm:"default:true"`
	// AgentFilter empty string = all agents; otherwise only matches that agent.
	AgentFilter string `gorm:"size:128;index"`
	// Scope limits game/env (empty = platform level).
	GameID string `gorm:"size:64;index"`
	Env    string `gorm:"size:64;index"`
	// Runtime state (maintained by the evaluator):
	HitCount    int        `gorm:"default:0"` // Current consecutive hit count
	LastFiredAt *time.Time // Last firing time (for cooldown checks)
	CreatedBy   string     `gorm:"size:64"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (AlertRule) TableName() string { return "alert_rules" }

// Rule constants.
const (
	AlertRuleLevelInfo     = "info"
	AlertRuleLevelWarning  = "warning"
	AlertRuleLevelCritical = "critical"
)

// AlertRuleModel provides CRUD for alert rules.
type AlertRuleModel struct {
	db *gorm.DB
}

func NewAlertRuleModel(db *gorm.DB) *AlertRuleModel {
	return &AlertRuleModel{db: db}
}

type ListAlertRulesOptions struct {
	Enabled *bool
	Metric  string
}

func (m *AlertRuleModel) List(ctx context.Context, opts ListAlertRulesOptions) ([]AlertRule, error) {
	q := m.db.WithContext(ctx).Model(&AlertRule{})
	if opts.Enabled != nil {
		q = q.Where("enabled = ?", *opts.Enabled)
	}
	if opts.Metric != "" {
		q = q.Where("metric = ?", opts.Metric)
	}
	var out []AlertRule
	err := q.Order("id ASC").Find(&out).Error
	return out, err
}

func (m *AlertRuleModel) FindByID(ctx context.Context, id uint) (*AlertRule, error) {
	var r AlertRule
	if err := m.db.WithContext(ctx).First(&r, id).Error; err != nil {
		return nil, err
	}
	return &r, nil
}

func (m *AlertRuleModel) Create(ctx context.Context, r *AlertRule) error {
	// Enabled=false is the zero value: gorm Create skips zero-value fields and lets default:true apply,
	// and after Create it backfills the struct with the default value. Remember the desired value first, then patch it.
	desired := r.Enabled
	if err := m.db.WithContext(ctx).Create(r).Error; err != nil {
		return err
	}
	return m.db.WithContext(ctx).Model(&AlertRule{}).
		Where("id = ?", r.ID).
		Update("enabled", desired).Error
}

func (m *AlertRuleModel) Update(ctx context.Context, id uint, updates map[string]interface{}) error {
	return m.db.WithContext(ctx).Model(&AlertRule{}).Where("id = ?", id).Updates(updates).Error
}

func (m *AlertRuleModel) Delete(ctx context.Context, id uint) error {
	return m.db.WithContext(ctx).Delete(&AlertRule{}, id).Error
}
