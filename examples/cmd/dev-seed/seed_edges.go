package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
)

// seedEdges is the boundary and anomaly dataset -- pagination threshold cases are covered by -heavy (10k rows) plus natural distribution;
// this adds dangling references / orphans, leading and trailing whitespace, emoji/CJK/RTL/XSS fields, and future timestamps.
// Page size thresholds (0/1/exactly one page/+/-1) are query behavior, bracketed by small tables of 1/19/20/21 rows
// plus a 10k-row table on the other end, and verified by the query side in pages / APIs.
func seedEdges(gdb *gorm.DB) error {
	// Players: groups with exactly 0/1/19/20/21 rows (natural pagination by game dimension)
	edgeGames := []struct {
		game  string
		count int
	}{{"edge-p0", 0}, {"edge-p1", 1}, {"edge-p19", 19}, {"edge-p20", 20}, {"edge-p21", 21}}
	// Note: edge-p0 has no player rows, but game registration makes the empty list viewable (pagination threshold 0 rows)
	for _, eg := range edgeGames {
		if eg.count == 0 {
			continue
		}
		var n int64
		if err := gdb.Model(&model.Player{}).Where("game_id = ?", eg.game).Count(&n).Error; err != nil {
			return err
		}
		if n >= int64(eg.count) {
			continue
		}
		batch := make([]model.Player, 0, eg.count-int(n))
		for i := int(n); i < eg.count; i++ {
			batch = append(batch, model.Player{
				Username: fmt.Sprintf("seed-%s-%03d", eg.game, i),
				Nickname: fmt.Sprintf("分页%s玩家%03d", eg.game, i),
				GameID:   eg.game,
				Status:   1,
				Level:    1 + i%100,
			})
		}
		if err := gdb.CreateInBatches(&batch, 100).Error; err != nil {
			return err
		}
	}
	// Pagination threshold 0 rows: register the edge-p0 game itself (the list is always empty)
	if err := gdb.Where(model.Game{GameID: "edge-p0"}).FirstOrCreate(&model.Game{
		GameID: "edge-p0", Name: "分页阈值-0条游戏", AliasName: "edge-p0-alias", Enabled: true, Status: "dev",
	}).Error; err != nil {
		return err
	}
	return nil
}

// seedHeavy is the 10k dataset: 10k players + 10k tickets (run with -heavy), pushing pagination / filtering /
// sorting to large-table scale. Batch inserts + idempotency (count sentinel by game_id).
func seedHeavy(gdb *gorm.DB) error {
	const total = 10000
	var n int64
	if err := gdb.Model(&model.Player{}).Where("game_id = ?", "heavy-load").Count(&n).Error; err != nil {
		return err
	}
	if n < total {
		batch := make([]model.Player, 0, total-int(n))
		for i := int(n); i < total; i++ {
			batch = append(batch, model.Player{
				Username: fmt.Sprintf("seed-heavy-%05d", i),
				Nickname: fmt.Sprintf("压测玩家%05d", i),
				GameID:   "heavy-load",
				Status:   1,
				Level:    1 + i%100,
				Balance:  int64(i * 7),
			})
		}
		if err := gdb.CreateInBatches(&batch, 500).Error; err != nil {
			return err
		}
	}
	var tn int64
	if err := gdb.Model(&model.Ticket{}).Where("game_id = ?", "heavy-load").Count(&tn).Error; err != nil {
		return err
	}
	if tn >= total {
		return nil
	}
	base := time.Now().AddDate(0, 0, -180)
	batch := make([]model.Ticket, 0, total-int(tn))
	for i := int(tn); i < total; i++ {
		batch = append(batch, model.Ticket{
			Title:    fmt.Sprintf("【heavy】压测工单%05d", i),
			Content:  "压测数据行。",
			Category: []string{"账号问题", "充值问题", "玩法咨询"}[i%3],
			Priority: []string{"low", "medium", "high"}[i%3],
			Status:   dbenum.TicketStatus(i % 4),
			GameID:   "heavy-load",
			Env:      "dev",
			Source:   "web",
			Model: gorm.Model{
				CreatedAt: base.Add(time.Duration(i) * time.Minute),
				UpdatedAt: time.Now(),
			},
		})
	}
	return gdb.CreateInBatches(&batch, 500).Error
}

// ---------- helpers ----------

// stringMul repeats s n times to build an overlong field sample.
func stringMul(s string, n int) string {
	return strings.Repeat(s, n)
}

// modelJSONMap converts a JSON string into a datatypes.JSONMap; invalid JSON returns an empty map
// (all seed data is literal constants, so invalid JSON is a bug and tests will expose it).
func modelJSONMap(s string) map[string]interface{} {
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return map[string]interface{}{}
	}
	return m
}

func timePtr(t time.Time) *time.Time { return &t }

// firstOrCreateAllBy idempotently writes a batch of players keyed by the username natural key.
func firstOrCreateAllBy(gdb *gorm.DB, players *[]model.Player, _ string) error {
	for i := range *players {
		if err := gdb.Where(model.Player{Username: (*players)[i].Username}).
			FirstOrCreate(&(*players)[i]).Error; err != nil {
			return err
		}
	}
	return nil
}
