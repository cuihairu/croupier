package mysql

// Extra applier/auditor tests (sqlmock unit-test scope): Open with a bad DSN and unreachable
// ping, EnsureSchema guards and both DDL error arms, all ValidateTransaction arms (before image,
// target table, column existence, key checks), ApplyTransaction reservation arms (BeginTx
// failure, reservation write failure, replay read failure, content conflict, replay hit with
// direct commit), real SQL shapes for the three row operations and commit failure handling,
// rawValue numeric/container/bad-JSON dispatch, and the Auditor execution failure arm.
//
// Honest skips: applyEvent's default fallback arm, update/delete's duplicate eventKey guard arm
// and update's keyValues error arm (the same bytes are already decoded by ValidateTransaction /
// rowColumns with deterministic rawValue results, so the duplicate guard is unreachable via
// public entry points); hashEvents' json.Marshal error arm (all ChangeEvent fields are
// serializable) and the "bad syntax" applyEvent decode arm (hashEvents' jsontext validation
// rejects the same closed syntax set first - the in-transaction decode failure arm is reached
// with 1e999, which is syntactically valid but numerically out of range); Auditor Append's
// json.Marshal error arm (EventIDs/TableNames are []string, always encodable); Open's
// EnsureSchema success arm needs a real DB (covered by integration-tagged tests, excluded from
// unit coverage); the result==nil arm (207) cannot be injected with sqlmock (WillReturnResult(nil)
// is treated as "unset" so Exec errors directly instead of returning (nil, nil)), honest skip kept.
// The RowsAffected error arm (211) is tested directly via NewErrorResult in
// TestApplyTransactionReserveResultArms.

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/pkg/cdc"
	"github.com/cuihairu/croupier/pkg/cdc/recovery"
)

// colsExistArgs returns n wildcard placeholders (column args vary by event image; only count matters).
func colsExistArgs(n int) []driver.Value {
	args := make([]driver.Value, 3+n)
	for i := range args {
		args[i] = anyArg{}
	}
	return args
}

// expectColsExist sets up a column-existence query (default pass: found=n).
func expectColsExist(mock sqlmock.Sqlmock, found, n int) {
	rows := sqlmock.NewRows([]string{"c"}).AddRow(found)
	mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM information_schema.columns").
		WithArgs(colsExistArgs(n)...).WillReturnRows(rows)
}

func validInsert(id string) cdc.ChangeEvent {
	return cdc.ChangeEvent{
		ID: id, SourceID: "source", SourceType: "mysql", Database: "app", Table: "rows",
		Operation: cdc.OpInsert, ColumnsMapped: true,
		After: map[string]json.RawMessage{"id": []byte(`1`), "name": []byte(`"x"`)},
	}
}

func TestOpenBadDSNAndUnreachable(t *testing.T) {
	const env = "CROUPIER_MYSQL_RECOVERY_DSN_EXTRA_TEST"

	t.Setenv(env, "no-slash-dsn") // driver DSN parse failure
	_, err := Open(context.Background(), env)
	require.ErrorContains(t, err, "mysql recovery: open:")

	t.Setenv(env, "root@tcp(127.0.0.1:1)/app?timeout=300ms&readTimeout=300ms&writeTimeout=300ms")
	_, err = Open(context.Background(), env)
	require.ErrorContains(t, err, "mysql recovery: ping")
}

func TestEnsureSchemaGuards(t *testing.T) {
	ctx := context.Background()
	require.ErrorContains(t, EnsureSchema(ctx, nil), "db is required")
	_, err := NewApplier(ctx, nil)
	require.ErrorContains(t, err, "db is required")

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectExec("CREATE DATABASE").WillReturnError(errors.New("net down"))
	require.ErrorContains(t, EnsureSchema(ctx, db), "ensure ledger database")

	db2, mock2, _ := sqlmock.New()
	defer db2.Close()
	mock2.ExpectExec("CREATE DATABASE").WillReturnResult(sqlmock.NewResult(0, 0))
	mock2.ExpectExec("CREATE TABLE").WillReturnError(errors.New("locked"))
	require.ErrorContains(t, EnsureSchema(ctx, db2), "ensure ledger:")

	db3, mock3, _ := sqlmock.New()
	defer db3.Close()
	mock3.ExpectExec("CREATE DATABASE").WillReturnResult(sqlmock.NewResult(0, 0))
	mock3.ExpectExec("CREATE TABLE").WillReturnResult(sqlmock.NewResult(0, 0))
	ap, err := NewApplier(ctx, db3)
	require.NoError(t, err)
	mock3.ExpectClose()
	require.NoError(t, ap.Close())
	require.NoError(t, mock3.ExpectationsWereMet())
}

