// Coverage targets: DB error branches of ListFAQs / CreateTicket /
// ListMyTickets (gorm callback injection of Query/Create errors).
package support

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// newPlayerFailHandler builds an isolated in-memory DB and injects a gorm
// callback error per op (op is "Query" or "Create").
func newPlayerFailHandler(t *testing.T, op string) *PlayerHandler {
	t.Helper()
	name := fmt.Sprintf("support_fail_%s", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(gsqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", name)), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrate(db))

	// The failure is scoped to the tickets table: the token gate's game-secret
	// lookup (games table) must still succeed so the test reaches the intended
	// TicketModel error branch instead of failing at authentication.
	fail := func(tx *gorm.DB) {
		if tx.Statement != nil && (tx.Statement.Table == "tickets" || tx.Statement.Table == "faqs") {
			_ = tx.AddError(errors.New("forced db failure"))
		}
	}
	cbName := "test:fail_" + op
	switch op {
	case "Query":
		require.NoError(t, db.Callback().Query().Before("gorm:query").Register(cbName, fail))
	case "Create":
		require.NoError(t, db.Callback().Create().Before("gorm:create").Register(cbName, fail))
	default:
		t.Fatalf("unsupported op %q", op)
	}
	t.Cleanup(func() {
		_ = db.Callback().Query().Remove(cbName)
		_ = db.Callback().Create().Remove(cbName)
	})
	require.NoError(t, db.Create(&model.Game{GameID: "demo", AliasName: "demo", SupportSecret: demoSupportSecret}).Error)
	return NewPlayerHandler(&svc.ServiceContext{
		FAQModel:    model.NewFAQModel(db),
		TicketModel: model.NewTicketModel(db),
		GameModel:   model.NewGameModel(db),
	})
}

func TestListFAQs_DBError(t *testing.T) {
	h := newPlayerFailHandler(t, "Query")
	c, w := playerReq(http.MethodGet, "/public/support/faqs", "")
	h.ListFAQs(c)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "internal_error") // AUD-047 opaque: original message goes to logs only
}

func TestCreateTicket_DBError(t *testing.T) {
	h := newPlayerFailHandler(t, "Create")
	token := signSupport(t, demoSupportSecret, "p-1", "demo", "prod", 1, time.Minute)
	c, w := supportReq(http.MethodPost, "/public/support/tickets",
		`{"title":"t","content":"c","playerId":"p-1"}`, token)
	h.CreateTicket(c)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "internal_error") // AUD-047 opaque: original message goes to logs only
}

func TestListMyTickets_DBError(t *testing.T) {
	h := newPlayerFailHandler(t, "Query")
	token := signSupport(t, demoSupportSecret, "p-1", "demo", "prod", 1, time.Minute)
	c, w := supportReq(http.MethodGet, "/public/support/tickets?playerId=p-1", "", token)
	h.ListMyTickets(c)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "internal_error") // AUD-047 opaque: original message goes to logs only
}
