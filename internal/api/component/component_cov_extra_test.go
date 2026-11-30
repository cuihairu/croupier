// Coverage targets: JSON parse errors in validateTemplateParams, tree parse
// errors in collectTreeNodeIDs, stale detection in List (skip non-builtin /
// builtin family key mismatch), params validation failures in Create/Update,
// params persistence and DB update failures in Update, and the warning branch
// for query composition template Upsert failures in RegenerateFromContracts.
// Product semantics are unchanged: only DB failures and unusual inputs are injected.
package component

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// ---- gorm error injection ----

var covSchemaCache = &sync.Map{}

func covStmtTable(tx *gorm.DB) string {
	if tx.Statement == nil {
		return ""
	}
	if tx.Statement.Table != "" {
		return tx.Statement.Table
	}
	for _, v := range []interface{}{tx.Statement.Model, tx.Statement.Dest} {
		if v == nil {
			continue
		}
		if s, err := schema.Parse(v, covSchemaCache, schema.NamingStrategy{}); err == nil {
			return s.Table
		}
	}
	return ""
}

type covFailureInjector struct {
	mu      sync.Mutex
	counts  map[string]int
	failAt  map[string]int
	failAll map[string]bool
}

func newCovFailureInjector() *covFailureInjector {
	return &covFailureInjector{
		counts:  map[string]int{},
		failAt:  map[string]int{},
		failAll: map[string]bool{},
	}
}

func (f *covFailureInjector) register(db *gorm.DB) {
	callback := func(op string) func(tx *gorm.DB) {
		return func(tx *gorm.DB) {
			table := covStmtTable(tx)
			if table == "" {
				return
			}
			key := op + ":" + table
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.failAll[key] {
				_ = tx.AddError(fmt.Errorf("injected %s failure on %s", op, table))
				return
			}
			if n, ok := f.failAt[key]; ok {
				f.counts[key]++
				if f.counts[key] >= n {
					_ = tx.AddError(fmt.Errorf("injected %s failure on %s", op, table))
				}
			}
		}
	}
	_ = db.Callback().Create().Before("gorm:create").Register("cov_fail_create", callback("create"))
	_ = db.Callback().Query().Before("gorm:query").Register("cov_fail_query", callback("query"))
	_ = db.Callback().Row().Before("gorm:row").Register("cov_fail_row", callback("query"))
	_ = db.Callback().Update().Before("gorm:update").Register("cov_fail_update", callback("update"))
	_ = db.Callback().Delete().Before("gorm:delete").Register("cov_fail_delete", callback("delete"))
}

// ---- pure functions ----

// validateTemplateParams: params is not valid JSON.
func TestValidateTemplateParamsCov_UnmarshalError(t *testing.T) {
	out, err := validateTemplateParams(json.RawMessage(`not-json`), json.RawMessage(`[{"id":"n1"}]`))
	require.Error(t, err)
	assert.Nil(t, out)
	assert.Contains(t, err.Error(), "params 格式无效")
}

// collectTreeNodeIDs: return immediately when tree is invalid JSON (no nodes collected).
func TestCollectTreeNodeIDSCov_BadTreeJSON(t *testing.T) {
	out := map[string]bool{}
	collectTreeNodeIDs(json.RawMessage(`{oops`), out)
	assert.Empty(t, out)

	// Valid JSON that is not an array also fails to decode into a node list.
	out2 := map[string]bool{}
	collectTreeNodeIDs(json.RawMessage(`{"id":"n1"}`), out2)
	assert.Empty(t, out2)
}

// ---- handler ----

