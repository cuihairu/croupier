package svc

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/cache"
	"github.com/cuihairu/croupier/internal/model"
	"gorm.io/gorm"
)

func (s *ServiceContext) cachedFetch(ctx context.Context, key string, dest interface{}, loader func() (interface{}, error)) error {
	if s != nil && s.CacheHelper != nil && key != "" {
		return s.CacheHelper.Remember(ctx, key, 0, dest, loader)
	}

	value, err := loader()
	if err != nil {
		return err
	}

	bytes, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(bytes, dest)
}

// -------- Admin helpers --------

// adminCacheSchemaVersion versions the admin cache payload. It is written into
// every entry; records without it are legacy full-model.Admin JSON (which
// contains PasswordHash/OTPSecret) and are dropped on read.
const adminCacheSchemaVersion = 1

// adminCacheEntry is the single explicit admin cache DTO. It deliberately
// carries only business/profile fields: credential material (PasswordHash,
// OTPSecret) and authentication state (OTPEnabled, EmailVerified,
// FailedAttempts, LockedUntil, TokenVersion) are never serialized into the
// cache. Login / refresh / 2FA read those fields from AdminModel (the
// authoritative DB record), never from here, so a cached admin can never
// authenticate anyone.
//
// Both the ID-key and the username-alias writes use this one type, so there is
// exactly one cache payload shape to reason about.
type adminCacheEntry struct {
	SchemaVersion int `json:"schemaVersion"`

	ID       uint   `json:"id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Email    string `json:"email"`
	Phone    string `json:"phone"`
	Avatar   string `json:"avatar"`
	Status   int    `json:"status"`

	MustChangePassword bool       `json:"mustChangePassword,omitempty"`
	PasswordExpiresAt  *time.Time `json:"passwordExpiresAt,omitempty"`
	LastLoginAt        *time.Time `json:"lastLoginAt,omitempty"`
	LastGameID         string     `json:"lastGameId,omitempty"`
	LastEnv            string     `json:"lastEnv,omitempty"`
	CreatedBy          uint       `json:"createdBy,omitempty"`
	UpdatedBy          uint       `json:"updatedBy,omitempty"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
}

func adminCacheEntryFromAdmin(admin *model.Admin) adminCacheEntry {
	if admin == nil {
		return adminCacheEntry{SchemaVersion: adminCacheSchemaVersion}
	}
	return adminCacheEntry{
		SchemaVersion:      adminCacheSchemaVersion,
		ID:                 admin.ID,
		Username:           admin.Username,
		Nickname:           admin.Nickname,
		Email:              admin.Email,
		Phone:              admin.Phone,
		Avatar:             admin.Avatar,
		Status:             admin.Status,
		MustChangePassword: admin.MustChangePassword,
		PasswordExpiresAt:  admin.PasswordExpiresAt,
		LastLoginAt:        admin.LastLoginAt,
		LastGameID:         admin.LastGameID,
		LastEnv:            admin.LastEnv,
		CreatedBy:          admin.CreatedBy,
		UpdatedBy:          admin.UpdatedBy,
		CreatedAt:          admin.CreatedAt,
		UpdatedAt:          admin.UpdatedAt,
	}
}

// toAdmin reconstructs the model.Admin callers consume. Credential fields stay
// zero by design; any flow that needs them must load from AdminModel.
func (e adminCacheEntry) toAdmin() *model.Admin {
	return &model.Admin{
		Model:              gorm.Model{ID: e.ID, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt},
		Username:           e.Username,
		Nickname:           e.Nickname,
		Email:              e.Email,
		Phone:              e.Phone,
		Avatar:             e.Avatar,
		Status:             e.Status,
		MustChangePassword: e.MustChangePassword,
		PasswordExpiresAt:  e.PasswordExpiresAt,
		LastLoginAt:        e.LastLoginAt,
		LastGameID:         e.LastGameID,
		LastEnv:            e.LastEnv,
		CreatedBy:          e.CreatedBy,
		UpdatedBy:          e.UpdatedBy,
	}
}

