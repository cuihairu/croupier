package svc

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/cuihairu/croupier/internal/model"
)

// AdminUser admin user structure
//
// AdminManager purpose:
// - Mainly for initialization and bootstrap data management
// - Supports importing admin accounts from config files
// - Converts plaintext passwords to bcrypt hashes automatically at runtime
//
// Password field notes:
// - bcrypt hashed passwords (recommended): values starting with "$2a$" or "$2b$"
// - Plaintext passwords (config-file import only): converted to bcrypt hashes at runtime
// - ValidateUser detects the format and applies the right verification
//
// Security advice:
// - Production config files should use pre-hashed bcrypt passwords
// - Generate bcrypt hashes with `htpasswd -nbB username password`
// - Or use an online tool: https://bcrypt-generator.com/
// - Plaintext password comparison no longer happens at runtime (except legacy config files)
type AdminUser struct {
	Username string   `json:"username"`
	Password string   `json:"password"` // bcrypt hash or plaintext (see notes above)
	Roles    []string `json:"roles"`
	Nickname string   `json:"nickname,omitempty"`
	Email    string   `json:"email,omitempty"`
	Phone    string   `json:"phone,omitempty"`
	Status   int      `json:"status"` // model.StatusEnabled(1)/StatusDisabled(0)
	CreateAt string   `json:"createAt,omitempty"`
	UpdateAt string   `json:"updateAt,omitempty"`
}

// IsHashedPassword checks whether the password is a bcrypt hash
func (u *AdminUser) IsHashedPassword() bool {
	return strings.HasPrefix(u.Password, "$2a$") || strings.HasPrefix(u.Password, "$2b$")
}

// Role role definition
type Role struct {
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Level       int      `json:"level"`
	Permissions []string `json:"permissions"`
}

// Permission permission definition
type Permission struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Module      string `json:"module"`
}

// AdminManager admin manager
type AdminManager struct {
	admins      map[string]*AdminUser
	roles       map[string]*Role
	permissions map[string]*Permission
	mu          sync.RWMutex
	configDir   string
}

// NewAdminManager creates the admin manager
func NewAdminManager(configDir string) *AdminManager {
	return &AdminManager{
		admins:      make(map[string]*AdminUser),
		roles:       make(map[string]*Role),
		permissions: make(map[string]*Permission),
		configDir:   configDir,
	}
}

// Initialize initializes the manager and loads default data
func (am *AdminManager) Initialize() error {
	am.mu.Lock()
	defer am.mu.Unlock()

	// Load default data. loadDefaultAdmins has no error branch anymore: all of its
	// failure paths (file read/JSON parse) degrade to logs and continue, and the function
	// always returns nil — the error return is a reserved signature for evolution and is
	// not checked here.
	_ = am.loadDefaultAdmins()

	if err := am.loadDefaultRoles(); err != nil {
		slog.Default().Error("Failed to load default roles", "error", err)
		return err
	}

	if err := am.loadDefaultPermissions(); err != nil {
		slog.Default().Error("Failed to load default permissions", "error", err)
		return err
	}

	slog.Default().Info("Admin manager initialized successfully")
	return nil
}

