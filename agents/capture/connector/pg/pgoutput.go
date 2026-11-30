package pg

import (
	"encoding/binary"
	"fmt"
)

// pgoutput protocol message decoding (binary payload, excluding the leading message-type byte — the caller dispatches by type
// and passes the remaining payload here; this file only decodes losslessly, event assembly is in decoder.go).
//
// Layout follows PG official docs for pgoutput v1; multi-byte values are big-endian. cstrings are NUL-terminated.

// TupleColumnKind is the shape of a tuple column value (pgoutput's four states 'n'/'u'/'t'/'b').
const (
	tupleNull      byte = 'n' // Value is SQL NULL
	tupleUnchanged byte = 'u' // TOAST not rewritten (this message does not carry the column value)
	tupleText      byte = 't' // Text-format value
	tupleBinary    byte = 'b' // Binary-format value (this decode layer does not request binary mode; rejected defensively)
)

// FlagReplicaIdentity relation column flag: the column is part of the replica identity key (primary key / identity index).
const FlagReplicaIdentity byte = 1

// Relation table structure (pgoutput Relation message). Column names are available ⇒ decoded events have
// ColumnsMapped=true (key difference from raw positional indexes in MySQL binlog).
type Relation struct {
	OID             uint32
	Schema          string
	Name            string
	ReplicaIdentity byte // 'd' default (identity index) / 'n' none / 'f' full row / 'i' index / ' ' unknown
	Columns         []RelationColumn
}

// RelationColumn column metadata.
type RelationColumn struct {
	Flags   byte
	Name    string
	TypeOID uint32
	TypeMod int32
}

// KeyColumns replica identity column name set (protects consumption for reconciliation join keys, filter profile §6).
// With identity 'f' (full row) or 'n' (none) there is no key info, so return nil — no guessing.
func (r *Relation) KeyColumns() []string {
	if r.ReplicaIdentity != 'd' && r.ReplicaIdentity != 'i' {
		return nil
	}
	var keys []string
	for _, c := range r.Columns {
		if c.Flags&FlagReplicaIdentity != 0 {
			keys = append(keys, c.Name)
		}
	}
	return keys
}

// parseCString reads a NUL-terminated string and advances the cursor.
func parseCString(b []byte, off int) (string, int, error) {
	end := off
	for end < len(b) && b[end] != 0 {
		end++
	}
	if end >= len(b) {
		return "", off, fmt.Errorf("pg: unterminated cstring at offset %d", off)
	}
	return string(b[off:end]), end + 1, nil
}

// ParseRelation parses a Relation message payload.
func ParseRelation(payload []byte) (*Relation, error) {
	if len(payload) < 10 {
		return nil, fmt.Errorf("pg: relation payload too short: %d", len(payload))
	}
	off := 0
	r := &Relation{OID: binary.BigEndian.Uint32(payload)}
	off += 4
	var err error
	if r.Schema, off, err = parseCString(payload, off); err != nil {
		return nil, fmt.Errorf("pg: relation schema: %w", err)
	}
	if r.Name, off, err = parseCString(payload, off); err != nil {
		return nil, fmt.Errorf("pg: relation name: %w", err)
	}
	r.ReplicaIdentity = payload[off]
	off++
	ncols := int(binary.BigEndian.Uint16(payload[off:]))
	off += 2
	if ncols > len(payload) { // Defense: the column count cannot exceed the payload byte count
		return nil, fmt.Errorf("pg: relation %s.%s column count %d exceeds payload", r.Schema, r.Name, ncols)
	}
	r.Columns = make([]RelationColumn, 0, ncols)
	for i := 0; i < ncols; i++ {
		c := RelationColumn{}
		if off+6 > len(payload) {
			return nil, fmt.Errorf("pg: relation %s.%s column %d truncated", r.Schema, r.Name, i)
		}
		c.Flags = payload[off]
		off++
		if c.Name, off, err = parseCString(payload, off); err != nil {
			return nil, fmt.Errorf("pg: relation %s.%s column %d name: %w", r.Schema, r.Name, i, err)
		}
		if off+8 > len(payload) {
			return nil, fmt.Errorf("pg: relation %s.%s column %d meta truncated", r.Schema, r.Name, i)
		}
		c.TypeOID = binary.BigEndian.Uint32(payload[off:])
		off += 4
		c.TypeMod = int32(binary.BigEndian.Uint32(payload[off:]))
		off += 4
		r.Columns = append(r.Columns, c)
	}
	return r, nil
}

