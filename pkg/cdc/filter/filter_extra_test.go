package filter

// Validate covers all arms (valid allow / multi-star rejection dispatched by field name / operation outside the closed set),
// componentMatch multi-star rejection, PushdownTables empty-include and source mismatch
// arms, plus Events' two ctx cancellation arms (outer receive cancel / blocked output cancel).
//
// No honest skips: pure functions and small state surfaces, all arms reachable.

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/pkg/cdc"
	"github.com/stretchr/testify/require"
)

func TestValidateArms(t *testing.T) {
	// Valid selector -> allowed
	require.NoError(t, Filter{Include: []Selector{
		{SourceID: "main", SourceType: "mysql", Database: "db", Table: "items",
			Operations: []cdc.Operation{cdc.OpInsert, cdc.OpUpdate, cdc.OpDelete}},
	}, Exclude: []Selector{{Table: "aud*"}}}.Validate())

	// Double star: dispatch by field name (one field set per selector -> deterministic error)
	for _, pair := range []struct{ field, value string }{
		{"sourceId", "a**b"},
		{"sourceType", "a**b"},
		{"database", "a**b"},
		{"table", "a**b"},
	} {
		only := Selector{}
		switch pair.field {
		case "sourceId":
			only.SourceID = pair.value
		case "sourceType":
			only.SourceType = pair.value
		case "database":
			only.Database = pair.value
		case "table":
			only.Table = pair.value
		}
		err := Filter{Include: []Selector{only}}.Validate()
		require.ErrorContains(t, err, "filter: "+pair.field, "field %s", pair.field)
		require.ErrorContains(t, err, "at most one '*' wildcard")

		// Exclude side is validated the same way
		err = Filter{Exclude: []Selector{only}}.Validate()
		require.ErrorContains(t, err, "at most one '*' wildcard")
	}

	// Operation outside the closed set
	err := Filter{Include: []Selector{{
		Operations: []cdc.Operation{cdc.Operation("weird")},
	}}}.Validate()
	require.ErrorContains(t, err, `invalid operation "weird"`)
}

func TestComponentMatchMultiStarRejected(t *testing.T) {
	require.False(t, componentMatch("a*b*c", "abc"), "multi-star must not match")
	require.False(t, componentMatch("a*b*c", "axbyc"))
	require.True(t, componentMatch("*", "anything"))
	require.True(t, componentMatch("", "anything"))
	require.False(t, componentMatch("exact", "other"))
	// Prefix/suffix handoff edge case: value equals the concatenation of prefix and suffix
	require.True(t, componentMatch("a*b", "ab"))
	require.True(t, componentMatch("a*b", "axxb"))
	require.False(t, componentMatch("a*b", "bxa"), "order must hold")
	require.False(t, componentMatch("a*b", "a"), "value shorter than parts")
}

func TestPushdownTablesGuards(t *testing.T) {
	// Empty include -> empty allowlist (non-nil)
	require.Equal(t, []string{}, (Filter{}).PushdownTables("main", "mysql"))

	// No include source matches -> empty allowlist
	f := Filter{Include: []Selector{
		{SourceID: "other", Database: "game", Table: "users"},
		{SourceType: "postgres", Database: "game", Table: "sessions"},
	}}
	require.Equal(t, []string{}, f.PushdownTables("main", "mysql"))

	// Wildcard source constraint allow + exact table -> narrowed allowlist
	f.Include = []Selector{
		{SourceID: "*", Database: "game", Table: "users"},
		{Database: "game", Table: "users"}, // dedup
		{Database: "game", Table: "sessions"},
	}
	require.Equal(t, []string{"game.sessions", "game.users"},
		f.PushdownTables("main", "mysql"))
}

func TestEventsCancellationArms(t *testing.T) {
	f := Filter{Include: []Selector{{Database: "db"}}}

	// Outer receive cancel: ctx cancelled, input never closed -> output closes directly
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	blocked := make(chan cdc.ChangeEvent) // never closed, never delivers
	out := f.Events(ctx, blocked)
	select {
	case _, ok := <-out:
		require.False(t, ok, "output must be closed")
	case <-time.After(time.Second):
		t.Fatal("cancelled ctx must close output immediately")
	}

	// Blocked output cancel: matched event already dequeued, no reader -> send blocks -> exit after cancel
	ctx2, cancel2 := context.WithCancel(context.Background())
	in := make(chan cdc.ChangeEvent, 1)
	in <- cdc.ChangeEvent{Database: "db", Table: "users", Operation: cdc.OpInsert}
	out2 := f.Events(ctx2, in)
	time.Sleep(30 * time.Millisecond) // wait for goroutine to block on output send
	cancel2()
	select {
	case _, ok := <-out2:
		require.False(t, ok, "output must be closed after cancel")
	case <-time.After(time.Second):
		t.Fatal("cancel while blocked on send must close output")
	}
}
