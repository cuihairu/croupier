package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"log/slog"
)

// AdminModel exposes CRUD helpers backed by gorm.
type AdminModel struct {
	db *gorm.DB
}

// NewAdminModel creates a new AdminModel.
func NewAdminModel(db *gorm.DB) *AdminModel {
	return &AdminModel{db: db}
}

// ListAdminsOptions controls pagination and filtering for listing admins.
type ListAdminsOptions struct {
	Page     int
	PageSize int
	Search   string
	Role     string
	Status   *int
}

// Create inserts an admin with the given password (hashed internally).
//
// Password format:
// - Bcrypt hash (recommended): "$2a$" or "$2b$" prefix - used directly
// - Plaintext (not recommended): will be hashed with bcrypt before storage
func (m *AdminModel) Create(ctx context.Context, admin *Admin, password string) error {
	var hashedPassword string

	// Check if password is already a bcrypt hash
	if strings.HasPrefix(password, "$2a$") || strings.HasPrefix(password, "$2b$") {
		hashedPassword = password
		slog.Default().Info("Using pre-hashed password for admin", "username", admin.Username)
	} else {
		// Warn about plaintext password in production
		slog.Default().Warn("Creating admin with plaintext password - will be hashed", "username", admin.Username)
		hashedBytes, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return fmt.Errorf("failed to hash password: %w", err)
		}
		hashedPassword = string(hashedBytes)
	}

	admin.PasswordHash = hashedPassword
	return m.db.WithContext(ctx).Create(admin).Error
}

// FindOne fetches an admin by ID.
func (m *AdminModel) FindOne(ctx context.Context, id uint) (*Admin, error) {
	var admin Admin
	if err := m.db.WithContext(ctx).First(&admin, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("admin not found")
		}
		return nil, err
	}
	return &admin, nil
}

// FindByUsername fetches an admin by username.
func (m *AdminModel) FindByUsername(ctx context.Context, username string) (*Admin, error) {
	var admin Admin
	if err := m.db.WithContext(ctx).Where("username = ?", username).First(&admin).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("admin not found")
		}
		return nil, err
	}
	return &admin, nil
}

// FindEmailsByDomain returns registered emails in the same domain (ignoring soft-deleted rows;
// #51c registration alias normalization dedup check — admins is small, so a LIKE scan is acceptable). Only the email column is fetched.
func (m *AdminModel) FindEmailsByDomain(ctx context.Context, domain string) ([]string, error) {
	var emails []string
	err := m.db.WithContext(ctx).Model(&Admin{}).Unscoped().
		Where("email LIKE ?", "%@"+domain).
		Pluck("email", &emails).Error
	return emails, err
}

// Update updates the admin with arbitrary fields.
func (m *AdminModel) Update(ctx context.Context, id uint, updates map[string]interface{}) error {
	return m.db.WithContext(ctx).Model(&Admin{}).Where("id = ?", id).Updates(updates).Error
}

// Delete hard-deletes an admin by ID. Hard delete by design: admins.username
// has a physical unique index, so a soft-deleted row would block recreating
// the same username with a duplicate-key 500 (same soft-deleted-row-occupies-unique-index issue as fd88b420f).
func (m *AdminModel) Delete(ctx context.Context, id uint) error {
	return m.db.WithContext(ctx).Unscoped().Delete(&Admin{}, id).Error
}

