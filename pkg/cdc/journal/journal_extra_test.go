package journal

// journal / capture supplementary tests: Open argument guards and directory/file open failure arms; recover
// of out-of-order lines, bad events, and duplicate IDs (conflicting and identical); Append's closed state/
// fault latching/capacity limit/write failure (read-only handle swap injecting EBADF); Close idempotence and
// Sync failure; Read's closed state/range normalization/out-of-range empty result/seek failure and external tampering
// (bad-line decoding, out-of-order lines, truncation leaving an incomplete range); Replay's nil sink/closed state/
// empty log/from-to normalization/flush failure for a complete transaction/ctx cancellation/switching transaction mid-group/
// broken in-group sequence/first sequence not 1, plus Capture/CaptureEvent argument guards,
// selection validation, Poll failure, ctx cancellation, consume and acknowledge failure arms.
//
// Skipped honestly: Seek/Truncate/Read error arms on regular files and the partial-tail
//
// Truncate failure arm (no injection seam); the ErrShortWrite sub-arm (*os.File short writes cannot be
// injected); Append and recover JSON encoding error arms (all fields serializable);
// Read's scanner.Err arm; Replay's line validation arm (after double validation by Append and recover,
// journal lines always pass Validate), the empty flush guard, the transaction-boundary flush arm
// (flush right after an End event is appended, so at the boundary the group is always unclosed -> error arm), and
// the trailing last<to boundary guard (Read guarantees a complete range or errors, unreachable via the public API).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/pkg/cdc"
	"github.com/cuihairu/croupier/pkg/cdc/filter"
	"github.com/stretchr/testify/require"
)

func mustMarshalRow(t *testing.T, row record) []byte {
	t.Helper()
	data, err := json.Marshal(row)
	require.NoError(t, err)
	return append(data, '\n')
}

func TestOpenGuardsAndDirectoryFailures(t *testing.T) {
	_, err := Open("")
	require.ErrorContains(t, err, "path is required")

	_, err = OpenWithLimit(filepath.Join(t.TempDir(), "j.jsonl"), -1)
	require.ErrorContains(t, err, "negative")

	// Parent path occupied by a file -> directory creation fails
	occupied := filepath.Join(t.TempDir(), "occupied")
	require.NoError(t, os.WriteFile(occupied, []byte("x"), 0o600))
	_, err = Open(filepath.Join(occupied, "sub", "j.jsonl"))
	require.ErrorContains(t, err, "create directory")

	// Path is a directory -> open fails
	dir := filepath.Join(t.TempDir(), "as-dir")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	_, err = Open(dir)
	require.ErrorContains(t, err, "journal: open")
}

func TestRecoverRejectsInvalidAndDuplicateRecords(t *testing.T) {
	valid := event("", 0, false)
	valid.ID = "e1"
	row1 := record{Sequence: 1, ID: "e1", Event: valid}

	// Out-of-order line (sequence is not next+1)
	bad := valid
	bad.ID = "e9"
	path := filepath.Join(t.TempDir(), "seq.jsonl")
	require.NoError(t, os.WriteFile(path, mustMarshalRow(t, record{Sequence: 5, ID: "e9", Event: bad}), 0o600))
	_, err := Open(path)
	require.ErrorContains(t, err, "invalid record")

	// Empty ID
	path2 := filepath.Join(t.TempDir(), "empty-id.jsonl")
	noID := valid
	noID.ID = ""
	require.NoError(t, os.WriteFile(path2, mustMarshalRow(t, record{Sequence: 1, ID: "", Event: noID}), 0o600))
	_, err = Open(path2)
	require.ErrorContains(t, err, "invalid record")

	// Row ID and event ID mismatch
	path3 := filepath.Join(t.TempDir(), "mismatch.jsonl")
	mis := valid
	mis.ID = "other"
	require.NoError(t, os.WriteFile(path3, mustMarshalRow(t, record{Sequence: 1, ID: "e1", Event: mis}), 0o600))
	_, err = Open(path3)
	require.ErrorContains(t, err, "invalid record")

	// Event contract validation fails
	path4 := filepath.Join(t.TempDir(), "bad-event.jsonl")
	invalid := valid
	invalid.SourceID = ""
	require.NoError(t, os.WriteFile(path4, mustMarshalRow(t, record{Sequence: 1, ID: "e1", Event: invalid}), 0o600))
	_, err = Open(path4)
	require.ErrorContains(t, err, "invalid event")

	// Same ID, different content (conflict)
	path5 := filepath.Join(t.TempDir(), "conflict.jsonl")
	diff := valid
	diff.Table = "other"
	var buf bytes.Buffer
	buf.Write(mustMarshalRow(t, row1))
	buf.Write(mustMarshalRow(t, record{Sequence: 2, ID: "e1", Event: diff}))
	require.NoError(t, os.WriteFile(path5, buf.Bytes(), 0o600))
	_, err = Open(path5)
	require.ErrorContains(t, err, "conflicting duplicate")

	// Same ID, same content (duplicate)
	path6 := filepath.Join(t.TempDir(), "dupe.jsonl")
	var buf2 bytes.Buffer
	buf2.Write(mustMarshalRow(t, row1))
	buf2.Write(mustMarshalRow(t, record{Sequence: 2, ID: "e1", Event: valid}))
	require.NoError(t, os.WriteFile(path6, buf2.Bytes(), 0o600))
	_, err = Open(path6)
	require.ErrorContains(t, err, "duplicate ID")
}

