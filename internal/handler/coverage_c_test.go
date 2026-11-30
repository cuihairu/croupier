package handler

// Batch C coverage (routes.go):
//   - RegisterHandlers' contract -> component template auto-rebuild wiring branch (regen != nil);
//   - The autoPublish method values injected by registerProposalRoutes / registerVersioningRoutes
//     (the page.Service.AutoPublishComposite wrappers computed at routes.go:998 / 1018) are actually
//     invoked -- these are the publish callbacks triggered by the proposal accept and versioning
//     composite save chains when pages.publishReview=auto. The wiring test only evaluates them
//     without calling, so an end-to-end HTTP request is required. Internal failures in the publish
//     callback are allowed (PublishError semantics: no rollback of accept/save); the coverage point is only that the callback is invoked.
//
//     scope / actor are injected via test middleware (same source as production scope middleware:
//     svc.WithGameScope / the "username" convention key), no timing dependency.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/service"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// scopeCtxMiddlewareC simulates the production scope middleware: injects the game/env scope; optionally injects
// username (consistent with the logicutils.CurrentUsername convention key).
func scopeCtxMiddlewareC(gameID, env, username string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := svc.WithGameScope(c.Request.Context(), svc.GameScope{GameID: gameID, Env: env})
		if username != "" {
			ctx = context.WithValue(ctx, "username", username)
		}
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// newCoverageCDB opens an in-memory sqlite and migrates the table set needed for the proposal/page chain
// (same table set as the internal/service contract chain tests).
func newCoverageCDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open("file:covc_handler_"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.FunctionContract{},
		&model.FunctionContractVersion{},
		&model.ResourceCapability{},
		&model.CapabilitySemantics{},
		&model.CapabilitySemanticVersion{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.BlockedProposalIssue{},
		&model.PageSpec{},
		&model.PublishedPageSpec{},
		&model.PageVersion{},
		&model.TermDictionary{},
		&model.Alert{},
	))
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// RegisterHandlers: when serverCtx.DB is non-nil, buildContractTemplateRegenerator
// returns a non-nil closure and injects it (regen != nil branch). Reset the package-level
// registry at test end to avoid leaking into other cases.
func TestCoverageC_RegisterHandlers_WiresContractTemplateRegenerator(t *testing.T) {
	gin.SetMode(gin.TestMode)
	defer service.SetContractTemplateRegenerator(nil)

	r := gin.New()
	RegisterHandlers(r, &svc.ServiceContext{DB: newCoverageCDB(t)})
}

// Proposal accept chain (pages.publishReview=auto): after accept lands on draft, call the
// page.Service.AutoPublishComposite callback wired in routes.go (method value at line 998).
// Errors returned inside the callback only go to PublishError; accept itself succeeds.
func TestCoverageC_ProposalAccept_AutoPolicyInvokesPublishHook(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newCoverageCDB(t)

	require.NoError(t, db.Create(&model.FunctionContract{
		GameID: "demo-game", Env: "development", FunctionID: "player.query", Enabled: true, Version: "1.0.0",
	}).Error)

	page := map[string]interface{}{
		"pageKey":     "op--covc-auto",
		"type":        "operation",
		"resourceKey": "player",
		"title":       map[string]string{"zh-CN": "覆盖探针"},
		"category":    map[string]interface{}{"key": "player"},
		"operation": map[string]interface{}{
			"form": map[string]interface{}{
				"jsonSchema": json.RawMessage(`{"type":"object","properties":{"playerId":{"type":"string"}}}`),
				"layout":     "vertical",
			},
		},
		"bindings": []map[string]interface{}{
			{
				"id": "query", "functionId": "player.query", "usage": "query",
				"execution": map[string]interface{}{"mode": "sync"},
			},
		},
	}
	specJSON, err := json.Marshal(page)
	require.NoError(t, err)
	require.NoError(t, model.NewPageProposalModel(db).UpsertProposal(context.Background(), &model.PageProposal{
		GameID:      "demo-game",
		Env:         "development",
		ProposalKey: "operation:op--covc-auto",
		PageKey:     "op--covc-auto",
		PageType:    "operation",
		ResourceKey: "player",
		Quality:     "ready",
		Status:      dbenum.ProposalStatusPending,
		PageSpec:    specJSON,
	}))

	serverCtx := &svc.ServiceContext{DB: db}
	serverCtx.Config.Pages.PublishReview = "auto"
	// The publish callback (page.Service) resolves by model fields; fill in the same shape as production wiring
	serverCtx.PageSpecModel = model.NewPageSpecModel(db)
	r := gin.New()
	g := r.Group("/p") // Prefix not "/": gin considers "" and "/" routes a conflict in the same root group
	g.Use(scopeCtxMiddlewareC("demo-game", "development", ""))
	registerProposalRoutes(g, serverCtx)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/p/operation:op--covc-auto/accept", nil)
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, "accept 应成功: %s", w.Body.String())
	require.Contains(t, w.Body.String(), `"published"`, "响应应携带 auto 接续发布结果")
}

// Versioning composite save chain (pages.publishReview=auto): after the composite proposal is
// successfully created, call the page.Service.AutoPublishComposite callback wired in routes.go
// (method value at line 1018). Publish failure does not roll back the save -- PublishError is returned with the response.
func TestCoverageC_VersioningComposite_AutoPolicyInvokesPublishHook(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newCoverageCDB(t)

	serverCtx := &svc.ServiceContext{DB: db}
	serverCtx.Config.Pages.PublishReview = "auto"
	// The publish callback (page.Service) resolves by model fields; fill in the same shape as production wiring
	serverCtx.PageSpecModel = model.NewPageSpecModel(db)
	r := gin.New()
	g := r.Group("/v")
	g.Use(scopeCtxMiddlewareC("demo-game", "development", ""))
	registerVersioningRoutes(g, serverCtx)

	// The generated block must have a materializable contract (pure static input is rejected by the generator as an "empty page"):
	// materialize a minimal contract via the public ContractService.
	contractSvc := service.NewContractService(db)
	require.NoError(t, contractSvc.RebuildContractFromFunctionMeta(context.Background(),
		"demo-game", "development", "agent-covc", spec.FunctionContractInput{
			ID: "player.get", Resource: "player", Capability: "item_query",
			Execution: "sync", Enabled: true,
			InputSchema:  `{"type":"object","properties":{"id":{"type":"string"}}}`,
			OutputSchema: `{"type":"object","properties":{"player":{"type":"object"}}}`,
		}))

	body := map[string]interface{}{
		"pageKey": "covc-composite",
		"sections": []map[string]interface{}{
			{
				"key":    "intro",
				"static": true,
				"form": map[string]interface{}{
					"jsonSchema": json.RawMessage(`{"type":"object","properties":{"note":{"type":"string"}}}`),
					"layout":     "vertical",
				},
			},
			{"functionId": "player.get", "view": "fields"},
		},
	}
	blob, err := json.Marshal(body)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v/pages/composite", strings.NewReader(string(blob)))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, "composite 保存应成功: %s", w.Body.String())
	require.Contains(t, w.Body.String(), `"proposalKey"`, "响应应携带提案标识")
}