// readCachedAdmin looks up key and returns a valid DTO entry.
//
// Legacy-format cleanup is on-read invalidation + overwrite: an entry whose
// schemaVersion is missing/unknown was written by the old code as the full
// model.Admin JSON (credentials included), so it is deleted here and the
// caller reloads from DB and rewrites both ID/username keys with the DTO.
// Unread legacy entries expire with the normal cache TTL.
func (s *ServiceContext) readCachedAdmin(ctx context.Context, key string) (adminCacheEntry, bool) {
	if s == nil || s.CacheHelper == nil || key == "" {
		return adminCacheEntry{}, false
	}

	var entry adminCacheEntry
	if err := s.CacheHelper.GetJSON(ctx, key, &entry); err != nil {
		if !cache.IsCacheMiss(err) {
			slog.ErrorContext(ctx, "failed to read cached admin", "key", key, "error", err)
		}
		return adminCacheEntry{}, false
	}
	if entry.SchemaVersion != adminCacheSchemaVersion {
		s.deleteCacheKey(ctx, key)
		return adminCacheEntry{}, false
	}
	return entry, true
}

func (s *ServiceContext) GetAdminCached(ctx context.Context, adminID uint) (*model.Admin, error) {
	if entry, ok := s.readCachedAdmin(ctx, cache.AdminIDCacheKey(adminID)); ok {
		admin := entry.toAdmin()
		s.cacheAdminAliases(ctx, admin)
		return admin, nil
	}

	admin, err := s.AdminModel.FindOne(ctx, adminID)
	if err != nil {
		return nil, err
	}
	s.cacheAdminAliases(ctx, admin)
	return adminCacheEntryFromAdmin(admin).toAdmin(), nil
}

// GetAdminByUsernameCached looks up an admin by username (after case/whitespace normalization).
// Debt fix: an empty username previously returned (nil, nil) silently, which was
// asymmetric with the "return an error on lookup failure" contract; it now returns
// an explicit error, and nil is only ever accompanied by an error.
func (s *ServiceContext) GetAdminByUsernameCached(ctx context.Context, username string) (*model.Admin, error) {
	normalized := strings.ToLower(strings.TrimSpace(username))
	if normalized == "" {
		return nil, fmt.Errorf("username 不能为空")
	}

	if entry, ok := s.readCachedAdmin(ctx, cache.AdminCacheKey(normalized)); ok {
		admin := entry.toAdmin()
		s.cacheAdminAliases(ctx, admin)
		return admin, nil
	}

	admin, err := s.AdminModel.FindByUsername(ctx, normalized)
	if err != nil {
		return nil, err
	}
	s.cacheAdminAliases(ctx, admin)
	return adminCacheEntryFromAdmin(admin).toAdmin(), nil
}

func (s *ServiceContext) GetAdminRolesCached(ctx context.Context, adminID uint) ([]model.Role, error) {
	var roles []model.Role
	if err := s.cachedFetch(ctx, cache.AdminRolesCacheKey(adminID), &roles, func() (interface{}, error) {
		list, err := s.AdminModel.GetAdminRoles(ctx, adminID)
		if err != nil {
			return nil, err
		}
		return list, nil
	}); err != nil {
		return nil, err
	}
	return roles, nil
}

func (s *ServiceContext) InvalidateAdminCache(ctx context.Context, adminID uint, username string) {
	s.deleteCacheKey(ctx, cache.AdminIDCacheKey(adminID))
	if trimmed := strings.ToLower(strings.TrimSpace(username)); trimmed != "" {
		s.deleteCacheKey(ctx, cache.AdminCacheKey(trimmed))
	}
	s.InvalidateAdminRolesCache(ctx, adminID)
}

func (s *ServiceContext) InvalidateAdminRolesCache(ctx context.Context, adminID uint) {
	s.deleteCacheKey(ctx, cache.AdminRolesCacheKey(adminID))
}

