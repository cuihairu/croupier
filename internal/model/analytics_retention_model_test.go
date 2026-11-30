package model

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestNewRetentionModel(t *testing.T) {
	db := setupTestDB(t)
	model := NewRetentionModel(db)
	assert.NotNil(t, model)
	assert.Same(t, db, model.db)
}

func TestUpsertCohort(t *testing.T) {
	db := setupTestDB(t)
	model := NewRetentionModel(db)
	ctx := context.Background()

	cohort := &RetentionCohort{
		GameID:      "test-game",
		Env:         "dev",
		Cohort:      "test-cohort",
		Users:       100,
		WindowStart: time.Now().Add(-24 * time.Hour),
		WindowEnd:   time.Now(),
	}

	// Test create
	err := model.UpsertCohort(ctx, cohort)
	assert.NoError(t, err)
	assert.NotZero(t, cohort.ID)

	// Test update
	cohort.Users = 95
	err = model.UpsertCohort(ctx, cohort)
	assert.NoError(t, err)
}

func TestListCohorts(t *testing.T) {
	db := setupTestDB(t)
	model := NewRetentionModel(db)
	ctx := context.Background()

	// Clean up data from previous tests
	db.Exec("DELETE FROM retention_cohorts")

	// Create test data
	now := time.Now()

	cohorts := []*RetentionCohort{
		{
			GameID:      "game1",
			Env:         "dev",
			Cohort:      "day1",
			Users:       100,
			WindowStart: now.Add(-48 * time.Hour),
			WindowEnd:   now.Add(-24 * time.Hour),
		},
		{
			GameID:      "game1",
			Env:         "dev",
			Cohort:      "day7",
			Users:       80,
			WindowStart: now.Add(-168 * time.Hour),
			WindowEnd:   now.Add(-144 * time.Hour),
		},
		{
			GameID:      "game2",
			Env:         "prod",
			Cohort:      "day1",
			Users:       200,
			WindowStart: now.Add(-24 * time.Hour),
			WindowEnd:   now,
		},
	}

	for _, cohort := range cohorts {
		err := model.UpsertCohort(ctx, cohort)
		assert.NoError(t, err)
	}

	// Test querying all
	all, err := model.ListCohorts(ctx, "", "", "")
	assert.NoError(t, err)
	assert.Len(t, all, 3)

	// Test filtering by game_id
	byGame, err := model.ListCohorts(ctx, "game1", "", "")
	assert.NoError(t, err)
	assert.Len(t, byGame, 2)

	// Test filtering by env
	byEnv, err := model.ListCohorts(ctx, "", "dev", "")
	assert.NoError(t, err)
	assert.Len(t, byEnv, 2)

	// Test filtering by cohort
	byCohort, err := model.ListCohorts(ctx, "", "", "day1")
	assert.NoError(t, err)
	assert.Len(t, byCohort, 2)

	// Test combined filtering
	combined, err := model.ListCohorts(ctx, "game1", "dev", "day1")
	assert.NoError(t, err)
	assert.Len(t, combined, 1)

	// Test empty result
	empty, err := model.ListCohorts(ctx, "nonexistent", "", "")
	assert.NoError(t, err)
	assert.Len(t, empty, 0)
}
