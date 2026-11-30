package profile

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/approvals"
	"github.com/cuihairu/croupier/internal/platform/objstore"
	"github.com/cuihairu/croupier/internal/svc"
)

type Service struct {
	adminModel *model.AdminModel
	gameModel  *model.GameModel
	roleModel  *model.RoleModel
	opsStore   *svc.OpsStateStore
	db         *gorm.DB
	// objectStore resolves the avatar object key into a currently accessible
	// URL (may be nil).
	objectStore objstore.Store
	// invalidateCache evicts the admin cache after a profile update (may be
	// nil).
	invalidateCache func(ctx context.Context, adminID uint, username string)
	// sms is the SMS provider registry (nil is treated as not integrated).
	sms *approvals.SMSRegistry
	// notifyBase is the platform-side (in-app / email) channel status source;
	// when nil the settings singleton is read.
	notifyBase func() NotificationBaseStatus
}

func NewService(adminModel *model.AdminModel, gameModel *model.GameModel, roleModel *model.RoleModel, opsStore ...*svc.OpsStateStore) *Service {
	var store *svc.OpsStateStore
	if len(opsStore) > 0 {
		store = opsStore[0]
	}
	return &Service{
		adminModel: adminModel,
		gameModel:  gameModel,
		roleModel:  roleModel,
		opsStore:   store,
	}
}

// WithDB attaches the primary DB so profile lookups can consult persistent
// tables (e.g. audit_records for last-login fallbacks).
func (s *Service) WithDB(db *gorm.DB) *Service {
	s.db = db
	return s
}

// WithObjectStore attaches the object store used to resolve the stored avatar
// object key into a readable URL on every read. Optional: without it the
// avatar degrades to the file driver's relative path form.
func (s *Service) WithObjectStore(store objstore.Store) *Service {
	s.objectStore = store
	return s
}

// resolveAvatar turns the persisted avatar object key into a URL the browser can
// load right now. Signing on read (rather than persisting a signed URL) is what
// keeps the avatar from breaking once the signature expires.
func (s *Service) resolveAvatar(ctx context.Context, key string) string {
	url, err := objstore.ResolveAvatarURL(ctx, s.objectStore, key)
	if err != nil {
		// A resolution failure must not fail the whole profile read — the avatar
		// degrades to empty and the frontend falls back to the placeholder image.
		slog.Default().Warn("头像地址解析失败，回退为占位图", "key", key, "error", err)
		return ""
	}
	return url
}

// WithNotifyBaseStatus overrides the platform-side (in-app / email) channel
// status source. Test seam: the production source is the settings singleton.
func (s *Service) WithNotifyBaseStatus(fn func() NotificationBaseStatus) *Service {
	s.notifyBase = fn
	return s
}

// WithSMSRegistry wires the SMS provider registry used to report whether the SMS
// channel is really available (docs/BUGS.md BUG-016).
func (s *Service) WithSMSRegistry(r *approvals.SMSRegistry) *Service {
	s.sms = r
	return s
}

// WithCacheInvalidator wires the admin-cache eviction hook.
//
// cache_layer caches the whole model.Admin (Avatar included) under both
// admin:id:<id> and admin:username:<name>; without eviction after a profile
// update the next reader keeps seeing the pre-update avatar until the TTL
// expires. The hook is injected rather than imported because invalidation lives
// on *svc.ServiceContext, which this package deliberately does not depend on.
func (s *Service) WithCacheInvalidator(fn func(ctx context.Context, adminID uint, username string)) *Service {
	s.invalidateCache = fn
	return s
}

// invalidateAdminCache drops cached admin rows after a profile update.
func (s *Service) invalidateAdminCache(ctx context.Context, id uint, username string) {
	if s.invalidateCache == nil {
		return
	}
	s.invalidateCache(ctx, id, username)
}

// GetProfile fetches the user's profile
func (s *Service) GetProfile(ctx context.Context, username string) (*ProfileGetResponse, error) {
	// Look up the admin
	admin, err := s.adminModel.FindByUsername(ctx, username)
	if err != nil {
		return nil, errors.New("用户不存在")
	}

	// Load roles
	roleModels, err := s.adminModel.GetAdminRoles(ctx, admin.ID)
	if err != nil {
		return nil, errors.New("获取用户角色失败")
	}

	roles := make([]string, 0, len(roleModels))
	for _, role := range roleModels {
		roles = append(roles, role.Name)
	}

	return &ProfileGetResponse{
		ProfileInfo: ProfileInfo{
			Id:       int64(admin.ID),
			Username: admin.Username,
			Nickname: admin.Nickname,
			Email:    admin.Email,
			Phone:    admin.Phone,
			Active:   admin.Status == 1,
			Roles:    roles,
			// The DB stores a bare object key; compute a currently valid access
			// URL here.
			Avatar:      s.resolveAvatar(ctx, admin.Avatar),
			CreatedAt:   admin.CreatedAt.String(),
			UpdatedAt:   admin.UpdatedAt.String(),
			LastLoginAt: s.resolveLastLoginAt(admin.Username, admin.LastLoginAt),
		},
	}, nil
}

