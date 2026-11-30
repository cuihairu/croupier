package logx

import (
	"context"
	"io"
	"log/slog"
	"os"
)

// ANSI color codes
const (
	colorReset  = "\033[0m"
	colorRed    = "\033[31m"
	colorYellow = "\033[33m"
	colorGreen  = "\033[32m"
	colorGray   = "\033[90m"
)

// coloredTextHandler is a text handler that adds color.
type coloredTextHandler struct {
	slog.Handler
	w io.Writer
}

// newColoredTextHandler creates a new colored text handler.
func newColoredTextHandler(w io.Writer, opts *slog.HandlerOptions) *coloredTextHandler {
	if opts == nil {
		opts = &slog.HandlerOptions{}
	}
	return &coloredTextHandler{
		Handler: slog.NewTextHandler(w, opts),
		w:       w,
	}
}

// Handle handles a log record and adds color.
func (h *coloredTextHandler) Handle(ctx context.Context, r slog.Record) error {
	// check whether output is to a terminal
	if f, ok := h.w.(*os.File); ok && !isTerminal(f) {
		return h.Handler.Handle(ctx, r)
	}

	// build the full log message first
	var buf []byte
	if r.Level >= slog.LevelError {
		buf = append(buf, colorRed...)
	} else if r.Level >= slog.LevelWarn {
		buf = append(buf, colorYellow...)
	} else if r.Level >= slog.LevelInfo {
		buf = append(buf, colorGreen...)
	} else {
		buf = append(buf, colorGray...)
	}

	// add the level
	buf = append(buf, r.Level.String()...)
	buf = append(buf, colorReset...)

	// add the time
	if !r.Time.IsZero() {
		buf = append(buf, ' ')
		buf = r.Time.AppendFormat(buf, "15:04:05.000")
	}

	// add the message
	buf = append(buf, ' ')
	buf = append(buf, r.Message...)

	// add the attributes
	r.Attrs(func(a slog.Attr) bool {
		buf = append(buf, ' ')
		buf = append(buf, a.Key...)
		buf = append(buf, '=')
		buf = append(buf, a.Value.String()...)
		return true
	})

	buf = append(buf, '\n')

	// write to the output
	_, err := h.w.Write(buf)
	return err
}

// isTerminal checks whether the file is a terminal.
func isTerminal(f *os.File) bool {
	fileInfo, _ := f.Stat()
	return (fileInfo.Mode() & os.ModeCharDevice) != 0
}
