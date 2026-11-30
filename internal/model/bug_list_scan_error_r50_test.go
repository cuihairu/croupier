package model

// Coverage sweep R50 reversal: items 2/3 of the header comment in bug_error_paths_test.go had
// registered the Scan error branches of ListTicketsByBug :374 / ListBugsByTicket :401 as
// defensively unreachable ("sqlite cannot simulate connection/column-level errors") -- but that
// file's own LinkBugTicket case (missing bug_ticket_links table reaching a non-NotFound First error)
// proved DDL-level failures also take the error branch: both methods' JOINs reference
// bug_ticket_links, so with the table missing Scan reports no such table. This file closes out
// both wings using the same newBugErrTestDB shape (exactly what dirty or half-migrated databases look like).
import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBugModel_ListTicketsByBug_ScanError(t *testing.T) {
	db := newBugErrTestDB(t) // Bug+Ticket tables created, bug_ticket_links missing
	ctx := context.Background()
	m := NewBugModel(db)

	bug := Bug{Title: "scan-err-bug", Status: BugStatusTriage}
	require.NoError(t, db.Create(&bug).Error)

	items, err := m.ListTicketsByBug(ctx, bug.ID)
	require.Error(t, err, "JOIN 缺表应走 Scan 错误分支（bug_error_paths_test 登记翻案）")
	assert.Contains(t, err.Error(), "bug_ticket_links")
	assert.Nil(t, items)
}

func TestBugModel_ListBugsByTicket_ScanError(t *testing.T) {
	db := newBugErrTestDB(t) // Bug+Ticket tables created, bug_ticket_links missing
	ctx := context.Background()
	m := NewBugModel(db)

	ticket := Ticket{Title: "scan-err-ticket", Status: dbenum.TicketStatusOpen, Priority: "high"}
	require.NoError(t, db.Create(&ticket).Error)

	bugs, err := m.ListBugsByTicket(ctx, ticket.ID)
	require.Error(t, err, "JOIN 缺表应走 Scan 错误分支（bug_error_paths_test 登记翻案）")
	assert.Contains(t, err.Error(), "bug_ticket_links")
	assert.Nil(t, bugs)
}
