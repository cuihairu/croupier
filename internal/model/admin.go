package model

import (
	"time"

	"gorm.io/gorm"
)

// Admin represents administrator accounts.
type Admin struct {
	gorm.Model
	Username     string `gorm:"uniqueIndex;size:64;not null"`
	Nickname     string `gorm:"size:128;index"`
	Email        string `gorm:"size:256;index"`
	Phone        string `gorm:"size:32;index"`
	Avatar       string `gorm:"size:512"`
	PasswordHash string `gorm:"size:255"`
	Status       int    `gorm:"default:1;index"` // 1:active 0:disabled
	OTPSecret    string `gorm:"size:64"`
	// OTPEnabled marks whether this local account has confirmed enabling TOTP second-factor verification;
	// it is checked only for local provider logins, LDAP/OIDC logins skip it (MFA is the IdP's responsibility).
	OTPEnabled bool `gorm:"not null;default:false"`
	// EmailVerified marks the registration email as having completed ownership verification (#51c batch 2).
	// Login is blocked only when auth.email.verificationRequired=true and the account has an email; LDAP/OIDC
	// logins skip it (email belongs to the IdP). Existing accounts are false; an admin can turn off the switch
	// to allow them through or have them go through the resend verification flow.
	EmailVerified bool `gorm:"not null;default:false"`
	// FailedAttempts records consecutive password failure counts (local provider only),
	// cleared on successful login; once the threshold is reached, LockedUntil carries the lock deadline.
	FailedAttempts int        `gorm:"not null;default:0"`
	LockedUntil    *time.Time `gorm:"index"`
	// TokenVersion increases monotonically and is written into claims when issuing a JWT; it is incremented on
	// password change/disable/logout, and the middleware rejects a mismatch, implementing immediate token revocation.
	TokenVersion int `gorm:"not null;default:0"`
	// MustChangePassword marks that the next login must first change the password (the scenario where a
	// temporary password is issued at creation). The login response carries mustChangePassword=true and the
	// frontend forces the password-change flow; it is cleared after a self-service change or an admin reset.
	MustChangePassword bool `gorm:"not null;default:false"`
	// PasswordExpiresAt is the password expiry deadline; NULL means valid indefinitely. When expired at login it is
	// treated like MustChangePassword (the frontend forces a password change), and it resets to NULL after a password change.
	PasswordExpiresAt *time.Time `gorm:"index"`
	LastLoginAt       *time.Time `gorm:"index"`
	LastGameID        string     `gorm:"size:64;index"` // Last selected game ID (business identifier)
	LastEnv           string     `gorm:"size:64"`       // Last selected environment
	CreatedBy         uint       `gorm:"index"`
	UpdatedBy         uint
}

// TableName implements gorm's tabler interface.
func (Admin) TableName() string {
	return "admins"
}