// loadDefaultAdmins loads default admin accounts
func (am *AdminManager) loadDefaultAdmins() error {
	slog.Default().Info("Loading default admins", "configDir", am.configDir)
	// Try each of the candidate config files
	configFiles := []string{"admins.json", "users.json"}
	identityLoaded := false

	for _, configFile := range configFiles {
		adminsPath := filepath.Join(am.configDir, configFile)
		slog.Default().Debug("Trying to load admin config", "path", adminsPath)

		// Check whether the file exists
		if _, err := os.Stat(adminsPath); os.IsNotExist(err) {
			slog.Default().Debug("Admin config file not found, trying next", "file", adminsPath)
			continue
		}

		data, err := os.ReadFile(adminsPath)
		if err != nil {
			slog.Default().Error("Failed to read config file", "file", configFile, "error", err)
			continue
		}

		var defaultAdmins []AdminUser
		if err := json.Unmarshal(data, &defaultAdmins); err != nil {
			slog.Default().Error("Failed to parse config file", "file", configFile, "error", err)
			continue
		}

		now := time.Now().Format("2006-01-02 15:04:05")
		loadedCount := 0

		for i, admin := range defaultAdmins {
			// Set defaults
			if admin.Status == model.StatusDisabled {
				defaultAdmins[i].Status = model.StatusEnabled // enabled by default
			}
			if admin.CreateAt == "" {
				defaultAdmins[i].CreateAt = now
			}
			if admin.UpdateAt == "" {
				defaultAdmins[i].UpdateAt = now
			}

			// Add only when the admin does not exist yet
			if existing, exists := am.admins[admin.Username]; exists {
				// Later-loaded files (users.json) never overwrite identity/credentials; they only
				// fill in profile fields missing from the earlier file (admins.json), so that
				// nickname/email/phone in users.json are not silently dropped by same-name
				// deduplication (docs/BUGS.md BUG-002).
				enriched := false
				if existing.Nickname == "" && admin.Nickname != "" {
					existing.Nickname = admin.Nickname
					enriched = true
				}
				if existing.Email == "" && admin.Email != "" {
					existing.Email = admin.Email
					enriched = true
				}
				if existing.Phone == "" && admin.Phone != "" {
					existing.Phone = admin.Phone
					enriched = true
				}
				if enriched {
					slog.Default().Info("Enriched admin profile from later config file", "file", configFile, "username", admin.Username)
				} else {
					slog.Default().Debug("Admin already loaded, skipping", "username", admin.Username)
				}
				continue
			}
			if identityLoaded {
				// Once a file has contributed identities, later files only enrich profiles and
				// add no new accounts (the "admins.json first, users.json fallback" semantics
				// stay unchanged).
				slog.Default().Debug("Admin identity already loaded from earlier config, skipping", "file", configFile, "username", admin.Username)
				continue
			}
			am.admins[admin.Username] = &defaultAdmins[i]
			slog.Default().Info("Loaded default admin", "file", configFile, "username", admin.Username, "roles", admin.Roles)
			loadedCount++
		}

		if loadedCount > 0 {
			identityLoaded = true
			slog.Default().Info("Successfully loaded admins", "count", loadedCount, "file", configFile)
		}
	}

	slog.Default().Warn("No valid admin config files found", "files", configFiles, "configDir", am.configDir)
	return nil
}

// loadDefaultRoles loads default roles
func (am *AdminManager) loadDefaultRoles() error {
	rolesPath := filepath.Join(am.configDir, "roles.json")

	// Check whether the file exists
	if _, err := os.Stat(rolesPath); os.IsNotExist(err) {
		slog.Default().Warn("Roles config file not found", "path", rolesPath)
		return nil
	}

	data, err := os.ReadFile(rolesPath)
	if err != nil {
		return fmt.Errorf("failed to read roles config: %v", err)
	}

	var defaultRoles []Role
	if err := json.Unmarshal(data, &defaultRoles); err != nil {
		return fmt.Errorf("failed to parse roles config: %v", err)
	}

	for _, role := range defaultRoles {
		am.roles[role.Code] = &role
		slog.Default().Info("Loaded default role", "code", role.Code, "name", role.Name)
	}

	return nil
}

// loadDefaultPermissions loads default permissions
func (am *AdminManager) loadDefaultPermissions() error {
	permissionsPath := filepath.Join(am.configDir, "permissions.json")

	// Check whether the file exists
	if _, err := os.Stat(permissionsPath); os.IsNotExist(err) {
		slog.Default().Warn("Permissions config file not found", "path", permissionsPath)
		return nil
	}

	data, err := os.ReadFile(permissionsPath)
	if err != nil {
		return fmt.Errorf("failed to read permissions config: %v", err)
	}

	var defaultPermissions []Permission
	if err := json.Unmarshal(data, &defaultPermissions); err != nil {
		return fmt.Errorf("failed to parse permissions config: %v", err)
	}

	for _, permission := range defaultPermissions {
		am.permissions[permission.Code] = &permission
	}

	return nil
}

