package pg

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/cuihairu/croupier/agents/capture/connector"
	"github.com/cuihairu/croupier/pkg/cdc/schema"
)

// Decoder is the pgoutput stream decoding state machine: it translates each replication message
// into a connector.ChangeEvent. Transaction events are buffered and emitted all at once on Commit
// (the whole transaction is atomic, preserving complete replay semantics when resuming from a
// commit EndLSN); Relation messages maintain the table structure cache (OID -> column names /
// identity keys) and advance the SchemaVersion revision on structure changes (consumed by DDL
// drift detection).
//
// Decision record (honest semantics):
//   - TOAST-unmodified column ('u'): the key is **absent** from the row image map (not null) --
//     the value was not carried, rather than being NULL;
//   - insufficient replica identity (update/delete with no old image): Before=nil; the
//     beforeImage=false capability declaration is the source of truth, nothing is fabricated;
//   - TRUNCATE: the connector.Operation closed set has no matching operation, so skip and count
//     (TruncatedRelations) -- consumers treat it as an observability signal;
//   - account: pgoutput does not carry the session account, so Account is always empty (existing
//     convention in the contract comments).
type Decoder struct {
	sourceID string
	// relations is the table structure cache (wire OID -> parsed result + revision).
	relations map[uint32]*relationEntry
	revision  int64 // global structure revision (+1 on each structure change; used as SchemaVersion)
	// schemaHist is the source-side schema evolution history: for each structure change, one
	// column-type mapping version is recorded at the message position (DDL -> versioned;
	// queried and validated by transaction position during recovery). See SchemaHistory.
	schemaHist *schema.History

	cur    *txnAcc
	curLSN LSN // EndLSN of the most recent Commit (decoder's current position snapshot)
	// curBeginLSN is the position of the current transaction's Begin message: pgoutput Relation
	// messages are catalog messages and carry no WAL position of their own (WALStart=0) -- the
	// effective point of a schema version falls back to the containing transaction's Begin
	// position (see cacheRelation).
	curBeginLSN string
	// TruncatedRelations is the number of skipped TRUNCATE relations (observability).
	TruncatedRelations int64
}

// relationEntry is a cache entry: structure + the revision assigned on first sight or change.
type relationEntry struct {
	rel      *Relation
	revision int64
}

// txnAcc is the event buffer for an in-progress transaction.
type txnAcc struct {
	xid    uint32
	events []connector.ChangeEvent
	seq    int64 // event sequence within the transaction (Tx.Seq, starting at 1)
}

// NewDecoder builds a decoder. sourceID goes into each event's SourceID (aligned with policy
// scope). Schema history is ordered by LSN position (decimal string comparison).
func NewDecoder(sourceID string) *Decoder {
	return &Decoder{
		sourceID:   sourceID,
		relations:  make(map[uint32]*relationEntry),
		schemaHist: schema.NewHistory(lsnLess),
	}
}

// lsnLess is a strict weak ordering for decimal LSN strings (LSN.Decimal() has no leading
// zeros, so length encodes magnitude).
func lsnLess(a, b string) bool {
	if len(a) != len(b) {
		return len(a) < len(b)
	}
	return a < b
}

// SchemaHistory returns the schema evolution history recorded by this decoder (structure
// changes -> column-type mapping versions, sorted by message position). The connector wires it
// into recovery validation; consumers should use Clone() or read-only access to avoid racing
// with concurrent Feed calls.
func (d *Decoder) SchemaHistory() *schema.History {
	return d.schemaHist
}

// Checkpoint returns the current position (decimal string of the most recent committed EndLSN;
// zero value if no commit yet). It is the decoding-layer source of truth for
// connector.SourceConnector.Checkpoint (wrapped by the stream wiring layer).
func (d *Decoder) Checkpoint() connector.Position {
	if d.curLSN == 0 {
		return connector.Position{}
	}
	return connector.Position{Kind: "lsn", Value: d.curLSN.Decimal()}
}

