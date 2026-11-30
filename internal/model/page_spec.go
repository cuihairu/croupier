package model

import (
	"context"
	"encoding/json"
	"time"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PageSpec stores the draft state of a canonical dashboard PageSpec. The
// indexed fields mirror immutable identifiers and list metadata; SpecJSON is
// the single source for the full page DSL.
type PageSpec struct {
	ID            uint           `gorm:"primarykey" json:"id"`
	CreatedAt     time.Time      `json:"createdAt"`
	UpdatedAt     time.Time      `json:"updatedAt"`
	DeletedAt     gorm.DeletedAt `gorm:"index" json:"-"`
	GameID        string         `gorm:"size:64;not null;default:'';uniqueIndex:uidx_page_specs_scope_key,priority:1;index:idx_page_specs_scope,priority:1" json:"gameId"`
	Env           string         `gorm:"size:64;not null;default:'';uniqueIndex:uidx_page_specs_scope_key,priority:2;index:idx_page_specs_scope,priority:2" json:"env"`
	PageKey       string         `gorm:"size:128;not null;uniqueIndex:uidx_page_specs_scope_key,priority:3" json:"pageKey"`
	Type          string         `gorm:"size:32" json:"type"` // resource/operation/task/report
	ResourceKey   string         `gorm:"size:128;index" json:"resourceKey,omitempty"`
	TitleJSON     string         `gorm:"type:text" json:"-"`
	CategoryKey   string         `gorm:"size:64;index" json:"categoryKey"`
	CategoryOrder int            `gorm:"default:0" json:"categoryOrder"`
	// MenuID references menu_items.id (same game database); nil means not attached to any menu.
	MenuID              *uint  `gorm:"index" json:"menuId,omitempty"`
	Order               int    `gorm:"default:0" json:"order"`
	Icon                string `gorm:"size:64" json:"icon,omitempty"`
	SpecJSON            string `gorm:"not null" json:"-"`
	Status              string `gorm:"size:32;default:'draft'" json:"status"` // draft/published/archived
	PublishedActive     bool   `gorm:"default:false;index" json:"publishedActive"`
	DraftRevision       int    `gorm:"default:1" json:"draftRevision"`
	PublishedVersion    int    `gorm:"default:0" json:"publishedVersion"`
	BaseProposalKey     string `gorm:"size:128;index" json:"baseProposalKey,omitempty"`
	BaseProposalVersion int    `gorm:"default:0" json:"baseProposalVersion,omitempty"`
	UpdatedBy           string `gorm:"size:128" json:"updatedBy,omitempty"`
}

func (PageSpec) TableName() string {
	return "page_specs"
}

// GetTitle returns the parsed title LocalizedText.
func (p *PageSpec) GetTitle() map[string]string {
	var title map[string]string
	if p.TitleJSON != "" {
		_ = json.Unmarshal([]byte(p.TitleJSON), &title)
	}
	return title
}

// SetTitle sets the title from LocalizedText.
// json.Marshal of map[string]string always succeeds and has no error path; the error return
// exists only to preserve the existing caller signature and always returns nil.
func (p *PageSpec) SetTitle(title map[string]string) error {
	b, _ := json.Marshal(title)
	p.TitleJSON = string(b)
	return nil
}

// GetSpec returns the raw canonical PageSpec JSON.
func (p *PageSpec) GetSpec() json.RawMessage {
	return json.RawMessage(p.SpecJSON)
}

// SetSpec stores canonical PageSpec JSON.
func (p *PageSpec) SetSpec(spec json.RawMessage) {
	p.SpecJSON = string(spec)
}

// PublishedPageSpec stores an immutable snapshot of a published page.
type PublishedPageSpec struct {
	ID                    uint       `gorm:"primarykey" json:"id"`
	CreatedAt             time.Time  `json:"createdAt"`
	GameID                string     `gorm:"size:64;not null;default:'';uniqueIndex:uidx_published_page_specs_scope_version,priority:1;index:idx_published_page_specs_scope,priority:1" json:"gameId"`
	Env                   string     `gorm:"size:64;not null;default:'';uniqueIndex:uidx_published_page_specs_scope_version,priority:2;index:idx_published_page_specs_scope,priority:2" json:"env"`
	PageKey               string     `gorm:"size:128;not null;uniqueIndex:uidx_published_page_specs_scope_version,priority:3" json:"pageKey"`
	Version               int        `gorm:"not null;uniqueIndex:uidx_published_page_specs_scope_version,priority:4;index" json:"version"`
	SpecJSON              string     `gorm:"type:text" json:"-"` // Full PageSpec JSON
	BindingContractsJSON  string     `gorm:"type:text" json:"-"`
	RendererSchemaVersion string     `gorm:"size:32;not null" json:"rendererSchemaVersion"`
	BaseProposalKey       string     `gorm:"size:128;index" json:"baseProposalKey,omitempty"`
	BaseProposalVersion   int        `gorm:"default:0" json:"baseProposalVersion,omitempty"`
	FunctionDigest        string     `gorm:"size:64" json:"functionDigest,omitempty"`
	SemanticsDigest       string     `gorm:"size:64" json:"semanticsDigest,omitempty"`
	GeneratorVersion      string     `gorm:"size:32" json:"generatorVersion,omitempty"`
	Active                bool       `gorm:"default:true;index" json:"active"`
	PublishedAt           time.Time  `json:"publishedAt"`
	UnpublishedAt         *time.Time `json:"unpublishedAt,omitempty"`
	PublishedBy           string     `gorm:"size:128" json:"publishedBy,omitempty"`
}

func (PublishedPageSpec) TableName() string {
	return "published_page_specs"
}

// PageVersion stores version history for page specs.
type PageVersion struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	CreatedAt time.Time `json:"createdAt"`
	GameID    string    `gorm:"size:64;not null;default:'';index:idx_page_versions_scope_key,priority:1;uniqueIndex:uidx_page_versions_scope_key_version,priority:1" json:"gameId"`
	Env       string    `gorm:"size:64;not null;default:'';index:idx_page_versions_scope_key,priority:2;uniqueIndex:uidx_page_versions_scope_key_version,priority:2" json:"env"`
	PageKey   string    `gorm:"size:128;not null;index:idx_page_versions_scope_key,priority:3;uniqueIndex:uidx_page_versions_scope_key_version,priority:3" json:"pageKey"`
	Version   int       `gorm:"index;uniqueIndex:uidx_page_versions_scope_key_version,priority:4" json:"version"`
	SpecJSON  string    `gorm:"type:text" json:"-"`    // Full PageSpec JSON
	Status    string    `gorm:"size:32" json:"status"` // draft/published
	Message   string    `gorm:"size:512" json:"message,omitempty"`
	CreatedBy string    `gorm:"size:128" json:"createdBy,omitempty"`
}

