package model

import (
	"errors"
	"time"

	"gorm.io/gorm"
)

// Common error definitions
var (
	ErrNotFound            = gorm.ErrRecordNotFound
	ErrDuplicateKey        = errors.New("duplicate key error")
	ErrInvalidData         = errors.New("invalid data")
	ErrInvalidPassword     = errors.New("invalid password")
	ErrPermissionDenied    = errors.New("permission denied")
	ErrInsufficientBalance = errors.New("insufficient balance")
)

// Status constants
const (
	StatusDisabled  = 0
	StatusEnabled   = 1
	StatusSuspended = 2
)

// Game status constants
const (
	GameStatusDev         = "dev"
	GameStatusTest        = "test"
	GameStatusRunning     = "running"
	GameStatusOnline      = "online"
	GameStatusOffline     = "offline"
	GameStatusMaintenance = "maintenance"
)

// Player status constants
const (
	PlayerStatusBanned    = 0
	PlayerStatusActive    = 1
	PlayerStatusSuspended = 2
)

// General pagination options
type PaginationOptions struct {
	Page     int
	PageSize int
}

// Normalize pagination parameters
func (opts *PaginationOptions) Normalize() {
	opts.normalizeWithLimit(maxPageSize)
}

// normalizeWithLimit applies the shared normalization with a caller-provided
// upper bound on page size.
func (opts *PaginationOptions) normalizeWithLimit(limit int) {
	if opts.Page <= 0 {
		opts.Page = 1
	}
	if opts.PageSize <= 0 {
		opts.PageSize = 20
	}
	if opts.PageSize > limit {
		opts.PageSize = limit
	}
}

// maxPageSize caps page size for interactive paginated endpoints. Aggregation
// callers that must scan a whole window page through offset windows via
// NewAggregationPagination instead, so their large windows are not truncated.
const maxPageSize = 100

// Compute offset
func (opts *PaginationOptions) Offset() int {
	return (opts.Page - 1) * opts.PageSize
}

// NewPagination returns normalized PaginationOptions. It clamps page >= 1 and
// 1 <= pageSize <= maxPageSize (default 20), and is the recommended
// constructor for interactive paged endpoints.
func NewPagination(page, pageSize int) PaginationOptions {
	opts := PaginationOptions{Page: page, PageSize: pageSize}
	opts.Normalize()
	return opts
}

// NewAggregationPagination returns normalized PaginationOptions whose page size
// is bounded by maxAggregationPageSize instead of the interactive cap, so
// window-wide aggregation scans can request larger pages.
func NewAggregationPagination(page, pageSize int) PaginationOptions {
	opts := PaginationOptions{Page: page, PageSize: pageSize}
	opts.normalizeWithLimit(maxAggregationPageSize)
	return opts
}

// maxAggregationPageSize bounds aggregation scan pages. It is a page-size
// guard only; window-wide aggregation still pages until the total is covered.
const maxAggregationPageSize = 5000

// General update timestamp tracking
type TimestampMixin struct {
	CreatedAt time.Time `gorm:"autoCreateTime"`
	UpdatedAt time.Time `gorm:"autoUpdateTime"`
}

// NowUTC returns the current UTC time
func NowUTC() time.Time {
	return time.Now().UTC()
}

// IsValidStatus checks whether a status value is valid
func IsValidStatus(status int) bool {
	return status >= 0 && status <= 2
}

// IsValidGameStatus checks whether a game status value is valid
func IsValidGameStatus(status string) bool {
	validStatuses := map[string]bool{
		GameStatusDev:         true,
		GameStatusTest:        true,
		GameStatusRunning:     true,
		GameStatusOnline:      true,
		GameStatusOffline:     true,
		GameStatusMaintenance: true,
	}
	return validStatuses[status]
}