// Tuple row image tuple.
type Tuple struct {
	Columns []TupleColumn
}

// TupleColumn single column value (Kind ∈ n/u/t/b; Text has a value only for t).
type TupleColumn struct {
	Kind byte
	Text []byte
}

// ParseTuple parses TupleData: uint16 column count + per column [kind, plus int32 length and bytes for t/b].
func ParseTuple(payload []byte) (*Tuple, error) {
	if len(payload) < 2 {
		return nil, fmt.Errorf("pg: tuple payload too short: %d", len(payload))
	}
	n := int(binary.BigEndian.Uint16(payload))
	t := &Tuple{Columns: make([]TupleColumn, 0, n)}
	off := 2
	for i := 0; i < n; i++ {
		if off >= len(payload) {
			return nil, fmt.Errorf("pg: tuple column %d truncated", i)
		}
		c := TupleColumn{Kind: payload[off]}
		off++
		switch c.Kind {
		case tupleNull, tupleUnchanged:
			// No accompanying value
		case tupleText, tupleBinary:
			if off+4 > len(payload) {
				return nil, fmt.Errorf("pg: tuple column %d length truncated", i)
			}
			sz := int(binary.BigEndian.Uint32(payload[off:]))
			off += 4
			if off+sz > len(payload) {
				return nil, fmt.Errorf("pg: tuple column %d data truncated", i)
			}
			c.Text = payload[off : off+sz]
			off += sz
		default:
			return nil, fmt.Errorf("pg: tuple column %d unknown kind %q", i, c.Kind)
		}
		t.Columns = append(t.Columns, c)
	}
	return t, nil
}

// BeginMsg transaction begin (XID is the PG transaction identifier).
type BeginMsg struct {
	XID uint32
}

// ParseBegin parses Begin: int64 finalLSN + int64 commitTS + int32 xid (the first two
// are taken from the decoder's Commit side for position/time; only xid is read here).
func ParseBegin(payload []byte) (BeginMsg, error) {
	if len(payload) < 20 {
		return BeginMsg{}, fmt.Errorf("pg: begin payload too short: %d", len(payload))
	}
	return BeginMsg{XID: binary.BigEndian.Uint32(payload[16:])}, nil
}

// CommitMsg transaction commit. EndLSN is the next position after the commit (resume start: from this position
// restart and atomically replay the entire transaction).
type CommitMsg struct {
	EndLSN LSN
	// TsUnixMs commit time (PG epoch microseconds → Unix milliseconds).
	TsUnixMs int64
}

// pgEpochUnixMs Unix milliseconds of PG's internal time epoch (2000-01-01 UTC).
const pgEpochUnixMs = int64(946684800) * 1000

// ParseCommit parses Commit: uint8 flags + int64 commitLSN + int64 endLSN +
// int64 commitTS (microseconds, PG epoch).
func ParseCommit(payload []byte) (CommitMsg, error) {
	if len(payload) < 25 {
		return CommitMsg{}, fmt.Errorf("pg: commit payload too short: %d", len(payload))
	}
	return CommitMsg{
		EndLSN:   LSN(binary.BigEndian.Uint64(payload[9:17])),
		TsUnixMs: pgEpochUnixMs + int64(binary.BigEndian.Uint64(payload[17:25]))/1000,
	}, nil
}

// InsertMsg insert: int32 relationOID + 'N' + tuple.
type InsertMsg struct {
	RelationOID uint32
	New         *Tuple
}

// ParseInsert parses an Insert payload.
func ParseInsert(payload []byte) (*InsertMsg, error) {
	if len(payload) < 5 {
		return nil, fmt.Errorf("pg: insert payload too short: %d", len(payload))
	}
	m := &InsertMsg{RelationOID: binary.BigEndian.Uint32(payload)}
	if payload[4] != 'N' {
		return nil, fmt.Errorf("pg: insert missing 'N' marker, got %q", payload[4])
	}
	t, err := ParseTuple(payload[5:])
	if err != nil {
		return nil, fmt.Errorf("pg: insert tuple: %w", err)
	}
	m.New = t
	return m, nil
}