// List returns paginated admins plus total count.
func (m *AdminModel) List(ctx context.Context, opts ListAdminsOptions) ([]Admin, int64, error) {
	if opts.Page <= 0 {
		opts.Page = 1
	}
	if opts.PageSize <= 0 {
		opts.PageSize = 20
	}

	var (
		admins []Admin
		total  int64
	)

	query := m.db.WithContext(ctx).Model(&Admin{})

	if opts.Search != "" {
		query = query.Where("username LIKE ? OR nickname LIKE ? OR email LIKE ?",
			"%"+opts.Search+"%", "%"+opts.Search+"%", "%"+opts.Search+"%")
	}

	if opts.Role != "" {
		query = query.Joins("INNER JOIN admin_roles ON admins.id = admin_roles.admin_id").
			Joins("INNER JOIN roles ON admin_roles.role_id = roles.id").
			Where("roles.name = ?", opts.Role)
	}

	if opts.Status != nil {
		query = query.Where("status = ?", *opts.Status)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (opts.Page - 1) * opts.PageSize
	if err := query.Offset(offset).Limit(opts.PageSize).Find(&admins).Error; err != nil {
		return nil, 0, err
	}

	return admins, total, nil
}

// ValidatePassword validates credentials and updates last login timestamp.
func (m *AdminModel) ValidatePassword(ctx context.Context, username, password string) (*Admin, error) {
	admin, err := m.FindByUsername(ctx, username)
	if err != nil {
		return nil, err
	}

	if err := bcrypt.CompareHashAndPassword([]byte(admin.PasswordHash), []byte(password)); err != nil {
		return nil, fmt.Errorf("invalid password")
	}

	now := time.Now().UTC()
	if err := m.Update(ctx, admin.ID, map[string]interface{}{
		"last_login_at": now,
	}); err != nil {
		// best-effort update
		fmt.Printf("failed to update last login time: %v\n", err)
	}
	admin.LastLoginAt = &now
	return admin, nil
}

// UpdatePassword updates an admin password.
func (m *AdminModel) UpdatePassword(ctx context.Context, id uint, newPassword string) error {
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("failed to hash password: %w", err)
	}
	return m.db.WithContext(ctx).
		Model(&Admin{}).
		Where("id = ?", id).
		Update("password_hash", string(hashedPassword)).Error
}

// RecordLoginFailure atomically increments the consecutive-failure counter
// and returns the new value. When the value reaches threshold, the account
// is locked until now+lockDuration. The increment is done in SQL so
// concurrent login attempts cannot lose updates.
func (m *AdminModel) RecordLoginFailure(ctx context.Context, id uint, threshold int, lockDuration time.Duration) (attempts int, lockedUntil *time.Time, err error) {
	if err := m.db.WithContext(ctx).Model(&Admin{}).Where("id = ?", id).
		Update("failed_attempts", gorm.Expr("failed_attempts + 1")).Error; err != nil {
		return 0, nil, err
	}
	var admin Admin
	if err := m.db.WithContext(ctx).Select("failed_attempts", "locked_until").
		Where("id = ?", id).First(&admin).Error; err != nil {
		return 0, nil, err
	}
	attempts = admin.FailedAttempts
	if attempts >= threshold && (admin.LockedUntil == nil || admin.LockedUntil.Before(time.Now())) {
		until := time.Now().Add(lockDuration).UTC()
		if err := m.db.WithContext(ctx).Model(&Admin{}).Where("id = ?", id).
			Update("locked_until", until).Error; err != nil {
			return attempts, nil, err
		}
		lockedUntil = &until
	}
	return attempts, lockedUntil, nil
}

// ResetLoginFailures clears the failure counter and any stale lock after a
// successful local login.
func (m *AdminModel) ResetLoginFailures(ctx context.Context, id uint) error {
	return m.db.WithContext(ctx).Model(&Admin{}).Where("id = ?", id).
		Updates(map[string]interface{}{
			"failed_attempts": 0,
			"locked_until":    nil,
		}).Error
}

// GetTokenVersion returns the admin's current token version.
func (m *AdminModel) GetTokenVersion(ctx context.Context, id uint) (int, error) {
	var admin Admin
	if err := m.db.WithContext(ctx).Select("token_version").Where("id = ?", id).First(&admin).Error; err != nil {
		return 0, err
	}
	return admin.TokenVersion, nil
}

// BumpTokenVersion atomically increments the token version, revoking every
// JWT issued before this point. Used by logout, password change and account
// disable.
func (m *AdminModel) BumpTokenVersion(ctx context.Context, id uint) error {
	return m.db.WithContext(ctx).Model(&Admin{}).Where("id = ?", id).
		Update("token_version", gorm.Expr("token_version + 1")).Error
}

// SetOTPSecret stages a TOTP secret for confirmation (not yet enabled).
func (m *AdminModel) SetOTPSecret(ctx context.Context, id uint, secret string) error {
	return m.db.WithContext(ctx).Model(&Admin{}).Where("id = ?", id).
		Update("otp_secret", secret).Error
}

// EnableOTP marks TOTP as confirmed for the admin.
func (m *AdminModel) EnableOTP(ctx context.Context, id uint) error {
	return m.db.WithContext(ctx).Model(&Admin{}).Where("id = ?", id).
		Update("otp_enabled", true).Error
}

