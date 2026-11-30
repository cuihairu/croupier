package model

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// #661: ProvisionRunModel.CompareAndSwapState atomically advances pending->applying;
// of the concurrent contenders only the first passes (RowsAffected check), the second returns ok=false.
func TestProvisionRunModel_CompareAndSwapState(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&ProvisionRun{}))
	m := NewProvisionRunModel(db)
	ctx := context.Background()

	run := &ProvisionRun{RunID: "prov-cas", Provider: "aws", Region: "r", GameID: "g", Env: "e", Policy: "ticket", Count: 1, State: "pending"}
	require.NoError(t, m.Create(ctx, run))

	// First CAS succeeds.
	ok, got, err := m.CompareAndSwapState(ctx, "prov-cas", "pending", "applying")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "applying", got.State)

	// Second CAS (from is no longer pending) fails; the current state is applying.
	ok, cur, err := m.CompareAndSwapState(ctx, "prov-cas", "pending", "applying")
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Equal(t, "applying", cur.State)

	// A non-existent run returns ok=false with no error.
	ok, _, err = m.CompareAndSwapState(ctx, "nope", "pending", "applying")
	require.NoError(t, err)
	assert.False(t, ok)
}
