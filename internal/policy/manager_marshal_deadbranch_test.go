package policy

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/model"
)

// This file covers the two marshal failure branches in manager.go.
// json.Marshal has no constructible failing input for []string (invalid UTF-8 is replaced with
// U+FFFD rather than erroring), so the fault is injected through the marshalRoles seam to reach the error branch.

// TestJSONMarshalStringSliceNeverFails verifies each suspect input shape in turn,
// proving json.Marshal always returns a nil error for []string.
func TestJSONMarshalStringSliceNeverFails(t *testing.T) {
	cases := [][]string{
		nil,
		{},
		{"admin"},
		{"管理员", "オペレーター", "👍"},
		{"invalid utf-8: \xff\xfe"},
		{"a", "a", "a"},
	}
	for _, roles := range cases {
		_, err := json.Marshal(roles)
		assert.NoError(t, err, "json.Marshal must never fail on []string: %#v", roles)
	}
}

// TestSetOverrideMarshalRolesInvariant end-to-end check: override policies with extreme role lists
// and default policies at every risk level always write successfully (the marshal error branch is not naturally reachable).
func TestSetOverrideMarshalRolesInvariant(t *testing.T) {
	db := setupTestDB(t)
	m, err := NewManager(db, "")
	require.NoError(t, err)
	ctx := context.Background()

	// setupTestDB uses file::memory:?cache=shared, so records leak across tests;
	// clean up rows written by this test at the end to avoid polluting later TestListOverrides counts.
	t.Cleanup(func() {
		db.Where("function_id LIKE ?", "fn.marshal.%").Delete(&model.FunctionPolicy{})
	})

	require.NoError(t, m.SetOverride(ctx, "fn.marshal.nil", &Policy{AllowedRoles: nil}))
	require.NoError(t, m.SetOverride(ctx, "fn.marshal.utf8", &Policy{AllowedRoles: []string{"角色\xff"}}))

	for _, risk := range []RiskLevel{RiskLow, RiskMedium, RiskHigh, RiskDanger, RiskUnknown} {
		require.NoError(t, m.EnsureDefaultPolicy(ctx, "fn.marshal."+string(risk), risk))
	}
}

// TestSetOverrideMarshalError injects a marshal failure to cover the error-return branches of SetOverride and
// EnsureDefaultPolicy, asserting no dirty writes land in the DB on failure.
func TestSetOverrideMarshalError(t *testing.T) {
	db := setupTestDB(t)
	m, err := NewManager(db, "")
	require.NoError(t, err)
	ctx := context.Background()

	orig := marshalRoles
	marshalRoles = func([]string) ([]byte, error) { return nil, errors.New("injected marshal failure") }
	t.Cleanup(func() { marshalRoles = orig })

	assert.Error(t, m.SetOverride(ctx, "fn.marshal.fail", &Policy{AllowedRoles: []string{"admin"}}))
	assert.Error(t, m.EnsureDefaultPolicy(ctx, "fn.marshal.fail.default", RiskHigh))

	var count int64
	require.NoError(t, db.Model(&model.FunctionPolicy{}).Where("function_id LIKE ?", "fn.marshal.fail%").Count(&count).Error)
	assert.Zero(t, count, "marshal 失败时不应有任何记录落库")
}
