package configexplorer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/configsource"
	"github.com/cuihairu/croupier/internal/svc"
)

// Service implements the online config explorer: read-only browsing of each
// config center, plus emergency edits on writable sources (written back to
// the config center itself).
type Service struct {
	svcCtx *svc.ServiceContext
}

func NewService(svcCtx *svc.ServiceContext) *Service {
	return &Service{svcCtx: svcCtx}
}

// ListBindings returns bindings for a game env (config masked).
func (s *Service) ListBindings(ctx context.Context, gameID, env string) ([]BindingDTO, error) {
	bindings, err := s.svcCtx.ConfigSourceBindingModel.ListByScope(ctx, gameID, env)
	if err != nil {
		return nil, err
	}
	out := make([]BindingDTO, 0, len(bindings))
	for i := range bindings {
		out = append(out, toBindingDTO(&bindings[i]))
	}
	return out, nil
}

// UpsertBinding creates or updates a binding.
func (s *Service) UpsertBinding(ctx context.Context, req *BindingUpsertRequest) (*BindingDTO, error) {
	if req == nil {
		return nil, errorx.NewBadRequest("request body cannot be empty")
	}
	// AUD-047: input validation is hoisted here as a 400 — the equivalent
	// validation embedded in the model layer Create/Update returns a bare
	// error that the unified error outlet renders as an opaque 500 (the
	// original text only reaches the logs), leaving the operator without the
	// reason. This gives the contract shape up front (same criteria, message
	// kept consistent).
	if _, ok := model.NormalizeConfigSourceType(req.Type); !ok {
		return nil, errorx.NewBadRequest("invalid config source type")
	}
	if strings.TrimSpace(req.GameID) == "" || strings.TrimSpace(req.Env) == "" || strings.TrimSpace(req.Name) == "" {
		return nil, errorx.NewBadRequest("gameId/env/name required")
	}
	binding := &model.ConfigSourceBinding{
		GameID: req.GameID,
		Env:    req.Env,
		Name:   req.Name,
		Type:   req.Type,
		Config: req.Config,
	}
	if req.ID > 0 {
		binding.ID = req.ID
		existing, err := s.svcCtx.ConfigSourceBindingModel.Get(ctx, req.ID)
		if err != nil {
			return nil, err
		}
		// game/env are immutable (a binding belongs to one specific game env)
		binding.GameID, binding.Env = existing.GameID, existing.Env
		// masked values (******) keep the old credential; an empty config keeps everything
		binding.Config = mergeMaskedConfig(existing.Config, req.Config)
		if err := s.svcCtx.ConfigSourceBindingModel.Update(ctx, binding); err != nil {
			return nil, err
		}
	} else {
		if err := s.svcCtx.ConfigSourceBindingModel.Create(ctx, binding); err != nil {
			return nil, err
		}
	}
	s.auditBindingChange(ctx, req.ID > 0, binding)
	return &BindingDTO{}, nil
}

// DeleteBinding removes a binding.
func (s *Service) DeleteBinding(ctx context.Context, id uint) error {
	binding, err := s.svcCtx.ConfigSourceBindingModel.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := s.svcCtx.ConfigSourceBindingModel.Delete(ctx, id); err != nil {
		return err
	}
	_, auditErr := s.svcCtx.AuditService.Log(ctx, audit.EventConfigSourceChange,
		audit.WithDetails(map[string]interface{}{
			"action": "delete", "gameId": binding.GameID, "env": binding.Env,
			"name": binding.Name, "type": binding.Type,
		}))
	if auditErr != nil {
		s.svcCtx.AuditService.ReportWriteGap(ctx, audit.EventConfigSourceChange, auditErr)
	}
	return nil
}

// source builds the adapter for a binding id.
func (s *Service) source(ctx context.Context, id uint) (*model.ConfigSourceBinding, configsource.Source, error) {
	binding, err := s.svcCtx.ConfigSourceBindingModel.Get(ctx, id)
	if err != nil {
		return nil, nil, errorx.NewNotFound("source not found")
	}
	src, err := configsource.New(binding)
	if err != nil {
		return binding, nil, err
	}
	return binding, src, nil
}

