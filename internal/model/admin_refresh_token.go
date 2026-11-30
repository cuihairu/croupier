package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"gorm.io/gorm"
)

// HashRefreshToken converts a plaintext refresh token into sha256 hex (64 fixed-length chars), shared by
// storage and redemption checks. The plaintext appears only once in the issue/rotation response; it is hashed when persisted.
func HashRefreshToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// AdminRefreshToken is the persistent state of refresh token rotation (AUD-052): one row corresponds
// to one issued refresh JWT. Non-empty UsedAt means the token has been redeemed once -- refresh tokens
// are one-time, redemption rotates out a new pair; a redeemed/revoked token appearing again is replay,
// triggering revocation of all refresh tokens for that account (reuse detection requires server-side
// persistent state, which a pure stateless JWT scheme cannot provide).
type AdminRefreshToken struct {
	gorm.Model
	// AdminID is the owning account (replay revokes the whole family by account).
	AdminID uint `gorm:"index"`
	// TokenHash = sha256 hex(raw refresh JWT); the unique index supports redemption/replay detection.
	TokenHash string `gorm:"size:64;uniqueIndex"`
	// RotatedFromID is the upstream token ID in the rotation chain (0 = issued directly at login), for audit traceback.
	RotatedFromID uint `gorm:"index"`
	ExpiresAt     time.Time
	UsedAt        *time.Time
	Revoked       bool
	// Issuance context (audit traceback; not part of redemption checks).
	ClientIP  string `gorm:"size:64"`
	UserAgent string `gorm:"size:255"`
}

func (AdminRefreshToken) TableName() string { return "admin_refresh_tokens" }

// AdminRefreshTokenModel provides data access for admin_refresh_tokens.
type AdminRefreshTokenModel struct {
	db *gorm.DB
}

// NewAdminRefreshTokenModel creates a refresh token model.
func NewAdminRefreshTokenModel(db *gorm.DB) *AdminRefreshTokenModel {
	return &AdminRefreshTokenModel{db: db}
}

// Create inserts a new refresh token row.
func (m *AdminRefreshTokenModel) Create(ctx context.Context, row *AdminRefreshToken) error {
	return m.db.WithContext(ctx).Create(row).Error
}

// FindByHash fetches a token row by hash (redemption/replay detection path).
func (m *AdminRefreshTokenModel) FindByHash(ctx context.Context, hash string) (*AdminRefreshToken, error) {
	var row AdminRefreshToken
	err := m.db.WithContext(ctx).Where("token_hash = ?", hash).First(&row).Error
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// MarkUsed marks redemption (rotation): one write, after which the token is void and replay is recognized.
func (m *AdminRefreshTokenModel) MarkUsed(ctx context.Context, id uint, usedAt time.Time) error {
	return m.db.WithContext(ctx).Model(&AdminRefreshToken{}).Where("id = ?", id).
		Update("used_at", usedAt).Error
}

// RevokeAllForAdmin revokes all non-revoked refresh tokens for the account (replay response / logout everywhere).
func (m *AdminRefreshTokenModel) RevokeAllForAdmin(ctx context.Context, adminID uint) error {
	return m.db.WithContext(ctx).Model(&AdminRefreshToken{}).
		Where("admin_id = ? AND revoked = ?", adminID, false).
		Update("revoked", true).Error
}