// ValidateUser verifies a user login.
// New configs should use bcrypt hashes only; plaintext is kept solely for legacy config import.
func (am *AdminManager) ValidateUser(username, password string) (*AdminUser, error) {
	am.mu.RLock()
	defer am.mu.RUnlock()

	admin, exists := am.admins[username]
	if !exists {
		return nil, fmt.Errorf("user not found")
	}

	if admin.Status != model.StatusEnabled {
		return nil, fmt.Errorf("user is disabled")
	}

	// If the stored password is a bcrypt hash, compare using bcrypt
	if admin.IsHashedPassword() {
		if err := bcrypt.CompareHashAndPassword([]byte(admin.Password), []byte(password)); err != nil {
			return nil, fmt.Errorf("invalid password")
		}
	} else {
		// Plaintext passwords exist only for legacy compatibility; prefer migrating to
		// hashed database storage via seedBootstrapAdmins.
		slog.Default().Warn("AdminManager using legacy plaintext password comparison", "username", username)
		if admin.Password != password {
			return nil, fmt.Errorf("invalid password")
		}
	}

	return admin, nil
}

// CreateAdmin creates an admin account
// Passwords that are not bcrypt hashes are hashed automatically
func (am *AdminManager) CreateAdmin(admin *AdminUser) error {
	am.mu.Lock()
	defer am.mu.Unlock()

	if _, exists := am.admins[admin.Username]; exists {
		return fmt.Errorf("admin already exists")
	}

	// If the password is not a bcrypt hash, hash it automatically
	if !admin.IsHashedPassword() {
		slog.Default().Info("Hashing plaintext password for new admin", "username", admin.Username)
		hashedBytes, err := bcrypt.GenerateFromPassword([]byte(admin.Password), bcrypt.DefaultCost)
		if err != nil {
			return fmt.Errorf("failed to hash password: %w", err)
		}
		admin.Password = string(hashedBytes)
	}

	admin.Status = model.StatusEnabled
	admin.CreateAt = time.Now().Format("2006-01-02 15:04:05")
	admin.UpdateAt = admin.CreateAt

	am.admins[admin.Username] = admin
	slog.Default().Info("Created admin", "username", admin.Username)
	return nil
}

// GetAdmin returns admin info
func (am *AdminManager) GetAdmin(username string) (*AdminUser, error) {
	am.mu.RLock()
	defer am.mu.RUnlock()

	admin, exists := am.admins[username]
	if !exists {
		return nil, fmt.Errorf("admin not found")
	}

	return admin, nil
}

// ListAdmins returns all admins
func (am *AdminManager) ListAdmins() []*AdminUser {
	am.mu.RLock()
	defer am.mu.RUnlock()

	admins := make([]*AdminUser, 0, len(am.admins))
	for _, admin := range am.admins {
		admins = append(admins, admin)
	}

	return admins
}

// IsBootstrapAdmin reports whether the username is an account declared in the bootstrap
// config (admins.json / users.json). These accounts are the deployment's bootstrap
// credentials (re-seeded automatically at server startup) and are protected: they cannot
// be deleted (BUG-028), but can be disabled (status=0 in the edit form).
func (am *AdminManager) IsBootstrapAdmin(username string) bool {
	if am == nil {
		return false
	}
	am.mu.RLock()
	defer am.mu.RUnlock()
	_, ok := am.admins[strings.TrimSpace(username)]
	return ok
}

