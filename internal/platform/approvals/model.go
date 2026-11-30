package approvals

import (
	"encoding/json"
	"github.com/cuihairu/croupier/internal/common/dbtype"
	"time"

	"gorm.io/gorm"
)

// ApprovalModel is the GORM model for approvals table
type ApprovalModel struct {
	ID              string      `gorm:"primaryKey;type:varchar(255)" json:"id"`
	State           string      `gorm:"type:varchar(50);not null;index" json:"state"`
	FunctionID      string      `gorm:"type:varchar(255);not null;index" json:"functionId"`
	GameID          string      `gorm:"type:varchar(255);not null;index" json:"gameId"`
	Env             string      `gorm:"type:varchar(100);not null;index" json:"env"`
	Actor           string      `gorm:"type:varchar(255);not null;index" json:"actor"`
	Approver        string      `gorm:"type:varchar(255);index" json:"approver"`
	ReviewedAt      *time.Time  `json:"reviewedAt"`
	Mode            string      `gorm:"type:varchar(50);default:invoke" json:"mode"`
	IdempotencyKey  string      `gorm:"type:varchar(255);index" json:"idempotencyKey"`
	Route           string      `gorm:"type:varchar(500)" json:"route"`
	TargetServiceID string      `gorm:"type:varchar(255);index" json:"targetServiceId"`
	HashKey         string      `gorm:"type:varchar(255);index" json:"hashKey"`
	Payload         []byte      `json:"payload"`
	MetadataJSON    dbtype.JSON `json:"metadataJson"`
	Reason          string      `gorm:"type:text" json:"reason"`
	ResultKind      string      `gorm:"type:varchar(50)" json:"resultKind"`
	TaskID          string      `gorm:"type:varchar(255);index" json:"taskId"`
	Result          []byte      `json:"result"`
	// ARCH-001 D7: durable dispatch intent for approved continuations.
	// A row is claimed at most once; claim_token identifies the winner and is
	// forwarded to the continuation for downstream fencing/deduplication.
	ClaimStatus   string         `gorm:"type:varchar(32);index;default:''" json:"claimStatus"`
	ClaimToken    string         `gorm:"type:varchar(64);index;default:''" json:"claimToken"`
	ClaimedAt     *time.Time     `json:"claimedAt"`
	PayloadDigest string         `gorm:"type:varchar(64)" json:"payloadDigest"`
	CreatedAt     time.Time      `gorm:"not null;index" json:"createdAt"`
	UpdatedAt     time.Time      `gorm:"not null" json:"updatedAt"`
	DeletedAt     gorm.DeletedAt `gorm:"index" json:"deletedAt"`
}

// TableName returns the table name for ApprovalModel
func (ApprovalModel) TableName() string {
	return "approvals"
}

// ToApproval converts ApprovalModel to Approval
func (a *ApprovalModel) ToApproval() *Approval {
	if a == nil {
		return nil
	}
	return &Approval{
		ID:              a.ID,
		State:           a.State,
		FunctionID:      a.FunctionID,
		GameID:          a.GameID,
		Env:             a.Env,
		Actor:           a.Actor,
		Approver:        a.Approver,
		ReviewedAt:      a.ReviewedAt,
		Mode:            a.Mode,
		IdempotencyKey:  a.IdempotencyKey,
		Route:           a.Route,
		TargetServiceID: a.TargetServiceID,
		HashKey:         a.HashKey,
		Payload:         a.Payload,
		Metadata:        decodeMetadataJSON(a.MetadataJSON),
		Reason:          a.Reason,
		ResultKind:      a.ResultKind,
		TaskID:          a.TaskID,
		Result:          a.Result,
		ClaimStatus:     a.ClaimStatus,
		ClaimToken:      a.ClaimToken,
		ClaimedAt:       a.ClaimedAt,
		PayloadDigest:   a.PayloadDigest,
		CreatedAt:       a.CreatedAt,
		UpdatedAt:       a.UpdatedAt,
	}
}

// FromApproval creates ApprovalModel from Approval
func FromApproval(a *Approval) *ApprovalModel {
	if a == nil {
		return nil
	}
	metadataJSON := encodeMetadataJSON(a.Metadata)
	return &ApprovalModel{
		ID:              a.ID,
		State:           a.State,
		FunctionID:      a.FunctionID,
		GameID:          a.GameID,
		Env:             a.Env,
		Actor:           a.Actor,
		Approver:        a.Approver,
		ReviewedAt:      a.ReviewedAt,
		Mode:            a.Mode,
		IdempotencyKey:  a.IdempotencyKey,
		Route:           a.Route,
		TargetServiceID: a.TargetServiceID,
		HashKey:         a.HashKey,
		Payload:         a.Payload,
		MetadataJSON:    metadataJSON,
		Reason:          a.Reason,
		ResultKind:      a.ResultKind,
		TaskID:          a.TaskID,
		Result:          a.Result,
		ClaimStatus:     a.ClaimStatus,
		ClaimToken:      a.ClaimToken,
		ClaimedAt:       a.ClaimedAt,
		PayloadDigest:   a.PayloadDigest,
		CreatedAt:       a.CreatedAt,
		UpdatedAt:       a.UpdatedAt,
	}
}

// AutoMigrate runs auto migration for ApprovalModel
func AutoMigrate(db *gorm.DB) error {
	return db.AutoMigrate(&ApprovalModel{})
}

func encodeMetadataJSON(metadata map[string]string) []byte {
	if len(metadata) == 0 {
		return nil
	}
	// json.Marshal on map[string]string never fails; the err fallback branch
	// was dead code and has been removed.
	raw, _ := json.Marshal(metadata)
	return raw
}

func decodeMetadataJSON(raw []byte) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	var metadata map[string]string
	if err := json.Unmarshal(raw, &metadata); err != nil || len(metadata) == 0 {
		return nil
	}
	return metadata
}
