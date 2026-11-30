package ops

// GAME-010 slice 4: route-level cases for the business-operation credential ops
// surface (GET query / POST cancel-confirm). Scopes are injected by the scope
// middleware (GameDBMiddleware in production); the cancel invoker is stubbed
// (D5 dispatch semantics are covered in the gameops/functioninvoke package; this
// file verifies the HTTP contract mapping: 200 view / 404 / the two 409 state
// conflicts / 503 channel unavailable).

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/gameops"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
	gosqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const durableOpsOpID = "cg:env-a:demo:018f3b27-5c2e-7b10-8000-0000000000ab"

// stubOpsCancelInvoker replays a scripted envelope or error (injected at the HTTP layer).
type stubOpsCancelInvoker struct {
	payload json.RawMessage
	err     error
	calls   int
}

func (s *stubOpsCancelInvoker) InvokeCancel(_ context.Context, _ string, _ []byte, _, _, _ string) (json.RawMessage, error) {
	s.calls++
	return s.payload, s.err
}

func newDurableOpsTestEnv(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(gosqlite.Open("file:"+t.Name()+"?mode=memory&cache=private"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.BusinessOperationCredential{}))
	svcCtx := &svc.ServiceContext{DB: db}

	r := gin.New()
	// Equivalent of GameDBMiddleware's production scope injection + audit username.
	r.Use(func(c *gin.Context) {
		ctx := svc.WithGameScope(c.Request.Context(), svc.GameScope{GameID: "cg", Env: "env-a"})
		c.Request = c.Request.WithContext(ctx)
		c.Set("username", "bob")
		c.Next()
	})
	h := NewDurableOpsHandler(svcCtx)
	r.GET("/business-operations/:operationId", h.DurableCredentialGet)
	r.POST("/business-operations/:operationId/cancel", h.DurableCredentialCancel)
	return r, db
}

func seedDurableCredential(t *testing.T, db *gorm.DB, outcome, cancelHint string, withResult bool) {
	t.Helper()
	store := gameops.NewCredentialStore(db)
	_, _, err := store.Register(context.Background(), "cg", "env-a", durableOpsOpID, "demo.durable", "fp-ops", []byte(`{"x":1}`), "alice", "demo.query", cancelHint)
	require.NoError(t, err)
	updates := map[string]interface{}{"outcome": outcome}
	if withResult {
		updates["game_receipt"] = "receipt-original"
		updates["result_json"] = model.JSON(`{"granted":true}`)
	}
	require.NoError(t, db.Model(&model.BusinessOperationCredential{}).Where("operation_id = ?", durableOpsOpID).Updates(updates).Error)
}

func TestDurableCredentialGet_ViewAndNotFound(t *testing.T) {
	r, db := newDurableOpsTestEnv(t)
	seedDurableCredential(t, db, model.BizOpOutcomeUnknown, "demo.cancel", true)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/business-operations/"+durableOpsOpID, nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var view gameops.CredentialReconcile
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &view))
	assert.Equal(t, durableOpsOpID, view.OperationID)
	assert.Equal(t, model.BizOpOutcomeUnknown, view.Outcome)
	assert.Equal(t, "receipt-original", view.GameReceipt)
	assert.JSONEq(t, `{"granted":true}`, string(view.Result))

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/business-operations/cg:env-a:demo:018f3b27-5c2e-7b10-8000-0000000000ff", nil))
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Contains(t, w.Body.String(), "not_found")
}

// Game confirms canceled → 200 + credential migration (D5's only canceled path).
func TestDurableCredentialCancel_GameConfirmed(t *testing.T) {
	r, db := newDurableOpsTestEnv(t)
	seedDurableCredential(t, db, model.BizOpOutcomePending, "demo.cancel", false)
	stub := &stubOpsCancelInvoker{payload: json.RawMessage(`{"operationId":"` + durableOpsOpID + `","requestFingerprint":"fp-ops","outcome":"canceled","gameReceipt":"cancel-ok"}`)}
	restore := swapCancelInvoker(t, stub)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/business-operations/"+durableOpsOpID+"/cancel", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var view gameops.CredentialReconcile
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &view))
	assert.Equal(t, model.BizOpOutcomeCanceled, view.Outcome)
	assert.Equal(t, "cancel-ok", view.GameReceipt)
	assert.Equal(t, 1, stub.calls)

	var row model.BusinessOperationCredential
	require.NoError(t, db.Where("operation_id = ?", durableOpsOpID).First(&row).Error)
	assert.Equal(t, model.BizOpOutcomeCanceled, row.Outcome)
	_ = restore
}