// cacheAdminAliases writes ONE explicit DTO (adminCacheEntry) under both keys.
// Never cache the full model.Admin: JSON serialization would include the
// password hash and TOTP secret (AUD-100).
func (s *ServiceContext) cacheAdminAliases(ctx context.Context, admin *model.Admin) {
	if admin == nil || s == nil || s.CacheHelper == nil {
		return
	}

	entry := adminCacheEntryFromAdmin(admin)
	if admin.ID != 0 {
		if err := s.CacheHelper.SetJSON(ctx, cache.AdminIDCacheKey(admin.ID), entry, 0); err != nil {
			slog.ErrorContext(ctx, "failed to cache admin by id", "error", err)
		}
	}

	if username := strings.ToLower(strings.TrimSpace(admin.Username)); username != "" {
		if err := s.CacheHelper.SetJSON(ctx, cache.AdminCacheKey(username), entry, 0); err != nil {
			slog.ErrorContext(ctx, "failed to cache admin by username", "error", err)
		}
	}
}

// -------- Role helpers --------

func (s *ServiceContext) GetRoleCached(ctx context.Context, roleID uint) (*model.Role, error) {
	var role model.Role
	if err := s.cachedFetch(ctx, cache.RoleCacheKey(roleID), &role, func() (interface{}, error) {
		return s.RoleModel.FindOne(ctx, roleID)
	}); err != nil {
		return nil, err
	}
	return &role, nil
}

func (s *ServiceContext) GetRolePermissionIDsCached(ctx context.Context, roleID uint) ([]string, error) {
	var ids []string
	if err := s.cachedFetch(ctx, cache.RolePermissionsCacheKey(roleID), &ids, func() (interface{}, error) {
		values, err := s.RoleModel.GetRolePermissionIDs(ctx, roleID)
		if err != nil {
			return nil, err
		}
		return values, nil
	}); err != nil {
		return nil, err
	}
	return ids, nil
}

func (s *ServiceContext) InvalidateRoleCache(ctx context.Context, roleID uint) {
	s.deleteCacheKey(ctx, cache.RoleCacheKey(roleID))
	s.deleteCacheKey(ctx, cache.RolePermissionsCacheKey(roleID))
}

// -------- Permission helpers --------

func (s *ServiceContext) GetPermissionCached(ctx context.Context, permissionID string) (*model.Permission, error) {
	normalized := strings.ToLower(strings.TrimSpace(permissionID))
	if normalized == "" {
		return nil, nil
	}

	var perm model.Permission
	if err := s.cachedFetch(ctx, cache.PermissionCacheKey(normalized), &perm, func() (interface{}, error) {
		return s.PermissionModel.FindOne(ctx, normalized)
	}); err != nil {
		return nil, err
	}
	return &perm, nil
}

func (s *ServiceContext) InvalidatePermissionCache(ctx context.Context, permissionID string) {
	normalized := strings.ToLower(strings.TrimSpace(permissionID))
	if normalized == "" {
		return
	}
	s.deleteCacheKey(ctx, cache.PermissionCacheKey(normalized))
}

// -------- Game helpers --------

func (s *ServiceContext) GetGameCached(ctx context.Context, gameID uint) (*model.Game, error) {
	var game model.Game
	if err := s.cachedFetch(ctx, cache.GameCacheKey(gameID), &game, func() (interface{}, error) {
		return s.GameModel.FindOne(ctx, gameID)
	}); err != nil {
		return nil, err
	}
	return &game, nil
}

func (s *ServiceContext) ListAllGamesCached(ctx context.Context) ([]model.Game, error) {
	var games []model.Game
	if err := s.cachedFetch(ctx, cache.GamesCacheKey(), &games, func() (interface{}, error) {
		items, err := s.GameModel.ListAll(ctx)
		if err != nil {
			return nil, err
		}
		return items, nil
	}); err != nil {
		return nil, err
	}
	return games, nil
}

func (s *ServiceContext) InvalidateGameCache(ctx context.Context, gameID uint) {
	s.deleteCacheKey(ctx, cache.GameCacheKey(gameID))
	s.deleteCacheKey(ctx, cache.GamesCacheKey())
}

// -------- shared helpers --------

func (s *ServiceContext) deleteCacheKey(ctx context.Context, key string) {
	if s == nil || s.Cache == nil || key == "" {
		return
	}
	if err := s.Cache.Delete(ctx, key); err != nil {
		slog.ErrorContext(ctx, "failed to delete cache key", "key", key, "error", err)
	}
}