func TestAppendClosedFaultCapacityAndWriteFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "j.jsonl")
	j, err := Open(path)
	require.NoError(t, err)

	// Closed state
	require.NoError(t, j.Close())
	_, _, err = j.Append(event("", 0, false))
	require.ErrorIs(t, err, os.ErrClosed)

	// Fault latching: refuse append after a prior write failure
	j2, err := Open(filepath.Join(t.TempDir(), "fault.jsonl"))
	require.NoError(t, err)
	defer j2.Close()
	j2.fault = errors.New("disk died")
	_, _, err = j2.Append(event("", 0, false))
	require.ErrorContains(t, err, "unavailable after prior write failure")
	j2.fault = nil

	// Capacity limit
	j3, err := OpenWithLimit(filepath.Join(t.TempDir(), "cap.jsonl"), 10)
	require.NoError(t, err)
	defer j3.Close()
	_, _, err = j3.Append(event("", 0, false))
	require.ErrorIs(t, err, ErrCapacityExceeded)

	// Write failure: swap in a read-only handle -> Seek succeeds, Write hits EBADF -> fault latched
	j4, err := Open(filepath.Join(t.TempDir(), "ro.jsonl"))
	require.NoError(t, err)
	defer j4.Close()
	ro, err := os.Open(path)
	require.NoError(t, err)
	j4.file = ro
	_, _, err = j4.Append(event("", 0, false))
	require.ErrorContains(t, err, "journal: append")
	require.Error(t, j4.fault)
	_, _, err = j4.Append(event("", 0, false))
	require.ErrorContains(t, err, "unavailable after prior write failure")
	require.NoError(t, ro.Close())

	// Pre-append Seek failure: closed handle -> seek end errors and latches the fault
	j5, err := Open(filepath.Join(t.TempDir(), "seek.jsonl"))
	require.NoError(t, err)
	defer j5.Close()
	closedHandle, err := os.Open(path)
	require.NoError(t, err)
	require.NoError(t, closedHandle.Close())
	j5.file = closedHandle
	_, _, err = j5.Append(event("", 0, false))
	require.ErrorContains(t, err, "seek end before append")
}

func TestCloseIdempotentAndSyncFailure(t *testing.T) {
	dir := t.TempDir()
	j, err := Open(filepath.Join(dir, "j.jsonl"))
	require.NoError(t, err)
	require.NoError(t, j.Close())
	require.NoError(t, j.Close()) // idempotent

	// Sync failure: closed handle -> Close returns an error but still marks closed
	j2, err := Open(filepath.Join(dir, "j2.jsonl"))
	require.NoError(t, err)
	closed, err := os.Open(filepath.Join(dir, "j.jsonl"))
	require.NoError(t, err)
	require.NoError(t, closed.Close())
	j2.file = closed
	require.Error(t, j2.Close())
	require.NoError(t, j2.Close()) // already marked closed; idempotent fallback
}

