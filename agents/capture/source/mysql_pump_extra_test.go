package source

// Additional tests for mysql_pump.go: transaction ID capture for MariaDB GTID
// events, the QueryEvent DDL commit boundary (GSet advance + staged flush),
// rowEvents v1/v2 translation of all event types (write/delete, paired update
// row images, and malformed-pair skipping), mustRowJSON's non-serializable
// placeholder fallback, and GetEvent failure converging silently under a
// deliberate shutdown.
//
// Honest skips: none (binlog event payloads can be constructed in memory).

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-mysql-org/go-mysql/mysql"
	"github.com/go-mysql-org/go-mysql/replication"
	"github.com/stretchr/testify/require"
)

func TestPumpCapturesMariadbGTID(t *testing.T) {
	gset, err := mysql.ParseGTIDSet("mariadb", "1-2-3")
	require.NoError(t, err)

	stream := &scriptedEventStream{events: []*replication.BinlogEvent{
		binlogEvent(replication.MARIADB_GTID_EVENT, &replication.MariadbGTIDEvent{
			GTID: mysql.MariadbGTID{DomainID: 1, ServerID: 2, SequenceNumber: 3},
		}),
		binlogEvent(replication.WRITE_ROWS_EVENTv1, rowsEvent([][]interface{}{{"a"}})),
		binlogEvent(replication.XID_EVENT, &replication.XIDEvent{GSet: gset}),
	}}
	s := newTestSource(nil)
	out := make(chan ChangeEvent, 4)
	go s.pump(context.Background(), stream, out)

	var events []ChangeEvent
	for event := range out {
		events = append(events, event)
	}
	require.Len(t, events, 1)
	require.Equal(t, "1-2-3", events[0].TxID, "mariadb GTID becomes the tx id")
	require.Equal(t, "1-2-3", events[0].GTID)
}

func TestPumpQueryEventCommitsPendingRows(t *testing.T) {
	// DDL query boundary: GSet advance + staged row event flush (the commit
	// path other than XID)
	gset, err := mysql.ParseGTIDSet("mysql", "3e11fa47-71ca-11e1-9e33-c80aa9429562:1-7")
	require.NoError(t, err)

	stream := &scriptedEventStream{events: []*replication.BinlogEvent{
		binlogEvent(replication.WRITE_ROWS_EVENTv2, rowsEvent([][]interface{}{{"row-a"}})),
		binlogEvent(replication.QUERY_EVENT, &replication.QueryEvent{
			Query: []byte("CREATE TABLE game.items2 (id int)"), GSet: gset,
		}),
	}}
	s := newTestSource(nil)
	out := make(chan ChangeEvent, 4)
	go s.pump(context.Background(), stream, out)

	var events []ChangeEvent
	for event := range out {
		events = append(events, event)
	}
	require.Len(t, events, 1)
	require.Equal(t, gset.String(), events[0].GTID, "query boundary advances the bookmark")
	require.True(t, events[0].TxEnd)
}

func TestRowEventsTranslatesAllEventTypes(t *testing.T) {
	s := newTestSource(nil)
	rows := [][]interface{}{{int64(1), "x"}}

	write := func(v replication.EventType) []ChangeEvent {
		e := rowsEvent(rows)
		return s.rowEvents(binlogEvent(v, e), e)
	}
	for _, v := range []replication.EventType{
		replication.WRITE_ROWS_EVENTv1, replication.WRITE_ROWS_EVENTv2,
	} {
		evs := write(v)
		require.Len(t, evs, 1, "write v%d must emit insert", v)
		require.Equal(t, OpInsert, evs[0].Op)
	}
	for _, v := range []replication.EventType{
		replication.DELETE_ROWS_EVENTv1, replication.DELETE_ROWS_EVENTv2,
	} {
		evs := write(v)
		require.Len(t, evs, 1, "delete v%d must emit delete", v)
		require.Equal(t, OpDelete, evs[0].Op)
	}

	// paired update row images (v1/v2): pair = e.Rows[i] = [before image,
	// after image]
	for _, v := range []replication.EventType{
		replication.UPDATE_ROWS_EVENTv1, replication.UPDATE_ROWS_EVENTv2,
	} {
		pair := rowsEvent([][]interface{}{{[]interface{}{"old"}, []interface{}{"new"}}})
		evs := s.rowEvents(binlogEvent(v, pair), pair)
		require.Len(t, evs, 1, "update v%d must emit one paired update", v)
		require.Equal(t, OpUpdate, evs[0].Op)
		require.NotEmpty(t, evs[0].BeforeJSON)
		require.NotEmpty(t, evs[0].AfterJSON)
	}
}

func TestRowEventsSkipsMalformedUpdatePairs(t *testing.T) {
	s := newTestSource(nil)
	e := rowsEvent([][]interface{}{
		{"lonely"},                               // odd-length pair -> skip
		{"not-slice", 42},                        // non-row-image slice -> skip
		{[]interface{}{"o"}, []interface{}{"n"}}, // valid pair
	})
	evs := s.rowEvents(binlogEvent(replication.UPDATE_ROWS_EVENTv2, e), e)
	require.Len(t, evs, 1, "malformed pairs must be skipped, good pair kept")
	require.Equal(t, OpUpdate, evs[0].Op)

	// non-row event type -> empty translation
	require.Empty(t, s.rowEvents(
		binlogEvent(replication.ROTATE_EVENT, &replication.RotateEvent{}),
		e))
}

func TestMustRowJSONErrorPlaceholder(t *testing.T) {
	// non-serializable value -> placeholder JSON; a single toxic row must not
	// block the whole stream
	raw := mustRowJSON([]interface{}{make(chan int)})
	require.True(t, strings.HasPrefix(string(raw), `{"rowJsonError":`), "got %s", raw)
}

func TestPumpSilentOnCancelledCtxError(t *testing.T) {
	// GetEvent failure + cancelled ctx -> silent return (a deliberate shutdown
	// must not spam error logs)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stream := &blockedEventStream{ctx: ctx}
	s := newTestSource(nil)
	out := make(chan ChangeEvent, 1)
	done := make(chan struct{})
	go func() {
		s.pump(ctx, stream, out)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pump must return promptly when ctx is cancelled")
	}
}

// blockedEventStream simulates a replication stream read interrupted by
// cancellation.
type blockedEventStream struct{ ctx context.Context }

func (b *blockedEventStream) GetEvent(ctx context.Context) (*replication.BinlogEvent, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