func (PageVersion) TableName() string {
	return "page_versions"
}

// PageSpecModel provides data access for page specs.
type PageSpecModel struct {
	db *gorm.DB
}

// NewPageSpecModel creates a new PageSpecModel.
func NewPageSpecModel(db *gorm.DB) *PageSpecModel {
	return &PageSpecModel{db: db}
}

// FindByScopeAndPageKey returns a page spec by PageIdentity.
func (m *PageSpecModel) FindByScopeAndPageKey(ctx context.Context, gameID, env, pageKey string) (*PageSpec, error) {
	var ps PageSpec
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND page_key = ?", gameID, env, pageKey).
		First(&ps).Error; err != nil {
		return nil, err
	}
	return &ps, nil
}

// ListByScope returns all page specs in a scope ordered by category and order.
func (m *PageSpecModel) ListByScope(ctx context.Context, gameID, env string) ([]PageSpec, error) {
	var items []PageSpec
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ?", gameID, env).
		Order("category_order ASC, \"order\" ASC, page_key ASC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// ListByScopeAndStatus returns page specs filtered by status in a scope.
func (m *PageSpecModel) ListByScopeAndStatus(ctx context.Context, gameID, env, status string) ([]PageSpec, error) {
	var items []PageSpec
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND status = ?", gameID, env, status).
		Order("category_order ASC, \"order\" ASC, page_key ASC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// Upsert creates or updates a page spec by PageIdentity.
func (m *PageSpecModel) Upsert(ctx context.Context, ps *PageSpec) error {
	db := dbctx.Resolve(ctx, m.db).WithContext(ctx)
	var existing PageSpec
	err := db.
		Where("game_id = ? AND env = ? AND page_key = ?", ps.GameID, ps.Env, ps.PageKey).
		First(&existing).Error
	if err == gorm.ErrRecordNotFound {
		return db.Create(ps).Error
	}
	if err != nil {
		return err
	}
	ps.ID = existing.ID
	ps.CreatedAt = existing.CreatedAt
	return db.Save(ps).Error
}

// Delete removes a page spec by PageIdentity. Hard delete: the scope+key
// unique index is physical, so a soft-deleted row would block recreating the
// same pageKey with a duplicate-key 500.
func (m *PageSpecModel) Delete(ctx context.Context, gameID, env, pageKey string) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Unscoped().
		Where("game_id = ? AND env = ? AND page_key = ?", gameID, env, pageKey).
		Delete(&PageSpec{}).Error
}

// UpdateMenuID sets or clears the menu association of a scoped page.
func (m *PageSpecModel) UpdateMenuID(ctx context.Context, gameID, env, pageKey string, menuID *uint) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&PageSpec{}).
		Where("game_id = ? AND env = ? AND page_key = ?", gameID, env, pageKey).
		Update("menu_id", menuID).Error
}

// UpdatePublishedPointer only advances the publication pointer columns (status/published_active/
// published_version/updated_at), leaving spec_json, draft_revision, and title untouched:
// after a self-healing independent revision publish, page list/version views must still match
// the current published snapshot, while manual unpublished drafts must be preserved as-is.
func (m *PageSpecModel) UpdatePublishedPointer(ctx context.Context, gameID, env, pageKey string, publishedVersion int, at time.Time) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&PageSpec{}).
		Where("game_id = ? AND env = ? AND page_key = ?", gameID, env, pageKey).
		Updates(map[string]any{
			"status":            "published",
			"published_active":  true,
			"published_version": publishedVersion,
			"updated_at":        at,
		}).Error
}