// Feed consumes a single pgoutput message payload (including the first byte message type;
// aligned with pglogrepl XLogData.WALData payload shape) and its message position (XLogData.WALStart
// decimal string; Relation messages use it to locate where a schema version takes effect;
// empty string = position unknown, the schema history skips that version -- no guessing). It
// returns the whole transaction's events when the commit completes (nil otherwise). Decode errors
// return an error (the caller treats them as protocol-fatal and reconnects with a new slot to
// resume).
func (d *Decoder) Feed(payload []byte, msgLSN string) ([]connector.ChangeEvent, error) {
	if len(payload) == 0 {
		return nil, fmt.Errorf("pg: empty payload")
	}
	typ, body := payload[0], payload[1:]
	switch typ {
	case 'B':
		begin, err := ParseBegin(body)
		if err != nil {
			return nil, fmt.Errorf("pg: begin: %w", err)
		}
		if d.cur != nil {
			return nil, fmt.Errorf("pg: begin inside transaction %d", d.cur.xid)
		}
		d.cur = &txnAcc{xid: begin.XID}
		d.curBeginLSN = msgLSN // transaction position (fallback for Relation positioning)
	case 'C':
		commit, err := ParseCommit(body)
		if err != nil {
			return nil, fmt.Errorf("pg: commit: %w", err)
		}
		if d.cur == nil {
			return nil, fmt.Errorf("pg: commit without begin")
		}
		events := d.cur.events
		d.cur = nil
		d.curLSN = commit.EndLSN
		// Transaction ended: clear the transaction Begin position. Relation is a catalog
		// message with no WAL position of its own, and cacheRelation falls back to the containing
		// transaction's Begin position; if not cleared, a Relation outside a transaction with an
		// unknown position would wrongly fall back to the stale position of the "previous
		// transaction", recording the new schema version earlier than the actual change (Record
		// not-after breaks the stream or misjudges the column set at a recovery point). A Relation
		// outside a transaction with no position should take cacheRelation's "skip (no guessing)"
		// path.
		d.curBeginLSN = ""
		if len(events) > 0 {
			events[len(events)-1].Tx.End = true
		}
		for i := range events {
			events[i].TsUnixMs = commit.TsUnixMs
			events[i].Position = connector.Position{Kind: "lsn", Value: commit.EndLSN.Decimal()}
			if err := events[i].Validate(); err != nil {
				// Failing the decoder's own self-check = a bug in this package (not a data
				// problem), expose it as an error.
				return nil, fmt.Errorf("pg: decoded event %d: %w", i, err)
			}
		}
		return events, nil
	case 'R':
		rel, err := ParseRelation(body)
		if err != nil {
			return nil, fmt.Errorf("pg: relation: %w", err)
		}
		if err := d.cacheRelation(rel, msgLSN); err != nil {
			return nil, fmt.Errorf("pg: relation %s.%s: %w", rel.Schema, rel.Name, err)
		}
	case 'I':
		msg, err := ParseInsert(body)
		if err != nil {
			return nil, fmt.Errorf("pg: insert: %w", err)
		}
		if err := d.appendRow(connector.OpInsert, msg.RelationOID, nil, msg.New); err != nil {
			return nil, fmt.Errorf("pg: insert: %w", err)
		}
	case 'U':
		msg, err := ParseUpdate(body)
		if err != nil {
			return nil, fmt.Errorf("pg: update: %w", err)
		}
		if err := d.appendRow(connector.OpUpdate, msg.RelationOID, msg.Old, msg.New); err != nil {
			return nil, fmt.Errorf("pg: update: %w", err)
		}
	case 'D':
		msg, err := ParseDelete(body)
		if err != nil {
			return nil, fmt.Errorf("pg: delete: %w", err)
		}
		if err := d.appendRow(connector.OpDelete, msg.RelationOID, msg.Old, nil); err != nil {
			return nil, fmt.Errorf("pg: delete: %w", err)
		}
	case 'T':
		msg, err := ParseTruncate(body)
		if err != nil {
			return nil, fmt.Errorf("pg: truncate: %w", err)
		}
		// The closed set has no truncate operation: skip and count (do not fabricate a delete,
		// and do not stay silent).
		d.TruncatedRelations += int64(len(msg.RelationOIDs))
	case 'Y', 'O', 'M':
		// Type / Origin / logical messages: irrelevant to row changes, skip.
	default:
		return nil, fmt.Errorf("pg: unknown pgoutput message type %q", typ)
	}
	return nil, nil
}

