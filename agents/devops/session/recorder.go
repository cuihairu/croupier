package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// SessionMeta is a session archive entry (JSONL append; events have two states:
// started/ended). Session content is replay-archived as asciicast v2 (casts/<id>.cast,
// directly playable by asciinema); this file is the session index — who, when, which
// host, how long, where the replay file is, and how big it is.
type SessionMeta struct {
	Event         string `json:"event"` // started | ended
	SessionID     string `json:"sessionId"`
	Protocol      string `json:"protocol"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	Operator      string `json:"operator"`
	Channel       string `json:"channel"` // provider name (ssh / guacd / ...)
	StartedUnixMs int64  `json:"startedUnixMs"`
	EndedUnixMs   int64  `json:"endedUnixMs,omitempty"`
	Outcome       string `json:"outcome,omitempty"` // ended state: closed | eof | error | cast-broken
	// Replay-archive closing stats (ended state; File is a relative declaration — ops joins it against SessionDir).
	CastFile   string `json:"castFile,omitempty"`
	CastEvents int    `json:"castEvents,omitempty"`
	CastBytes  int64  `json:"castBytes,omitempty"`
}

// Recorder is the session archive writer (JSONL append-only; single file sessions.jsonl).
type Recorder struct {
	mu sync.Mutex
	f  *os.File
}

// OpenRecorder opens the session archive (creating the directory if missing).
func OpenRecorder(dir string) (*Recorder, error) {
	if dir == "" {
		return nil, fmt.Errorf("session: recorder dir is required")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("session: create recorder dir: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "sessions.jsonl"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("session: open archive: %w", err)
	}
	return &Recorder{f: f}, nil
}

// append writes one JSONL line (same semantics as the audit truth source: a successful append is the record).
// All reads and writes of f stay inside the mutex: Close running concurrently with leftover goroutines from the
// session cleanup chain causes no data race (2026-11-17 CI race gate evidence: EndStats reading f vs Close nil-ing it).
func (r *Recorder) append(meta SessionMeta) error {
	if r == nil {
		return fmt.Errorf("session: recorder is closed")
	}
	line, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("session: marshal meta: %w", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return fmt.Errorf("session: recorder is closed")
	}
	if _, err := r.f.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("session: append archive: %w", err)
	}
	return nil
}

// Start records session start (the error is only returned for the caller to log; it does not block an established session).
func (r *Recorder) Start(meta SessionMeta) error {
	meta.Event = "started"
	return r.append(meta)
}

// End records session end (idempotency comes from the event lines themselves; no state machine). Calls after
// the archive is closed uniformly return recorder is closed (the check is inside append's lock, see append).
func (r *Recorder) End(sessionID string, outcome string) error {
	if r == nil {
		return fmt.Errorf("session: recorder is closed")
	}
	return r.append(SessionMeta{
		Event:       "ended",
		SessionID:   sessionID,
		EndedUnixMs: time.Now().UnixMilli(),
		Outcome:     outcome,
	})
}

// EndStats records session end together with replay-archive closing stats (used by Hub disconnect cleanup;
// stats.File stores only the file name — the directory is located via the SessionDir contract).
// Safe to call concurrently with Close (same as append).
func (r *Recorder) EndStats(sessionID, outcome string, stats CastStats) error {
	if r == nil {
		return fmt.Errorf("session: recorder is closed")
	}
	file := ""
	if stats.File != "" {
		file = filepath.Base(stats.File)
	}
	return r.append(SessionMeta{
		Event:       "ended",
		SessionID:   sessionID,
		EndedUnixMs: time.Now().UnixMilli(),
		Outcome:     outcome,
		CastFile:    file,
		CastEvents:  stats.Events,
		CastBytes:   stats.Bytes,
	})
}

// Close closes the archive file (idempotent; safe concurrently with writes/end bookkeeping — f is set to nil inside the lock).
func (r *Recorder) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}
