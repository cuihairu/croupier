package model

import (
	"context"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// Incident incident record (docs/design/incident-reports.md §2.2): three
// entry points — manual registration / external API / auto-source one-click
// conversion — linked to a configured category (functional domain) by
// category_id. Stored in the meta DB (cross-game aggregate reporting is the
// main use case, game_id is only a filter column).
type Incident struct {
	gorm.Model
	IncidentKey *string `gorm:"size:128;uniqueIndex:uidx_incidents_key"` // idempotency key; NULL for manual registration (unique index allows multiple NULLs), required for external/auto sources
	Title       string  `gorm:"size:255;not null"`
	CategoryID  uint    `gorm:"index"`
	Subcategory string  `gorm:"size:64"`
	Severity    string  `gorm:"size:16;index"`
	Status      string  `gorm:"size:16;index"`
	Source      string  `gorm:"size:32;index"` // manual|external|alert|cicd|probe|supervisor|bug
	// Responsibility attribution (snapshot at registration; execlog retention is
	// limited, attribution is not looked up retroactively)
	ResponsibleType string `gorm:"size:16;index"` // agent|operator|change|unknown
	ResponsibleID   string `gorm:"size:255;index"`
	// Timeline (basis for duration metrics: impact duration / MTTR)
	DetectedAt time.Time `gorm:"index"`
	ResolvedAt *time.Time
	// Associations
	GameID     string            `gorm:"size:64;index"`
	Env        string            `gorm:"size:64;index"`
	ExecLogIDs JSON              `gorm:"type:json"` // list of related execution_logs.ID (traceability references)
	RefType    string            `gorm:"size:32"`   // alert|cicd_build|bug|probe_window|supervisor_event
	RefID      string            `gorm:"size:128;index"`
	Details    datatypes.JSONMap `gorm:"type:json"`
	CreatedBy  string            `gorm:"size:64"` // manual=operator; external=token name
}

func (Incident) TableName() string { return "incidents" }

// Incident state machine: open → acknowledged → resolved; resolved can be
// reopened (clears ResolvedAt).
const (
	IncidentStatusOpen         = "open"
	IncidentStatusAcked        = "acknowledged"
	IncidentStatusResolved     = "resolved"
	IncidentSeverityInfo       = "info"
	IncidentSeverityWarning    = "warning"
	IncidentSeverityCritical   = "critical"
	IncidentSourceManual       = "manual"
	IncidentSourceExternal     = "external"
	IncidentSourceAlert        = "alert"
	IncidentSourceCicd         = "cicd"
	IncidentSourceProbe        = "probe"
	IncidentSourceSupervisor   = "supervisor"
	IncidentSourceBug          = "bug"
	IncidentRespAgent          = "agent"
	IncidentRespOperator       = "operator"
	IncidentRespChange         = "change"
	IncidentRespUnknown        = "unknown"
	IncidentRefAlert           = "alert"
	IncidentRefCicdBuild       = "cicd_build"
	IncidentRefBug             = "bug"
	IncidentRefProbeWindow     = "probe_window"
	IncidentRefSupervisorEvent = "supervisor_event"
)

// ValidIncidentStatuses / ValidIncidentSeverities / ValidIncidentSources /
// ValidIncidentRespTypes / ValidIncidentRefTypes are closed-set validation
// tables for registration and transitions.
var (
	ValidIncidentStatuses = map[string]struct{}{
		IncidentStatusOpen: {}, IncidentStatusAcked: {}, IncidentStatusResolved: {},
	}
	ValidIncidentSeverities = map[string]struct{}{
		IncidentSeverityInfo: {}, IncidentSeverityWarning: {}, IncidentSeverityCritical: {},
	}
	ValidIncidentSources = map[string]struct{}{
		IncidentSourceManual: {}, IncidentSourceExternal: {}, IncidentSourceAlert: {},
		IncidentSourceCicd: {}, IncidentSourceProbe: {}, IncidentSourceSupervisor: {},
		IncidentSourceBug: {},
	}
	ValidIncidentRespTypes = map[string]struct{}{
		IncidentRespAgent: {}, IncidentRespOperator: {}, IncidentRespChange: {}, IncidentRespUnknown: {},
	}
	ValidIncidentRefTypes = map[string]struct{}{
		IncidentRefAlert: {}, IncidentRefCicdBuild: {}, IncidentRefBug: {},
		IncidentRefProbeWindow: {}, IncidentRefSupervisorEvent: {},
	}
)

// IncidentQueryOptions controls incident list filtering.
type IncidentQueryOptions struct {
	PaginationOptions
	CategoryID      uint
	Subcategory     string
	Status          string
	Severity        string
	Source          string
	ResponsibleType string
	ResponsibleID   string
	GameID          string
	Env             string
	// GameIDs/Envs are set filters (AUD-036 token game/env allowed surface):
	// when non-empty they filter by IN, coexisting with the GameID/Env single
	// value (single value takes precedence over the set, see List).
	GameIDs []string
	Envs    []string
	From    *time.Time
	To      *time.Time
}

// IncidentModel provides data access for incidents.
type IncidentModel struct {
	db *gorm.DB
}

func NewIncidentModel(db *gorm.DB) *IncidentModel {
	return &IncidentModel{db: db}
}

func (m *IncidentModel) Create(ctx context.Context, row *Incident) error {
	return m.db.WithContext(ctx).Create(row).Error
}

func (m *IncidentModel) Get(ctx context.Context, id uint) (*Incident, error) {
	var row Incident
	if err := m.db.WithContext(ctx).First(&row, id).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// FindByKey gets an incident by idempotency key (external API idempotent replay check).
func (m *IncidentModel) FindByKey(ctx context.Context, key string) (*Incident, error) {
	var row Incident
	err := m.db.WithContext(ctx).Where("incident_key = ?", key).First(&row).Error
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (m *IncidentModel) Update(ctx context.Context, id uint, updates map[string]interface{}) error {
	return m.db.WithContext(ctx).Model(&Incident{}).Where("id = ?", id).Updates(updates).Error
}

// List queries incidents by filter with pagination (detected_at descending).
func (m *IncidentModel) List(ctx context.Context, opts IncidentQueryOptions) ([]Incident, int64, error) {
	opts.Normalize()
	query := m.db.WithContext(ctx).Model(&Incident{})
	if opts.CategoryID != 0 {
		query = query.Where("category_id = ?", opts.CategoryID)
	}
	if opts.Subcategory != "" {
		query = query.Where("subcategory = ?", opts.Subcategory)
	}
	if opts.Status != "" {
		query = query.Where("status = ?", opts.Status)
	}
	if opts.Severity != "" {
		query = query.Where("severity = ?", opts.Severity)
	}
	if opts.Source != "" {
		query = query.Where("source = ?", opts.Source)
	}
	if opts.ResponsibleType != "" {
		query = query.Where("responsible_type = ?", opts.ResponsibleType)
	}
	if opts.ResponsibleID != "" {
		query = query.Where("responsible_id = ?", opts.ResponsibleID)
	}
	if opts.GameID != "" {
		query = query.Where("game_id = ?", opts.GameID)
	}
	if opts.Env != "" {
		query = query.Where("env = ?", opts.Env)
	}
	if len(opts.GameIDs) > 0 {
		query = query.Where("game_id IN ?", opts.GameIDs)
	}
	if len(opts.Envs) > 0 {
		query = query.Where("env IN ?", opts.Envs)
	}
	if opts.From != nil {
		query = query.Where("detected_at >= ?", *opts.From)
	}
	if opts.To != nil {
		query = query.Where("detected_at < ?", *opts.To)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []Incident
	err := query.Order("detected_at DESC, id DESC").
		Offset(opts.Offset()).Limit(opts.PageSize).Find(&rows).Error
	return rows, total, err
}

// ReassignCategory merges all incidents under one category into the target category (category deletion cascade).
func (m *IncidentModel) ReassignCategory(ctx context.Context, fromID, toID uint) error {
	return m.db.WithContext(ctx).Model(&Incident{}).
		Where("category_id = ?", fromID).
		Update("category_id", toID).Error
}

// CountByCategory counts incidents under a category (deletion cascade hint).
func (m *IncidentModel) CountByCategory(ctx context.Context, categoryID uint) (int64, error) {
	var count int64
	err := m.db.WithContext(ctx).Model(&Incident{}).
		Where("category_id = ?", categoryID).Count(&count).Error
	return count, err
}