func TestCloseNilReceiverAndEmpty(t *testing.T) {
	require.NoError(t, (*Applier)(nil).Close())
	require.NoError(t, (&Applier{}).Close())
}

func TestCapabilitiesReportsGuarantees(t *testing.T) {
	caps, err := (&Applier{}).Capabilities(context.Background())
	require.NoError(t, err)
	require.True(t, caps.AtomicTransactions)
	require.True(t, caps.IdempotentTransactions)
	require.Equal(t,
		[]cdc.Operation{cdc.OpInsert, cdc.OpUpdate, cdc.OpDelete},
		caps.SupportedOperations)
}

func TestValidateTransactionCoversImageTargetAndKeyArms(t *testing.T) {
	ctx := context.Background()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	applier := &Applier{db: db}

	// empty transaction
	require.ErrorContains(t,
		applier.ValidateTransaction(ctx, recovery.Plan{}, nil), "empty transaction")

	// operation outside the closed set
	unsupported := validInsert("e-unsupported")
	unsupported.Operation = cdc.Operation("truncate")
	require.ErrorContains(t,
		applier.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{unsupported}),
		"unsupported operation")

	// delete without before image
	del := validInsert("e-del")
	del.Operation = cdc.OpDelete
	del.After = nil
	require.ErrorContains(t,
		applier.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{del}),
		"has no before image")

	// no target schema/table
	orphan := validInsert("e-orphan")
	orphan.Database = ""
	require.ErrorContains(t,
		applier.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{orphan}),
		"no target schema and table")

	// empty image -> no recoverable columns (short-circuits before query)
	noCols := validInsert("e-nocols")
	noCols.After = map[string]json.RawMessage{}
	require.ErrorContains(t,
		applier.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{noCols}),
		"has no recoverable columns")

	// column-existence query failure
	catalogErr := validInsert("e-dberr")
	mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM information_schema.columns").
		WithArgs(colsExistArgs(2)...).WillReturnError(errors.New("catalog down"))
	require.ErrorContains(t,
		applier.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{catalogErr}),
		"inspect table")

	// some columns missing
	expectColsExist(mock, 1, 2)
	missing := validInsert("e-missing")
	require.ErrorContains(t,
		applier.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{missing}),
		"do not all exist")

	// update without key (column check passed)
	expectColsExist(mock, 2, 2)
	upd := validInsert("e-upd")
	upd.Operation = cdc.OpUpdate
	require.ErrorContains(t,
		applier.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{upd}),
		"has no key columns")

	// key column not in image
	expectColsExist(mock, 2, 2)
	updKey := upd
	updKey.Key = []string{"id", "missing_col"}
	require.ErrorContains(t,
		applier.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{updKey}),
		"key column")

	// all pass: insert (column check + insert needs no key)
	expectColsExist(mock, 2, 2)
	require.NoError(t,
		applier.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{validInsert("e-ok")}))

	// all pass: delete with key and before image (before-image column check)
	expectColsExist(mock, 1, 1)
	okDel := del
	okDel.Before = map[string]json.RawMessage{"id": []byte(`7`)}
	okDel.Key = []string{"id"}
	require.NoError(t,
		applier.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{okDel}))

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestApplyTransactionReserveArms(t *testing.T) {
	ctx := context.Background()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	a := &Applier{db: db}

	// input guards
	good := []cdc.ChangeEvent{validInsert("e-ok")}
	require.ErrorContains(t, a.ApplyTransaction(ctx, "", "tx", good), "are required")
	require.ErrorContains(t, a.ApplyTransaction(ctx, "req", "", good), "are required")

	// validation failure propagated
	bad := validInsert("e-bad")
	bad.ColumnsMapped = false
	require.ErrorContains(t, a.ApplyTransaction(ctx, "req", "tx", []cdc.ChangeEvent{bad}),
		"columns are not mapped")

	hash, err := hashEvents(good)
	require.NoError(t, err)

	// BeginTx failure
	expectColsExist(mock, 2, 2)
	mock.ExpectBegin().WillReturnError(errors.New("pool broken"))
	require.ErrorContains(t, a.ApplyTransaction(ctx, "req", "tx", good), "begin")

	// reservation write failure
	expectColsExist(mock, 2, 2)
	mock.ExpectBegin()
	mock.ExpectExec("INSERT IGNORE").WillReturnError(errors.New("write denied"))
	require.ErrorContains(t, a.ApplyTransaction(ctx, "req", "tx", good), "reserve transaction")

	// replay read failure
	expectColsExist(mock, 2, 2)
	mock.ExpectBegin()
	mock.ExpectExec("INSERT IGNORE").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT event_count, event_hash").WillReturnError(errors.New("read fail"))
	require.ErrorContains(t, a.ApplyTransaction(ctx, "req", "tx", good), "read applied transaction")

	// replay content conflict (count mismatch)
	expectColsExist(mock, 2, 2)
	mock.ExpectBegin()
	mock.ExpectExec("INSERT IGNORE").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT event_count, event_hash").
		WillReturnRows(sqlmock.NewRows([]string{"event_count", "event_hash"}).AddRow(int64(9), hash))
	require.ErrorContains(t, a.ApplyTransaction(ctx, "req", "tx", good),
		"already applied with different content")

	// replay content conflict (hash mismatch)
	expectColsExist(mock, 2, 2)
	mock.ExpectBegin()
	mock.ExpectExec("INSERT IGNORE").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT event_count, event_hash").
		WillReturnRows(sqlmock.NewRows([]string{"event_count", "event_hash"}).
			AddRow(int64(1), []byte("different")))
	require.ErrorContains(t, a.ApplyTransaction(ctx, "req", "tx", good),
		"already applied with different content")

	// replay hit -> idempotent direct commit
	expectColsExist(mock, 2, 2)
	mock.ExpectBegin()
	mock.ExpectExec("INSERT IGNORE").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT event_count, event_hash").
		WillReturnRows(sqlmock.NewRows([]string{"event_count", "event_hash"}).AddRow(int64(1), hash))
	mock.ExpectCommit()
	require.NoError(t, a.ApplyTransaction(ctx, "req", "tx", good))

	require.NoError(t, mock.ExpectationsWereMet())
}