func TestReadGuardsAndRangeNormalization(t *testing.T) {
	dir := t.TempDir()
	j, err := Open(filepath.Join(dir, "j.jsonl"))
	require.NoError(t, err)
	defer j.Close()
	for i := 0; i < 2; i++ {
		e := event("", 0, false)
		e.TsUnixMs = int64(i + 1)
		_, _, err = j.Append(e)
		require.NoError(t, err)
	}

	// Range normalization: from=0 -> 1, to=0 -> next
	rows, err := j.Read(0, 0)
	require.NoError(t, err)
	require.Len(t, rows, 2)

	// from past the end -> empty result
	rows, err = j.Read(3, 0)
	require.NoError(t, err)
	require.Empty(t, rows)

	// Reversed range -> rejected
	_, err = j.Read(3, 1)
	require.ErrorContains(t, err, "invalid sequence range")

	// Closed state
	require.NoError(t, j.Close())
	_, err = j.Read(1, 0)
	require.ErrorIs(t, err, os.ErrClosed)

	// seek failure: handle closed but not marked closed (an empty log returns early at the
	// range check and never reaches Seek, so append one event first)
	j2, err := Open(filepath.Join(dir, "j2.jsonl"))
	require.NoError(t, err)
	defer j2.Close()
	_, _, err = j2.Append(event("", 0, false))
	require.NoError(t, err)
	closed, err := os.Open(filepath.Join(dir, "j.jsonl"))
	require.NoError(t, err)
	require.NoError(t, closed.Close())
	j2.file = closed
	_, err = j2.Read(1, 0)
	require.Error(t, err)
}

