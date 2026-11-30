// Coverage target (group J): the rows.Scan failure branch of db.go Read
// (166.44,168.4).
//
// database/sql allocates lastcols inside Rows.Next using the driver's
// Columns() value "at that moment", while the caller (Read) built its Scan
// targets from the result of the first Columns() call. A custom driver that
// makes the two Columns() calls return different column counts triggers
// "sql: expected N destination arguments in Scan, not M" deterministically.
package configsource

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// staticRowsV10 is a minimal driver.Rows implementation with a fixed column count.
type staticRowsV10 struct {
	cols []string
	rows [][]driver.Value
	pos  int
}

func (r *staticRowsV10) Columns() []string { return r.cols }
func (r *staticRowsV10) Close() error      { return nil }
func (r *staticRowsV10) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// scanMismatchRowsV10 reports 2 columns on the first Columns() call (the one
// Read uses to build its Scan targets) and 1 column on the second query
// inside Next → lastcols length mismatches the Scan targets.
type scanMismatchRowsV10 struct {
	columnCalls int
	rowsServed  int
}

func (r *scanMismatchRowsV10) Columns() []string {
	r.columnCalls++
	if r.columnCalls <= 1 {
		return []string{"id", "name"}
	}
	return []string{"id"}
}

func (r *scanMismatchRowsV10) Close() error { return nil }
func (r *scanMismatchRowsV10) Next(dest []driver.Value) error {
	if r.rowsServed >= 1 {
		return io.EOF
	}
	r.rowsServed++
	if len(dest) == 0 {
		return errors.New("no destination slots")
	}
	dest[0] = int64(1)
	return nil
}

// fakeDriverConnV10 supports only QueryContext: it intercepts the raw SQL and
// returns preloaded rows.
type fakeDriverConnV10 struct {
	query func(query string) (driver.Rows, error)
}

func (c *fakeDriverConnV10) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepare not supported")
}
func (c *fakeDriverConnV10) Close() error              { return nil }
func (c *fakeDriverConnV10) Begin() (driver.Tx, error) { return nil, errors.New("begin not supported") }
func (c *fakeDriverConnV10) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	return c.query(query)
}

type fakeRowsDriverV10 struct {
	query func(string) (driver.Rows, error)
}

func (d fakeRowsDriverV10) Open(string) (driver.Conn, error) {
	return nil, errors.New("open must go through connector")
}

type fakeRowsConnectorV10 struct {
	query func(string) (driver.Rows, error)
}

func (c fakeRowsConnectorV10) Connect(context.Context) (driver.Conn, error) {
	return &fakeDriverConnV10{query: c.query}, nil
}
func (c fakeRowsConnectorV10) Driver() driver.Driver { return fakeRowsDriverV10(c) }

// newFakeDriverDBSourceV10 opens the gorm connection with a fake driver
// (bypassing real MySQL), semantically identical to production: SHOW TABLES
// and SELECT are both answered by the query callback.
func newFakeDriverDBSourceV10(t *testing.T, query func(string) (driver.Rows, error)) *dbSource {
	t.Helper()
	sqlDB := sql.OpenDB(fakeRowsConnectorV10{query: query})
	t.Cleanup(func() { _ = sqlDB.Close() })
	gdb, err := gorm.Open(gormmysql.New(gormmysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{})
	require.NoError(t, err)
	return &dbSource{db: gdb}
}

func TestDBSourceReadScanErrorV10(t *testing.T) {
	selectRows := &scanMismatchRowsV10{}
	s := newFakeDriverDBSourceV10(t, func(query string) (driver.Rows, error) {
		if strings.Contains(query, "SHOW TABLES") {
			return &staticRowsV10{
				cols: []string{"Tables_in_db"},
				rows: [][]driver.Value{{"t1"}},
			}, nil
		}
		return selectRows, nil
	})

	_, err := s.Read(context.Background(), "t1.csv")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "destination arguments in Scan")
}

// Control group: with the same fake driver and a constant column count, Read
// produces CSV normally (ensuring the failure above really comes from the Scan
// target mismatch, not from driver wiring).
func TestDBSourceReadWithFakeDriverOKV10(t *testing.T) {
	s := newFakeDriverDBSourceV10(t, func(query string) (driver.Rows, error) {
		if strings.Contains(query, "SHOW TABLES") {
			return &staticRowsV10{
				cols: []string{"Tables_in_db"},
				rows: [][]driver.Value{{"game_activity"}},
			}, nil
		}
		return &staticRowsV10{
			cols: []string{"id", "name"},
			rows: [][]driver.Value{{int64(1), "Alice"}},
		}, nil
	})

	out, err := s.Read(context.Background(), "game_activity.csv")
	require.NoError(t, err)
	assert.Equal(t, "id,name\n1,Alice\n", string(out))
}