// cancel_failed → 200 + original result preserved (the response honestly reports
// cancel_failed instead of claiming a rollback; the envelope's own receipt must not
// overwrite the original business result — compensation references the original credential).
func TestDurableCredentialCancel_CancelFailedKeepsResult(t *testing.T) {
	r, db := newDurableOpsTestEnv(t)
	seedDurableCredential(t, db, model.BizOpOutcomeUnknown, "demo.cancel", true)
	stub := &stubOpsCancelInvoker{payload: json.RawMessage(`{"operationId":"` + durableOpsOpID + `","requestFingerprint":"fp-ops","outcome":"cancel_failed","gameReceipt":"cancel-attempt","result":{"rolledBack":true}}`)}
	swapCancelInvoker(t, stub)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/business-operations/"+durableOpsOpID+"/cancel", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var view gameops.CredentialReconcile
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &view))
	assert.Equal(t, model.BizOpOutcomeCancelFailed, view.Outcome)
	assert.Equal(t, "receipt-original", view.GameReceipt, "视图回原回执")
	assert.JSONEq(t, `{"granted":true}`, string(view.Result), "视图回原 result")

	var row model.BusinessOperationCredential
	require.NoError(t, db.Where("operation_id = ?", durableOpsOpID).First(&row).Error)
	assert.Equal(t, "receipt-original", row.GameReceipt, "取消失败保留原回执")
	assert.JSONEq(t, `{"granted":true}`, string(row.ResultJSON), "取消失败保留原 result")
}

// Terminal credential (succeeded) → 409 cancel_not_applicable, no dispatch (contract
// §5: revocation goes through compensation/a new revocation operationId).
func TestDurableCredentialCancel_TerminalRefused(t *testing.T) {
	r, db := newDurableOpsTestEnv(t)
	seedDurableCredential(t, db, model.BizOpOutcomeSucceeded, "demo.cancel", true)
	stub := &stubOpsCancelInvoker{}
	swapCancelInvoker(t, stub)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/business-operations/"+durableOpsOpID+"/cancel", nil))
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "cancel_not_applicable")
	assert.Equal(t, 0, stub.calls)
}

// No cancel function declared → 409 cancel_not_supported, no dispatch.
func TestDurableCredentialCancel_NoHintRefused(t *testing.T) {
	r, db := newDurableOpsTestEnv(t)
	seedDurableCredential(t, db, model.BizOpOutcomePending, "", false)
	stub := &stubOpsCancelInvoker{}
	swapCancelInvoker(t, stub)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/business-operations/"+durableOpsOpID+"/cancel", nil))
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "cancel_not_supported")
	assert.Equal(t, 0, stub.calls)
}

// invoker dispatch failure → 500 passed through as-is, credential untouched (the
// confirm can be retried; do not falsely report cancel_failed).
func TestDurableCredentialCancel_DispatchFailureIntact(t *testing.T) {
	r, db := newDurableOpsTestEnv(t)
	seedDurableCredential(t, db, model.BizOpOutcomePending, "demo.cancel", false)
	stub := &stubOpsCancelInvoker{err: context.DeadlineExceeded}
	swapCancelInvoker(t, stub)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/business-operations/"+durableOpsOpID+"/cancel", nil))
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "internal_error")

	var row model.BusinessOperationCredential
	require.NoError(t, db.Where("operation_id = ?", durableOpsOpID).First(&row).Error)
	assert.Equal(t, model.BizOpOutcomePending, row.Outcome)
}

// Dispatcher not wired → 503 channel unavailable (not a successful cancel).
func TestDurableCredentialCancel_NilDispatcher503(t *testing.T) {
	_, db := newDurableOpsTestEnv(t)
	seedDurableCredential(t, db, model.BizOpOutcomePending, "demo.cancel", false)
	// Production invoker (svcCtx.Dispatcher is nil) → blocked first by the handler
	// guard before ConfirmCancellation.
	h := NewDurableOpsHandler(&svc.ServiceContext{DB: db})
	r2 := gin.New()
	r2.Use(func(c *gin.Context) {
		ctx := svc.WithGameScope(c.Request.Context(), svc.GameScope{GameID: "cg", Env: "env-a"})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	r2.POST("/business-operations/:operationId/cancel", h.DurableCredentialCancel)

	w := httptest.NewRecorder()
	r2.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/business-operations/"+durableOpsOpID+"/cancel", nil))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Contains(t, w.Body.String(), "service_unavailable")
}

func swapCancelInvoker(t *testing.T, stub gameops.CancelInvoker) func() {
	t.Helper()
	original := newCancelInvoker
	newCancelInvoker = func(_ *svc.ServiceContext) gameops.CancelInvoker { return stub }
	t.Cleanup(func() { newCancelInvoker = original })
	return func() { newCancelInvoker = original }
}