func TestReadDetectsExternalCorruption(t *testing.T) {
	// Two events plus an externally overwritten bad second line in range -> decode failure
	// (appended bad lines always fall outside the normalized to, so they are unreadable)
	path := filepath.Join(t.TempDir(), "junk.jsonl")
	j, err := Open(path)
	require.NoError(t, err)
	defer j.Close()
	for i := 0; i < 2; i++ {
		e := event("", 0, false)
		e.TsUnixMs = int64(i + 1)
		_, _, err = j.Append(e)
		require.NoError(t, err)
	}
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	line2 := int64(bytes.IndexByte(raw, '\n') + 1)
	ext, err := os.OpenFile(path, os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = ext.WriteAt([]byte("junk\n"), line2)
	require.NoError(t, err)
	require.NoError(t, ext.Close())
	_, err = j.Read(1, 0)
	require.ErrorContains(t, err, "decode sequence")

	// External overwrite of the second in-range line with an out-of-order line (sequence drift)
	path2 := filepath.Join(t.TempDir(), "drift.jsonl")
	j2, err := Open(path2)
	require.NoError(t, err)
	defer j2.Close()
	for i := 0; i < 2; i++ {
		e := event("", 0, false)
		e.TsUnixMs = int64(i + 1)
		_, _, err = j2.Append(e)
		require.NoError(t, err)
	}
	drift := event("", 0, false)
	drift.ID = "drift"
	drift.TsUnixMs = 9
	rowBytes := mustMarshalRow(t, record{Sequence: 9, ID: "drift", Event: drift})
	rawDrift, err := os.ReadFile(path2)
	require.NoError(t, err)
	offset2 := int64(bytes.IndexByte(rawDrift, '\n') + 1)
	ext, err = os.OpenFile(path2, os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = ext.WriteAt(rowBytes, offset2)
	require.NoError(t, err)
	require.NoError(t, ext.Close())
	_, err = j2.Read(1, 0)
	require.ErrorContains(t, err, "unexpected sequence")

	// External truncation -> accounted sequence remains but rows are missing -> incomplete range
	// (the two events must differ; identical bare event() values are deduplicated by Append)
	path3 := filepath.Join(t.TempDir(), "cut.jsonl")
	j3, err := Open(path3)
	require.NoError(t, err)
	defer j3.Close()
	for i := 0; i < 2; i++ {
		e := event("", 0, false)
		e.TsUnixMs = int64(i + 1)
		_, _, err = j3.Append(e)
		require.NoError(t, err)
	}
	rawCut, err := os.ReadFile(path3)
	require.NoError(t, err)
	cut := bytes.IndexByte(rawCut, '\n') + 1
	require.NoError(t, os.Truncate(path3, int64(cut)))
	_, err = j3.Read(1, 0)
	require.ErrorContains(t, err, "is incomplete")
}

func TestReplayGuardsAndRangeNormalization(t *testing.T) {
	j, err := Open(filepath.Join(t.TempDir(), "j.jsonl"))
	require.NoError(t, err)
	defer j.Close()
	_, _, err = j.Append(event("tx-a", 1, true))
	require.NoError(t, err)

	// nil sink
	_, err = j.Replay(context.Background(), 1, 1, nil)
	require.ErrorContains(t, err, "sink is required")

	// Empty journal -> nothing to emit
	empty, err := Open(filepath.Join(t.TempDir(), "empty.jsonl"))
	require.NoError(t, err)
	defer empty.Close()
	last, err := empty.Replay(context.Background(), 0, 0, &recordingSink{})
	require.NoError(t, err)
	require.Zero(t, last)

	// from=0 / to=0 normalize to the actual range; the complete transaction is emitted
	sink := &recordingSink{}
	last, err = j.Replay(context.Background(), 0, 0, sink)
	require.NoError(t, err)
	require.Equal(t, uint64(1), last)
	require.Equal(t, [][]string{{"tx-a"}}, sink.groups)

	// Closed state -> Read failure propagates
	require.NoError(t, j.Close())
	_, err = j.Replay(context.Background(), 1, 1, &recordingSink{})
	require.ErrorIs(t, err, os.ErrClosed)

	// ctx already canceled -> exits on the first loop iteration
	j2, err := Open(filepath.Join(t.TempDir(), "j2.jsonl"))
	require.NoError(t, err)
	defer j2.Close()
	_, _, err = j2.Append(event("tx-a", 1, true))
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	last, err = j2.Replay(ctx, 1, 1, &recordingSink{})
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, last)
}

func TestReplayRejectsBrokenTransactionGroups(t *testing.T) {
	ctx := context.Background()

	// Complete transaction plus sink failure -> flush fails and last does not advance
	j, err := Open(filepath.Join(t.TempDir(), "sink-fail.jsonl"))
	require.NoError(t, err)
	defer j.Close()
	_, _, err = j.Append(event("tx-a", 1, true))
	require.NoError(t, err)
	last, err := j.Replay(ctx, 1, 1, &recordingSink{err: errors.New("apply failed")})
	require.ErrorContains(t, err, "apply failed")
	require.Zero(t, last)

	// Transaction switch within a group: the previous transaction is unclosed
	j2, err := Open(filepath.Join(t.TempDir(), "switch.jsonl"))
	require.NoError(t, err)
	defer j2.Close()
	for _, e := range []cdc.ChangeEvent{event("tx-a", 1, false), event("tx-b", 1, false)} {
		_, _, err = j2.Append(e)
		require.NoError(t, err)
	}
	_, err = j2.Replay(ctx, 1, 2, &recordingSink{})
	require.ErrorIs(t, err, ErrIncompleteTx)

	// Broken in-group sequence: same transaction seq 1 -> 3
	j3, err := Open(filepath.Join(t.TempDir(), "gap.jsonl"))
	require.NoError(t, err)
	defer j3.Close()
	for _, e := range []cdc.ChangeEvent{event("tx-a", 1, false), event("tx-a", 3, false)} {
		_, _, err = j3.Append(e)
		require.NoError(t, err)
	}
	_, err = j3.Replay(ctx, 1, 2, &recordingSink{})
	require.ErrorIs(t, err, ErrIncompleteTx)

	// First sequence in group is not 1
	j4, err := Open(filepath.Join(t.TempDir(), "offset.jsonl"))
	require.NoError(t, err)
	defer j4.Close()
	_, _, err = j4.Append(event("tx-a", 2, true))
	require.NoError(t, err)
	_, err = j4.Replay(ctx, 1, 1, &recordingSink{})
	require.ErrorIs(t, err, ErrIncompleteTx)

	// Prior event has no transaction metadata: sameTransaction empty ID arm (an event with End
	// but no metadata is allowed -> forms its own group, not treated as a boundary)
	j5, err := Open(filepath.Join(t.TempDir(), "metaless.jsonl"))
	require.NoError(t, err)
	defer j5.Close()
	_, _, err = j5.Append(event("tx-a", 1, true))
	require.NoError(t, err)
	_, _, err = j5.Append(event("", 0, true))
	require.NoError(t, err)
	sinkMetaless := &recordingSink{}
	last, err = j5.Replay(ctx, 2, 2, sinkMetaless)
	require.NoError(t, err)
	require.Equal(t, uint64(2), last)
}

func TestCaptureGuardsAndErrorArms(t *testing.T) {
	ctx := context.Background()
	j, err := Open(filepath.Join(t.TempDir(), "j.jsonl"))
	require.NoError(t, err)
	defer j.Close()
	selection := filter.Filter{Include: []filter.Selector{{}}}

	// Argument guards
	_, err = Capture(ctx, nil, j, selection, cdc.PollRequest{})
	require.ErrorContains(t, err, "source and journal are required")
	_, err = Capture(ctx, &fakeSource{}, nil, selection, cdc.PollRequest{})
	require.ErrorContains(t, err, "source and journal are required")

	// Selection validation failure
	badSelection := filter.Filter{Include: []filter.Selector{{
		Operations: []cdc.Operation{cdc.Operation("weird")},
	}}}
	_, err = Capture(ctx, &fakeSource{}, j, badSelection, cdc.PollRequest{})
	require.ErrorContains(t, err, "invalid operation")

	// Poll failure
	_, err = Capture(ctx, &errSource{err: errors.New("source down")}, j, selection, cdc.PollRequest{})
	require.ErrorContains(t, err, "poll source")

	// ctx cancellation (event channel never closes; a pre-canceled ctx makes select take Done immediately)
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Capture(cancelledCtx, &stuckSource{}, j, selection, cdc.PollRequest{})
	require.ErrorIs(t, err, context.Canceled)

	// CaptureEvent: missing source / selection validation / position kind outside the closed set
	_, err = CaptureEvent(ctx, nil, j, selection, event("", 0, false), nil)
	require.ErrorContains(t, err, "source is required")
	_, err = CaptureEvent(ctx, &fakeSource{}, j, badSelection, event("", 0, false), nil)
	require.ErrorContains(t, err, "invalid operation")
	bad := event("", 0, false)
	bad.Position = cdc.Position{Kind: "weird"}
	_, err = CaptureEvent(ctx, &fakeSource{}, nil, selection, bad, nil)
	require.ErrorContains(t, err, "invalid position kind")

	// Consume failure
	_, err = CaptureEvent(ctx, &fakeSource{}, nil, selection, event("", 0, false),
		func(cdc.ChangeEvent) error { return errors.New("consumer down") })
	require.ErrorContains(t, err, "consume source event")

	// Acknowledge failure
	_, err = CaptureEvent(ctx, &ackErrSource{}, nil, selection, event("", 0, false), nil)
	require.ErrorContains(t, err, "acknowledge source position")
}

// errSource Poll always fails.
type errSource struct {
	cdc.SourceConnector
	err error
}

func (s *errSource) Poll(context.Context, cdc.PollRequest) (<-chan cdc.ChangeEvent, error) {
	return nil, s.err
}

// stuckSource event channel never closes (for the ctx cancellation arm only).
type stuckSource struct {
	cdc.SourceConnector
}

func (s *stuckSource) Poll(context.Context, cdc.PollRequest) (<-chan cdc.ChangeEvent, error) {
	out := make(chan cdc.ChangeEvent)
	return out, nil
}

// ackErrSource acknowledgement always fails.
type ackErrSource struct {
	cdc.SourceConnector
}

func (s *ackErrSource) Poll(context.Context, cdc.PollRequest) (<-chan cdc.ChangeEvent, error) {
	out := make(chan cdc.ChangeEvent, 1)
	out <- event("", 0, false)
	close(out)
	return out, nil
}

func (s *ackErrSource) AckCheckpoint(context.Context, cdc.Position) error {
	return errors.New("ack refused")
}
