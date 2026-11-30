package svc

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/outlet"
	"gorm.io/gorm"
)

// messageSink persists an outlet.StationNotice into the messages table (the persistence
// surface at the head of the in-station outlet chain; the outlet package depends only on the MessageSink interface, never back on model).
type messageSink struct {
	db *gorm.DB
}

// Create implements outlet.MessageSink. Upserts by (recipient, ref_type, ref_id)
// (the in-station side of incident-reports §6 repush idempotency): when the same key exists the title/
// content is refreshed and the level only ever rises (info→warn→critical), no new row.
func (s messageSink) Create(ctx context.Context, n outlet.StationNotice) error {
	scopeJSON, err := json.Marshal(n.Scope)
	if err != nil {
		return err
	}
	db := s.db.WithContext(ctx)
	var existing model.Message
	err = db.Where("recipient = ? AND ref_type = ? AND ref_id = ?", n.To, n.RefType, n.RefID).
		First(&existing).Error
	if err == nil {
		updates := map[string]interface{}{"title": n.Title, "content": n.Content}
		if noticeLevelRank(n.Level) > noticeLevelRank(existing.Level) {
			updates["level"] = n.Level
		}
		return db.Model(&model.Message{}).Where("id = ?", existing.ID).Updates(updates).Error
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return model.NewMessageModel(s.db).Create(ctx, &model.Message{
		To:      n.To,
		Type:    n.Type,
		Title:   n.Title,
		Content: n.Content,
		Level:   n.Level,
		Source:  n.Source,
		RefType: n.RefType,
		RefID:   n.RefID,
		Scope:   model.JSON(scopeJSON),
	})
}

// noticeLevelRank orders notice levels (the upgrade decision behind only-ever-rises).
func noticeLevelRank(level string) int {
	switch level {
	case model.MessageLevelCritical:
		return 2
	case model.MessageLevelWarn:
		return 1
	default:
		return 0
	}
}
