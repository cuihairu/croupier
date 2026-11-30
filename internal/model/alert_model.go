package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// AlertModel provides CRUD operations for alerts and silences.
type AlertModel struct {
	db *gorm.DB
}

// NewAlertModel creates a new alert model helper.
func NewAlertModel(db *gorm.DB) *AlertModel {
	return &AlertModel{db: db}
}

// ListAlertsOptions controls filtering/pagination.
type ListAlertsOptions struct {
	PaginationOptions
	Level  string
	Status string
	Source string
	// HandleStatus workflow status filter (pending/acknowledged/ignored/escalated).
	HandleStatus string
	// ExcludeSources excluded alert sources: /ops/alerts is the infrastructure
	// alert center; function-domain business alerts (source=contract schema
	// breaking changes) are shown by function-domain diagnostics and are not
	// mixed into the ops alert list.
	ExcludeSources []string
	// GameID/Env scope filter (4862). When non-empty:
	//   (game_id = ? AND env = ?) OR (game_id = '' AND env = '')
	// that is, alerts in the current scope + platform-level alerts (globally
	// visible). When empty, no filter (global view; dashboard alert page
	// /api/v1/alerts has no scope). Passed in by the service layer from
	// GameScopeFromContext; the model layer does not read ctx scope
	// (internal/model cannot import internal/svc — import cycle).
	ScopeGameID string
	ScopeEnv    string
}

// Create inserts a new alert.
func (m *AlertModel) Create(ctx context.Context, alert *Alert) error {
	return m.db.WithContext(ctx).Create(alert).Error
}

// UpsertByAlertID writes idempotently by the alert_id unique key (inbound
// webhook dedup): a repeat push with the same alert_id returns the existing
// row (dedup) without inserting again. Returns (row, created, error).
func (m *AlertModel) UpsertByAlertID(ctx context.Context, alert *Alert) (row *Alert, created bool, err error) {
	existing, err := m.FindByAlertID(ctx, alert.AlertID)
	if err == nil {
		return existing, false, nil
	}
	if !strings.Contains(err.Error(), "not found") {
		return nil, false, err
	}
	if err := m.Create(ctx, alert); err != nil {
		return nil, false, err
	}
	return alert, true, nil
}

// FindByAlertID returns alert by external alert id.
func (m *AlertModel) FindByAlertID(ctx context.Context, alertID string) (*Alert, error) {
	if strings.TrimSpace(alertID) == "" {
		return nil, errors.New("alert_id is required")
	}
	var alert Alert
	if err := m.db.WithContext(ctx).
		Where("alert_id = ?", alertID).
		First(&alert).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("alert %s not found", alertID)
		}
		return nil, err
	}
	return &alert, nil
}

// UpdateStatus updates alert status.
func (m *AlertModel) UpdateStatus(ctx context.Context, id uint, status string) error {
	return m.db.WithContext(ctx).
		Model(&Alert{}).
		Where("id = ?", id).
		Update("status", status).Error
}

// UpdateLifecycle persists a lifecycle transition in one shot: status +
// message + details updated in a single statement (no half state), located
// by the alert_id idempotency key. details must use datatypes.JSONMap to be
// serialized by Valuer (a bare map direct update is not accepted by the driver).
func (m *AlertModel) UpdateLifecycle(ctx context.Context, alertID, status, message string, details map[string]interface{}) error {
	if strings.TrimSpace(alertID) == "" {
		return errors.New("alert_id is required")
	}
	return m.db.WithContext(ctx).
		Model(&Alert{}).
		Where("alert_id = ?", alertID).
		Updates(map[string]interface{}{
			"status":  status,
			"message": message,
			"details": datatypes.JSONMap(details),
		}).Error
}

// HandleTransition workflow-transition audit payload (handled_at is read from
// the server's database clock, not trusted from the client).
type HandleTransition struct {
	HandleStatus  string
	HandledBy     string
	HandledRemark string
}

// UpdateHandling applies a risk-event workflow transition: handle_status +
// handler/remark/timestamp persisted in one write (audit fields in the same
// transaction, no half state).
func (m *AlertModel) UpdateHandling(ctx context.Context, id uint, t HandleTransition) error {
	now := NowUTC()
	return m.db.WithContext(ctx).
		Model(&Alert{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"handle_status":  t.HandleStatus,
			"handled_by":     t.HandledBy,
			"handled_remark": t.HandledRemark,
			"handled_at":     now,
		}).Error
}

