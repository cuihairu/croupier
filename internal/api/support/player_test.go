package support

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// supportDBSeq makes every named in-memory DB name unique for the process so
// repeated runs of the same test do not reopen a still-live DB.
var supportDBSeq atomic.Uint64

// supportDBDSN returns a DSN whose named in-memory database is unique per
// invocation. A named shared-cache DB is destroyed only when its last
// connection closes, and the gorm pool keeps one idle connection open, so two
// iterations of the same test (-count=N, used by the nightly flaky probe)
// would reopen the *same* database and hit the UNIQUE constraint on the
// seeded demo game row.
func supportDBDSN(base string) string {
	return fmt.Sprintf("file:%s_%d_%d?mode=memory&cache=shared",
		base, os.Getpid(), supportDBSeq.Add(1))
}

func newPlayerHandler(t *testing.T) *PlayerHandler {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(supportDBDSN(
		fmt.Sprintf("support_player_%s", strings.ReplaceAll(t.Name(), "/", "_")))), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrate(db))
	return NewPlayerHandler(&svc.ServiceContext{
		FAQModel:    model.NewFAQModel(db),
		TicketModel: model.NewTicketModel(db),
	})
}

func playerReq(method, target, body string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	reader := strings.NewReader(body)
	if body == "" {
		reader = strings.NewReader("")
	}
	c.Request = httptest.NewRequest(method, target, reader)
	c.Request.Header.Set("Content-Type", "application/json")
	return c, w
}

func TestPlayerFAQs_OnlyVisible(t *testing.T) {
	h := newPlayerHandler(t)
	require.NoError(t, h.svcCtx.FAQModel.Create(nil, &model.FAQ{ //nolint:staticcheck // deliberately nil context: the model layer does not consume ctx
		Question: "怎么充值", Answer: "商店页", Category: "pay", Visible: true, Slug: "pay-how",
	}))
	hidden := &model.FAQ{Question: "隐藏条目", Answer: "内部", Category: "pay", Visible: false}
	require.NoError(t, h.svcCtx.FAQModel.Create(nil, hidden)) //nolint:staticcheck // deliberately nil context: the model layer does not consume ctx
	// gorm default:true turns the zero value false into true on Create, so hide explicitly with Update
	require.NoError(t, h.svcCtx.FAQModel.Update(context.TODO(), hidden.ID, map[string]interface{}{"visible": false}))

	c, w := playerReq(http.MethodGet, "/public/support/faqs", "")
	h.ListFAQs(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "怎么充值")
	assert.NotContains(t, w.Body.String(), "隐藏条目")
}

func TestPlayerCreateTicket_Validation(t *testing.T) {
	h, _ := newPlayerSupportHandler(t, "")
	token := signSupport(t, demoSupportSecret, "p-100", "demo", "prod", 2, time.Minute)
	// title/content are still required; an empty playerId is now valid because
	// identity comes from the token claims (AUD-041), so it is no longer a
	// validation failure.
	cases := []struct {
		body string
		want int
	}{
		{`{"title":"","content":"x","playerId":"p-100"}`, http.StatusBadRequest},
		{`{"title":"t","content":"","playerId":"p-100"}`, http.StatusBadRequest},
		{`{"title":"t","content":"c","playerId":""}`, http.StatusOK},
	}
	for _, tc := range cases {
		c, w := supportReq(http.MethodPost, "/public/support/tickets", tc.body, token)
		h.CreateTicket(c)
		assert.Equal(t, tc.want, w.Code, tc.body)
	}
}

func TestPlayerTicketRoundTrip(t *testing.T) {
	h, _ := newPlayerSupportHandler(t, "")
	token := signSupport(t, demoSupportSecret, "p-100", "demo", "prod", 2, time.Minute)

	// Create from the game client with full player context (identity from the
	// token; gameId/env query must match the claims).
	c, w := supportReq(http.MethodPost, "/public/support/tickets?gameId=demo&env=prod", `{
		"title":"背包打不开",
		"content":"点背包按钮没反应",
		"playerId":"p-100",
		"serverId":"s-1",
		"playerLevel": 88,
		"deviceOs":"Android 15",
		"deviceModel":"Pixel 9",
		"language":"zh-CN"
	}`, token)
	h.CreateTicket(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"status":"open"`)

	var stored model.Ticket
	require.NoError(t, h.svcCtx.TicketModel.DB().First(&stored).Error)
	assert.Equal(t, "player", stored.Source)
	assert.Equal(t, "demo", stored.GameID)
	assert.Equal(t, "s-1", stored.ServerID)
	assert.Equal(t, 88, stored.PlayerLevel)

	// Player lists their own tickets: public projection only.
	c, w = supportReq(http.MethodGet, "/public/support/tickets?playerId=p-100", "", token)
	h.ListMyTickets(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "背包打不开")
	assert.NotContains(t, w.Body.String(), "assignee", "internal fields must not leak")

	// Another player's token sees nothing (query playerId cannot enumerate).
	other := signSupport(t, demoSupportSecret, "p-999", "demo", "prod", 2, time.Minute)
	c, w = supportReq(http.MethodGet, "/public/support/tickets?playerId=p-999", "", other)
	h.ListMyTickets(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), "背包打不开")
}