func (s *Service) resolveLastLoginAt(username string, ts *time.Time) string {
	if ts != nil && !ts.IsZero() {
		return ts.UTC().Format(time.RFC3339)
	}
	// The legacy in-memory ops audit trail was removed; fall back to the
	// persistent audit_records table (auth.login by this actor).
	if s == nil || s.db == nil {
		return ""
	}
	var last string
	if err := s.db.Table("audit_records").
		Select("MAX(timestamp)").
		Where("event_type = ? AND outcome = 'success' AND actor_id = ?", "auth.login", strings.TrimSpace(username)).
		Scan(&last).Error; err != nil {
		return ""
	}
	last = strings.TrimSpace(last)
	if last == "" {
		return ""
	}
	parsedAt, err := time.Parse(time.RFC3339Nano, last)
	if err != nil {
		// SQLite stores timestamps as "2006-01-02 15:04:05.999999999-07:00".
		for _, layout := range []string{"2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05"} {
			if parsed, parseErr := time.Parse(layout, last); parseErr == nil {
				parsedAt = parsed
				err = nil
				break
			}
		}
	}
	if err != nil || parsedAt.IsZero() {
		return ""
	}
	return parsedAt.UTC().Format(time.RFC3339)
}

// GetUserGames lists the user's games
func (s *Service) GetUserGames(ctx context.Context, username string) (*ProfileGamesResponse, error) {
	admin, err := s.adminModel.FindByUsername(ctx, username)
	if err != nil {
		return nil, errors.New("用户不存在")
	}

	roleModels, err := s.adminModel.GetAdminRoles(ctx, admin.ID)
	if err != nil {
		return nil, errors.New("获取用户角色失败")
	}

	envScopes, err := s.adminModel.GetAdminEnvScopes(ctx, admin.ID)
	if err != nil {
		return nil, errors.New("获取游戏环境列表失败")
	}

	gameModels, err := s.gameModel.ListAll(ctx)
	if err != nil {
		return nil, errors.New("获取游戏列表失败")
	}
	bindings, err := s.gameModel.ListAllEnvBindings(ctx)
	if err != nil {
		return nil, errors.New("获取游戏环境列表失败")
	}

	// game_envs is the single source of truth for selectable environments.
	// admin_game_env_scopes only narrows that authoritative set for non-admins.
	bindingsByGameID := make(map[string][]model.GameEnvBinding)
	for _, binding := range bindings {
		gameID := strings.TrimSpace(binding.GameID)
		env := strings.TrimSpace(binding.Env)
		if gameID == "" || env == "" {
			continue
		}
		bindingsByGameID[gameID] = append(bindingsByGameID[gameID], binding)
	}

	isAdmin := hasProfileAdminRole(roleModels)
	envScopeFilter := make(map[uint]map[string]struct{}, len(envScopes))
	if !isAdmin {
		for _, scope := range envScopes {
			env := strings.ToLower(strings.TrimSpace(scope.Env))
			if scope.GameID == 0 || env == "" {
				continue
			}
			if envScopeFilter[scope.GameID] == nil {
				envScopeFilter[scope.GameID] = make(map[string]struct{})
			}
			envScopeFilter[scope.GameID][env] = struct{}{}
		}
	}

	// Permissions shown under every game (RBAC is not split per game, so
	// resolving once is enough; see permissions.go)
	perms := collectUserPermissionSet(ctx, s, roleModels)

	games := make([]ProfileGame, 0, len(gameModels))
	seen := make(map[string]struct{}, len(gameModels))
	for _, game := range gameModels {
		gameID := strings.TrimSpace(game.GameID)
		if gameID == "" {
			continue
		}
		if !isAdmin && len(envScopeFilter[game.ID]) == 0 {
			continue
		}
		if _, ok := seen[gameID]; ok {
			continue
		}

		gameBindings := bindingsByGameID[gameID]
		envMeta := make([]model.GameEnv, 0, len(gameBindings))
		envs := make([]string, 0, len(gameBindings))
		for _, binding := range gameBindings {
			// bindingsByGameID construction (lines above) already dropped bindings
			// whose env is empty after TrimSpace, so env is never empty here; the
			// former empty-value branch was dead code and has been removed.
			env := strings.TrimSpace(binding.Env)
			if !isAdmin {
				if _, authorized := envScopeFilter[game.ID][strings.ToLower(env)]; !authorized {
					continue
				}
			}
			envMeta = append(envMeta, model.GameEnv{
				Env:         env,
				Description: binding.Description,
				Color:       binding.Color,
			})
			envs = append(envs, env)
		}
		if len(envs) == 0 {
			// A game without an authoritative environment binding cannot produce
			// a valid request scope and must not be selectable in the UI.
			continue
		}
		seen[gameID] = struct{}{}

		gameName := strings.TrimSpace(game.AliasName)
		if gameName == "" {
			gameName = gameID
		}

		games = append(games, ProfileGame{
			GameId:   gameID,
			GameName: gameName,
			Color:    game.Color,
			Envs:     envs,
			EnvMeta:  envMeta,
			// Real permissions: RBAC is not split per game, so the permission set
			// is identical across all visible games. Wildcard → ["*"] (the
			// frontend renders "all permissions"); otherwise return the actual
			// permission ids held. The old implementation hardcoded []string{}
			// here, leaving the admin column permanently empty (BUG-018).
			Permissions:     perGamePermissions(perms.Resolved),
			AccessLevel:     perms.Resolved.AccessLevel,
			PermissionScope: accessScopeRole,
		})
	}

	return &ProfileGamesResponse{
		Games: games,
	}, nil
}

