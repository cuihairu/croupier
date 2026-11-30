package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

// asciicast v2 (the asciinema replay format): one JSON object per line —
// a header on the first line, then one event {time, eventtype, eventdata} per
// line. It was chosen as the session-content replay archive because it is an
// open format, consumed directly by asciinema play/cat, with a monotonic
// timeline that can be trimmed. This file only writes; it never reads back
// (the replay consumer is asciinema / the frontend player).
//
// Honest boundary: the archive content is the SSH terminal output event
// stream (including server-side echo of input), not a keyboard-event-level
// recording; asciicast 'i' (input) events are not recorded — terminal echo
// already covers audit readability, and keyboard-level recording would add a
// sensitive-input-at-rest surface (passwords and the like).

// CastHeader is the asciicast v2 header (fields per the asciinema-2.0 spec).
type CastHeader struct {
	Version   int               `json:"version"` // always 2
	Width     int               `json:"width"`
	Height    int               `json:"height"`
	Timestamp int64             `json:"timestamp"`
	Title     string            `json:"title,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
}

// castEvent is one asciicast v2 event line. Data comes in two shapes:
//   - "o" (output): a JSON string (raw terminal bytes)
//   - "r" (resize): a JSON array [cols, rows]
type castEvent struct {
	Time  float64         `json:"time"`
	Event string          `json:"event"`
	Data  json.RawMessage `json:"eventdata"`
}

// CastWriter is a per-session asciicast writer (casts/<sessionID>.cast,
// appended as JSONL).
type CastWriter struct {
	mu    sync.Mutex
	f     *os.File
	bw    *bufio.Writer
	start time.Time
	mono  func() time.Time // injected for tests
	count int
	bytes int64
	err   error // sticky: after the first write failure everything is a no-op; the session surface treats this as "archive broken"
}

// validCastSessionID is the allowlist for session ids (C-010). Only
// [A-Za-z0-9_-]: newSessionID produces hex ([0-9a-f]), and clients may pass
// through req.SessionID — anything outside the allowlist (../, /, \, etc.)
// would let filepath.Join escape the cast directory and write arbitrary
// paths. Fail-closed.
var validCastSessionID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// castFileName maps a session id to its archive file name.
func castFileName(sessionID string) string { return sessionID + ".cast" }

// OpenCast opens the session-content replay archive and writes the header
// (creating dir if it does not exist).
func OpenCast(dir, sessionID string, header CastHeader, now time.Time) (*CastWriter, error) {
	if dir == "" {
		return nil, fmt.Errorf("session: cast dir is required")
	}
	if sessionID == "" {
		return nil, fmt.Errorf("session: cast session id is required")
	}
	// C-010: path traversal (latent). Run sessionID through the allowlist
	// before it reaches filepath.Join; reject anything containing ../, /, \
	// and the like — no longer splicing a client-controlled string into the
	// archive path.
	if !validCastSessionID.MatchString(sessionID) {
		return nil, fmt.Errorf("session: cast session id %q contains invalid characters (only [A-Za-z0-9_-] allowed)", sessionID)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("session: create cast dir: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, castFileName(sessionID)),
		os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return nil, fmt.Errorf("session: open cast: %w", err)
	}
	if header.Version == 0 {
		header.Version = 2
	}
	w := &CastWriter{f: f, bw: bufio.NewWriter(f), start: now, mono: time.Now}
	line, merr := json.Marshal(header)
	if merr != nil {
		_ = f.Close()
		return nil, fmt.Errorf("session: marshal cast header: %w", merr)
	}
	if _, werr := w.bw.Write(append(line, '\n')); werr != nil {
		_ = f.Close()
		return nil, fmt.Errorf("session: write cast header: %w", werr)
	}
	return w, nil
}

// Output appends one terminal output event (best effort; a failure sets the
// sticky error and the Hub winds the session down).
func (w *CastWriter) Output(data []byte) {
	w.append("o", mustJSONString(string(data)))
}

// Resize appends one window-resize event (the replaying terminal resizes to
// match).
func (w *CastWriter) Resize(cols, rows int) {
	raw, _ := json.Marshal([]int{cols, rows})
	w.append("r", raw)
}

func (w *CastWriter) append(eventType string, data json.RawMessage) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return
	}
	ev := castEvent{Time: w.mono().Sub(w.start).Seconds(), Event: eventType, Data: data}
	line, err := json.Marshal(ev)
	if err != nil {
		w.err = fmt.Errorf("session: marshal cast event: %w", err)
		return
	}
	if _, err := w.bw.Write(append(line, '\n')); err != nil {
		w.err = fmt.Errorf("session: write cast event: %w", err)
		return
	}
	w.count++
	w.bytes += int64(len(line) + 1)
}

// Events reports the number of events written so far (content events, header
// excluded).
func (w *CastWriter) Events() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.count
}

// Err returns the sticky write error (nil = everything written so far
// succeeded).
func (w *CastWriter) Err() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

// Close flushes and closes the archive (idempotent; returns the flush error —
// the sticky error takes precedence).
func (w *CastWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return w.err
	}
	ferr := w.bw.Flush()
	if ferr == nil {
		ferr = w.f.Close()
	} else {
		_ = w.f.Close()
	}
	w.f = nil
	if w.err != nil {
		return w.err
	}
	return ferr
}

// mustJSONString converts text to a JSON string literal (json.Marshal on a
// string always succeeds).
func mustJSONString(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

// CastProbe asserts the shape of a replay archive (shared by tests and
// ops spot checks).
type CastProbe struct{}

// ValidateCastFile checks that a .cast file is a valid asciicast v2 (header
// version == 2, event line time non-negative, "o" event data a string, "r"
// event data [cols,rows]) and returns the event count. A minimal
// programmatic entry point proven against real replay samples — no asciinema
// installation required.
func ValidateCastFile(path string) (int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
	if len(lines) < 2 {
		return 0, fmt.Errorf("cast: expected header + at least one event, got %d lines", len(lines))
	}
	var header CastHeader
	if err := json.Unmarshal(lines[0], &header); err != nil {
		return 0, fmt.Errorf("cast: header: %w", err)
	}
	if header.Version != 2 {
		return 0, fmt.Errorf("cast: header version = %d, want 2", header.Version)
	}
	events := 0
	for i, line := range lines[1:] {
		var ev struct {
			Time  float64         `json:"time"`
			Event string          `json:"event"`
			Data  json.RawMessage `json:"eventdata"`
		}
		if err := json.Unmarshal(line, &ev); err != nil {
			return events, fmt.Errorf("cast: event %d: %w", i, err)
		}
		if ev.Time < 0 {
			return events, fmt.Errorf("cast: event %d: negative time", i)
		}
		switch ev.Event {
		case "o":
			var s string
			if err := json.Unmarshal(ev.Data, &s); err != nil {
				return events, fmt.Errorf("cast: event %d: output data not a string", i)
			}
		case "r":
			var wh []int
			if err := json.Unmarshal(ev.Data, &wh); err != nil || len(wh) != 2 {
				return events, fmt.Errorf("cast: event %d: resize data not [cols,rows]", i)
			}
		default:
			return events, fmt.Errorf("cast: event %d: unknown event type %q", i, ev.Event)
		}
		events++
	}
	return events, nil
}