// ClearMenuReferences detaches pages from the given menus (menu deletion
// cleanup). Missing menu references must not linger after the menu rows are
// gone.
func (m *PageSpecModel) ClearMenuReferences(ctx context.Context, gameID, env string, menuIDs []uint) error {
	if len(menuIDs) == 0 {
		return nil
	}
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&PageSpec{}).
		Where("game_id = ? AND env = ? AND menu_id IN ?", gameID, env, menuIDs).
		Update("menu_id", nil).Error
}

// PublishedPageSpecModel provides data access for published page specs.
type PublishedPageSpecModel struct {
	db *gorm.DB
}

// NewPublishedPageSpecModel creates a new PublishedPageSpecModel.
func NewPublishedPageSpecModel(db *gorm.DB) *PublishedPageSpecModel {
	return &PublishedPageSpecModel{db: db}
}

// FindByScopePageKeyAndVersion returns a published page spec.
func (m *PublishedPageSpecModel) FindByScopePageKeyAndVersion(ctx context.Context, gameID, env, pageKey string, version int) (*PublishedPageSpec, error) {
	var ps PublishedPageSpec
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND page_key = ? AND version = ?", gameID, env, pageKey, version).
		First(&ps).Error; err != nil {
		return nil, err
	}
	return &ps, nil
}

// FindLatestByScopeAndPageKey returns the active published version of a page.
func (m *PublishedPageSpecModel) FindLatestByScopeAndPageKey(ctx context.Context, gameID, env, pageKey string) (*PublishedPageSpec, error) {
	var ps PublishedPageSpec
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND page_key = ? AND active = ?", gameID, env, pageKey, true).
		Order("version DESC").
		First(&ps).Error; err != nil {
		return nil, err
	}
	return &ps, nil
}

