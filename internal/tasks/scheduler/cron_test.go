package scheduler

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseCron_Valid(t *testing.T) {
	cases := []struct {
		expr  string
		match time.Time
		hit   bool
	}{
		{"* * * * *", time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC), true},
		{"0 0 * * *", time.Date(2026, 8, 26, 0, 0, 0, 0, time.UTC), true},
		{"0 0 * * *", time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC), false},
		{"*/15 * * * *", time.Date(2026, 8, 26, 10, 45, 0, 0, time.UTC), true},
		{"*/15 * * * *", time.Date(2026, 8, 26, 10, 43, 0, 0, time.UTC), false},
		{"30 10 * * 3", time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC), true}, // Wed
		{"0 9-17 * * *", time.Date(2026, 8, 26, 12, 0, 0, 0, time.UTC), true},
		{"0 9-17 * * *", time.Date(2026, 8, 26, 18, 0, 0, 0, time.UTC), false},
		{"1,15,30 2 * * *", time.Date(2026, 8, 26, 2, 15, 0, 0, time.UTC), true},
		{"5/10 * * * *", time.Date(2026, 8, 26, 2, 15, 0, 0, time.UTC), true},  // 5,15,25,...
		{"5/10 * * * *", time.Date(2026, 8, 26, 2, 13, 0, 0, time.UTC), false}, // 13 not in 5+10k
		{"0 0 1 * *", time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), true},
		{"0 0 29 2 *", time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC), true}, // leap year
	}
	for _, tc := range cases {
		spec, err := ParseCron(tc.expr)
		require.NoError(t, err, tc.expr)
		assert.Equal(t, tc.hit, spec.Matches(tc.match), "%s vs %s", tc.expr, tc.match)
	}
}

func TestParseCron_Invalid(t *testing.T) {
	for _, expr := range []string{
		"", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *",
		"* * 0 * *", "* * * 13 *", "* * * * 7", "a * * * *", "*/0 * * * *",
		"5-1 * * * *",
	} {
		_, err := ParseCron(expr)
		assert.Error(t, err, expr)
	}
}

func TestCronNext(t *testing.T) {
	spec, err := ParseCron("30 2 * * *") // 02:30 every day
	require.NoError(t, err)

	base := time.Date(2026, 8, 26, 10, 0, 0, 0, time.UTC)
	next := spec.Next(base)
	assert.Equal(t, time.Date(2026, 8, 27, 2, 30, 0, 0, time.UTC), next)

	// Strictly greater: when the current time matches, take the next one.
	at := time.Date(2026, 8, 27, 2, 30, 0, 0, time.UTC)
	next = spec.Next(at)
	assert.Equal(t, time.Date(2026, 8, 28, 2, 30, 0, 0, time.UTC), next)

	// Month-end crossing.
	spec2, _ := ParseCron("0 0 1 * *")
	next2 := spec2.Next(time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC))
	assert.Equal(t, time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), next2)
}

func TestDayDOWOrSemantics(t *testing.T) {
	// 2026-08-26 is a Wednesday (3). Day=25 or DOW=3 should both match via OR semantics.
	spec, err := ParseCron("0 0 25 * 3")
	require.NoError(t, err)
	assert.True(t, spec.Matches(time.Date(2026, 8, 26, 0, 0, 0, 0, time.UTC)))
}

func TestSlotAlignment(t *testing.T) {
	in := time.Date(2026, 8, 26, 10, 30, 45, 999, time.UTC)
	assert.Equal(t, time.Date(2026, 8, 26, 10, 30, 0, 0, time.UTC), Slot(in))
}
