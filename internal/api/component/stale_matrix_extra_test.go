// Fill gaps in component package branches: the computeStaleKeys full capability
// matrix, Regenerate error propagation, and seed-demo-constants missing-table
// failures.
package component

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/gin-gonic/gin"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var staleDBSeq atomic.Int64

func newStaleDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:stalemtx%d?mode=memory&cache=shared", staleDBSeq.Add(1))
	db, err := gorm.Open(gsqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.ComponentTemplate{},
		&model.FunctionContract{},
		&model.ResourceCapability{},
		&model.CapabilitySemantics{},
	))
	return db
}

func seedStaleContracts(t *testing.T, db *gorm.DB) {
	t.Helper()
	contracts := []*model.FunctionContract{
		{GameID: "demo", Env: "dev", FunctionID: "player.list", ResourceKey: "player", Capability: dbenum.CapabilityCollectionQuery, Enabled: true,
			InputSchema:  model.JSON(`{"type":"object","properties":{"kw":{"type":"string"}}}`),
			OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array"}}}`)},
		{GameID: "demo", Env: "dev", FunctionID: "player.get", ResourceKey: "player", Capability: dbenum.CapabilityItemQuery, Enabled: true,
			InputSchema:  model.JSON(`{"type":"object","properties":{"id":{"type":"string"}}}`),
			OutputSchema: model.JSON(`{"type":"object"}`)},
		{GameID: "demo", Env: "dev", FunctionID: "player.create", ResourceKey: "player", Capability: dbenum.CapabilityCreate, Enabled: true},
		{GameID: "demo", Env: "dev", FunctionID: "player.update", ResourceKey: "player", Capability: dbenum.CapabilityUpdate, Enabled: true},
		{GameID: "demo", Env: "dev", FunctionID: "player.delete", ResourceKey: "player", Capability: dbenum.CapabilityDelete, Enabled: true},
		// Trigger each continue/fallback branch: empty function ID, empty resource key, unknown capability
		{GameID: "demo", Env: "dev", FunctionID: " ", Capability: dbenum.CapabilityAction, Enabled: true},
		{GameID: "demo", Env: "dev", FunctionID: "mystery.fn", Capability: dbenum.CapabilityUnknown, Enabled: true},
		{GameID: "demo", Env: "dev", FunctionID: "search.log", Capability: dbenum.CapabilityCollectionQuery, Enabled: true,
			InputSchema:  model.JSON(`{"type":"object","properties":{"kw":{"type":"string"}}}`),
			OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array"}}}`)},
	}
	for i := range contracts {
		require.NoError(t, db.Create(contracts[i]).Error)
	}
}

func loadStaleContracts(t *testing.T, db *gorm.DB) []*model.FunctionContract {
	t.Helper()
	var contracts []*model.FunctionContract
	require.NoError(t, db.Where("game_id = ? AND env = ?", "demo", "dev").Find(&contracts).Error)
	require.NotEmpty(t, contracts)
	return contracts
}

// Contracts per capability + builtin templates -> all computeStaleKeys branches
// (capability switch, resource grouping, CRUD combinations, stale marking, and
// no false staleness for freshly generated templates).
func TestComputeStaleKeysFullMatrix(t *testing.T) {
	db := newStaleDB(t)
	seedStaleContracts(t, db)
	h := NewHandler(model.NewComponentTemplateModel(db), model.NewFunctionContractModel(db))
	contracts := loadStaleContracts(t, db)
	require.NoError(t, h.RegenerateFromContracts(context.Background(), contracts))

	items, total, err := h.model.List(context.Background(), model.ComponentTemplateListOptions{
		PaginationOptions: model.PaginationOptions{Page: 1, PageSize: 100},
	})
	require.NoError(t, err)
	require.Positive(t, total)

	// Freshly generated -> no stale expected
	stale := h.computeStaleKeys(context.Background(), "demo", "dev", items)
	assert.Empty(t, stale, "刚生成的 builtin 模板不应 stale")

	// Tamper with one builtin template tree -> stale
	tampered := items[0]
	require.NoError(t, db.Model(&model.ComponentTemplate{}).Where("key = ?", tampered.Key).
		Update("tree", model.JSON(`[{"id":"x","type":"text","props":{}}]`)).Error)
	items2, _, err := h.model.List(context.Background(), model.ComponentTemplateListOptions{
		PaginationOptions: model.PaginationOptions{Page: 1, PageSize: 100},
	})
	require.NoError(t, err)
	stale2 := h.computeStaleKeys(context.Background(), "demo", "dev", items2)
	assert.True(t, stale2[tampered.Key], "被篡改的模板应标记 stale")
}

// List with scope headers -> computeStaleKeys wiring (200 at the handler layer).
func TestListWithStaleHeaders(t *testing.T) {
	db := newStaleDB(t)
	seedStaleContracts(t, db)
	h := NewHandler(model.NewComponentTemplateModel(db), model.NewFunctionContractModel(db))
	contracts := loadStaleContracts(t, db)
	require.NoError(t, h.RegenerateFromContracts(context.Background(), contracts))

	gin.SetMode(gin.TestMode)
	r := gin.New()
	h.Register(r.Group("/api/v1/component-templates"))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/component-templates", nil)
	req.Header.Set("X-Game-ID", "demo")
	req.Header.Set("X-Env", "dev")
	r.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code)
	var resp struct {
		Items []TemplateDTO `json:"items"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.NotEmpty(t, resp.Items)
}

// seed-demo-constants with a missing table: Create fails -> 500 error response.
func TestSeedDemoConstantsCreateFailure(t *testing.T) {
	db := setupV4DB(t)
	require.NoError(t, db.Migrator().DropTable(&model.ComponentTemplate{}))
	h := NewHandler(model.NewComponentTemplateModel(db), nil)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h.Register(r.Group("/api/v1/component-templates"))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/component-templates/seed-demo-constants", nil))
	assert.Equal(t, 500, w.Code)
}

// When writing a builtin template fails during Regenerate (missing table): the
// generator warns per item but does not abort as a whole (intended behavior: a
// single failure only calls WarnContext and Regenerate still returns 200).
func TestRegenerateContractError(t *testing.T) {
	db := setupV4DB(t)
	seedStaleContracts(t, db)
	h := NewHandler(model.NewComponentTemplateModel(db), model.NewFunctionContractModel(db))
	require.NoError(t, db.Migrator().DropTable(&model.ComponentTemplate{}))
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h.Register(r.Group("/api/v1/component-templates"))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/component-templates/regenerate", nil))
	assert.Equal(t, 200, w.Code, "单条写入失败只告警，整体不中断")
}