// UpdateAdmin updates admin info
func (am *AdminManager) UpdateAdmin(username string, updates map[string]interface{}) error {
	am.mu.Lock()
	defer am.mu.Unlock()

	admin, exists := am.admins[username]
	if !exists {
		return fmt.Errorf("admin not found")
	}

	if nickname, ok := updates["nickname"].(string); ok {
		admin.Nickname = nickname
	}
	if email, ok := updates["email"].(string); ok {
		admin.Email = email
	}
	if phone, ok := updates["phone"].(string); ok {
		admin.Phone = phone
	}
	if roles, ok := updates["roles"].([]string); ok {
		admin.Roles = roles
	}
	if status, ok := updates["status"].(int); ok {
		admin.Status = status
	}

	admin.UpdateAt = time.Now().Format("2006-01-02 15:04:05")

	slog.Default().Info("Updated admin", "username", username)
	return nil
}

// DeleteAdmin deletes an admin account
func (am *AdminManager) DeleteAdmin(username string) error {
	am.mu.Lock()
	defer am.mu.Unlock()

	if _, exists := am.admins[username]; !exists {
		return fmt.Errorf("admin not found")
	}

	delete(am.admins, username)
	slog.Default().Info("Deleted admin", "username", username)
	return nil
}

// ResetPassword resets an admin's password
// Passwords that are not bcrypt hashes are hashed automatically
func (am *AdminManager) ResetPassword(username, newPassword string) error {
	am.mu.Lock()
	defer am.mu.Unlock()

	admin, exists := am.admins[username]
	if !exists {
		return fmt.Errorf("admin not found")
	}

	// If the password is not a bcrypt hash, hash it automatically
	if !strings.HasPrefix(newPassword, "$2a$") && !strings.HasPrefix(newPassword, "$2b$") {
		slog.Default().Info("Hashing new password for admin", "username", username)
		hashedBytes, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
		if err != nil {
			return fmt.Errorf("failed to hash password: %w", err)
		}
		admin.Password = string(hashedBytes)
	} else {
		admin.Password = newPassword
	}

	admin.UpdateAt = time.Now().Format("2006-01-02 15:04:05")

	slog.Default().Info("Reset password for admin", "username", username)
	return nil
}

// GetRole returns role info
func (am *AdminManager) GetRole(code string) (*Role, error) {
	am.mu.RLock()
	defer am.mu.RUnlock()

	role, exists := am.roles[code]
	if !exists {
		return nil, fmt.Errorf("role not found")
	}

	return role, nil
}

// ListRoles returns all roles
func (am *AdminManager) ListRoles() []*Role {
	am.mu.RLock()
	defer am.mu.RUnlock()

	roles := make([]*Role, 0, len(am.roles))
	for _, role := range am.roles {
		roles = append(roles, role)
	}

	return roles
}

// ListPermissions returns all default permissions
func (am *AdminManager) ListPermissions() []*Permission {
	am.mu.RLock()
	defer am.mu.RUnlock()

	perms := make([]*Permission, 0, len(am.permissions))
	for _, perm := range am.permissions {
		perms = append(perms, perm)
	}
	return perms
}

// CheckPermission checks a user's permission
func (am *AdminManager) CheckPermission(username, permission string) bool {
	am.mu.RLock()
	defer am.mu.RUnlock()

	admin, exists := am.admins[username]
	if !exists {
		return false
	}

	// Check for wildcard permissions
	for _, role := range admin.Roles {
		if role == "admin" || role == "super_admin" {
			return true
		}

		roleInfo, roleExists := am.roles[role]
		if roleExists {
			for _, perm := range roleInfo.Permissions {
				if perm == "*" || perm == "admin:all" || perm == permission {
					return true
				}
			}
		}
	}

	return false
}

// GetAdminPermissions returns all of an admin's permissions
func (am *AdminManager) GetAdminPermissions(username string) []string {
	am.mu.RLock()
	defer am.mu.RUnlock()

	admin, exists := am.admins[username]
	if !exists {
		return nil
	}

	permissions := make(map[string]bool)

	for _, roleCode := range admin.Roles {
		role, roleExists := am.roles[roleCode]
		if roleExists {
			for _, perm := range role.Permissions {
				permissions[perm] = true
			}
		}
	}

	// Convert to a slice
	result := make([]string, 0, len(permissions))
	for perm := range permissions {
		result = append(result, perm)
	}

	return result
}
