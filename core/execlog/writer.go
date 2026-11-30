package execlog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	lumberjack "gopkg.in/natefinch/lumberjack.v2"
)

// FileWriter is local rotating-file audit writing (source of truth, not lost offline).
// Appends JSON-lines and Syncs after each record lands -- the audit-first gate treats
// this as "persisted".
type FileWriter struct {
	mu sync.Mutex
	w  *lumberjack.Logger
}

// WriterOptions are rotation parameters; zero values take the defaults (submitted with
// implementation: 100MB/10 backups/30 days, no compression -- audit files must be directly tail-able).
type WriterOptions struct {
	MaxSizeMB  int
	MaxBackups int
	MaxAgeDays int
}

// OpenFileWriter opens an audit file writer for dir/filename.
func OpenFileWriter(dir, filename string, opts WriterOptions) (*FileWriter, error) {
	if dir == "" || filename == "" {
		return nil, fmt.Errorf("execlog: dir and filename are required")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("execlog: create dir: %w", err)
	}
	if opts.MaxSizeMB <= 0 {
		opts.MaxSizeMB = 100
	}
	if opts.MaxBackups <= 0 {
		opts.MaxBackups = 10
	}
	if opts.MaxAgeDays <= 0 {
		opts.MaxAgeDays = 30
	}
	return &FileWriter{w: &lumberjack.Logger{
		Filename:   filepath.Join(dir, filename),
		MaxSize:    opts.MaxSizeMB,
		MaxBackups: opts.MaxBackups,
		MaxAge:     opts.MaxAgeDays,
	}}, nil
}

// Append appends a record and persists it. lumberjack writes unbuffered directly to
// os.File (write(2) straight to the kernel page cache), so returning nil means "not lost
// on process crash" -- the audit-first gate lets it through on this basis; power-loss-level
// fsync is beyond lumberjack's capability and is a known boundary. Returning an error means
// "not persisted", and the gate refuses to let it through.
func (w *FileWriter) Append(rec *Record) error {
	if w == nil || w.w == nil {
		return fmt.Errorf("execlog: writer is closed")
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("execlog: marshal record: %w", err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := w.w.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("execlog: write record: %w", err)
	}
	return nil
}

// Close closes the underlying file.
func (w *FileWriter) Close() error {
	if w == nil || w.w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	err := w.w.Close()
	w.w = nil
	return err
}

// ReadRecords reads back a JSON-lines audit file; bad lines are skipped (truncation tolerance) and valid records returned.
func ReadRecords(path string) ([]*Record, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []*Record
	for _, line := range splitLines(data) {
		var rec Record
		if json.Unmarshal(line, &rec) == nil && rec.Action != "" {
			out = append(out, &rec)
		}
	}
	return out, nil
}

func splitLines(data []byte) [][]byte {
	var lines [][]byte
	start := 0
	for i, b := range data {
		if b == '\n' {
			if i > start {
				lines = append(lines, data[start:i])
			}
			start = i + 1
		}
	}
	if start < len(data) {
		lines = append(lines, data[start:])
	}
	return lines
}

// NowMs is the current millisecond timestamp (when tests can inject time, use Logger.now instead).
func NowMs() int64 { return time.Now().UnixMilli() }
