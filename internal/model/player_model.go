package model

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// PlayerModel provides player data access methods
type PlayerModel struct {
	db *gorm.DB
}

// NewPlayerModel creates a player model instance
func NewPlayerModel(db *gorm.DB) *PlayerModel {
	return &PlayerModel{db: db}
}

// ListPlayersOptions controls pagination and filtering options for player list queries
type ListPlayersOptions struct {
	Page     int
	PageSize int
	GameID   string
	Search   string
	Status   *int
	Level    *int
	VIP      *int
}

// Create creates a new player
func (m *PlayerModel) Create(ctx context.Context, player *Player, password string) error {
	if password != "" {
		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return fmt.Errorf("failed to hash password: %w", err)
		}
		player.Password = string(hashedPassword)
	}
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Create(player).Error
}

// FindOne gets a player by ID
func (m *PlayerModel) FindOne(ctx context.Context, id uint) (*Player, error) {
	var player Player
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).First(&player, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("player not found")
		}
		return nil, err
	}
	return &player, nil
}

// FindByUsername gets a player by username
func (m *PlayerModel) FindByUsername(ctx context.Context, username string, gameID string) (*Player, error) {
	var player Player
	query := dbctx.Resolve(ctx, m.db).WithContext(ctx).Where("username = ?", username)
	if gameID != "" {
		query = query.Where("game_id = ?", gameID)
	}
	if err := query.First(&player).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("player not found")
		}
		return nil, err
	}
	return &player, nil
}

// Update updates a player
//
// Writing the "balance" or "status" keys is legacy local demo/auxiliary state
// only (ADR 0002 Decision 2), never game currency or a game ban; new callers
// are frozen by scripts/check_local_player_writes.sh.
func (m *PlayerModel) Update(ctx context.Context, id uint, updates map[string]interface{}) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&Player{}).Where("id = ?", id).Updates(updates).Error
}

// Delete deletes a player
func (m *PlayerModel) Delete(ctx context.Context, id uint) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Delete(&Player{}, id).Error
}

// List fetches the player list with pagination
func (m *PlayerModel) List(ctx context.Context, opts ListPlayersOptions) ([]Player, int64, error) {
	if opts.Page <= 0 {
		opts.Page = 1
	}
	if opts.PageSize <= 0 {
		opts.PageSize = 20
	}

	var (
		players []Player
		total   int64
	)

	query := dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&Player{})

	if opts.GameID != "" {
		query = query.Where("game_id = ?", opts.GameID)
	}

	if opts.Search != "" {
		query = query.Where("username LIKE ? OR nickname LIKE ? OR email LIKE ?",
			"%"+opts.Search+"%", "%"+opts.Search+"%", "%"+opts.Search+"%")
	}

	if opts.Status != nil {
		query = query.Where("status = ?", *opts.Status)
	}

	if opts.Level != nil {
		query = query.Where("level = ?", *opts.Level)
	}

	if opts.VIP != nil {
		query = query.Where("vip = ?", *opts.VIP)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (opts.Page - 1) * opts.PageSize
	if err := query.Offset(offset).Limit(opts.PageSize).Find(&players).Error; err != nil {
		return nil, 0, err
	}

	return players, total, nil
}

// ValidatePassword validates a player's password
func (m *PlayerModel) ValidatePassword(ctx context.Context, username, password, gameID string) (*Player, error) {
	player, err := m.FindByUsername(ctx, username, gameID)
	if err != nil {
		return nil, err
	}

	if player.Password == "" {
		return nil, fmt.Errorf("no password set for this player")
	}

	if err := bcrypt.CompareHashAndPassword([]byte(player.Password), []byte(password)); err != nil {
		return nil, fmt.Errorf("invalid password")
	}

	return player, nil
}

// UpdatePassword updates a player's password
func (m *PlayerModel) UpdatePassword(ctx context.Context, id uint, newPassword string) error {
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("failed to hash password: %w", err)
	}
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&Player{}).
		Where("id = ?", id).
		Update("password", string(hashedPassword)).Error
}

