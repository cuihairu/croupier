package model

// #21 coverage sweep supplementary tests - bug.go error-path branch coverage and registration.
//
// Branch handling:
// 1. LinkBugTicket line 342: First(&existing) returns a non-NotFound error -
//    reached by omitting the bug_ticket_links table (TestBugModel_LinkBugTicket_ExistingQueryError).
// 2. ListTicketsByBug line 374: Scan(&rows) error - R50 reversal closed out (reached by omitting
//    the bug_ticket_links table, same technique as item 1; see
//    bug_list_scan_error_r50_test.go - the original "sqlite cannot simulate" registration does not hold).
// 3. ListBugsByTicket line 401: Scan(&rows) error - same R50 reversal closure.
//
// Construction: use an independent DSN on a shared in-memory DB and manually create schema corruption/connection failure.
// Since a sqlite in-memory DB cannot truly simulate connection-level errors, DDL-level errors such as
// "table does not exist/column does not exist" are used to reach the error branches of Scan/First.
//
// 2026-09-28 fix: the first version of two sanity check cases omitted the bug_ticket_links table,
// contradicting their own assertion that "no error under a normal schema"; a fresh run would always fail (masked by
// test caching and landed broken); newBugErrNormalDB was split out to build the complete schema.

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openBugErrDB(t *testing.T, migrate ...any) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:bug_err_"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(migrate...))
	return db
}

// newBugErrTestDB deliberately builds only the Bug/Ticket tables and not bug_ticket_links,
// for use by LinkBugTicket's non-NotFound error branch of First.
func newBugErrTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	return openBugErrDB(t, &Bug{}, &Ticket{})
}

// newBugErrNormalDB builds the complete schema (including bug_ticket_links) for the normal-path
// sanity check - without this table the List*By* JOINs report no such table,
// so "no error under a normal structure" cannot be tested (the initial version omitted this table; a fresh run always failed; fixed 2026-09-28).
func newBugErrNormalDB(t *testing.T) *gorm.DB {
	t.Helper()
	return openBugErrDB(t, &Bug{}, &Ticket{}, &BugTicketLink{})
}

// LinkBugTicket: First(&existing) takes the non-NotFound error path (table missing/column wrong).
func TestBugModel_LinkBugTicket_ExistingQueryError(t *testing.T) {
	db := newBugErrTestDB(t)
	ctx := context.Background()
	m := NewBugModel(db)

	bug := Bug{Title: "err-link-bug", Status: BugStatusTriage}
	require.NoError(t, db.Create(&bug).Error)
	ticket := Ticket{Title: "err-link-ticket", Status: dbenum.TicketStatusOpen, Priority: "high"}
	require.NoError(t, db.Create(&ticket).Error)

	// bug_ticket_links table missing → First(&existing) returns an SQL error (not NotFound)
	err := m.LinkBugTicket(ctx, bug.ID, ticket.ID, "alice")
	require.Error(t, err, "缺关联表应报错，而非静默成功或 NotFound")
	assert.NotContains(t, err.Error(), "record not found", "应为 DDL 级错误，非 NotFound")
}

// ListTicketsByBug: normal-schema sanity (error branch closure in the new R50 file).
func TestBugModel_ListTicketsByBug_NormalShapeSanity(t *testing.T) {
	db := newBugErrNormalDB(t)
	ctx := context.Background()
	m := NewBugModel(db)

	bug := Bug{Title: "err-list-bug", Status: BugStatusTriage}
	require.NoError(t, db.Create(&bug).Error)

	// Normal-path sanity check
	_, err := m.ListTicketsByBug(ctx, bug.ID)
	require.NoError(t, err, "正常表结构下不应报错")

	// Normal-schema sanity; the error branch (missing-table DDL fault) is closed out in the R50 reversal,
	// see bug_list_scan_error_r50_test.go.
}

// ListBugsByTicket: normal-schema sanity (error branch closure in the new R50 file).
func TestBugModel_ListBugsByTicket_NormalShapeSanity(t *testing.T) {
	db := newBugErrNormalDB(t)
	ctx := context.Background()
	m := NewBugModel(db)

	ticket := Ticket{Title: "err-list-ticket", Status: dbenum.TicketStatusOpen, Priority: "high"}
	require.NoError(t, db.Create(&ticket).Error)

	_, err := m.ListBugsByTicket(ctx, ticket.ID)
	require.NoError(t, err, "正常表结构下不应报错")
}
