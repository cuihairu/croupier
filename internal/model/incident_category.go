package model

import (
	"context"
	"encoding/json"
	"errors"

	"gorm.io/gorm"
)

// IncidentCategory is an incident category (functional domain) of the incident reporting system, fully
// configurable in the database: name, leader, subcategory allowlist, visibility scope, and enabled state
// are all editable; slug cannot be changed after row creation (external APIs and report payloads reference it stably by slug). Design: docs/design/incident-reports.md §2.1/§3.
type IncidentCategory struct {
	gorm.Model
	Name          string `gorm:"size:64;not null;uniqueIndex:uidx_incident_categories_name"`
	Slug          string `gorm:"size:64;not null;uniqueIndex:uidx_incident_categories_slug"`
	Sort          int
	Leader        string `gorm:"size:64;index"`
	Subcategories JSON   `gorm:"type:json"` // Subcategory allowlist (string array, empty = no subcategory restriction)
	Audience      JSON   `gorm:"type:json"` // Visibility scope {roles:[], users:[]}
	Enabled       bool
	Builtin       bool // Marker for the uncategorized and seed rows; uncategorized cannot be deleted and slug cannot be changed
}

func (IncidentCategory) TableName() string { return "incident_categories" }

// Category slug stable identifier (seed value; name/leader/subcategories are editable, slug is not).
const (
	IncidentCatUncategorized = "uncategorized"
	IncidentCatFrontend      = "frontend"
	IncidentCatClient        = "client"
	IncidentCatArt           = "art"
	IncidentCatDesign        = "design"
	IncidentCatQA            = "qa"
	IncidentCatOps           = "ops"
)

// incidentCategorySeed is the seeding definition for one default category.
type incidentCategorySeed struct {
	Slug          string
	Name          string
	Sort          int
	Builtin       bool
	Subcategories []string
}

// incidentCategorySeeds are the default categories shared by the 0040 migration and first startup
// (uncategorized fallback + six functional domains). The subcategory allowlists are initial samples; they are edited later in the settings page.
func incidentCategorySeeds() []incidentCategorySeed {
	return []incidentCategorySeed{
		{Slug: IncidentCatUncategorized, Name: "未分类", Sort: 0, Builtin: true},
		{Slug: IncidentCatFrontend, Name: "前端", Sort: 1, Builtin: true},
		{Slug: IncidentCatClient, Name: "客户端", Sort: 2, Builtin: true,
			Subcategories: []string{"崩溃", "性能", "网络"}},
		{Slug: IncidentCatArt, Name: "美术", Sort: 3, Builtin: true},
		{Slug: IncidentCatDesign, Name: "策划", Sort: 4, Builtin: true},
		{Slug: IncidentCatQA, Name: "测试", Sort: 5, Builtin: true},
		{Slug: IncidentCatOps, Name: "运维", Sort: 6, Builtin: true,
			Subcategories: []string{"部署", "配置", "探活", "编译"}},
	}
}

// SeedIncidentCategories idempotent seeding: insert only when a row is missing by slug; existing rows are not modified.
func SeedIncidentCategories(ctx context.Context, db *gorm.DB) error {
	m := NewIncidentCategoryModel(db)
	for _, seed := range incidentCategorySeeds() {
		var count int64
		if err := m.db.WithContext(ctx).Model(&IncidentCategory{}).
			Where("slug = ?", seed.Slug).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			continue
		}
		row := &IncidentCategory{
			Name:    seed.Name,
			Slug:    seed.Slug,
			Sort:    seed.Sort,
			Enabled: true,
			Builtin: seed.Builtin,
		}
		if len(seed.Subcategories) > 0 {
			// []string always marshals successfully via json.Marshal
			subRaw, _ := json.Marshal(seed.Subcategories)
			row.Subcategories = JSON(subRaw)
		}
		if err := m.Create(ctx, row); err != nil {
			return err
		}
	}
	return nil
}

// IncidentCategoryModel provides data access for incident_categories.
type IncidentCategoryModel struct {
	db *gorm.DB
}

func NewIncidentCategoryModel(db *gorm.DB) *IncidentCategoryModel {
	return &IncidentCategoryModel{db: db}
}

func (m *IncidentCategoryModel) Create(ctx context.Context, row *IncidentCategory) error {
	return m.db.WithContext(ctx).Create(row).Error
}

func (m *IncidentCategoryModel) Get(ctx context.Context, id uint) (*IncidentCategory, error) {
	var row IncidentCategory
	if err := m.db.WithContext(ctx).First(&row, id).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// GetBySlug fetches a category by slug (external APIs reference it by slug).
func (m *IncidentCategoryModel) GetBySlug(ctx context.Context, slug string) (*IncidentCategory, error) {
	var row IncidentCategory
	if err := m.db.WithContext(ctx).Where("slug = ?", slug).First(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// List returns all categories (including disabled ones; enabledOnly=true fetches only enabled rows, for the registration selector).
func (m *IncidentCategoryModel) List(ctx context.Context, enabledOnly bool) ([]IncidentCategory, error) {
	query := m.db.WithContext(ctx).Model(&IncidentCategory{})
	if enabledOnly {
		query = query.Where("enabled = ?", true)
	}
	var rows []IncidentCategory
	err := query.Order("sort ASC, id ASC").Find(&rows).Error
	return rows, err
}

func (m *IncidentCategoryModel) Update(ctx context.Context, id uint, updates map[string]interface{}) error {
	res := m.db.WithContext(ctx).Model(&IncidentCategory{}).Where("id = ?", id).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		if err := m.db.WithContext(ctx).First(&IncidentCategory{}, id).Error; err != nil {
			return err
		}
	}
	return nil
}

// Delete physically deletes the row; builtin protection is adjudicated by the caller (service layer).
func (m *IncidentCategoryModel) Delete(ctx context.Context, id uint) error {
	return m.db.WithContext(ctx).Delete(&IncidentCategory{}, id).Error
}

// CountEnabledByIDs validates whether a set of category IDs are all enabled rows (registration validation; returns the missing IDs).
func (m *IncidentCategoryModel) MissingEnabledIDs(ctx context.Context, ids []uint) ([]uint, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var rows []IncidentCategory
	if err := m.db.WithContext(ctx).
		Where("id IN ? AND enabled = ?", ids, true).Find(&rows).Error; err != nil {
		return nil, err
	}
	seen := make(map[uint]bool, len(rows))
	for _, r := range rows {
		seen[r.ID] = true
	}
	var missing []uint
	for _, id := range ids {
		if !seen[id] {
			missing = append(missing, id)
		}
	}
	return missing, nil
}

// UncategorizedID fetches the uncategorized fallback row ID (merge target when deleting a category; missing is treated as a data anomaly and errors).
func (m *IncidentCategoryModel) UncategorizedID(ctx context.Context) (uint, error) {
	var row IncidentCategory
	err := m.db.WithContext(ctx).Where("slug = ?", IncidentCatUncategorized).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, errors.New("incident category: uncategorized row missing")
	}
	return row.ID, err
}
