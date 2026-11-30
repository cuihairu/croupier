package source

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/go-mysql-org/go-mysql/replication"
)

// binlogEventStream is the minimal event-stream surface the pump needs;
// *replication.BinlogStreamer implements it in production, while tests can
// replay commit boundaries with in-memory event sequences.
type binlogEventStream interface {
	GetEvent(context.Context) (*replication.BinlogEvent, error)
}

// pump consumes the binlog event stream: row events are staged by the source
// transaction's GTID first, and at the commit boundary (XID/Query) the
// transaction ID, contiguous sequence numbers, and end-of-transaction marker
// are filled in before the whitelist filter lets them into out. The GTID set
// advances only at boundaries, so uncommitted row events are never exposed
// early. Fatal errors are logged and out is closed — once the upstream runner
// notices the closed stream, the supervisor takes over and restarts recovery.
func (s *MySQLSource) pump(ctx context.Context, streamer binlogEventStream, out chan<- ChangeEvent) {
	defer close(out)
	pending := make([]ChangeEvent, 0)
	currentTxID := ""
	// Before releasing, advance the GTID set to the commit point (the GSet
	// carried by XID/Query already includes this transaction) and use it as the
	// position for all committed events — emitRows no longer fills the GTID per
	// event; the bridging surface (bridgeEvent → Position.Value) and
	// IdempotencyKey depend on it.
	flush := func() {
		if len(pending) > 0 {
			gtid := s.gtidSnapshot()
			for index := range pending {
				pending[index].GTID = gtid
			}
			for _, event := range annotateTx(pending, currentTxID) {
				// C-028: the send gains a ctx.Done branch, so after the consumer
				// stops, Close no longer blocks forever on out<- (aligning with
				// the PG pump's ctx convergence).
				select {
				case out <- event:
				case <-ctx.Done():
					return
				}
			}
		}
		pending = pending[:0]
		currentTxID = ""
	}
	for {
		ev, err := streamer.GetEvent(ctx)
		if err != nil {
			select {
			case <-ctx.Done():
				return // deliberate shutdown, stay silent
			default:
			}
			s.log.Error("mysql binlog stream ended", "err", err)
			return
		}

		switch e := ev.Event.(type) {
		case *replication.GTIDEvent:
			if gtid, err := e.GTIDNext(); err == nil && gtid != nil {
				currentTxID = gtid.String()
			}
		case *replication.MariadbGTIDEvent:
			if gtid, err := e.GTIDNext(); err == nil && gtid != nil {
				currentTxID = gtid.String()
			}
		case *replication.QueryEvent: // BEGIN or DDL transaction boundary
			// BEGIN only opens a transaction; the position must wait for the
			// XID commit before advancing. DDL / explicit commits are still
			// handled as Query boundaries.
			if isTransactionBegin(e.Query) {
				continue
			}
			if e.GSet != nil {
				s.setGTID(e.GSet.String())
			}
			flush()
		case *replication.XIDEvent:
			if e.GSet != nil {
				s.setGTID(e.GSet.String())
			}
			flush()
		case *replication.RowsEvent:
			pending = append(pending, s.rowEvents(ev, e)...)
		}
	}
}

// isTransactionBegin reports whether a QueryEvent is merely a transaction-start
// statement. At BEGIN the source has already put the current GTID into the
// GSet, but the transaction is not committed yet, so the recovery position
// must not advance on that basis.
func isTransactionBegin(query []byte) bool {
	q := strings.ToUpper(strings.TrimSpace(string(query)))
	return q == "BEGIN" || strings.HasPrefix(q, "BEGIN ") ||
		q == "START TRANSACTION" || strings.HasPrefix(q, "START TRANSACTION ")
}

// annotateTx fills in the transaction ID, contiguous sequence numbers, and
// end-of-transaction marker for the row events pending release within a
// transaction.
func annotateTx(pending []ChangeEvent, txID string) []ChangeEvent {
	for index := range pending {
		pending[index].TxID = txID
		pending[index].TxSeq = int64(index + 1)
		pending[index].TxEnd = index+1 == len(pending)
	}
	return pending
}

// rowEvents translates row events by event type (v1/v2 share the RowsEvent
// payload); the whitelist filters early here, and transaction metadata is
// filled in by the pump loop at the commit boundary.
func (s *MySQLSource) rowEvents(ev *replication.BinlogEvent, e *replication.RowsEvent) []ChangeEvent {
	tsUnixMs := int64(ev.Header.Timestamp) * 1000
	serverID := strconv.FormatUint(uint64(ev.Header.ServerID), 10)
	events := make([]ChangeEvent, 0)

	switch ev.Header.EventType {
	case replication.WRITE_ROWS_EVENTv1, replication.WRITE_ROWS_EVENTv2:
		events = append(events, s.emitRows(e, e.Rows, nil, OpInsert, tsUnixMs, serverID)...)
	case replication.DELETE_ROWS_EVENTv1, replication.DELETE_ROWS_EVENTv2:
		events = append(events, s.emitRows(e, e.Rows, nil, OpDelete, tsUnixMs, serverID)...)
	case replication.UPDATE_ROWS_EVENTv1, replication.UPDATE_ROWS_EVENTv2:
		// UPDATE row images come in pairs: Rows[i] = [before, after].
		for _, pair := range e.Rows {
			if len(pair) != 2 {
				continue
			}
			before, okB := pair[0].([]interface{})
			after, okA := pair[1].([]interface{})
			if !okB || !okA {
				continue
			}
			events = append(events, s.emitRows(e, [][]interface{}{after}, [][]interface{}{before}, OpUpdate, tsUnixMs, serverID)...)
		}
	}
	return events
}

// emitRows translates row images into uncommitted ChangeEvents (positional
// array JSON, no column names — no schema cache, the C1 boundary; returned
// after whitelist filtering).
func (s *MySQLSource) emitRows(tbl *replication.RowsEvent, afters, befores [][]interface{}, op Op, tsUnixMs int64, serverID string) []ChangeEvent {
	db, table := string(tbl.Table.Schema), string(tbl.Table.Table)
	probe := ChangeEvent{Database: db, Table: table}
	if !probe.MatchesTable(s.cfg.Tables) {
		return nil
	}
	events := make([]ChangeEvent, 0, len(afters))
	for i, after := range afters {
		ce := ChangeEvent{
			SourceType: "mysql",
			Database:   db,
			Table:      table,
			Op:         op,
			AfterJSON:  mustRowJSON(after),
			TsUnixMs:   tsUnixMs,
			ServerID:   serverID,
			// Account: MySQL binlog ROW events do not carry the session account
			// (contrary to design §3.3's optimistic assumption; the doc boundary
			// has been added) — the lineage gate cannot get a native value on the
			// MySQL side either, so C1 always leaves it empty and C2 wiring must
			// treat it as a degraded state.
		}
		if i < len(befores) {
			ce.BeforeJSON = mustRowJSON(befores[i])
		}
		events = append(events, ce)
	}
	return events
}

func mustRowJSON(row []interface{}) json.RawMessage {
	data, err := json.Marshal(row)
	if err != nil {
		// Row-image values all come from go-mysql decoding
		// (int/string/[]byte/time/decimal), so this is unreachable; in the
		// unlikely failure case serialize an error placeholder rather than let
		// one poisoned row block the whole stream.
		return json.RawMessage(fmt.Sprintf(`{"rowJsonError":%q}`, err.Error()))
	}
	return data
}
