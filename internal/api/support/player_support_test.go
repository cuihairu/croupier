package support

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/security/jwtutil"
	"github.com/cuihairu/croupier/internal/svc"
)

// AUD-041 acceptance (A1-A7): the public support-ticket surface is gated by a
// game-issued player-support token, identity comes from claims only, and the
// anonymous/enumerable path is gone.

const (
	demoSupportSecret = "demo-support-secret-0123456789"
	prevSupportSecret = "demo-support-secret-previous-01"
)

// newPlayerSupportHandler builds a handler with a TicketModel, a GameModel and
// one registered game carrying a support secret (plus an optional previous
// version for rotation tests).
func newPlayerSupportHandler(t *testing.T, previousSecret string) (*PlayerHandler, *gorm.DB) {
	t.Helper()
	name := fmt.Sprintf("support_token_%s", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(gsqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", name)), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Game{}, &model.Ticket{}))
	game := &model.Game{
		GameID:                "demo",
		AliasName:             "demo",
		Name:                  "Demo",
		SupportSecret:         demoSupportSecret,
		SupportSecretPrevious: previousSecret,
		SupportSecretVersion:  2,
	}
	require.NoError(t, db.Create(game).Error)
	return NewPlayerHandler(&svc.ServiceContext{
		TicketModel: model.NewTicketModel(db),
		GameModel:   model.NewGameModel(db),
	}), db
}

func signSupport(t *testing.T, secret, playerID, gameID, env string, keyID int, ttl time.Duration) string {
	t.Helper()
	token, err := jwtutil.SignPlayerSupport(secret, playerID, gameID, env, keyID, ttl, time.Now().UTC())
	require.NoError(t, err)
	return token
}

func supportReq(method, target, body, token string) (*gin.Context, *httptest.ResponseRecorder) {
	c, w := playerReq(method, target, body)
	if token != "" {
		c.Request.Header.Set(jwtutil.PlayerSupportTokenHeader, token)
	}
	return c, w
}

// A1: a valid token creates a ticket with identity from claims; a body
// playerId conflicting with the claims is rejected 400.
func TestPlayerSupportToken_CreateFromClaimsA1(t *testing.T) {
	h, db := newPlayerSupportHandler(t, "")
	token := signSupport(t, demoSupportSecret, "p-100", "demo", "prod", 2, time.Minute)

	c, w := supportReq(http.MethodPost, "/public/support/tickets?gameId=demo&env=prod",
		`{"title":"背包打不开","content":"点背包按钮没反应","playerId":"p-100","serverId":"s-1","playerLevel":88}`, token)
	h.CreateTicket(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"status":"open"`)

	var stored model.Ticket
	require.NoError(t, db.First(&stored).Error)
	assert.Equal(t, "p-100", stored.PlayerID)
	assert.Equal(t, "demo", stored.GameID)
	assert.Equal(t, "prod", stored.Env)
	assert.Equal(t, "s-1", stored.ServerID)

	// A conflicting body playerId is rejected (never silently trusted).
	c, w = supportReq(http.MethodPost, "/public/support/tickets",
		`{"title":"t","content":"c","playerId":"someone-else"}`, token)
	h.CreateTicket(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	// An omitted body playerId is fine: identity is the claim.
	c, w = supportReq(http.MethodPost, "/public/support/tickets",
		`{"title":"无 playerId","content":"身份来自 token"}`, token)
	h.CreateTicket(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

// A2: missing or expired token -> 401.
func TestPlayerSupportToken_CreateRequiresValidTokenA2(t *testing.T) {
	h, _ := newPlayerSupportHandler(t, "")

	c, w := supportReq(http.MethodPost, "/public/support/tickets",
		`{"title":"t","content":"c","playerId":"p-100"}`, "")
	h.CreateTicket(c)
	assert.Equal(t, http.StatusUnauthorized, w.Code)

	expired, err := jwtutil.SignPlayerSupport(demoSupportSecret, "p-100", "demo", "prod", 2, -time.Hour, time.Now().UTC().Add(-2*time.Hour))
	require.NoError(t, err)
	c, w = supportReq(http.MethodPost, "/public/support/tickets",
		`{"title":"t","content":"c","playerId":"p-100"}`, expired)
	h.CreateTicket(c)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// A3: list with a submitted playerId but no token -> 401 (no enumeration).
func TestPlayerSupportToken_ListRequiresTokenA3(t *testing.T) {
	h, _ := newPlayerSupportHandler(t, "")
	c, w := supportReq(http.MethodGet, "/public/support/tickets?playerId=p-100", "", "")
	h.ListMyTickets(c)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// A4: list with a valid token returns only that player's tickets, public
// projection only; a conflicting query playerId is rejected.
func TestPlayerSupportToken_ListOwnTicketsOnlyA4(t *testing.T) {
	h, db := newPlayerSupportHandler(t, "")
	for _, p := range []struct{ id, title string }{
		{"p-100", "背包打不开"},
		{"p-200", "别人的工单"},
	} {
		require.NoError(t, db.Create(&model.Ticket{Title: p.title, Content: "x", PlayerID: p.id, GameID: "demo", Env: "prod"}).Error)
	}
	token := signSupport(t, demoSupportSecret, "p-100", "demo", "prod", 2, time.Minute)

	c, w := supportReq(http.MethodGet, "/public/support/tickets", "", token)
	h.ListMyTickets(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "背包打不开")
	assert.NotContains(t, w.Body.String(), "别人的工单")
	assert.NotContains(t, w.Body.String(), "assignee")

	c, w = supportReq(http.MethodGet, "/public/support/tickets?playerId=p-200", "", token)
	h.ListMyTickets(c)
	assert.Equal(t, http.StatusBadRequest, w.Code, "the query playerId cannot override the token identity")
}

// A5: a token for game A used against game B's scope -> 403.
func TestPlayerSupportToken_CrossScopeForbiddenA5(t *testing.T) {
	h, db := newPlayerSupportHandler(t, "")
	require.NoError(t, db.Create(&model.Game{GameID: "other", Name: "Other", AliasName: "other", SupportSecret: "other-secret-0123456789"}).Error)
	token := signSupport(t, demoSupportSecret, "p-100", "demo", "prod", 2, time.Minute)

	c, w := supportReq(http.MethodGet, "/public/support/tickets?gameId=other&env=prod", "", token)
	h.ListMyTickets(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

// A6: a token signed with the previous secret verifies during the rotation
// overlap; once that version is retired (previous slot replaced), it fails.
func TestPlayerSupportToken_RotationOverlapA6(t *testing.T) {
	h, db := newPlayerSupportHandler(t, prevSupportSecret)
	oldToken := signSupport(t, prevSupportSecret, "p-100", "demo", "prod", 1, time.Minute)

	c, w := supportReq(http.MethodGet, "/public/support/tickets", "", oldToken)
	h.ListMyTickets(c)
	assert.Equal(t, http.StatusOK, w.Code, "previous secret still verifies during the overlap window")

	// Rotate again: the previous slot now holds the current secret, so the
	// oldest version is retired. Simulate the second rotation in place
	// (previous = current, current = a fresh secret).
	require.NoError(t, db.Model(&model.Game{}).Where("game_id = ?", "demo").Updates(map[string]any{
		"support_secret":          "demo-support-secret-rotated-02",
		"support_secret_previous": demoSupportSecret,
		"support_secret_version":  3,
	}).Error)
	c, w = supportReq(http.MethodGet, "/public/support/tickets", "", oldToken)
	h.ListMyTickets(c)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// A token signed with an unrelated secret is rejected.
func TestPlayerSupportToken_WrongSecretRejected(t *testing.T) {
	h, _ := newPlayerSupportHandler(t, "")
	token := signSupport(t, "attacker-secret-0123456789", "p-100", "demo", "prod", 2, time.Minute)
	c, w := supportReq(http.MethodGet, "/public/support/tickets", "", token)
	h.ListMyTickets(c)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// A game with no registered secret cannot accept any token.
func TestPlayerSupportToken_GameWithoutSecret(t *testing.T) {
	h, db := newPlayerSupportHandler(t, "")
	require.NoError(t, db.Create(&model.Game{GameID: "nosecret", Name: "NoSecret", AliasName: "nosecret"}).Error)
	token := signSupport(t, demoSupportSecret, "p-1", "nosecret", "prod", 1, time.Minute)
	c, w := supportReq(http.MethodGet, "/public/support/tickets?gameId=nosecret", "", token)
	h.ListMyTickets(c)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// The admin read path never exposes the secret (A7): the Game model columns
// are json:"-", and GameInfo only carries a boolean.
func TestPlayerSupportToken_SecretNeverSerializedA7(t *testing.T) {
	_, db := newPlayerSupportHandler(t, "")
	var g model.Game
	require.NoError(t, db.First(&g).Error)
	raw, err := json.Marshal(g)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), demoSupportSecret)
	assert.NotContains(t, string(raw), "supportSecret")
	assert.NotContains(t, string(raw), "SupportSecret")
}
