// Package pg is the PostgreSQL logical replication decoding layer (CDC
// platformization batch 4306 P0, first increment): pgoutput protocol binary
// payloads → connector.ChangeEvent (the platform contract surface).
//
// Positioning: pure logic, zero drivers — this package opens no network
// connections and imports no pgx/pglogrepl; the replication stream handshake
// (CREATE_REPLICATION_SLOT/START_REPLICATION/keepalive) is the next increment
// (the streaming wiring layer), with live verification following a 4301-style
// checklist. Unit tests lock the protocol layout with handcrafted binary
// fixtures.
//
// Protocol reference: the PostgreSQL document "Logical Replication Message
// Formats" (pgoutput, protocol_version=1). Transaction events are emitted
// once at the Commit point (transaction integrity: restoring from a commit
// position replays the whole transaction atomically).
package pg

import (
	"fmt"
	"strconv"
	"strings"
)

// LSN is a PostgreSQL WAL position (Log Sequence Number, uint64). The standard
// string form is "X/Y" (two hex segments, e.g. "16/3C219F48"); the checkpoint
// persistence form uses a decimal string (the connector.Position.Value
// contract comment specifies "LSN decimal").
type LSN uint64

// ParseLSN parses an LSN string: it accepts the "X/Y" hex standard form and a
// pure decimal string (the latter is this package's Decimal() output, the
// bookmark replay path). Other forms are an error.
func ParseLSN(s string) (LSN, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("pg: empty lsn")
	}
	if hi, lo, ok := strings.Cut(s, "/"); ok {
		h, err := strconv.ParseUint(hi, 16, 32)
		if err != nil {
			return 0, fmt.Errorf("pg: malformed lsn %q: %w", s, err)
		}
		l, err := strconv.ParseUint(lo, 16, 32)
		if err != nil {
			return 0, fmt.Errorf("pg: malformed lsn %q: %w", s, err)
		}
		return LSN(h<<32 | l), nil
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("pg: malformed lsn %q: %w", s, err)
	}
	return LSN(v), nil
}

// String is the standard display form "X/Y" (two hex segments, PG psql style).
func (l LSN) String() string {
	return fmt.Sprintf("%X/%X", uint64(l)>>32, uint64(l)&0xFFFFFFFF)
}

// Decimal is the decimal string (connector.Position.Value persistence form;
// reversible via ParseLSN).
func (l LSN) Decimal() string {
	return strconv.FormatUint(uint64(l), 10)
}