func hasProfileAdminRole(roles []model.Role) bool {
	for _, role := range roles {
		switch strings.ToLower(strings.TrimSpace(role.Name)) {
		case "admin", "super_admin":
			return true
		}
	}
	return false
}

// UpdateProfile updates the user's profile
func (s *Service) UpdateProfile(ctx context.Context, username string, req *ProfileUpdateRequest) (*ProfileUpdateResponse, error) {
	// Look up the admin
	admin, err := s.adminModel.FindByUsername(ctx, username)
	if err != nil {
		return nil, errors.New("用户不存在")
	}

	// Only write fields actually carried by the request. A nil pointer = not
	// carried = keep the stored value; an explicit empty string means "clear
	// this field" (e.g. reset the avatar back to the placeholder image).
	updates := map[string]interface{}{}
	if req.Nickname != nil {
		updates["nickname"] = *req.Nickname
	}
	if req.Email != nil {
		updates["email"] = *req.Email
	}
	if req.Phone != nil {
		updates["phone"] = *req.Phone
	}
	if req.Avatar != nil {
		// Avatars store only the object key, never a signed or prefixed URL. A
		// signed URL expires (S3 driver defaults to a 15min TTL), so persisting
		// it becomes a dead link on a timer. See the objstore package for
		// driver-specific URL resolution.
		key, err := objstore.NormalizeAvatarKey(*req.Avatar)
		if err != nil {
			return nil, err
		}
		if key == "" {
			// Empty after normalization = the user cleared the avatar; store the
			// empty string directly.
			updates["avatar"] = ""
		} else {
			updates["avatar"] = key
		}
	}
	if len(updates) == 0 {
		// A fully empty request needs no DB write (otherwise gorm Updates with
		// an empty map misreports a no-op error).
		return &ProfileUpdateResponse{Ok: true}, nil
	}

	// Save the update
	if err := s.adminModel.Update(ctx, admin.ID, updates); err != nil {
		return nil, errors.New("更新失败")
	}
	// An avatar change must invalidate the admin cache: cache_layer caches the
	// whole model.Admin (Avatar included), so readers going through
	// GetAdminCached would keep hitting the old avatar.
	s.invalidateAdminCache(ctx, admin.ID, admin.Username)

	return &ProfileUpdateResponse{Ok: true}, nil
}

