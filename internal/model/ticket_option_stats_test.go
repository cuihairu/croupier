package model

// #21 Model-layer coverage tests for server-side dropdown aggregation (coverage audit: ticket_model.go 79.2% is
// the lowest file in the internal/ tree, with gaps in ListCategories/ListAssignees/
// listOptionStats - only frontend consumption tests existed).
//
// Semantics: distinct non-empty values + COUNT descending? No - listOptionStats sorts by name ASC,
// excludes empty strings, and supports optional (game_id, env) filtering. Tests use unique name prefixes and dedicated scopes,
// so they do not interfere with other cases sharing the in-memory database (cache=shared) in this package.

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/testdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/cuihairu/croupier/internal/dbenum"
)

func createOptionTicket(t *testing.T, m *TicketModel, category, assignee, gameID, env string) {
	t.Helper()
	require.NoError(t, m.Create(context.Background(), &Ticket{
		Title:    "opt-stat-" + category + assignee + gameID + env,
		Content:  "coverage",
		Category: category,
		Priority: "low",
		Status:   dbenum.TicketStatusOpen,
		Assignee: assignee,
		GameID:   gameID,
		Env:      env,
	}))
}

// Distinct non-empty aggregation + count + name ASC sorting; empty strings are neither counted nor emitted.
func TestTicketModel_ListOptionStats_AggregatesDistinctSorted(t *testing.T) {
	db := setupTicketTestDB(t)
	m := NewTicketModel(db)
	ctx := context.Background()

	createOptionTicket(t, m, "cova-alpha", "cova-op-a", "covgame", "covenv")
	createOptionTicket(t, m, "cova-alpha", "cova-op-a", "covgame", "covenv")
	createOptionTicket(t, m, "cova-beta", "cova-op-b", "covgame", "covenv")
	createOptionTicket(t, m, "", "cova-op-a", "covgame", "covenv") // empty category must not produce a row

	cats, err := m.ListCategories(ctx, "covgame", "covenv")
	require.NoError(t, err)
	require.Len(t, cats, 2, "空 category 排除后仅两行，got %v", cats)
	assert.Equal(t, TicketOptionStat{Name: "cova-alpha", Count: 2}, cats[0], "name ASC 排序")
	assert.Equal(t, TicketOptionStat{Name: "cova-beta", Count: 1}, cats[1])

	assignees, err := m.ListAssignees(ctx, "covgame", "covenv")
	require.NoError(t, err)
	require.Len(t, assignees, 2)
	assert.Equal(t, TicketOptionStat{Name: "cova-op-a", Count: 3}, assignees[0])
	assert.Equal(t, TicketOptionStat{Name: "cova-op-b", Count: 1}, assignees[1])
}

// (game_id, env) filter branches: both values, game only, and neither each work as expected.
// Use dedicated scopes (the covgame2 family) - tests in this package share an in-memory database; avoid cross-case data bleed.
func TestTicketModel_ListOptionStats_ScopeFiltering(t *testing.T) {
	db := setupTicketTestDB(t)
	m := NewTicketModel(db)
	ctx := context.Background()

	createOptionTicket(t, m, "cova-scope-a", "", "covgame2", "covenv2")
	createOptionTicket(t, m, "cova-scope-b", "", "covgame2", "prod2")
	createOptionTicket(t, m, "cova-scope-c", "", "othergame2", "prod2")

	both, err := m.ListCategories(ctx, "covgame2", "covenv2")
	require.NoError(t, err)
	require.Len(t, both, 1)
	assert.Equal(t, "cova-scope-a", both[0].Name)

	gameOnly, err := m.ListCategories(ctx, "covgame2", "")
	require.NoError(t, err)
	require.Len(t, gameOnly, 2, "仅按 game 过滤应含两个 env 的行")

	unscoped, err := m.ListCategories(ctx, "", "")
	require.NoError(t, err)
	names := map[string]int{}
	for _, r := range unscoped {
		names[r.Name] = r.Count
	}
	assert.Equal(t, 1, names["cova-scope-c"], "无 scope 时全量聚合")
}

// Missing table (migration not run): return an error rather than panic.
func TestTicketModel_ListOptionStats_TableMissingErrors(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/ticket-bare.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	m := NewTicketModel(db)

	_, err = m.ListCategories(context.Background(), "covgame", "covenv")
	require.Error(t, err)
	_, err = m.ListAssignees(context.Background(), "covgame", "covenv")
	require.Error(t, err)
}