// RowsAffected error arm (211): sqlmock's NewErrorResult makes result non-nil but
// RowsAffected always fails, testable via direct injection. The result==nil arm (207) cannot
// be injected with sqlmock - WillReturnResult(nil) is treated as "unset" so Exec errors directly
// instead of returning (nil, nil); this arm stays honestly skipped.
func TestApplyTransactionReserveResultArms(t *testing.T) {
	ctx := context.Background()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	a := &Applier{db: db}
	good := []cdc.ChangeEvent{validInsert("e-ok")}

	// reservation succeeded but RowsAffected read failed -> driver error propagated
	expectColsExist(mock, 2, 2)
	mock.ExpectBegin()
	mock.ExpectExec("INSERT IGNORE").
		WillReturnResult(sqlmock.NewErrorResult(errors.New("rows broken")))
	require.ErrorContains(t, a.ApplyTransaction(ctx, "req", "tx", good),
		"read reserve result")

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestApplyTransactionAppliesRowOperations(t *testing.T) {
	ctx := context.Background()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	a := &Applier{db: db}

	events := []cdc.ChangeEvent{
		{
			ID: "ins", SourceID: "s", SourceType: "mysql", Database: "app", Table: "rows",
			Operation: cdc.OpInsert, ColumnsMapped: true, Key: []string{"id"},
			After: map[string]json.RawMessage{"name": []byte(`"n"`), "id": []byte(`1`)},
		},
		{
			ID: "upd", SourceID: "s", SourceType: "mysql", Database: "app", Table: "rows",
			Operation: cdc.OpUpdate, ColumnsMapped: true, Key: []string{"id"},
			After: map[string]json.RawMessage{
				"id": []byte(`1`), "name": []byte(`"n2"`), "meta": []byte(`{"hp":3}`),
			},
		},
		{
			ID: "del", SourceID: "s", SourceType: "mysql", Database: "app", Table: "rows",
			Operation: cdc.OpDelete, ColumnsMapped: true, Key: []string{"id"},
			Before: map[string]json.RawMessage{"id": []byte(`2`)},
		},
	}

	// column-existence check once per event in order
	expectColsExist(mock, 2, 2)
	expectColsExist(mock, 3, 3)
	expectColsExist(mock, 1, 1)

	mock.ExpectBegin()
	mock.ExpectExec("INSERT IGNORE INTO .croupier_recovery...applied_transactions").
		WithArgs("req", "tx", int64(3), anyArg{}).
		WillReturnResult(sqlmock.NewResult(1, 1))
	// insert: columns sorted to [id, name]
	mock.ExpectExec("INSERT INTO `app`.`rows`").
		WithArgs(int64(1), "n").
		WillReturnResult(sqlmock.NewResult(0, 1))
	// update: columns sorted to [id, meta, name], followed by key values
	mock.ExpectExec("UPDATE `app`.`rows` SET").
		WithArgs(int64(1), `{"hp":3}`, "n2", int64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	// delete: by key
	mock.ExpectExec("DELETE FROM `app`.`rows`").
		WithArgs(int64(2)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	require.NoError(t, a.ApplyTransaction(ctx, "req", "tx", events))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestApplyTransactionCommitFailure(t *testing.T) {
	ctx := context.Background()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	a := &Applier{db: db}

	expectColsExist(mock, 2, 2)
	mock.ExpectBegin()
	mock.ExpectExec("INSERT IGNORE INTO .croupier_recovery...applied_transactions").
		WithArgs("req", "tx", int64(1), anyArg{}).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec("INSERT INTO `app`.`rows`").
		WithArgs(int64(1), "x").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit().WillReturnError(errors.New("commit lost"))
	require.ErrorContains(t, a.ApplyTransaction(ctx, "req", "tx", []cdc.ChangeEvent{validInsert("e")}),
		"commit")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRawValueDispatch(t *testing.T) {
	v, err := rawValue(nil)
	require.NoError(t, err)
	require.Nil(t, v)

	_, err = rawValue(json.RawMessage("{bad"))
	require.ErrorContains(t, err, "decode row value")

	// integer preferred, float fallback
	v, err = rawValue(json.RawMessage(`5`))
	require.NoError(t, err)
	require.Equal(t, int64(5), v)
	v, err = rawValue(json.RawMessage(`1.5`))
	require.NoError(t, err)
	require.Equal(t, 1.5, v)

	// numeric out of range (both Int64 and Float64 fail)
	_, err = rawValue(json.RawMessage(`1e999`))
	require.ErrorContains(t, err, "decode numeric")

	// containers passed through as raw strings
	v, err = rawValue(json.RawMessage(`{"a":1}`))
	require.NoError(t, err)
	require.Equal(t, `{"a":1}`, v)
	v, err = rawValue(json.RawMessage(`[1,2]`))
	require.NoError(t, err)
	require.Equal(t, `[1,2]`, v)

	// default branch: string / bool / JSON null
	v, err = rawValue(json.RawMessage(`"txt"`))
	require.NoError(t, err)
	require.Equal(t, "txt", v)
	v, err = rawValue(json.RawMessage(`true`))
	require.NoError(t, err)
	require.Equal(t, true, v)
	v, err = rawValue(json.RawMessage(`null`))
	require.NoError(t, err)
	require.Nil(t, v)
}

func TestAuditorAppendExecFailure(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	a := &Auditor{db: db}
	record := recovery.AuditRecord{
		RequestID: "req-9", Principal: "op", SourceID: "src", TargetID: "tgt",
		SnapshotID: "snap", Stage: "transaction_applied", Mode: recovery.ModeApply,
		Sequence: 1, EventIDs: []string{"e1"}, TableNames: []string{"app.rows"},
		At: time.Unix(1730000000, 0),
	}
	mock.ExpectExec("INSERT INTO .croupier_recovery...audit_records").
		WillReturnError(errors.New("audit down"))
	require.ErrorContains(t, a.Append(context.Background(), record), "append")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestNewApplierPropagatesSchemaFailure(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectExec("CREATE DATABASE").WillReturnError(errors.New("denied"))
	_, err = NewApplier(context.Background(), db)
	require.ErrorContains(t, err, "ensure ledger database")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestNewAuditorSchemaArms(t *testing.T) {
	ctx := context.Background()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectExec("CREATE DATABASE").WillReturnError(errors.New("denied"))
	_, err = NewAuditor(ctx, db)
	require.ErrorContains(t, err, "ensure schema database")

	db2, mock2, _ := sqlmock.New()
	defer db2.Close()
	mock2.ExpectExec("CREATE DATABASE").WillReturnResult(sqlmock.NewResult(0, 0))
	mock2.ExpectExec("CREATE TABLE").WillReturnError(errors.New("locked"))
	_, err = NewAuditor(ctx, db2)
	require.ErrorContains(t, err, "ensure schema:")

	db3, mock3, _ := sqlmock.New()
	defer db3.Close()
	mock3.ExpectExec("CREATE DATABASE").WillReturnResult(sqlmock.NewResult(0, 0))
	mock3.ExpectExec("CREATE TABLE").WillReturnResult(sqlmock.NewResult(0, 0))
	auditor, err := NewAuditor(ctx, db3)
	require.NoError(t, err)
	require.NotNil(t, auditor)
	mock3.ExpectClose()
	require.NoError(t, db3.Close())
	require.NoError(t, mock3.ExpectationsWereMet())
}

// Row-operation failure propagation via ApplyTransaction: invalid-syntax JSON is rejected
// early by hashEvents' encoding check (rawValue and jsontext validate the same closed syntax
// set), so the only value that passes is syntactically valid but numerically out of range -
// rawValue's Float64 range error fires inside the transaction -> full rollback.
func TestApplyTransactionRowApplyFailuresRollBack(t *testing.T) {
	ctx := context.Background()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	a := &Applier{db: db}

	const overflow = `1e999` // valid syntax, out of range for both Int64/Float64

	// insert after-image out-of-range value -> fails before write
	badInsert := validInsert("e-badv")
	badInsert.After["name"] = json.RawMessage(overflow)
	// update after-image out-of-range value -> SET value decode failure
	badUpdImg := cdc.ChangeEvent{
		ID: "e-badupd", SourceID: "s", SourceType: "mysql", Database: "app", Table: "rows",
		Operation: cdc.OpUpdate, ColumnsMapped: true, Key: []string{"id"},
		After: map[string]json.RawMessage{"id": []byte(`1`), "name": json.RawMessage(overflow)},
	}
	// update key column out-of-range value -> WHERE value decode failure
	badUpdKey := cdc.ChangeEvent{
		ID: "e-badkey", SourceID: "s", SourceType: "mysql", Database: "app", Table: "rows",
		Operation: cdc.OpUpdate, ColumnsMapped: true, Key: []string{"id"},
		After: map[string]json.RawMessage{"id": json.RawMessage(overflow), "name": []byte(`"n"`)},
	}
	// delete before-image key out-of-range value -> WHERE value decode failure
	badDel := cdc.ChangeEvent{
		ID: "e-baddel", SourceID: "s", SourceType: "mysql", Database: "app", Table: "rows",
		Operation: cdc.OpDelete, ColumnsMapped: true, Key: []string{"id"},
		Before: map[string]json.RawMessage{"id": json.RawMessage(overflow)},
	}

	cases := []struct {
		events []cdc.ChangeEvent
		cols   int
	}{
		{[]cdc.ChangeEvent{badInsert}, 2},
		{[]cdc.ChangeEvent{badUpdImg}, 2},
		{[]cdc.ChangeEvent{badUpdKey}, 2},
		{[]cdc.ChangeEvent{badDel}, 1},
	}
	for i, tc := range cases {
		expectColsExist(mock, tc.cols, tc.cols)
		mock.ExpectBegin()
		mock.ExpectExec("INSERT IGNORE INTO .croupier_recovery...applied_transactions").
			WithArgs("req", fmt.Sprintf("tx-%d", i), int64(1), anyArg{}).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectRollback()
		err := a.ApplyTransaction(ctx, "req", fmt.Sprintf("tx-%d", i), tc.events)
		require.ErrorContains(t, err, "decode numeric", "case %d", i)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}

// Direct tests for key and row-image helper guards (the same guards inside applyEvent are
// shadowed by ValidateTransaction via public entry points, so direct testing is required).
func TestEventKeyAndImageHelpers(t *testing.T) {
	base := cdc.ChangeEvent{ID: "e", Operation: cdc.OpUpdate}

	_, err := eventKey(base)
	require.ErrorContains(t, err, "has no key columns")

	noCol := base
	noCol.Key = []string{"id"}
	noCol.After = map[string]json.RawMessage{"name": []byte(`"x"`)}
	_, err = eventKey(noCol)
	require.ErrorContains(t, err, "key column")

	delNoImg := base
	delNoImg.Operation = cdc.OpDelete
	delNoImg.Key = []string{"id"}
	_, err = eventKey(delNoImg)
	require.ErrorContains(t, err, "key column")

	_, err = keyValues(map[string]json.RawMessage{"id": []byte("{bad")}, []string{"id"})
	require.ErrorContains(t, err, "decode row value")

	_, _, err = rowColumns(map[string]json.RawMessage{"id": []byte("[oops")})
	require.ErrorContains(t, err, "decode row value")
}
