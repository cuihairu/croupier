package execlog

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ExportFormat is the export file format (config defaults to jsonl, pending implementation approval).
type ExportFormat string

const (
	ExportJSONL ExportFormat = "jsonl"
	ExportCSV   ExportFormat = "csv"
)

// ExportOptions holds export parameters: scan audit files under SourceDir (including rotated files),
// filter by time window, then write to DestDir. A zero-value time window means all records.
type ExportOptions struct {
	SourceDir   string
	Filename    string // audit file base name (OpenFileWriter's filename; rotated files are included automatically)
	DestDir     string
	Format      ExportFormat // default jsonl
	SinceUnixMs int64
	UntilUnixMs int64
}

// Export exports audit records and returns the number of exported rows. Filename form: execlog-export-<ts>.<fmt>.
func Export(opts ExportOptions) (int, error) {
	if opts.SourceDir == "" || opts.Filename == "" || opts.DestDir == "" {
		return 0, fmt.Errorf("execlog: export requires sourceDir, filename and destDir")
	}
	format := opts.Format
	if format == "" {
		format = ExportJSONL
	}
	if format != ExportJSONL && format != ExportCSV {
		return 0, fmt.Errorf("execlog: unsupported export format %q", format)
	}

	// lumberjack rotated filename: base name + -<timestamp> + original extension; the active file is the base name itself.
	ext := filepath.Ext(opts.Filename)
	base := strings.TrimSuffix(opts.Filename, ext)
	matches, err := filepath.Glob(filepath.Join(opts.SourceDir, base+"-*"+ext))
	if err != nil {
		return 0, err
	}
	if fileExists(filepath.Join(opts.SourceDir, opts.Filename)) {
		matches = append(matches, filepath.Join(opts.SourceDir, opts.Filename))
	}

	var recs []*Record
	for _, p := range matches {
		rs, err := ReadRecords(p)
		if err != nil {
			continue // tolerate deletion during rotation or truncated half-line
		}
		recs = append(recs, rs...)
	}
	recs = filterRange(recs, opts.SinceUnixMs, opts.UntilUnixMs)

	if err := os.MkdirAll(opts.DestDir, 0o755); err != nil {
		return 0, err
	}
	dest := filepath.Join(opts.DestDir, fmt.Sprintf("execlog-export-%d%s", time.Now().UnixMilli(), exportExt(format)))
	if format == ExportCSV {
		return len(recs), writeCSV(dest, recs)
	}
	return len(recs), writeJSONL(dest, recs)
}

func filterRange(recs []*Record, sinceMs, untilMs int64) []*Record {
	out := make([]*Record, 0, len(recs))
	for _, r := range recs {
		if sinceMs > 0 && r.TsUnixMs < sinceMs {
			continue
		}
		if untilMs > 0 && r.TsUnixMs > untilMs {
			continue
		}
		out = append(out, r)
	}
	return out
}

func exportExt(f ExportFormat) string {
	if f == ExportCSV {
		return ".csv"
	}
	return ".jsonl"
}

func writeJSONL(dest string, recs []*Record) error {
	var b strings.Builder
	for _, r := range recs {
		line, err := json.Marshal(r)
		if err != nil {
			continue
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return os.WriteFile(dest, []byte(b.String()), 0o644)
}

var csvHeader = []string{"taskId", "operator", "agentType", "agentInstance", "action", "params", "status", "summary", "durationMs", "tsUnixMs", "gameId", "env"}

func writeCSV(dest string, recs []*Record) error {
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if err := w.Write(csvHeader); err != nil {
		return err
	}
	for _, r := range recs {
		if err := w.Write([]string{
			r.TaskID, r.Operator, r.AgentType, r.AgentInstance, r.Action,
			string(r.Params), string(r.Status), r.Summary,
			fmt.Sprintf("%d", r.DurationMs), fmt.Sprintf("%d", r.TsUnixMs),
			r.GameID, r.Env,
		}); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