// appendRow puts a row event into the transaction buffer: look up column names in the structure
// cache -> translate the tuple into a row image -> contract self-check -> enqueue (position and
// time are backfilled uniformly at Commit).
func (d *Decoder) appendRow(op connector.Operation, relOID uint32, old, new *Tuple) error {
	if d.cur == nil {
		return fmt.Errorf("row message outside transaction")
	}
	entry, ok := d.relations[relOID]
	if !ok {
		return fmt.Errorf("relation %d referenced before its relation message", relOID)
	}
	rel := entry.rel

	ce := connector.ChangeEvent{
		SourceID:      d.sourceID,
		SourceType:    "postgres",
		Database:      rel.Schema,
		Table:         rel.Name,
		Operation:     op,
		ColumnsMapped: true, // pgoutput Relation carries column names (key difference from raw MySQL binlog indexes)
		Key:           rel.KeyColumns(),
		Tx:            connector.TxInfo{ID: strconv.FormatUint(uint64(d.cur.xid), 10)},
		SchemaVersion: entry.revision,
	}
	var err error
	if op != connector.OpDelete {
		if ce.After, err = d.tupleImage(rel, new); err != nil {
			return err
		}
	}
	if op != connector.OpInsert {
		// Old-image availability depends on the source REPLICA IDENTITY: 'K' identity-key tuple
		// has 'u' for non-key columns (key-only image); missing (identity 'd' with no index for an
		// update? PG guarantees d/i send K, f sends O, n sends no old tuple) = Before unavailable,
		// nil rather than fabricated.
		if ce.Before, err = d.tupleImage(rel, old); err != nil {
			return err
		}
	}
	if op == connector.OpUpdate && len(ce.Before) == 0 && len(ce.After) == 0 {
		// The contract self-check on the row image part (full Validate only runs after position and
		// time are backfilled at Commit): the protocol guarantees an update carries at least the new
		// image, so both images being empty = a bug in this package, exposed as an error.
		return fmt.Errorf("pg: update event has neither before nor after image")
	}
	d.cur.seq++
	ce.Tx.Seq = d.cur.seq
	d.cur.events = append(d.cur.events, ce)
	return nil
}

// tupleImage converts a tuple into a row image map (column name -> JSON value). 'n' = JSON null
// (value truly NULL); 'u' = missing key (TOAST unmodified, value not carried); an empty image
// returns nil (contract convention "unavailable = nil" for Before/After). A tuple column count
// that differs from the Relation column count = protocol/cache drift, rejected with an error.
func (d *Decoder) tupleImage(rel *Relation, t *Tuple) (map[string]json.RawMessage, error) {
	if t == nil {
		return nil, nil
	}
	if len(t.Columns) != len(rel.Columns) {
		return nil, fmt.Errorf("relation %s.%s: tuple has %d columns, relation says %d",
			rel.Schema, rel.Name, len(t.Columns), len(rel.Columns))
	}
	var image map[string]json.RawMessage
	for i, c := range t.Columns {
		switch c.Kind {
		case tupleNull:
			if image == nil {
				image = make(map[string]json.RawMessage, len(rel.Columns))
			}
			image[rel.Columns[i].Name] = json.RawMessage("null")
		case tupleUnchanged:
			// Missing key (not null) -- TOAST unmodified; this message does not carry the column value.
		case tupleText:
			v, err := datumJSON(rel.Columns[i].TypeOID, c.Text)
			if err != nil {
				return nil, fmt.Errorf("relation %s.%s column %s: %w", rel.Schema, rel.Name, rel.Columns[i].Name, err)
			}
			if image == nil {
				image = make(map[string]json.RawMessage, len(rel.Columns))
			}
			image[rel.Columns[i].Name] = v
		case tupleBinary:
			return nil, fmt.Errorf("relation %s.%s column %s: binary datum not supported (text mode only)",
				rel.Schema, rel.Name, rel.Columns[i].Name)
		default:
			return nil, fmt.Errorf("relation %s.%s column %s: unknown tuple kind %q",
				rel.Schema, rel.Name, rel.Columns[i].Name, c.Kind)
		}
	}
	if len(image) == 0 {
		return nil, nil
	}
	return image, nil
}