// UpdateMsg update: int32 relationOID + [ 'K'|'O' + old tuple ] + 'N' + new tuple.
// The old tuple appears only when replica identity provides one ('K' = identity key columns, 'O' = full row); missing = Before is
// unavailable (capability-honesty policy; decoder sets nil rather than fabricating).
type UpdateMsg struct {
	RelationOID uint32
	Old         *Tuple // nil = not provided by the source
	OldIsKey    bool   // true = Old comes from 'K' (identity key columns only, all other columns marked 'u')
	New         *Tuple
}

// ParseUpdate parses an Update payload.
func ParseUpdate(payload []byte) (*UpdateMsg, error) {
	if len(payload) < 5 {
		return nil, fmt.Errorf("pg: update payload too short: %d", len(payload))
	}
	off := 4
	m := &UpdateMsg{RelationOID: binary.BigEndian.Uint32(payload)}
	switch payload[off] {
	case 'K':
		m.OldIsKey = true
		off++
		t, err := ParseTuple(payload[off:])
		if err != nil {
			return nil, fmt.Errorf("pg: update key tuple: %w", err)
		}
		m.Old = t
		off += tupleSize(payload[off:])
		if off >= len(payload) || payload[off] != 'N' {
			return nil, fmt.Errorf("pg: update missing new-tuple 'N' marker")
		}
		off++
	case 'O':
		off++
		t, err := ParseTuple(payload[off:])
		if err != nil {
			return nil, fmt.Errorf("pg: update old tuple: %w", err)
		}
		m.Old = t
		off += tupleSize(payload[off:])
		if off >= len(payload) || payload[off] != 'N' {
			return nil, fmt.Errorf("pg: update missing new-tuple 'N' marker")
		}
		off++
	case 'N':
		off++
	default:
		return nil, fmt.Errorf("pg: update unexpected marker %q", payload[off])
	}
	t, err := ParseTuple(payload[off:])
	if err != nil {
		return nil, fmt.Errorf("pg: update new tuple: %w", err)
	}
	m.New = t
	return m, nil
}

// tupleSize computes the total byte size of TupleData starting at b (measures lengths in one
// pass to advance the cursor for the "two tuples in one payload" scenario).
func tupleSize(b []byte) int {
	t, err := ParseTuple(b)
	if err != nil {
		return 0
	}
	off := 2
	for _, c := range t.Columns {
		off++ // kind
		if c.Kind == tupleText || c.Kind == tupleBinary {
			off += 4 + len(c.Text)
		}
	}
	return off
}

// DeleteMsg delete: int32 relationOID + 'K'|'O' + old tuple (with replica identity 'n', the source
// still sends an old tuple but all columns are 'u'/'n' — Before is unavailable, decoder sets nil).
type DeleteMsg struct {
	RelationOID uint32
	OldIsKey    bool
	Old         *Tuple
}

// ParseDelete parses a Delete payload.
func ParseDelete(payload []byte) (*DeleteMsg, error) {
	if len(payload) < 6 {
		return nil, fmt.Errorf("pg: delete payload too short: %d", len(payload))
	}
	m := &DeleteMsg{RelationOID: binary.BigEndian.Uint32(payload)}
	switch payload[4] {
	case 'K':
		m.OldIsKey = true
	case 'O':
	default:
		return nil, fmt.Errorf("pg: delete unexpected marker %q", payload[4])
	}
	t, err := ParseTuple(payload[5:])
	if err != nil {
		return nil, fmt.Errorf("pg: delete old tuple: %w", err)
	}
	m.Old = t
	return m, nil
}

// TruncateMsg truncate (connector.Operation has no truncate — the decoder skips it and
// counts it, see decoder.go; parsing is kept here to lock the layout in tests).
type TruncateMsg struct {
	RelationOIDs []uint32
}

// ParseTruncate parses Truncate: int32 relation count + uint8 flags + int32 oid list.
func ParseTruncate(payload []byte) (*TruncateMsg, error) {
	if len(payload) < 5 {
		return nil, fmt.Errorf("pg: truncate payload too short: %d", len(payload))
	}
	n := int(binary.BigEndian.Uint32(payload))
	if len(payload) < 5+n*4 {
		return nil, fmt.Errorf("pg: truncate relation list truncated: want %d oids, payload %d bytes", n, len(payload))
	}
	m := &TruncateMsg{RelationOIDs: make([]uint32, 0, n)}
	off := 5 // Skip the flags byte
	for i := 0; i < n; i++ {
		m.RelationOIDs = append(m.RelationOIDs, binary.BigEndian.Uint32(payload[off:]))
		off += 4
	}
	return m, nil
}
