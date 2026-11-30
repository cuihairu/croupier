package cdc

// Additional contract tests: closed-set Operation/Position validation,
// Position.String/ParsePosition round trips and malformed strings, all
// Capabilities Has/Enabled/Requires/Validate wings, strict ParseCapabilities
// (bad JSON and unknown keys rejected), ErrUnsupportedSnapshot errors.Is
// (direct/wrapped/unrelated), ChangeEvent QualifiedTable and Validate guards.
//
// Honest skips: none - all pure functions / pure conditional branches, directly testable.

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOperationValid(t *testing.T) {
	require.True(t, OpInsert.Valid())
	require.True(t, OpUpdate.Valid())
	require.True(t, OpDelete.Valid())
	require.False(t, Operation("truncate").Valid())
	require.False(t, Operation("").Valid())
}

func TestPositionValidAndString(t *testing.T) {
	for _, kind := range []string{"gtid", "lsn", "scn", "token"} {
		require.True(t, Position{Kind: kind}.Valid())
	}
	require.False(t, Position{}.Valid())
	require.False(t, Position{Kind: "binlog-off"}.Valid())

	require.Empty(t, Position{}.String())
	require.Equal(t, "gtid:uuid-set", Position{Kind: "gtid", Value: "uuid-set"}.String())
}

func TestParsePositionRoundTripAndErrors(t *testing.T) {
	// empty string = zero position
	p, err := ParsePosition("")
	require.NoError(t, err)
	require.Equal(t, Position{}, p)

	p, err = ParsePosition("lsn:1042")
	require.NoError(t, err)
	require.Equal(t, Position{Kind: "lsn", Value: "1042"}, p)
	require.Equal(t, "lsn:1042", p.String())

	// no colon / empty kind / unknown kind
	_, err = ParsePosition("noseparator")
	require.ErrorContains(t, err, `malformed position`)
	_, err = ParsePosition(":1042")
	require.ErrorContains(t, err, `malformed position`)
	_, err = ParsePosition("binlog-off:42")
	require.ErrorContains(t, err, `unknown position kind`)
}

func TestCapabilitiesHasEnabled(t *testing.T) {
	var zero Capabilities
	for _, cap := range AllCapabilities() {
		require.False(t, zero.Has(cap))
	}
	require.False(t, zero.Has(Capability("unknown")))

	full := Capabilities{
		BeforeImage: true, AfterImage: true, TransactionMetadata: true,
		Snapshot: true, ResumableCheckpoint: true, Pushdown: true, SchemaHistory: true,
	}
	require.Len(t, full.Enabled(), len(AllCapabilities()))

	sub := Capabilities{BeforeImage: true, Pushdown: true}
	require.Equal(t, []Capability{CapBeforeImage, CapPushdown}, sub.Enabled())
	require.Empty(t, Capabilities{}.Enabled())
}

func TestCapabilitiesRequires(t *testing.T) {
	src := Capabilities{BeforeImage: true}

	require.NoError(t, src.Requires())
	require.NoError(t, src.Requires(CapBeforeImage))

	err := src.Requires(CapAfterImage)
	require.ErrorContains(t, err, "afterImage")

	err = src.Requires(CapAfterImage, CapSnapshot)
	require.ErrorContains(t, err, "afterImage, snapshot")
}

func TestCapabilitiesValidate(t *testing.T) {
	require.ErrorContains(t,
		(Capabilities{Snapshot: true}).Validate(), "snapshot without resumableCheckpoint")
	require.NoError(t, (Capabilities{Snapshot: true, ResumableCheckpoint: true}).Validate())
	require.NoError(t, (Capabilities{ResumableCheckpoint: true}).Validate())
}

func TestParseCapabilitiesStrict(t *testing.T) {
	c, err := ParseCapabilities([]byte(`{"beforeImage":true,"pushdown":true}`))
	require.NoError(t, err)
	require.True(t, c.Has(CapBeforeImage))
	require.True(t, c.Has(CapPushdown))
	require.False(t, c.Has(CapSnapshot))

	// bad JSON
	_, err = ParseCapabilities([]byte(`{`))
	require.ErrorContains(t, err, "parse capabilities")

	// unknown capability key rejected (closed-set contract)
	_, err = ParseCapabilities([]byte(`{"beforeImage":true,"futureCap":true}`))
	require.ErrorContains(t, err, "unknown field")
}

func TestErrUnsupportedSnapshotIs(t *testing.T) {
	require.True(t, errors.Is(ErrUnsupportedSnapshot, ErrUnsupportedSnapshot))
	require.True(t, errors.Is(fmt.Errorf("open: %w", ErrUnsupportedSnapshot), ErrUnsupportedSnapshot))
	require.False(t, errors.Is(errors.New("other"), ErrUnsupportedSnapshot))
	require.Contains(t, ErrUnsupportedSnapshot.Error(), "does not support snapshot")

	// errors.Is short-circuits on equality and uses fmt.wrapError's own Is for %w
	// wrapping; only the two wings of the contract method itself can be tested directly.
	require.True(t, errUnsupportedSnapshot{}.Is(ErrUnsupportedSnapshot))
	require.False(t, errUnsupportedSnapshot{}.Is(errors.New("other")))
}

func TestChangeEventValidate(t *testing.T) {
	valid := ChangeEvent{
		SourceID: "src", SourceType: "mysql", Database: "app", Table: "rows",
		Operation: OpInsert, Position: Position{Kind: "gtid", Value: "x"},
		TsUnixMs: 1730000000000,
	}
	require.Equal(t, "app.rows", valid.QualifiedTable())

	// each guard wing
	noSource := valid
	noSource.SourceID = ""
	require.ErrorContains(t, noSource.Validate(), "missing source identity")

	noTable := valid
	noTable.Table = ""
	require.ErrorContains(t, noTable.Validate(), "missing table identity")

	badOp := valid
	badOp.Operation = "truncate"
	require.ErrorContains(t, badOp.Validate(), "unknown operation")

	badPos := valid
	badPos.Position = Position{}
	require.ErrorContains(t, badPos.Validate(), "position kind")

	noTs := valid
	noTs.TsUnixMs = 0
	require.ErrorContains(t, noTs.Validate(), "timestamp missing")

	// update without either image: rejected by the contract (insufficient capability -> nil is not valid for update)
	imgless := valid
	imgless.Operation = OpUpdate
	require.ErrorContains(t, imgless.Validate(), "neither before nor after image")

	// insert without images is valid (insufficient capability -> nil); update with one image is valid
	require.NoError(t, valid.Validate())

	upd := valid
	upd.Operation = OpUpdate
	upd.After = map[string]json.RawMessage{"id": []byte("1")}
	require.NoError(t, upd.Validate())
}