// List returns paginated alerts.
func (m *AlertModel) List(ctx context.Context, opts ListAlertsOptions) ([]Alert, int64, error) {
	opts.Normalize()

	var (
		items []Alert
		total int64
	)

	query := m.db.WithContext(ctx).Model(&Alert{})

	if opts.Level != "" {
		query = query.Where("level = ?", opts.Level)
	}
	if opts.Status != "" {
		query = query.Where("status = ?", opts.Status)
	}
	if opts.HandleStatus != "" {
		query = query.Where("handle_status = ?", opts.HandleStatus)
	}
	if opts.Source != "" {
		query = query.Where("source = ?", opts.Source)
	}
	if len(opts.ExcludeSources) > 0 {
		query = query.Where("source NOT IN ?", opts.ExcludeSources)
	}
	// 4862 scope filter: when game_id/env are both non-empty, current scope alerts
	// + platform-level (empty game_id/env) alerts; when either is empty, no
	// filter (global view, dashboard alert page). Platform-level alerts may
	// have game_id/env as an empty string or NULL.
	if opts.ScopeGameID != "" && opts.ScopeEnv != "" {
		query = query.Where(
			"(game_id = ? AND env = ?) OR ((game_id = '' OR game_id IS NULL) AND (env = '' OR env IS NULL))",
			opts.ScopeGameID, opts.ScopeEnv,
		)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err := query.
		Offset(opts.Offset()).
		Limit(opts.PageSize).
		Order("created_at DESC").
		Find(&items).Error; err != nil {
		return nil, 0, err
	}

	return items, total, nil
}

// CreateSilence records a new silence window.
func (m *AlertModel) CreateSilence(ctx context.Context, silence *AlertSilence) error {
	if silence.ExpiresAt.IsZero() && silence.DurationMinute > 0 {
		silence.ExpiresAt = NowUTC().Add(time.Duration(silence.DurationMinute) * time.Minute)
	}
	return m.db.WithContext(ctx).Create(silence).Error
}

// ListSilencesOptions filters silence entries.
type ListSilencesOptions struct {
	ActiveOnly bool
}

// ListSilences returns alert silences.
func (m *AlertModel) ListSilences(ctx context.Context, opts ListSilencesOptions) ([]AlertSilence, error) {
	query := m.db.WithContext(ctx).Model(&AlertSilence{})
	if opts.ActiveOnly {
		query = query.Where("expires_at > ?", NowUTC())
	}

	var silences []AlertSilence
	if err := query.Order("created_at DESC").Find(&silences).Error; err != nil {
		return nil, err
	}
	return silences, nil
}

// DeleteSilence removes silence entry by ID.
func (m *AlertModel) DeleteSilence(ctx context.Context, silenceID uint) error {
	return m.db.WithContext(ctx).Where("id = ?", silenceID).Delete(&AlertSilence{}).Error
}

// BootstrapAlerts ensures seed data for testing/dev.
func (m *AlertModel) BootstrapAlerts(ctx context.Context, alerts []Alert) error {
	for _, alert := range alerts {
		if alert.AlertID == "" {
			continue
		}
		var existing Alert
		if err := m.db.WithContext(ctx).Where("alert_id = ?", alert.AlertID).First(&existing).Error; err == nil {
			continue
		}
		if err := m.Create(ctx, &alert); err != nil {
			return err
		}
	}
	return nil
}

// PruneExpiredSilences removes expired silences.
func (m *AlertModel) PruneExpiredSilences(ctx context.Context) error {
	return m.db.WithContext(ctx).
		Where("expires_at <= ?", NowUTC()).
		Delete(&AlertSilence{}).Error
}

// FindByIDs returns alerts indexed by their primary key.
func (m *AlertModel) FindByIDs(ctx context.Context, ids []uint) (map[uint]*Alert, error) {
	result := make(map[uint]*Alert)
	if len(ids) == 0 {
		return result, nil
	}

	var alerts []Alert
	if err := m.db.WithContext(ctx).
		Where("id IN ?", ids).
		Find(&alerts).Error; err != nil {
		return nil, err
	}

	for i := range alerts {
		alert := alerts[i]
		result[alert.ID] = &alerts[i]
	}
	return result, nil
}
