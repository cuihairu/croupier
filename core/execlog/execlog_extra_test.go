package execlog

// Extra tests for export.go / logger.go / writer.go: Export glob pattern
// errors, rotated-file read-failure tolerance, DestDir creation failure,
// until-window exclusion arm, CSV target creation failure (read-only dir)
// arm; Logger default TsUnixMs injection (now closure and assignment arms)
// and nil-receiver UploadFailures; FileWriter dir creation failure, Marshal
// failure, write-failure arm, ReadRecords missing file, splitLines no-newline
// segment, NowMs direct call.
//
// Honest skips: writeJSONL's json.Marshal error arm is unreachable via
// Export -- ReadRecords only yields wholly valid JSON records with non-empty
// Action, whose Params fragments are always re-encodable, so it is tested
// in-package (bad Params -> writeJSONL directly); writeCSV's csv.Writer.Write /
// w.Write arms are driver I/O with no seam besides target-creation failure.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestExportGlobPatternAndReadErrors(t *testing.T) {
	dir, dest := t.TempDir(), t.TempDir()

	// glob pattern error: filename contains an unclosed '[' -> ErrBadPattern
	_, err := Export(ExportOptions{SourceDir: dir, Filename: "exec[.log", DestDir: dest})
	require.Error(t, err)
	require.Contains(t, err.Error(), "syntax error in pattern")

	// rotated-file read-failure tolerance: pattern-matched dir rejected by ReadRecords -> continue
	w, err := OpenFileWriter(dir, "exec.log", WriterOptions{})
	require.NoError(t, err)
	require.NoError(t, w.Append(sampleRec(StatusSuccess)))
	require.NoError(t, w.Close())
	rotated := filepath.Join(dir, "exec-2026-01-01T00-00-00.000.log")
	require.NoError(t, os.MkdirAll(rotated, 0o755))
	active, err := os.ReadFile(filepath.Join(dir, "exec.log"))
	require.NoError(t, err)

	// active file itself merged in (52-54 arm)
	n, err := Export(ExportOptions{SourceDir: dir, Filename: "exec.log", DestDir: dest})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	_ = active
}

func TestExportMkdirAllFailure(t *testing.T) {
	dir := t.TempDir()
	occupied := filepath.Join(dir, "occupied")
	require.NoError(t, os.WriteFile(occupied, []byte("x"), 0o600))
	_, err := Export(ExportOptions{SourceDir: dir, Filename: "exec.log",
		DestDir: filepath.Join(occupied, "out")})
	require.Error(t, err)
	require.Contains(t, err.Error(), "not a directory")
}

func TestExportFilterRangeExcludesAfterUntil(t *testing.T) {
	dir, dest := t.TempDir(), t.TempDir()
	w, err := OpenFileWriter(dir, "exec.log", WriterOptions{})
	require.NoError(t, err)
	inside := sampleRec(StatusSuccess)
	inside.TsUnixMs = 4000
	outside := sampleRec(StatusFailure)
	outside.TsUnixMs = 9000
	for _, r := range []*Record{inside, outside} {
		require.NoError(t, w.Append(r))
	}
	require.NoError(t, w.Close())

	// until=5000 excludes 9000 (until arm); since=0 does not exclude
	n, err := Export(ExportOptions{SourceDir: dir, Filename: "exec.log", DestDir: dest, UntilUnixMs: 5000})
	require.NoError(t, err)
	require.Equal(t, 1, n)
}

