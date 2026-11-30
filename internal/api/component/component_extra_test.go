// Coverage targets: full Update/Create/Delete handler paths (binding errors,
// 404s, conflicts), queryInt/currentUser, loadContracts nil and DB-error
// branches, generator edges (nil/empty FunctionID skipped, fallback without
// ResourceKey, delete capability, upsert failures only logged), and pure
// functions such as sanitizeKey.
package component

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newV4Router(h *Handler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h.Register(r.Group("/api/v1/component-templates"))
	return r
}

func doReq(r *gin.Engine, method, target, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	var rd *strings.Reader
	if body == "" {
		rd = strings.NewReader("")
	} else {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rd)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

// ---- pure functions ----

func TestQueryInt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		query string
		want  int
	}{
		{"", 42},   // missing → default
		{"  ", 42}, // whitespace only
		{"7", 7},   // plain number
		{"1a", 42}, // non-numeric falls back to default
		{" 9 ", 9}, // number with surrounding spaces
		{"-3", 42}, // sign is not a numeric segment → default
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/?page="+url.QueryEscape(tc.query), nil)
		assert.Equal(t, tc.want, queryInt(c, "page", 42), "query=%q", tc.query)
	}
}

func TestCurrentUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	assert.Empty(t, currentUser(c))

	c.Set("username", "alice")
	assert.Equal(t, "alice", currentUser(c))

	c.Set("username", 123) // non-string type → empty
	assert.Empty(t, currentUser(c))
}

func TestSanitizeKey(t *testing.T) {
	assert.Equal(t, "player.list", sanitizeKey("Player.List"))
	assert.Equal(t, "a-b", sanitizeKey("A B"))
	assert.Equal(t, "a--c", sanitizeKey("a!@c"))
	assert.Equal(t, "--", sanitizeKey("玩家")) // non-ASCII runes are replaced with - one by one
}

func TestLastSegment(t *testing.T) {
	assert.Equal(t, "send", lastSegment("mail.send"))
	assert.Equal(t, "solo", lastSegment("solo"))
}

func TestIconForView(t *testing.T) {
	assert.Equal(t, "TableOutlined", iconForView("table"))
	assert.Equal(t, "ProfileOutlined", iconForView("fields"))
	assert.Equal(t, "FormOutlined", iconForView("form"))
	assert.Equal(t, "FormOutlined", iconForView("unknown"))
}

func TestToJSONStringArray(t *testing.T) {
	assert.Equal(t, `[]`, toJSONStringArray(nil))
	assert.Equal(t, `["a","b"]`, toJSONStringArray([]string{"a", "b"}))
}

// ---- handler layer ----