// ChangePassword changes the password
func (s *Service) ChangePassword(ctx context.Context, username string, req *ChangePasswordRequest) (*ChangePasswordResponse, error) {
	// Verify the old password
	_, err := s.adminModel.ValidatePassword(ctx, username, req.OldPassword)
	if err != nil {
		return nil, errors.New("旧密码错误")
	}

	// Look up the admin
	admin, err := s.adminModel.FindByUsername(ctx, username)
	if err != nil {
		return nil, errors.New("用户不存在")
	}

	// The new password passes the strength baseline (8-128 / weak-password
	// list / 2-4 categories) plus the account security policy (settings.*
	// security keys: min length / require uppercase / require special
	// characters). Account creation and reset share the same validation
	// entry point; this spot previously skipped validation — a gap in the
	// policy chain.
	if err := utils.ValidatePasswordForUser(req.NewPassword, username); err != nil {
		return nil, err
	}

	// Update the password
	if err := s.adminModel.UpdatePassword(ctx, admin.ID, req.NewPassword); err != nil {
		return nil, errors.New("修改密码失败")
	}

	// A successful change lifts the "must change password after login"
	// constraint (OPEN-ISSUES #20); expiry is recomputed per the account
	// security policy: with maxAgeDays>0 the new password restarts its clock
	// now, when disabled (0) it is cleared (nil = never expires).
	if err := s.adminModel.Update(ctx, admin.ID, map[string]interface{}{
		"must_change_password": false,
		"password_expires_at":  utils.PasswordExpiresAtFromPolicy(),
	}); err != nil {
		return nil, errors.New("修改密码失败")
	}

	// A password change revokes all issued tokens (old tokens become invalid
	// once the current request completes; the frontend must guide the user
	// to log in again)
	if err := s.adminModel.BumpTokenVersion(ctx, admin.ID); err != nil {
		return nil, errors.New("修改密码失败")
	}

	return &ChangePasswordResponse{Ok: true}, nil
}

// GetPermissions lists the user's permissions
func (s *Service) GetPermissions(ctx context.Context, username string) (*ProfilePermissionsResponse, error) {
	// Look up the admin
	admin, err := s.adminModel.FindByUsername(ctx, username)
	if err != nil {
		return nil, errors.New("用户不存在")
	}

	// Load roles
	roleModels, err := s.adminModel.GetAdminRoles(ctx, admin.ID)
	if err != nil {
		return nil, errors.New("获取用户角色失败")
	}

	// Resolve roles and permissions once, shared by both consumers (role
	// names no longer leak into PermissionIDs, BUG-019)
	set := collectUserPermissionSet(ctx, s, roleModels)

	return &ProfilePermissionsResponse{
		// Real resources → action groups; the old implementation returned
		// fabricated resource:"role" data here
		Permissions:     set.Resolved.Groups,
		Admin:           set.IsAdmin,
		Roles:           set.Roles,
		PermissionIDs:   set.PermissionIDs,
		AccessLevel:     set.Resolved.AccessLevel,
		PermissionScope: accessScopeRole,
		FullAccess:      set.Resolved.FullAccess,
		RolePermissions: set.RoleGrants,
	}, nil
}

// UpdateScope persists the user's game/env selection after validating
// that the game/env exists and the user is authorized.
func (s *Service) UpdateScope(ctx context.Context, adminID uint, gameID, env string) error {
	gameID = strings.TrimSpace(gameID)
	env = strings.TrimSpace(env)
	if gameID == "" || env == "" {
		return errorx.NewBadRequest("gameId 和 env 不能为空")
	}

	// Validate game/env exists
	game, err := s.gameModel.FindByGameIDString(ctx, gameID)
	if err != nil || game == nil {
		return errorx.NewNotFound("游戏不存在")
	}
	bound, err := s.gameModel.HasEnvBinding(ctx, gameID, env)
	if err != nil {
		return err
	}
	if !bound {
		return errorx.NewNotFound("游戏环境不存在")
	}

	// Validate user authorization
	roles, err := s.adminModel.GetAdminRoles(ctx, adminID)
	isAdmin := false
	if err == nil {
		for _, r := range roles {
			name := strings.ToLower(strings.TrimSpace(r.Name))
			if name == "admin" || name == "super_admin" {
				isAdmin = true
				break
			}
		}
	}

	if !isAdmin {
		authorized := false
		envScopes, err := s.adminModel.GetAdminEnvScopes(ctx, adminID)
		if err == nil {
			for _, s := range envScopes {
				if s.GameID == game.ID && strings.EqualFold(strings.TrimSpace(s.Env), env) {
					authorized = true
					break
				}
			}
		}
		if !authorized {
			return errorx.NewForbidden("无权访问该游戏环境")
		}
	}

	return s.adminModel.UpdateLastScope(ctx, adminID, gameID, env)
}