// DisableOTP clears the TOTP secret and disables the second factor.
func (m *AdminModel) DisableOTP(ctx context.Context, id uint) error {
	return m.db.WithContext(ctx).Model(&Admin{}).Where("id = ?", id).
		Updates(map[string]interface{}{
			"otp_secret":  "",
			"otp_enabled": false,
		}).Error
}

// AssignRole attaches a role to an admin.
func (m *AdminModel) AssignRole(ctx context.Context, adminID, roleID uint) error {
	adminRole := &AdminRole{
		AdminID: adminID,
		RoleID:  roleID,
	}
	return m.db.WithContext(ctx).Create(adminRole).Error
}

// RemoveRole detaches a role from an admin.
func (m *AdminModel) RemoveRole(ctx context.Context, adminID, roleID uint) error {
	return m.db.WithContext(ctx).
		Where("admin_id = ? AND role_id = ?", adminID, roleID).
		Delete(&AdminRole{}).Error
}

// GetAdminRoles returns roles for an admin.
func (m *AdminModel) GetAdminRoles(ctx context.Context, adminID uint) ([]Role, error) {
	var roles []Role
	err := m.db.WithContext(ctx).
		Joins("INNER JOIN admin_roles ON roles.id = admin_roles.role_id").
		Where("admin_roles.admin_id = ?", adminID).
		Find(&roles).Error
	return roles, err
}

// SetGameScope assigns a game scope to an admin.
func (m *AdminModel) SetGameScope(ctx context.Context, adminID, gameID uint) error {
	scope := &AdminGameScope{
		AdminID: adminID,
		GameID:  gameID,
	}
	return m.db.WithContext(ctx).Create(scope).Error
}

// RemoveGameScope removes a game scope entry.
func (m *AdminModel) RemoveGameScope(ctx context.Context, adminID, gameID uint) error {
	return m.db.WithContext(ctx).
		Where("admin_id = ? AND game_id = ?", adminID, gameID).
		Delete(&AdminGameScope{}).Error
}

// SetGameEnvScope assigns a game env scope to an admin.
func (m *AdminModel) SetGameEnvScope(ctx context.Context, adminID, gameID uint, env string) error {
	scope := &AdminGameEnvScope{
		AdminID: adminID,
		GameID:  gameID,
		Env:     env,
	}
	return m.db.WithContext(ctx).Create(scope).Error
}

// RemoveGameEnvScope removes a game env scope entry.
func (m *AdminModel) RemoveGameEnvScope(ctx context.Context, adminID, gameID uint, env string) error {
	return m.db.WithContext(ctx).
		Where("admin_id = ? AND game_id = ? AND env = ?", adminID, gameID, env).
		Delete(&AdminGameEnvScope{}).Error
}

// GetAdminGames returns all games scoped to an admin.
func (m *AdminModel) GetAdminGames(ctx context.Context, adminID uint) ([]AdminGameScope, error) {
	var scopes []AdminGameScope
	err := m.db.WithContext(ctx).
		Where("admin_id = ?", adminID).
		Find(&scopes).Error
	return scopes, err
}

// GetAdminEnvScopes returns all game-env scopes for an admin.
func (m *AdminModel) GetAdminEnvScopes(ctx context.Context, adminID uint) ([]AdminGameEnvScope, error) {
	var scopes []AdminGameEnvScope
	err := m.db.WithContext(ctx).
		Where("admin_id = ?", adminID).
		Find(&scopes).Error
	return scopes, err
}

// LastScope holds the last-selected game/env for an admin.
type LastScope struct {
	GameID string
	Env    string
}

// GetLastScope returns the admin's last-selected game/env.
func (m *AdminModel) GetLastScope(ctx context.Context, adminID uint) (LastScope, error) {
	var admin Admin
	err := m.db.WithContext(ctx).Select("last_game_id", "last_env").Where("id = ?", adminID).First(&admin).Error
	if err != nil {
		return LastScope{}, err
	}
	return LastScope{GameID: admin.LastGameID, Env: admin.LastEnv}, nil
}

// UpdateLastScope persists the admin's game/env selection.
func (m *AdminModel) UpdateLastScope(ctx context.Context, adminID uint, gameID, env string) error {
	return m.db.WithContext(ctx).Model(&Admin{}).Where("id = ?", adminID).
		Updates(map[string]interface{}{
			"last_game_id": gameID,
			"last_env":     env,
		}).Error
}
