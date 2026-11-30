package model

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// EmailVerification carries the registration email verification token (OPEN-ISSUES #51c batch 2).
//
// Design notes:
//   - Store only the SHA-256 hash, not plaintext: the token is sent via email links and cannot be replayed if the database leaks
//   - One-time semantics are carried by used_at (same as admin_otp_recovery_codes): the verification callback's single
//     UPDATE ... WHERE used_at IS NULL naturally guards against concurrent reuse
//   - Resend invalidates: before issuing a new token, mark all of the account's unused tokens as used, so old links fail immediately.
type EmailVerification struct {
	ID        uint   `gorm:"primarykey"`
	AdminID   uint   `gorm:"not null;index"`
	TokenHash string `gorm:"size:64;not null;uniqueIndex"`
	// Purpose reserves the purpose distinction (currently only register); reusing
	// this table for change-email / password-recovery later avoids another column migration.
	Purpose   string     `gorm:"size:32;not null;default:register;index"`
	ExpiresAt time.Time  `gorm:"index"`
	UsedAt    *time.Time `gorm:"index"`
	CreatedAt time.Time  `gorm:"autoCreateTime"`
}

func (EmailVerification) TableName() string { return "email_verifications" }

// EmailVerificationModel persists email verification tokens.
type EmailVerificationModel struct {
	db *gorm.DB
}

func NewEmailVerificationModel(db *gorm.DB) *EmailVerificationModel {
	return &EmailVerificationModel{db: db}
}

func (m *EmailVerificationModel) ensure() error {
	if m == nil || m.db == nil {
		return errors.New("email verification model 未初始化")
	}
	return nil
}

// CreateInvalidatingActive invalidates the account's unused tokens of the same purpose and writes a new token
// in one transaction. Resend invalidates: each account has at most one usable token, and an old email link reports invalid.
func (m *EmailVerificationModel) CreateInvalidatingActive(ctx context.Context, row *EmailVerification) error {
	if err := m.ensure(); err != nil {
		return err
	}
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		if err := tx.Model(&EmailVerification{}).
			Where("admin_id = ? AND purpose = ? AND used_at IS NULL", row.AdminID, row.Purpose).
			Update("used_at", now).Error; err != nil {
			return err
		}
		return tx.Create(row).Error
	})
}

// FindValidByTokenHash returns the unused, unexpired token for that hash; not found (used / expired / nonexistent)
// uniformly returns nil, nil - the external reason is not distinguished, avoiding token validity probing.
func (m *EmailVerificationModel) FindValidByTokenHash(ctx context.Context, tokenHash string) (*EmailVerification, error) {
	if err := m.ensure(); err != nil {
		return nil, err
	}
	var row EmailVerification
	err := m.db.WithContext(ctx).
		Where("token_hash = ? AND used_at IS NULL AND expires_at > ?", tokenHash, time.Now()).
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

// Consume marks the token used and sets the corresponding account's email_verified true in one
// transaction. The single UPDATE ... WHERE used_at IS NULL guards against concurrent reuse; a false
// return means the token was already consumed concurrently.
func (m *EmailVerificationModel) Consume(ctx context.Context, verification *EmailVerification) (bool, error) {
	if err := m.ensure(); err != nil {
		return false, err
	}
	now := time.Now()
	var consumed bool
	err := m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&EmailVerification{}).
			Where("id = ? AND used_at IS NULL", verification.ID).
			Update("used_at", now)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		consumed = true
		return tx.Model(&Admin{}).Where("id = ?", verification.AdminID).
			Update("email_verified", true).Error
	})
	if err != nil {
		return false, err
	}
	return consumed, nil
}

// LatestCreatedAtFor returns the time of the most recent token issuance for the account's purpose (zero value
// means never issued). Used for resend rate control: resend requests within the interval are rejected directly, preventing flooding.
func (m *EmailVerificationModel) LatestCreatedAtFor(ctx context.Context, adminID uint, purpose string) (time.Time, error) {
	if err := m.ensure(); err != nil {
		return time.Time{}, err
	}
	var row EmailVerification
	err := m.db.WithContext(ctx).
		Where("admin_id = ? AND purpose = ?", adminID, purpose).
		Order("id DESC").First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return time.Time{}, nil
		}
		return time.Time{}, err
	}
	return row.CreatedAt, nil
}
