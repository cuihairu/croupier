package model

import (
	"context"
	"errors"
	"strings"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// CicdIntegration is a record of an external CI/CD system integration (OPEN-ISSUES #58: pluggable
// provider abstraction). Kind selects the integration protocol (jenkins/gitlab-ci/github-actions/generic,
// enum in internal/cicd); the connection credential lives in Token - API read-side masking (tokenSet/
// tokenMasked follows the notification.* convention) never echoes plaintext. Provider-specific settings
// (job name, project id, workflow file, status value mapping, etc.) are stored in Extra.
type CicdIntegration struct {
	gorm.Model
	GameID string `gorm:"size:64;index:idx_cicd_int_scope,priority:1"`
	Env    string `gorm:"size:64;index:idx_cicd_int_scope,priority:2"`

	// Provider type (closed set from internal/cicd.Kinds)
	Kind string `gorm:"size:32;index"`
	Name string `gorm:"size:128;uniqueIndex:uniq_cicd_int_name,priority:3"`

	// Service endpoint (base URL, e.g. https://ci.example.com)
	Endpoint string `gorm:"size:512"`
	// Access credential (API token / PAT / custom header value). Masked on read, never echoed.
	Token string `gorm:"size:512"`
	// Provider-specific settings (jenkins: job/crumbDisabled; gitlab-ci: project;
	// github-actions: repo/workflow/branch; generic: triggerUrl/statusUrl/header*)
	Extra datatypes.JSONMap `gorm:"type:json"`

	Enabled   bool   `gorm:"default:true"`
	CreatedBy string `gorm:"size:64"`
}

func (CicdIntegration) TableName() string { return "cicd_integrations" }

// Closed set of valid provider types (aligned with the internal/cicd registry; held independently in
// the model layer to preserve the layering direction where model does not import internal business packages).
var cicdKinds = map[string]struct{}{
	"jenkins": {}, "gitlab-ci": {}, "github-actions": {}, "generic": {},
}

// ValidateCicdIntegration validates required fields and shape. Error messages surface in the admin form.
func ValidateCicdIntegration(in *CicdIntegration) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Endpoint = strings.TrimSpace(in.Endpoint)
	in.Kind = strings.TrimSpace(in.Kind)
	if in.Name == "" {
		return errors.New("名称不能为空")
	}
	if len(in.Name) > 128 {
		return errors.New("名称过长（≤128）")
	}
	if _, ok := cicdKinds[in.Kind]; !ok {
		return errors.New("未知的 CI/CD 类型（可选 jenkins/gitlab-ci/github-actions/generic）")
	}
	if !strings.HasPrefix(in.Endpoint, "http://") && !strings.HasPrefix(in.Endpoint, "https://") {
		return errors.New("服务端点必须是 http(s) URL")
	}
	if len(in.Endpoint) > 512 {
		return errors.New("服务端点过长（≤512）")
	}
	if len(in.Token) > 512 {
		return errors.New("凭据过长（≤512）")
	}
	return nil
}

type CicdIntegrationModel struct {
	db *gorm.DB
}

func NewCicdIntegrationModel(db *gorm.DB) *CicdIntegrationModel {
	return &CicdIntegrationModel{db: db}
}

func (m *CicdIntegrationModel) Create(ctx context.Context, in *CicdIntegration) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Create(in).Error
}

func (m *CicdIntegrationModel) GetByID(ctx context.Context, id uint) (*CicdIntegration, error) {
	var row CicdIntegration
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).First(&row, id).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// List filters by optional scope (empty game/env means no restriction), stable output sorted by name ASC.
func (m *CicdIntegrationModel) List(ctx context.Context, gameID, env string) ([]CicdIntegration, error) {
	q := dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&CicdIntegration{})
	if gameID = strings.TrimSpace(gameID); gameID != "" {
		q = q.Where("game_id = ?", gameID)
	}
	if env = strings.TrimSpace(env); env != "" {
		q = q.Where("env = ?", env)
	}
	var rows []CicdIntegration
	if err := q.Order("name ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// Update overwrites non-zero fields (empty Token means "keep existing credential", guaranteed by service layer).
func (m *CicdIntegrationModel) Update(ctx context.Context, in *CicdIntegration) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Save(in).Error
}

func (m *CicdIntegrationModel) Delete(ctx context.Context, id uint) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Delete(&CicdIntegration{}, id).Error
}

// CountByKind returns the integration count per provider type (for the settings overview).
func (m *CicdIntegrationModel) CountByKind(ctx context.Context) (map[string]int64, error) {
	type row struct {
		Kind  string
		Count int64
	}
	var rows []row
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&CicdIntegration{}).
		Select("kind, count(*) as count").Group("kind").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[r.Kind] = r.Count
	}
	return out, nil
}

// MaskToken follows the notification secret convention: only the last 4 characters of a non-empty credential are echoed.
func MaskToken(token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return ""
	}
	if len(token) <= 4 {
		return "****"
	}
	return "****" + token[len(token)-4:]
}