// numericTypeOIDs lists the types whose text values can pass through directly as JSON numbers
// (int8/int2/int4/float4/float8/numeric) -- in PG text format a numeric value is already its
// canonical decimal string. NaN/Infinity and other non-JSON-legal literals fall back to strings
// (numbers are never fabricated).
var numericTypeOIDs = map[uint32]bool{
	20:   true, // int8
	21:   true, // int2
	23:   true, // int4
	700:  true, // float4
	701:  true, // float8
	1700: true, // numeric
}

// boolTypeOID is the bool type OID (text values "t"/"f").
const boolTypeOID = 16

// datumJSON converts a text datum to a JSON value (by type OID): numerics pass through, bool
// translates to true/false, everything else becomes a JSON string -- shapes without type
// information are never guessed (the honest-semantics policy applies to the data plane too).
func datumJSON(typeOID uint32, raw []byte) (json.RawMessage, error) {
	switch {
	case typeOID == boolTypeOID:
		switch string(raw) {
		case "t":
			return json.RawMessage("true"), nil
		case "f":
			return json.RawMessage("false"), nil
		default:
			return nil, fmt.Errorf("invalid bool datum %q", raw)
		}
	case numericTypeOIDs[typeOID] && json.Valid(raw):
		// Numeric text is already a JSON number literal; copy it away from the underlying payload
		// (the upstream may reuse the buffer).
		return json.RawMessage(append([]byte(nil), raw...)), nil
	default:
		v, err := json.Marshal(string(raw))
		if err != nil {
			return nil, err // string marshaling cannot fail; defensive return
		}
		return v, nil
	}
}

// cacheRelation updates the structure cache: reuse when the shape is unchanged (revision stays
// stable); on first sight or change, increment the global revision (SchemaVersion drift signal)
// and record that version in the schema history at the message position. A pgoutput Relation is a
// catalog message and carries no WAL position of its own (WALStart=0) -- the containing
// transaction's Begin position is used as a fallback (the version takes effect from that
// transaction, which is semantically correct); outside a transaction with the position still
// unknown, skip everything: no history record, no revision increment, no relation cache update
// (the revision and history must advance together, otherwise later DML produces a SchemaVersion
// the history cannot resolve, and recovery validation rejects that table at that point as
// "no version" -- fail-closed, no guessing). A discontinuous history chain (out-of-order
// positions) is exposed as a protocol-fatal error, never silently dropping a version.
func (d *Decoder) cacheRelation(rel *Relation, lsn string) error {
	if cur, ok := d.relations[rel.OID]; ok && relationEqual(cur.rel, rel) {
		return nil
	}
	if lsn == "" || lsn == "0" {
		lsn = d.curBeginLSN // catalog message position missing -> fall back to transaction position
	}
	if lsn == "" || lsn == "0" {
		return nil // outside a transaction with no position: skip (no guessing) -- no revision increment, no cache update
	}
	d.revision++
	d.relations[rel.OID] = &relationEntry{rel: rel, revision: d.revision}
	if err := d.schemaHist.Record(rel.Schema+"."+rel.Name, d.revision, lsn, tableSchemaOf(rel)); err != nil {
		return err
	}
	return nil
}

// tableSchemaOf converts a Relation to a schema.TableSchema (column-type mapping; Type takes the
// wire OID decimal string, TypeMod passes through -- the recovery side interprets them with the
// same semantics, without cross-dialect guessing).
func tableSchemaOf(rel *Relation) schema.TableSchema {
	cols := make([]schema.Column, len(rel.Columns))
	for i, c := range rel.Columns {
		cols[i] = schema.Column{
			Name:    c.Name,
			Type:    strconv.FormatUint(uint64(c.TypeOID), 10),
			TypeMod: int64(c.TypeMod),
		}
	}
	return schema.TableSchema{Database: rel.Schema, Table: rel.Name, Columns: cols}
}

func relationEqual(a, b *Relation) bool {
	if a.OID != b.OID || a.Schema != b.Schema || a.Name != b.Name || a.ReplicaIdentity != b.ReplicaIdentity {
		return false
	}
	if len(a.Columns) != len(b.Columns) {
		return false
	}
	for i := range a.Columns {
		ac, bc := a.Columns[i], b.Columns[i]
		if ac.Flags != bc.Flags || ac.Name != bc.Name || ac.TypeOID != bc.TypeOID || ac.TypeMod != bc.TypeMod {
			return false
		}
	}
	return true
}
