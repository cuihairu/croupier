package policy

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGetPolicy_DefaultRowScanError injects a default row with invalid created_at:
// the manual query still returns ErrRecordNotFound while the default query fails to scan,
// covering the branch where GetPolicy's second query returns an error other than ErrRecordNotFound.
func TestGetPolicy_DefaultRowScanError(t *testing.T) {
	db := setupTestDB(t)
	m, err := NewManager(db, "")
	require.NoError(t, err)

	require.NoError(t, db.Exec(
		`INSERT INTO function_policies (function_id, source, require_approval, created_at, updated_at)
		 VALUES ('fn.b2', 'default', 'zzz', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`).Error)

	_, err = m.GetPolicy(context.Background(), "fn.b2", RiskLow)
	assert.Error(t, err)
}