// List lists direct children of dir in a source.
func (s *Service) List(ctx context.Context, sourceID uint, dir string) ([]EntryDTO, error) {
	_, src, err := s.source(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	entries, err := src.List(ctx, dir)
	if err != nil {
		return nil, err
	}
	out := make([]EntryDTO, 0, len(entries))
	for _, e := range entries {
		dto := EntryDTO{Name: e.Name, Path: e.Path, Dir: e.Dir, Size: e.Size}
		if !e.ModTime.IsZero() {
			dto.ModTime = e.ModTime.UTC().Format("2006-01-02T15:04:05Z")
		}
		out = append(out, dto)
	}
	return out, nil
}

// Read fetches a file for online viewing.
func (s *Service) Read(ctx context.Context, sourceID uint, path string) (*FileResponse, error) {
	binding, src, err := s.source(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	content, err := src.Read(ctx, path)
	if err != nil {
		return nil, err
	}
	format := formatOf(path)
	resp := &FileResponse{
		Path:     path,
		Format:   format,
		Size:     int64(len(content)),
		Writable: model.WritableConfigSourceType(binding.Type),
	}
	if isTextFormat(format) {
		resp.Text = string(content)
	} else {
		resp.Base64 = base64.StdEncoding.EncodeToString(content)
	}
	return resp, nil
}

// Write performs the emergency edit: only writable sources are allowed, reason is required, and content is written back to the source itself.
func (s *Service) Write(ctx context.Context, req *WriteRequest, actor string) error {
	if req == nil || req.SourceID == 0 || strings.TrimSpace(req.Path) == "" {
		return errorx.NewBadRequest("sourceId/path required")
	}
	if strings.TrimSpace(req.Reason) == "" {
		return errorx.NewBadRequest("reason required for emergency edit")
	}
	binding, src, err := s.source(ctx, req.SourceID)
	if err != nil {
		return err
	}
	ws, ok := src.(configsource.WritableSource)
	if !ok {
		// AUD-047: rejecting a read-only source is a client input error; surface it as a 400 rather than an opaque 500.
		return errorx.NewBadRequest(fmt.Sprintf("source %s is read-only (改 %s 请走项目组流程)",
			binding.Type, binding.Type))
	}
	if err := ws.Write(ctx, req.Path, []byte(req.Content), req.Reason); err != nil {
		return err
	}
	_, auditErr := s.svcCtx.AuditService.Log(ctx, audit.EventConfigEmergencyEdit,
		audit.WithActorID(actor, "user", actor),
		audit.WithResourceID("config_source", fmt.Sprintf("%d", req.SourceID)),
		audit.WithDetails(map[string]interface{}{
			"gameId": binding.GameID, "env": binding.Env, "type": binding.Type,
			"path": req.Path, "reason": req.Reason,
			"size": len(req.Content),
		}))
	if auditErr != nil {
		s.svcCtx.AuditService.ReportWriteGap(ctx, audit.EventConfigEmergencyEdit, auditErr)
	}
	return nil
}

func (s *Service) auditBindingChange(ctx context.Context, isUpdate bool, b *model.ConfigSourceBinding) {
	action := "create"
	if isUpdate {
		action = "update"
	}
	_, auditErr := s.svcCtx.AuditService.Log(ctx, audit.EventConfigSourceChange,
		audit.WithDetails(map[string]interface{}{
			"action": action, "gameId": b.GameID, "env": b.Env,
			"name": b.Name, "type": b.Type,
		}))
	if auditErr != nil {
		s.svcCtx.AuditService.ReportWriteGap(ctx, audit.EventConfigSourceChange, auditErr)
	}
}

// mergeMaskedConfig overwrites old values with the submitted config, but
// fields whose value is the masked placeholder (******) keep the old
// credential; an empty new config keeps the old value wholesale.
func mergeMaskedConfig(oldJSON, newJSON string) string {
	if strings.TrimSpace(newJSON) == "" {
		return oldJSON
	}
	var oldCfg, newCfg map[string]interface{}
	if err := json.Unmarshal([]byte(oldJSON), &oldCfg); err != nil {
		return newJSON
	}
	if err := json.Unmarshal([]byte(newJSON), &newCfg); err != nil {
		return oldJSON
	}
	for key, val := range newCfg {
		if s, ok := val.(string); ok && s == "******" {
			if oldVal, exists := oldCfg[key]; exists {
				newCfg[key] = oldVal
			} else {
				delete(newCfg, key)
			}
		}
	}
	// Masked password placeholder embedded in the DSN: replace that segment of the new DSN with the old DSN credential segment (user:pass@)
	if s, ok := newCfg["dsn"].(string); ok && strings.Contains(s, ":******@") {
		if oldDSN, exists := oldCfg["dsn"].(string); exists {
			newCfg["dsn"] = restoreDSNPassword(oldDSN, s)
		}
	}
	// Design-debt cleanup: newCfg is a json.Unmarshal product whose values
	// are all JSON-representable types (string/float64/bool/nil/slice/map),
	// so marshaling it again always succeeds; the former err fallback branch
	// was unreachable and has been removed.
	out, _ := json.Marshal(newCfg)
	return string(out)
}

// restoreDSNPassword replaces the masked password segment "user:******@" in
// newDSN with the credential segment (user:pass@) from oldDSN. Falls back to
// oldDSN when either DSN does not match the expected shape.
func restoreDSNPassword(oldDSN, newDSN string) string {
	oldAt := strings.Index(oldDSN, "@")
	newAt := strings.Index(newDSN, "@")
	if oldAt < 0 || newAt < 0 {
		return oldDSN
	}
	oldCred := oldDSN[:oldAt+1]
	if !strings.Contains(oldCred, ":") {
		return oldDSN
	}
	return oldCred + newDSN[newAt+1:]
}

func toBindingDTO(b *model.ConfigSourceBinding) BindingDTO {
	return BindingDTO{
		ID:        b.ID,
		GameID:    b.GameID,
		Env:       b.Env,
		Name:      b.Name,
		Type:      b.Type,
		Config:    configsource.MaskSecrets(b.Config),
		Writable:  model.WritableConfigSourceType(b.Type),
		CreatedAt: b.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		UpdatedAt: b.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z"),
	}
}

// formatOf infers the viewer format from the file extension.
func formatOf(path string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	switch ext {
	case "yml":
		return "yaml"
	case "py":
		return "python"
	case "":
		return "plaintext"
	default:
		return ext
	}
}

// isTextFormat reports whether the format renders as text (otherwise base64 is returned to the frontend).
func isTextFormat(format string) bool {
	switch format {
	case "json", "yaml", "csv", "ini", "xml", "lua", "python", "txt", "md", "toml", "properties", "plaintext":
		return true
	default:
		return false
	}
}
