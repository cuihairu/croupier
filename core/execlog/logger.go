package execlog

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"
)

// Uploader reports audit records to the server for audit storage (grouped by
// scope into game DB, following audit-chain integrity); the local file is the source of truth.
type Uploader interface {
	UploadExecLog(ctx context.Context, rec *Record) error
}

// UploaderFunc adapts a function into an Uploader.
type UploaderFunc func(ctx context.Context, rec *Record) error

// UploadExecLog implements Uploader.
func (f UploaderFunc) UploadExecLog(ctx context.Context, rec *Record) error {
	return f(ctx, rec)
}

// Logger is the dual-write facade: local file is truth (failures propagate), upload is
// best-effort (failures count + callback, never block); polls use Record, commands use Gate.
type Logger struct {
	w              *FileWriter
	uploader       Uploader
	uploadTimeout  time.Duration
	now            func() time.Time
	uploadFailures atomic.Int64
	onUploadError  func(error)
}

// Option is a Logger assembly option.
type Option func(*Logger)

// WithUploader sets the server upload channel (server-side ingest endpoint is a remaining item).
func WithUploader(up Uploader) Option {
	return func(l *Logger) { l.uploader = up }
}

// WithUploadTimeout sets the per-upload timeout (default 5s).
func WithUploadTimeout(d time.Duration) Option {
	return func(l *Logger) { l.uploadTimeout = d }
}

// WithUploadErrorHook sets the upload failure callback (alert hook, consumed by herald).
func WithUploadErrorHook(fn func(error)) Option {
	return func(l *Logger) { l.onUploadError = fn }
}

// New assembles a dual-write Logger. w is required.
func New(w *FileWriter, opts ...Option) *Logger {
	l := &Logger{w: w, uploadTimeout: 5 * time.Second, now: func() time.Time { return time.Now() }}
	for _, opt := range opts {
		opt(l)
	}
	return l
}

// Record appends an execution record (observation polls and command results); local persistence
// failures propagate the error (source of truth not lost), upload failures only increment a counter.
func (l *Logger) Record(rec *Record) error {
	if l == nil || l.w == nil {
		return fmt.Errorf("execlog: logger is closed")
	}
	if rec.TsUnixMs == 0 {
		rec.TsUnixMs = l.now().UnixMilli()
	}
	if !rec.ScopeRequired() {
		return fmt.Errorf("execlog: gameId and env are required (scope contract)")
	}
	if err := l.w.Append(rec); err != nil {
		return err
	}
	l.tryUpload(rec)
	return nil
}

func (l *Logger) tryUpload(rec *Record) {
	if l.uploader == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), l.uploadTimeout)
	defer cancel()
	if err := l.uploader.UploadExecLog(ctx, rec); err != nil {
		l.uploadFailures.Add(1)
		if l.onUploadError != nil {
			l.onUploadError(err)
		}
	}
}

// UploadFailures returns the cumulative upload failure count (dashboard/alert reading).
func (l *Logger) UploadFailures() int64 {
	if l == nil {
		return 0
	}
	return l.uploadFailures.Load()
}

// Gate returns the audit-first clearance gate (for command execution only).
func (l *Logger) Gate() *Gate { return &Gate{l: l} }
