package model

import (
	"gorm.io/gorm"
)

// Player is the player struct (corresponds to player.api)
type Player struct {
	gorm.Model
	Username string `gorm:"size:64;not null;index:idx_player_username_game,priority:1"`
	Nickname string `gorm:"size:128;index"`
	Email    string `gorm:"size:256;index"`
	Phone    string `gorm:"size:32;index"`
	GameID   string `gorm:"size:64;index:idx_player_game_status,priority:1;index:idx_player_username_game,priority:2;not null"`
	Status   int    `gorm:"default:1;index:idx_player_game_status,priority:2"` // 1:active 0:banned 2:suspended (local auxiliary only, ADR 0002 D2)
	Balance  int64  `gorm:"default:0;index"`                                   // local demo/auxiliary balance, never game currency (ADR 0002 D2)
	Level    int    `gorm:"default:1;index"`
	VIP      int    `gorm:"column:vip;default:0;index"` // Column name explicitly set to 'vip'
	Password string `gorm:"size:255"`                   // password hash
}

// TableName implements the GORM table name interface
func (Player) TableName() string {
	return "players"
}

// IsActive checks whether the player is active
func (p *Player) IsActive() bool {
	return p.Status == 1
}

// IsBanned checks whether the player is banned
func (p *Player) IsBanned() bool {
	return p.Status == 0
}

// IsSuspended checks whether the player is suspended
func (p *Player) IsSuspended() bool {
	return p.Status == 2
}

// Ban bans the player
func (p *Player) Ban() {
	p.Status = 0
}

// Suspend suspends the player
func (p *Player) Suspend() {
	p.Status = 2
}

// Activate activates the player
func (p *Player) Activate() {
	p.Status = 1
}