// UpdateBalance updates a player's balance
//
// Deprecated: local demo/auxiliary account state only (ADR 0002 Decision 2);
// Balance never represents game currency. Real grants go through game
// functions with durable operation credentials. New callers are frozen by
// scripts/check_local_player_writes.sh pending GAME-007 sign-off.
func (m *PlayerModel) UpdateBalance(ctx context.Context, id uint, amount int64, reason string) (*Player, error) {
	var player Player
	err := dbctx.Resolve(ctx, m.db).WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// First fetch the current player info
		if err := tx.First(&player, id).Error; err != nil {
			return err
		}

		// Update the balance
		newBalance := player.Balance + amount
		if newBalance < 0 {
			return fmt.Errorf("insufficient balance")
		}

		return tx.Model(&player).Updates(map[string]interface{}{
			"balance":    newBalance,
			"updated_at": time.Now(),
		}).Error
	})

	if err != nil {
		return nil, err
	}

	// Re-fetch the updated player info
	return m.FindOne(ctx, id)
}

// BanPlayer bans a player
//
// Deprecated: local demo/auxiliary status only (ADR 0002 Decision 2); Status
// never represents a game ban. Real bans go through game-authority functions.
// New callers are frozen by scripts/check_local_player_writes.sh.
func (m *PlayerModel) BanPlayer(ctx context.Context, id uint) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&Player{}).
		Where("id = ?", id).
		Update("status", 0).Error
}

// SuspendPlayer suspends a player
//
// Deprecated: local demo/auxiliary status only (ADR 0002 Decision 2); not a
// game-side suspension. Frozen by scripts/check_local_player_writes.sh.
func (m *PlayerModel) SuspendPlayer(ctx context.Context, id uint) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&Player{}).
		Where("id = ?", id).
		Update("status", 2).Error
}

// ActivatePlayer activates a player
//
// Deprecated: local demo/auxiliary status only (ADR 0002 Decision 2); not a
// game-side unban. Frozen by scripts/check_local_player_writes.sh.
func (m *PlayerModel) ActivatePlayer(ctx context.Context, id uint) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&Player{}).
		Where("id = ?", id).
		Update("status", 1).Error
}

// DailyNewPlayerStat captures per-day signup counts.
type DailyNewPlayerStat struct {
	Day   time.Time
	Count int64
}

// CountNewPlayers returns the number of players created in the provided window.
func (m *PlayerModel) CountNewPlayers(ctx context.Context, gameID string, start, end time.Time) (int64, error) {
	query := m.scopedPlayers(ctx, gameID, start, end)
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// DailyNewPlayers aggregates new player counts per day within the window.
func (m *PlayerModel) DailyNewPlayers(ctx context.Context, gameID string, start, end time.Time) ([]DailyNewPlayerStat, error) {
	type row struct {
		Day   string
		Count int64
	}

	query := m.scopedPlayers(ctx, gameID, start, end).
		Select("DATE(created_at) AS day, COUNT(*) AS count").
		Group("day").
		Order("day ASC")

	var rows []row
	if err := query.Scan(&rows).Error; err != nil {
		return nil, err
	}

	stats := make([]DailyNewPlayerStat, 0, len(rows))
	for _, r := range rows {
		day, err := time.Parse("2006-01-02", r.Day)
		if err != nil {
			day = time.Time{}
		}
		stats = append(stats, DailyNewPlayerStat{
			Day:   day,
			Count: r.Count,
		})
	}
	return stats, nil
}

func (m *PlayerModel) scopedPlayers(ctx context.Context, gameID string, start, end time.Time) *gorm.DB {
	query := dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&Player{})
	if gameID != "" {
		query = query.Where("game_id = ?", gameID)
	}
	if !start.IsZero() {
		query = query.Where("created_at >= ?", start)
	}
	if !end.IsZero() {
		query = query.Where("created_at <= ?", end)
	}
	return query
}
