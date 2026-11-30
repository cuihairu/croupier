package source

import (
	"context"
	"encoding/json"
	"fmt"
)

// Provider is the event-source Provider interface (design §3.2): it translates
// source logs into a ChangeEvent stream. Implementations own reconnection and
// position advancement; events enter the channel only after MatchesTable
// filtering.
type Provider interface {
	// Open establishes the CDC connection and resumes from the bookmark position.
	// The returned event channel closes after ctx cancellation or a fatal error.
	Open(ctx context.Context, bookmark Bookmark) (<-chan ChangeEvent, error)
	// Bookmark snapshots the current position (persisted periodically by the runner
	// before a crash).
	Bookmark() Bookmark
	Close() error
}

// Bookmark is a position bookmark (GTID/LSN bookmark, crash-safe): local atomic
// persistence plus dual-write reporting to the server (the reporting side lands
// with the C2 wire). After a crash it resumes reading from the bookmark — no
// lost events, idempotent deduplication.
type Bookmark struct {
	// GTIDSet holds the MySQL GTID set form (e.g. "3E11FA47-71CA-11E1-9E33-C80AA9429562:1-5");
	// on the PG side it is an LSN string stored in the same field.
	Position string `json:"position"`
	// UpdatedAtUnixMs is the time of the most recent advancement (for ops
	// investigating position-lag alerts).
	UpdatedAtUnixMs int64 `json:"updatedAtUnixMs"`
}

// Valid reports whether the bookmark is usable (empty position = rescan from
// the earliest available point, the degradation path when the binlog retention
// period is shorter than the downtime, design §9).
func (b Bookmark) Valid() bool { return b.Position != "" }

// Store persists the position (local file, atomic write via tmp+rename).
type Store struct {
	path string
}

// NewStore creates a position-file accessor.
func NewStore(path string) *Store { return &Store{path: path} }

// Load reads the bookmark back; a missing file returns a zero-value bookmark
// (first start / degraded rescan after position loss).
func (s *Store) Load() (Bookmark, error) {
	data, err := readFile(s.path)
	if err != nil {
		return Bookmark{}, nil // missing/unreadable = empty bookmark, does not block first start
	}
	var b Bookmark
	if err := json.Unmarshal(data, &b); err != nil {
		return Bookmark{}, fmt.Errorf("source: corrupt bookmark %s: %w", s.path, err)
	}
	return b, nil
}

// Save atomically persists the bookmark (write a temp file in the same
// directory, then rename over it — after a crash it is either the old position
// or the new one, never a half-written file).
func (s *Store) Save(b Bookmark) error {
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return atomicWrite(s.path, data)
}
