package model

import (
	"time"

	"gorm.io/gorm"
)

// Announcement is an admin announcement: an operational notice for all users or specified roles.
// Content is Markdown; popup=true shows a popup after login to users who have not confirmed,
// until explicitly dismissed (announcement_reads records the confirmation state).
type Announcement struct {
	gorm.Model
	Title     string `gorm:"size:255;not null"`
	ContentMd string `gorm:"type:text;not null"`
	// Audience: all | role (role must match RoleName)
	Audience string `gorm:"size:32;not null;default:all"`
	Role     string `gorm:"size:128"`
	Popup    bool   `gorm:"default:false"`
	Active   bool   `gorm:"default:true;index"`
	// Publication window (optional; zero value means no restriction)
	StartAt *time.Time
	EndAt   *time.Time
	// CreatedBy is the publishing admin username (for audit display).
	CreatedBy string `gorm:"size:128"`
}

func (Announcement) TableName() string { return "announcements" }

// AnnouncementRead records a user's confirmation of an announcement (no popup after dismiss).
type AnnouncementRead struct {
	gorm.Model
	AnnouncementID uint      `gorm:"not null;uniqueIndex:uidx_announcement_read,priority:1"`
	Username       string    `gorm:"size:128;not null;uniqueIndex:uidx_announcement_read,priority:2"`
	ReadAt         time.Time `gorm:"not null"`
}

func (AnnouncementRead) TableName() string { return "announcement_reads" }

// AnnouncementGame is a many-to-many announcement<->game binding (#45): one announcement can bind to multiple games
// (GameID stores the game identifier, same semantics as X-Game-ID); bound to no game means visible to all servers.
type AnnouncementGame struct {
	gorm.Model
	AnnouncementID uint `gorm:"not null;uniqueIndex:uidx_announcement_game,priority:1"`
	// GameID is the game identifier (same semantics as games.name / X-Game-ID)
	GameID string `gorm:"size:64;not null;uniqueIndex:uidx_announcement_game,priority:2"`
}

func (AnnouncementGame) TableName() string { return "announcement_games" }
