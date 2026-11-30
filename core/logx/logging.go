// Package logx assembles structured logging (slog + lumberjack, #11 "keep").
// Moved from internal/cli/common/logging.go: console|json formats, rotating
// files, level counting; std log bridges to the same writer, shared by all agents.
package logx

import (
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	lumberjack "gopkg.in/natefinch/lumberjack.v2"
)

// LogConfig holds logging configuration (a generic structure for all services).
type LogConfig struct {
	Level      string `json:",omitempty" yaml:",omitempty"` // debug|info|warn|error
	Format     string `json:",omitempty" yaml:",omitempty"` // console|json
	Output     string `json:",omitempty" yaml:",omitempty"` // stdout|stderr
	File       string `json:",omitempty" yaml:",omitempty"` // log file path
	MaxSize    int    `json:",omitempty" yaml:",omitempty"` // max size of one log file (MB)
	MaxBackups int    `json:",omitempty" yaml:",omitempty"` // max number of old log files to keep
	MaxAge     int    `json:",omitempty" yaml:",omitempty"` // max days to keep old log files
	Compress   bool   `json:",omitempty" yaml:",omitempty"` // whether to compress old log files
}

// SetupLoggerWithFile configures both std log and slog default logger.
// format: console|json; level: debug|info|warn|error.
// If filePath != "", logs write to a rotating file.
func SetupLoggerWithFile(level, format, filePath string, maxSizeMB, maxBackups, maxAgeDays int, compress bool) {
	// choose console writer: default stdout (avoid the terminal's red stderr)
	var console io.Writer = os.Stdout
	if dest := strings.ToLower(os.Getenv("LOG_OUTPUT")); dest == "stderr" {
		console = os.Stderr
	}
	if v := os.Getenv("CROUPIER_LOG_OUTPUT"); strings.ToLower(v) == "stderr" {
		console = os.Stderr
	}
	// optional file writer
	var file io.Writer
	if strings.TrimSpace(filePath) != "" {
		// ensure parent dir exists to avoid silent failures in lumberjack writer
		if dir := filepath.Dir(filePath); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				// fallback: output to console only, with a hint
				log.Printf("warn: create log dir failed: %v (using console output)", err)
			}
		}
		file = &lumberjack.Logger{Filename: filePath, MaxSize: maxSizeMB, MaxBackups: maxBackups, MaxAge: maxAgeDays, Compress: compress}
	}
	// dual write: console + file (console only if no file configured)
	var w io.Writer
	if file != nil {
		w = io.MultiWriter(console, file)
	} else {
		w = console
	}
	// slog handler
	var h slog.Handler
	lvl := slog.LevelInfo
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: lvl}
	if strings.ToLower(format) == "json" {
		h = slog.NewJSONHandler(w, opts)
	} else {
		// use the custom colored text handler
		h = newColoredTextHandler(w, opts)
	}
	// wrap with a counting handler
	h = &countHandler{next: h}
	slog.SetDefault(slog.New(h))
	// std log bridge to the same writer (simple; keep std flags minimal when json)
	if strings.ToLower(format) == "json" {
		log.SetFlags(0)
	} else {
		log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	}
	log.SetOutput(writerFunc(func(p []byte) (int, error) { return w.Write(p) }))
}