// Create: params validation failure -> 400.
func TestCreateHandlerCov_ParamsInvalid(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	r := newV4Router(h)

	w := doReq(r, http.MethodPost, "/api/v1/component-templates",
		`{"key":"p--bad","name":{"zh-CN":"x"},"params":"oops","tree":[{"id":"n1"}]}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "params")
}

// Update: params validation failure -> 400.
func TestUpdateHandlerCov_ParamsInvalid(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	r := newV4Router(h)

	body := `{"key":"u--p","name":{"zh-CN":"x"},"tree":[{"id":"n1"}]}`
	require.Equal(t, http.StatusOK, doReq(r, http.MethodPost, "/api/v1/component-templates", body).Code)

	w := doReq(r, http.MethodPut, "/api/v1/component-templates/u--p",
		`{"key":"u--p","name":{"zh-CN":"y"},"params":[{"key":"a"}],"tree":[{"id":"n1"}]}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// Update: valid params are persisted (updates["params"] branch).
func TestUpdateHandlerCov_ParamsPersisted(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	r := newV4Router(h)

	body := `{"key":"u--pp","name":{"zh-CN":"x"},"tree":[{"id":"n1"}]}`
	require.Equal(t, http.StatusOK, doReq(r, http.MethodPost, "/api/v1/component-templates", body).Code)

	patch := `{"key":"u--pp","name":{"zh-CN":"y"},"params":[{"key":"title1","label":{"zh-CN":"标题"},"nodeId":"n1","prop":"title","default":"你好"}],"tree":[{"id":"n1"}]}`
	w := doReq(r, http.MethodPut, "/api/v1/component-templates/u--pp", patch)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	tpl, err := h.model.FindByKey(context.Background(), "u--pp")
	require.NoError(t, err)
	assert.Contains(t, string(tpl.Params), `"title1"`)
}

// Update: model.Update DB failure -> 500 (inject the update error after FindByKey succeeds).
func TestUpdateHandlerCov_UpdateDBError(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	r := newV4Router(h)

	body := `{"key":"u--db","name":{"zh-CN":"x"},"tree":[{"id":"n1"}]}`
	require.Equal(t, http.StatusOK, doReq(r, http.MethodPost, "/api/v1/component-templates", body).Code)

	inj := newCovFailureInjector()
	inj.register(db)
	inj.failAll["update:component_templates"] = true

	w := doReq(r, http.MethodPut, "/api/v1/component-templates/u--db",
		`{"key":"u--db","name":{"zh-CN":"y"},"tree":[{"id":"n2"}]}`)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// ---- List stale detection ----

// When contracts exist: non-builtin templates are skipped by stale detection;
// builtin family keys with no matching generation condition (function removed /
// capability changed) are marked stale.
func TestListHandlerCov_StaleDetectionBranches(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), model.NewFunctionContractModel(db))
	r := newV4Router(h)

	// Contract: one action function (produces the expected value fn--cov.fn).
	require.NoError(t, db.Create(&model.FunctionContract{
		GameID: "covgame", Env: "dev", FunctionID: "cov.fn", Version: "1.0.0",
		Enabled: true, Capability: dbenum.CapabilityAction, Execution: "sync",
	}).Error)

	// Non-builtin template: not subject to stale detection even if its key is not in the expected set.
	require.NoError(t, db.Create(&model.ComponentTemplate{
		Key: "custom--x", Name: model.JSON(`{"zh-CN":"自定义"}`),
		Tree: model.JSON(`[]`), Builtin: false, CreatedBy: "cov",
	}).Error)
	// Builtin family key with no generation condition -> stale.
	require.NoError(t, db.Create(&model.ComponentTemplate{
		Key: "fn--ghost", Name: model.JSON(`{"zh-CN":"幽灵"}`),
		Tree: model.JSON(`[]`), Builtin: true,
	}).Error)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/component-templates", nil)
	req.Header.Set("X-Game-ID", "covgame")
	req.Header.Set("X-Env", "dev")
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"stale":true`)
	assert.Contains(t, w.Body.String(), `"fn--ghost"`)
}

// ---- Generator ----

// RegenerateFromContracts: when a collection_query contract with query
// parameters fails to Upsert its query composition template -> log a warning
// only; the overall call still succeeds (slog branch).
func TestRegenerateFromContractsCov_QueryTemplateUpsertFailure(t *testing.T) {
	db := setupV4DB(t)
	h := NewHandler(model.NewComponentTemplateModel(db), model.NewFunctionContractModel(db))

	contracts := []*model.FunctionContract{{
		GameID: "covgame", Env: "dev", FunctionID: "cov.search", Version: "1.0.0",
		Enabled: true, Capability: dbenum.CapabilityCollectionQuery, Execution: "sync",
		InputSchema: model.JSON(`{"type":"object","properties":{"kw":{"type":"string"}}}`),
	}}

	// After dropping the table, upserts for single functions / query compositions / CRUD all fail, but only warnings are logged and no error is returned.
	require.NoError(t, db.Migrator().DropTable("component_templates"))
	require.NoError(t, h.RegenerateFromContracts(context.Background(), contracts))
}