// ListByScope returns all published page specs in a scope.
func (m *PublishedPageSpecModel) ListByScope(ctx context.Context, gameID, env string) ([]PublishedPageSpec, error) {
	var items []PublishedPageSpec
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ?", gameID, env).
		Order("page_key ASC, version DESC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// ListLatestActiveByScope returns active published pages for a scope.
func (m *PublishedPageSpecModel) ListLatestActiveByScope(ctx context.Context, gameID, env string) ([]PublishedPageSpec, error) {
	var items []PublishedPageSpec
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND active = ?", gameID, env, true).
		Order("page_key ASC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// DeactivatePage marks all published snapshots of a scoped page inactive.
func (m *PublishedPageSpecModel) DeactivatePage(ctx context.Context, gameID, env, pageKey string, at time.Time) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&PublishedPageSpec{}).
		Where("game_id = ? AND env = ? AND page_key = ? AND active = ?", gameID, env, pageKey, true).
		Select("active", "unpublished_at").
		Updates(PublishedPageSpec{
			Active:        false,
			UnpublishedAt: &at,
		}).Error
}

// Create inserts a new published page spec.
func (m *PublishedPageSpecModel) Create(ctx context.Context, ps *PublishedPageSpec) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Create(ps).Error
}

// PageVersionModel provides data access for page versions.
type PageVersionModel struct {
	db *gorm.DB
}

// NewPageVersionModel creates a new PageVersionModel.
func NewPageVersionModel(db *gorm.DB) *PageVersionModel {
	return &PageVersionModel{db: db}
}

// ListByScopeAndPageKey returns version history for a scoped page.
func (m *PageVersionModel) ListByScopeAndPageKey(ctx context.Context, gameID, env, pageKey string) ([]PageVersion, error) {
	var items []PageVersion
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND page_key = ?", gameID, env, pageKey).
		Order("version DESC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// ListByScopeAndPageKeyPaged returns one newest-first page of versions plus
// the total count, so version-history UIs never materialize the full list.
func (m *PageVersionModel) ListByScopeAndPageKeyPaged(ctx context.Context, gameID, env, pageKey string, limit, offset int) ([]PageVersion, int64, error) {
	db := dbctx.Resolve(ctx, m.db).WithContext(ctx)
	var total int64
	if err := db.Model(&PageVersion{}).
		Where("game_id = ? AND env = ? AND page_key = ?", gameID, env, pageKey).
		Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []PageVersion
	if err := db.Where("game_id = ? AND env = ? AND page_key = ?", gameID, env, pageKey).
		Order("version DESC").
		Limit(limit).
		Offset(offset).
		Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// UpsertByScopePageKeyVersion stores one logical snapshot per PageIdentity version.
func (m *PageVersionModel) UpsertByScopePageKeyVersion(ctx context.Context, pv *PageVersion) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "game_id"},
			{Name: "env"},
			{Name: "page_key"},
			{Name: "version"},
		},
		DoUpdates: clause.AssignmentColumns([]string{
			"spec_json",
			"status",
			"message",
			"created_by",
		}),
	}).Create(pv).Error
}

// GetNextVersion returns the next version number for a scoped page.
func (m *PageVersionModel) GetNextVersion(ctx context.Context, gameID, env, pageKey string) (int, error) {
	var maxVersion int
	err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&PageVersion{}).
		Where("game_id = ? AND env = ? AND page_key = ?", gameID, env, pageKey).
		Select("COALESCE(MAX(version), 0)").
		Scan(&maxVersion).Error
	return maxVersion + 1, err
}

// DeleteByScopeAndPageKey deletes all published versions of a page
// (cleanup of obsolete page schemas, e.g. the legacy tab-composite).
// Hard delete by design: PublishedPageSpec carries no DeletedAt, so the
// scope+key+version unique index is never occupied by soft-deleted rows.
func (m *PublishedPageSpecModel) DeleteByScopeAndPageKey(ctx context.Context, gameID, env, pageKey string) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("game_id = ? AND env = ? AND page_key = ?", gameID, env, pageKey).
		Delete(&PublishedPageSpec{}).Error
}
