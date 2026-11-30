package schema

// Additional schema.go tests: all of ColumnNames (non-empty and empty column sets),
// Record's no-comparator and missing-identity arms, Validate's out-of-order error arm
// (Record rejects out-of-order entries, so an out-of-order chain can only be injected by
// building tables directly in-package -- defensive audit surface), and the three
// tableSchemaEqual false arms: identity mismatch, column count mismatch, column content mismatch.
//
// No honest skips: every arm is reachable (the out-of-order arm via direct in-package construction).

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestColumnNames(t *testing.T) {
	ts := testSchema("db", "items", "id", "name")
	require.Equal(t, []string{"id", "name"}, ts.ColumnNames())
	require.Empty(t, TableSchema{}.ColumnNames())
}

func TestRecordGuardsNoComparatorAndNoIdentity(t *testing.T) {
	// No comparator -> rejected
	h := NewHistory(nil)
	require.ErrorContains(t, h.Record("db.items", 1, "10", testSchema("db", "items", "id")),
		"history has no position comparator")

	// Missing table identity -> rejected
	h2 := NewHistory(lsnLessForTest)
	require.ErrorContains(t, h2.Record("db.items", 1, "10",
		TableSchema{Columns: []Column{{Name: "id"}}}),
		"has no table identity")
}

func TestValidateDetectsOutOfOrderChain(t *testing.T) {
	// Out-of-order chain: the Record entry point rejects it first; Validate is only
	// reachable via direct construction as a defensive audit surface
	h := &History{
		less: lsnLessForTest,
		tables: map[string][]Version{
			"db.items": {
				{Revision: 2, From: "20"},
				{Revision: 1, From: "10"},
			},
		},
	}
	require.ErrorContains(t, h.Validate(), "positions out of order")

	// Control: ascending chain passes
	ok := &History{
		less: lsnLessForTest,
		tables: map[string][]Version{
			"db.items": {
				{Revision: 1, From: "10"},
				{Revision: 2, From: "20"},
			},
		},
	}
	require.NoError(t, ok.Validate())
}

func TestTableSchemaEqualFalseArms(t *testing.T) {
	base := testSchema("db", "items", "id", "name")

	// Identity mismatch (different table names)
	require.False(t, tableSchemaEqual(base, testSchema("db", "other", "id", "name")))
	// Column count mismatch
	require.False(t, tableSchemaEqual(base, testSchema("db", "items", "id")))
	// Column content mismatch (same count, different names)
	require.False(t, tableSchemaEqual(base, testSchema("db", "items", "id", "other")))
	// Control: equality passes
	require.True(t, tableSchemaEqual(base, testSchema("db", "items", "id", "name")))
}
