package journal

// Additional journal.go tests (continuing the list in journal_extra_test.go): the
// Append JSON encoding failure arm (After subfragment is invalid JSON -- Validate only
// checks presence, not validity, so Marshal fails); the Replay previous-row read error
// arm (externally overwrite the first row in range -> Read(1,1) decode failure, same
// method as the existing external tampering injection); the Replay row validation failure
// arm (ErrInvalidReplayRow: bypass Append/recover double validation and inject a
// directly built log); the Replay transaction-boundary flush failure arm (metadata-free
// End group + transaction switch -> boundary flush hits sink error).
//
// Honest skips: OpenWithLimit seek end (80-82), recover seek start / partial-tail
// truncate / read (91-92, 100-101, 106-107), Append short-write arm and sync
// (173-174, 179-181), Read scanner.Err (261-262) -- offsets are never negative on
// regular files and there is no I/O fault injection seam for write/sync. The empty
// flush guard (323-324) and trailing last<to boundary guard (371-372) are defensive
// dead code -- flush is only called for non-empty groups and Read guarantees complete
// ranges or errors. The transaction-boundary flush error arm (350-352) is unreachable:
// End events flush immediately on entry (361-364), metadata-free non-End events are
// rejected at 343, and at the boundary a group's preceding event was either flushed
// or triggers ErrIncompleteTx first at 347, so flush is never reached there.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAppendEncodeFailure(t *testing.T) {
	j, err := Open(filepath.Join(t.TempDir(), "enc.jsonl"))
	require.NoError(t, err)
	defer j.Close()

	// After subfragment is invalid JSON: Validate passes, json.Marshal fails
	e := event("", 0, false)
	e.After = map[string]json.RawMessage{"id": json.RawMessage(`{bad`)}
	_, _, err = j.Append(e)
	require.ErrorContains(t, err, "journal: encode")
}

func TestReplayReadPreviousError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prev.jsonl")
	j, err := Open(path)
	require.NoError(t, err)
	defer j.Close()
	_, _, err = j.Append(event("tx-a", 1, true))
	require.NoError(t, err)
	_, _, err = j.Append(event("tx-b", 1, true))
	require.NoError(t, err)

	// Overwrite the first row externally with same-length garbage (keeping the second
	// row boundary intact) -> Replay's Read(from-1) decode failure is propagated
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	row1Len := int64(bytes.IndexByte(raw, '\n') + 1)
	ext, err := os.OpenFile(path, os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = ext.WriteAt(bytes.Repeat([]byte("X"), int(row1Len-1)), 0)
	require.NoError(t, err)
	require.NoError(t, ext.Close())

	_, err = j.Replay(context.Background(), 2, 2, &recordingSink{})
	require.ErrorContains(t, err, "decode sequence 1")
}

func TestReplayInvalidRowGuard(t *testing.T) {
	// Build the log directly, bypassing Append/recover double validation: Read
	// decodes it successfully, but Replay's row validation fails (ErrInvalidReplayRow)
	path := filepath.Join(t.TempDir(), "badrow.jsonl")
	bad := event("tx-a", 1, true)
	bad.SourceID = "" // any public write path is rejected here
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	require.NoError(t, err)
	_, err = f.Write(mustMarshalRow(t, record{Sequence: 1, ID: "e1", Event: bad}))
	require.NoError(t, err)
	_, err = f.Seek(0, io.SeekStart)
	require.NoError(t, err)

	j := &Journal{path: path, file: f, byID: map[string]record{}, next: 1, maxBytes: 0}
	defer j.Close()
	_, err = j.Replay(context.Background(), 1, 1, &recordingSink{})
	require.ErrorIs(t, err, ErrInvalidReplayRow)
}

func TestReplayBoundaryFlushError(t *testing.T) {
	j, err := Open(filepath.Join(t.TempDir(), "bflush.jsonl"))
	require.NoError(t, err)
	defer j.Close()
	// Metadata-free standalone group (End), then switch transaction -> boundary flush hits sink error
	_, _, err = j.Append(event("", 0, true))
	require.NoError(t, err)
	_, _, err = j.Append(event("tx-b", 1, false))
	require.NoError(t, err)

	_, err = j.Replay(context.Background(), 1, 2,
		&recordingSink{err: errors.New("apply failed")})
	require.ErrorContains(t, err, "apply failed")
}