func TestExportCSVCreateFailure(t *testing.T) {
	dir := t.TempDir()
	w, err := OpenFileWriter(dir, "exec.log", WriterOptions{})
	require.NoError(t, err)
	require.NoError(t, w.Append(sampleRec(StatusSuccess)))
	require.NoError(t, w.Close())

	ro := filepath.Join(t.TempDir(), "ro")
	require.NoError(t, os.MkdirAll(ro, 0o755))
	require.NoError(t, os.Chmod(ro, 0o555))
	t.Cleanup(func() { _ = os.Chmod(ro, 0o755) })

	// MkdirAll succeeds on an existing dir; os.Create on a read-only dir -> EACCES
	n, err := Export(ExportOptions{SourceDir: dir, Filename: "exec.log", DestDir: ro, Format: ExportCSV})
	require.Error(t, err)
	require.Equal(t, 1, n)
}

func TestExportJSONLSkipsUnmarshalableRecord(t *testing.T) {
	dest := t.TempDir()
	bad := sampleRec(StatusSuccess)
	bad.Params = json.RawMessage("{bad") // not re-encodable
	err := writeJSONL(filepath.Join(dest, "out.jsonl"), []*Record{bad})
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(dest, "out.jsonl"))
	require.NoError(t, err)
	require.Empty(t, data, "unmarshalable record must be skipped")
}

func TestLoggerRecordsDefaultTimestamp(t *testing.T) {
	l, dir := newTestLogger(t)
	rec := sampleRec(StatusSuccess)
	rec.TsUnixMs = 0 // triggers the now closure and assignment arms
	require.NoError(t, l.Record(rec))
	require.Greater(t, rec.TsUnixMs, int64(0), "default timestamp must be injected")

	recs, err := ReadRecords(filepath.Join(dir, "exec.log"))
	require.NoError(t, err)
	require.Len(t, recs, 1)
	require.Equal(t, rec.TsUnixMs, recs[0].TsUnixMs)
}

func TestUploadFailuresNilSafe(t *testing.T) {
	var nilL *Logger
	require.Zero(t, nilL.UploadFailures())
}

func TestFileWriterErrorArms(t *testing.T) {
	// dir creation failure (parent path occupied by a file)
	occupied := filepath.Join(t.TempDir(), "occupied")
	require.NoError(t, os.WriteFile(occupied, []byte("x"), 0o600))
	_, err := OpenFileWriter(filepath.Join(occupied, "sub"), "exec.log", WriterOptions{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "create dir")

	// Marshal failure: Params not encodable
	w, err := OpenFileWriter(t.TempDir(), "exec.log", WriterOptions{})
	require.NoError(t, err)
	defer func() { _ = w.Close() }()
	bad := sampleRec(StatusSuccess)
	bad.Params = json.RawMessage("{bad")
	require.ErrorContains(t, w.Append(bad), "marshal record")

	// underlying write failure: lumberjack's MaxSize error (writeLen > max)
	// returns before opening -> hits the Write wrapping arm. A dir placeholder
	// is renamed, not errored (openNew renames it to backup then rebuilds).
	big := sampleRec(StatusSuccess)
	big.Params = json.RawMessage(`"` + strings.Repeat("a", 2<<20) + `"`) // >1MB
	w2, err := OpenFileWriter(t.TempDir(), "exec.log", WriterOptions{MaxSizeMB: 1})
	require.NoError(t, err)
	defer func() { _ = w2.Close() }()
	require.ErrorContains(t, w2.Append(big), "write record")
}

func TestReadRecordsMissingFile(t *testing.T) {
	_, err := ReadRecords(filepath.Join(t.TempDir(), "nope.log"))
	require.Error(t, err)
}

func TestSplitLinesTrailingSegment(t *testing.T) {
	// no trailing newline: the last segment is still collected (113-115 arm)
	require.Equal(t, [][]byte{[]byte("a"), []byte("b")}, splitLines([]byte("a\nb")))
	require.Equal(t, [][]byte{[]byte("a"), []byte("b")}, splitLines([]byte("a\nb\n")))
	// empty content
	require.Empty(t, splitLines(nil))
}

func TestNowMs(t *testing.T) {
	require.Greater(t, NowMs(), int64(0))
	require.LessOrEqual(t, NowMs(), time.Now().UnixMilli())
}