func TestCreateHandler_Errors(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	r := newV4Router(h)

	// JSON syntax error → 400.
	w := doReq(r, http.MethodPost, "/api/v1/component-templates", `{"key":`)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	// Blank key → 400.
	w = doReq(r, http.MethodPost, "/api/v1/component-templates",
		`{"key":"  ","name":{"zh-CN":"x"},"tree":[]}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "key")

	// Missing required name → 400.
	w = doReq(r, http.MethodPost, "/api/v1/component-templates", `{"key":"k","tree":[]}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	// Duplicate key → unique-index conflict → 500.
	body := `{"key":"dup--x","name":{"zh-CN":"x"},"tree":[{"type":"fnForm"}]}`
	w = doReq(r, http.MethodPost, "/api/v1/component-templates", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	w = doReq(r, http.MethodPost, "/api/v1/component-templates", body)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestCreateHandler_CurrentUser(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("username", "qa-er"); c.Next() })
	h.Register(r.Group("/api/v1/component-templates"))

	w := doReq(r, http.MethodPost, "/api/v1/component-templates",
		`{"key":"mine--1","name":{"zh-CN":"我的"},"tree":[]}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"createdBy":"qa-er"`)

	tpl, err := h.model.FindByKey(context.Background(), "mine--1")
	require.NoError(t, err)
	assert.Equal(t, "qa-er", tpl.CreatedBy)
}

func TestUpdateHandler(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	r := newV4Router(h)

	body := `{"key":"u--1","name":{"zh-CN":"原名"},"tree":[{"type":"fnForm"}]}`
	require.Equal(t, http.StatusOK, doReq(r, http.MethodPost, "/api/v1/component-templates", body).Code)

	// Full update: name/tree/description/category/icon/requiredFunctions.
	patch := `{"key":"u--1","name":{"zh-CN":"新名"},"tree":[{"type":"fnTable"}],"description":{"zh-CN":"d"},"category":"自定义","icon":"StarOutlined","requiredFunctions":["a.b"]}`
	w := doReq(r, http.MethodPut, "/api/v1/component-templates/u--1", patch)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"updated":"u--1"`)

	tpl, err := h.model.FindByKey(context.Background(), "u--1")
	require.NoError(t, err)
	assert.Contains(t, string(tpl.Name), "新名")
	assert.Contains(t, string(tpl.Description), "d")
	assert.Equal(t, "自定义", tpl.Category)
	assert.Equal(t, "StarOutlined", tpl.Icon)
	assert.Contains(t, string(tpl.RequiredFunctions), "a.b")
	assert.False(t, tpl.Builtin)

	// Not found → 404.
	w = doReq(r, http.MethodPut, "/api/v1/component-templates/none", patch)
	assert.Equal(t, http.StatusNotFound, w.Code)

	// JSON syntax error → 400.
	w = doReq(r, http.MethodPut, "/api/v1/component-templates/u--1", `{`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestDeleteHandler_NotFound(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	r := newV4Router(h)
	w := doReq(r, http.MethodDelete, "/api/v1/component-templates/ghost", "")
	assert.Equal(t, http.StatusNotFound, w.Code)
}

// TestTemplateDigestHandlerSurface covers the U11 wire surface: after Update
// the digest refreshes to match the new tree; List/Get responses expose the
// digest and updatedAt (the comparison surface for frontend snapshots).
func TestTemplateDigestHandlerSurface(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	r := newV4Router(h)

	require.Equal(t, http.StatusOK, doReq(r, http.MethodPost, "/api/v1/component-templates",
		`{"key":"dg--1","name":{"zh-CN":"x"},"tree":[{"type":"fnForm","props":{"functionId":"mail.send"}}]}`).Code)

	// Update swaps the tree → digest refreshes to the new content fingerprint
	require.Equal(t, http.StatusOK, doReq(r, http.MethodPut, "/api/v1/component-templates/dg--1",
		`{"key":"dg--1","name":{"zh-CN":"x"},"tree":[{"type":"fnTable","props":{"functionId":"player.list"}}]}`).Code)
	tpl, err := h.model.FindByKey(context.Background(), "dg--1")
	require.NoError(t, err)
	require.NotEmpty(t, tpl.Digest, "Update must persist the digest")
	assert.Equal(t, model.ComputeTemplateDigest(model.JSON(`[{"type":"fnTable","props":{"functionId":"player.list"}}]`)), tpl.Digest)

	// Get exposes digest + updatedAt
	w := doReq(r, http.MethodGet, "/api/v1/component-templates/dg--1", "")
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `"digest":"`+tpl.Digest+`"`)
	assert.Contains(t, body, `"updatedAt":`)

	// List exposes them as well
	w = doReq(r, http.MethodGet, "/api/v1/component-templates", "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"digest":"`+tpl.Digest+`"`)
	assert.Contains(t, w.Body.String(), `"updatedAt":`)
}

func TestListHandler_PaginationAndDbError(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	r := newV4Router(h)
	for i := range 3 {
		body := `{"key":"p--` + string(rune('a'+i)) + `","name":{"zh-CN":"x"},"tree":[]}`
		require.Equal(t, http.StatusOK, doReq(r, http.MethodPost, "/api/v1/component-templates", body).Code)
	}

	// page=2&pageSize=1 → the 2nd record; invalid paging params fall back to
	// defaults.
	w := doReq(r, http.MethodGet, "/api/v1/component-templates?page=2&pageSize=1", "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"total":3`)
	assert.Contains(t, w.Body.String(), "p--b")

	w = doReq(r, http.MethodGet, "/api/v1/component-templates?page=zz", "")
	assert.Equal(t, http.StatusOK, w.Code)

	// DB error → 500.
	require.NoError(t, db.Migrator().DropTable("component_templates"))
	w = doReq(r, http.MethodGet, "/api/v1/component-templates", "")
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestRegenerateHandler_NilContractModel(t *testing.T) {
	db := setupV4DB(t)
	// contractMdl is nil: loadContracts returns nil,nil and regenerate still
	// succeeds.
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	r := newV4Router(h)
	w := doReq(r, http.MethodPost, "/api/v1/component-templates/regenerate", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"regenerated":0`)
}

func TestRegenerateHandler_LoadContractsError(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), model.NewFunctionContractModel(db))
	r := newV4Router(h)
	require.NoError(t, db.Migrator().DropTable("function_contracts"))
	w := doReq(r, http.MethodPost, "/api/v1/component-templates/regenerate", "")
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// ---- generator ----

func TestGenerateSingleFunctionTemplates_Edges(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	ctx := context.Background()

	// nil contracts and empty FunctionIDs are skipped; action contracts without
	// a ResourceKey derive one from the fid prefix.
	contracts := []*model.FunctionContract{
		nil,
		{GameID: "demo", Env: "dev", FunctionID: "  "},
		{GameID: "demo", Env: "dev", FunctionID: "ticket.create", Capability: dbenum.CapabilityAction},
		{GameID: "demo", Env: "dev", FunctionID: "mail.get", ResourceKey: "mail", Capability: dbenum.CapabilityItemQuery},
	}
	require.NoError(t, h.GenerateSingleFunctionTemplates(ctx, contracts))

	_, total, err := h.model.List(ctx, model.ComponentTemplateListOptions{})
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)

	tpl, err := h.model.FindByKey(ctx, "fn--ticket.create")
	require.NoError(t, err)
	assert.Equal(t, "函数组件", tpl.Category)
	assert.Equal(t, "FormOutlined", tpl.Icon) // action → form view
	assert.Contains(t, string(tpl.Name), "ticket·create")

	tpl, err = h.model.FindByKey(ctx, "fn--mail.get")
	require.NoError(t, err)
	assert.Equal(t, "ProfileOutlined", tpl.Icon) // item_query → fields view
}

func TestGenerateCRUDTemplate_MixedAndDelete(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	ctx := context.Background()

	contracts := []*model.FunctionContract{
		{GameID: "demo", Env: "dev", FunctionID: "order.list", ResourceKey: "order", Capability: dbenum.CapabilityCollectionQuery},
		{GameID: "demo", Env: "dev", FunctionID: "order.get", ResourceKey: "order", Capability: dbenum.CapabilityItemQuery},
		{GameID: "demo", Env: "dev", FunctionID: "order.delete", ResourceKey: "order", Capability: dbenum.CapabilityDelete},
		{GameID: "demo", Env: "dev", FunctionID: "other.list", ResourceKey: "other", Capability: dbenum.CapabilityCollectionQuery}, // non-target resource is skipped
	}
	require.NoError(t, h.GenerateCRUDTemplate(ctx, "order", contracts))

	tpl, err := h.model.FindByKey(ctx, "crud--order")
	require.NoError(t, err)
	assert.Equal(t, "资源管理", tpl.Category)
	assert.Contains(t, string(tpl.RequiredFunctions), "order.list")
	assert.Contains(t, string(tpl.RequiredFunctions), "order.get")

	// Missing list → nothing generated.
	require.NoError(t, h.GenerateCRUDTemplate(ctx, "other", contracts))
	_, err = h.model.FindByKey(ctx, "crud--other")
	assert.Error(t, err)
}

func TestRegenerateFromContracts_UpsertErrorsLogged(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	ctx := context.Background()
	contracts := []*model.FunctionContract{
		{GameID: "demo", Env: "dev", FunctionID: "a.list", ResourceKey: "a", Capability: dbenum.CapabilityCollectionQuery},
		{GameID: "demo", Env: "dev", FunctionID: "a.get", ResourceKey: "a", Capability: dbenum.CapabilityItemQuery},
	}
	// The table is dropped: both single-function and CRUD upserts fail, but
	// only a log is recorded — no error returned.
	require.NoError(t, db.Migrator().DropTable("component_templates"))
	assert.NoError(t, h.RegenerateFromContracts(ctx, contracts))
}

// C1: buildCRUDTree adds the create entry (toolbar button), edit/delete row
// actions (including row-identity param mapping and the delete danger
// confirmation), and the full RequiredFunctions dependency declaration.
func TestBuildCRUDTree_FullCapabilities(t *testing.T) {
	fns := []string{"p.list", "p.get"}
	tree := buildCRUDTree(
		&model.FunctionContract{FunctionID: "p.list", ResourceKey: "player"},
		&model.FunctionContract{FunctionID: "p.get", ResourceKey: "player", InputSchema: model.JSON(`{"type":"object","properties":{"uid":{"type":"string"}}}`)},
		&model.FunctionContract{FunctionID: "p.create"},
		&model.FunctionContract{FunctionID: "p.update", InputSchema: model.JSON(`{"type":"object","properties":{"uid":{"type":"string"}}}`)},
		&model.FunctionContract{FunctionID: "p.delete", InputSchema: model.JSON(`{"type":"object","properties":{"uid":{"type":"string"}}}`)},
		&fns,
	)
	// Create entry (root-level button compiled into the table toolbar) + the
	// three write-operation modals
	assert.Contains(t, tree, `"onClick":{"kind":"openModal","target":"create-modal"}`)
	assert.Contains(t, tree, `"functionId":"p.create"`)
	assert.Contains(t, tree, `"functionId":"p.update"`)
	assert.Contains(t, tree, `"functionId":"p.delete"`)
	// Modals declare stable sectionKeys: the last 6 characters of each id are
	// all "-modal", and without an explicit declaration the compiler's
	// modal-<last6-of-id> grouping fallback would merge them into one modal
	// group (all row actions pointing at the same target)
	assert.Contains(t, tree, `"sectionKey":"detail-modal"`)
	assert.Contains(t, tree, `"sectionKey":"create-modal"`)
	assert.Contains(t, tree, `"sectionKey":"edit-modal"`)
	assert.Contains(t, tree, `"sectionKey":"delete-modal"`)
	// Row actions: detail/edit/delete (delete marked danger), row-identity
	// param uid → {{row.uid}}
	assert.Contains(t, tree, `{"label":"查看详情","targetSection":"detail-modal","params":{"uid":"{{row.uid}}"}}`)
	assert.Contains(t, tree, `{"label":"编辑","targetSection":"edit-modal","params":{"uid":"{{row.uid}}"}}`)
	assert.Contains(t, tree, `{"label":"删除","targetSection":"delete-modal","params":{"uid":"{{row.uid}}"},"danger":true}`)
	// Full RequiredFunctions dependency (write operations no longer omitted
	// from the declaration)
	assert.ElementsMatch(t, []string{"p.list", "p.get", "p.create", "p.update", "p.delete"}, fns)
}

// C1: when a write capability is missing, the corresponding entry is
// explicitly not generated — no unreachable nodes left in the tree.
func TestBuildCRUDTree_PartialCapabilities(t *testing.T) {
	fns := []string{"p.list", "p.get"}
	tree := buildCRUDTree(
		&model.FunctionContract{FunctionID: "p.list", ResourceKey: "player"},
		&model.FunctionContract{FunctionID: "p.get", ResourceKey: "player"},
		nil, nil, nil,
		&fns,
	)
	assert.NotContains(t, tree, "create-modal")
	assert.NotContains(t, tree, "edit-modal")
	assert.NotContains(t, tree, "delete-modal")
	assert.NotContains(t, tree, `"label":"编辑"`)
	assert.NotContains(t, tree, `"label":"删除"`)
	assert.ElementsMatch(t, []string{"p.list", "p.get"}, fns)
}

// C1: missing write capabilities are declared explicitly in the template
// description (shown in both the template list and the "start from template"
// cards) — the absence of corresponding tree nodes must not stand in for
// discoverability of the capability gap.
func TestGenerateCRUDTemplate_MissingCapabilitiesExplicit(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	ctx := context.Background()

	contracts := func(base string, caps ...dbenum.Capability) []*model.FunctionContract {
		out := make([]*model.FunctionContract, 0, len(caps))
		for _, cap := range caps {
			out = append(out, &model.FunctionContract{
				GameID: "demo", Env: "dev",
				FunctionID: base + "." + cap.String(), ResourceKey: base, Capability: cap,
			})
		}
		return out
	}

	// Read-only resource: none of the three write entries is generated and the
	// description calls out every gap
	require.NoError(t, h.GenerateCRUDTemplate(ctx, "ledger", contracts("ledger",
		dbenum.CapabilityCollectionQuery, dbenum.CapabilityItemQuery)))
	tpl, err := h.model.FindByKey(ctx, "crud--ledger")
	require.NoError(t, err)
	assert.Contains(t, string(tpl.Description), "缺 create/update/delete 能力")
	assert.NotContains(t, string(tpl.Tree), "create-modal")
	assert.NotContains(t, string(tpl.Tree), "edit-modal")
	assert.NotContains(t, string(tpl.Tree), "delete-modal")

	// create only: only the missing update/delete are called out; the create
	// entry is generated as usual
	require.NoError(t, h.GenerateCRUDTemplate(ctx, "ticket", contracts("ticket",
		dbenum.CapabilityCollectionQuery, dbenum.CapabilityItemQuery, dbenum.CapabilityCreate)))
	tpl, err = h.model.FindByKey(ctx, "crud--ticket")
	require.NoError(t, err)
	assert.Contains(t, string(tpl.Description), "缺 update/delete 能力")
	assert.Contains(t, string(tpl.Tree), "create-modal")
	assert.NotContains(t, string(tpl.Tree), "delete-modal")

	// All capabilities present: the description keeps the full-flow copy and no
	// gap notice appears
	require.NoError(t, h.GenerateCRUDTemplate(ctx, "order", contracts("order",
		dbenum.CapabilityCollectionQuery, dbenum.CapabilityItemQuery,
		dbenum.CapabilityCreate, dbenum.CapabilityUpdate, dbenum.CapabilityDelete)))
	tpl, err = h.model.FindByKey(ctx, "crud--order")
	require.NoError(t, err)
	assert.Contains(t, string(tpl.Description), "增删改")
	assert.NotContains(t, string(tpl.Description), "缺")
}

// C1: the row-identity field is derived from the contract input schema
// (id/uid/uuid first, then a unique property, falling back to id).
func TestCrudInputKey(t *testing.T) {
	assert.Equal(t, "id", crudInputKey(nil))
	assert.Equal(t, "id", crudInputKey(&model.FunctionContract{}))
	assert.Equal(t, "uid", crudInputKey(&model.FunctionContract{
		InputSchema: model.JSON(`{"type":"object","properties":{"name":{"type":"string"},"uid":{"type":"string"}}}`),
	}))
	assert.Equal(t, "playerId", crudInputKey(&model.FunctionContract{
		InputSchema: model.JSON(`{"type":"object","properties":{"playerId":{"type":"string"}}}`),
	}))
}
