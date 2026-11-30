package functioninvoke

// GAME-010 slice 3: deterministic unit tests for the D4 automatic convergence loop. No 60s ticker dependency —
// call convergeOne/tick directly with a per-function stub caller returning authoritative envelopes or
// failures, and assert credential state, metering and alert gates. For the rationale on dispatch going
// through the Dispatcher (not Govern), see the converge.go file header.

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/cuihairu/croupier/core/transport"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/gameops"
	"github.com/cuihairu/croupier/internal/svc"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const convergeOpID = "test-game:test-env:demo:018f3b27-5c2e-7b10-8000-000000000010"

// perFuncCaller replays different payloads per FunctionId: the query function (demo.query) returns an
// authoritative envelope, while the business function (demo.durable) returns a retryable failure —
// modeling a real game topology where direct invocation fails but the query surface can answer.
type perFuncCaller struct {
	payloads map[string][]byte
	err      error
}

func (c *perFuncCaller) Call(_ context.Context, msgID uint32, body []byte) (uint32, []byte, error) {
	if c.err != nil {
		return 0, nil, c.err
	}
	switch msgID {
	case protocol.MsgInvokeRequest:
		req := &sdkv1.InvokeRequest{}
		if err := proto.Unmarshal(body, req); err != nil {
			return 0, nil, err
		}
		payload, ok := c.payloads[req.GetFunctionId()]
		if !ok {
			return 0, nil, assert.AnError
		}
		resp := &sdkv1.InvokeResponse{Payload: payload}
		b, merr := proto.Marshal(resp)
		if merr != nil {
			return 0, nil, merr
		}
		return protocol.MsgInvokeResponse, b, nil
	}
	return 0, nil, nil
}

func setupConverger(t *testing.T, caller transport.SessionCaller) (*OperationConverger, *svc.ServiceContext) {
	t.Helper()
	svcCtx, _ := setupDispatchSvc(t, map[string]transport.SessionCaller{"a1": caller})
	require.NoError(t, svcCtx.DB.AutoMigrate(&model.BusinessOperationCredential{}, &model.Alert{}))
	svcCtx.AlertModel = model.NewAlertModel(svcCtx.DB)
	registerDispatchAgent(t, svcCtx.RegistryStore, "a1", "demo.query", "demo.durable")
	return NewOperationConverger(svcCtx, slog.New(slog.NewTextHandler(io.Discard, nil))), svcCtx
}

func insertCredential(t *testing.T, svcCtx *svc.ServiceContext, outcome string, queryHint string) model.BusinessOperationCredential {
	t.Helper()
	cred := model.BusinessOperationCredential{
		GameID: "test-game", Env: "test-env", OperationID: convergeOpID,
		Domain: "demo", FunctionID: "demo.durable",
		RequestFingerprint: "fp", RequestPayload: model.JSON(`{"x":1}`),
		Outcome: outcome, QueryHint: queryHint,
		CreatedAt: time.Now().Add(-time.Hour), UpdatedAt: time.Now().Add(-time.Hour),
	}
	require.NoError(t, svcCtx.DB.Create(&cred).Error)
	return cred
}

func getCredential(t *testing.T, svcCtx *svc.ServiceContext) model.BusinessOperationCredential {
	t.Helper()
	var cred model.BusinessOperationCredential
	require.NoError(t, svcCtx.DB.Where("operation_id = ?", convergeOpID).First(&cred).Error)
	return cred
}

func succeedQueryPayload() map[string][]byte {
	return map[string][]byte{
		"demo.query": []byte(`{"operationId":"` + convergeOpID + `","outcome":"succeeded","gameReceipt":"from-query"}`),
	}
}

func TestConvergeUnknown_QueryEnvelopeConverges(t *testing.T) {
	caller := &perFuncCaller{payloads: succeedQueryPayload()}
	converger, svcCtx := setupConverger(t, caller)
	cred := insertCredential(t, svcCtx, model.BizOpOutcomeUnknown, "demo.query")

	ctx := scopedContext(context.Background(), cred)
	converger.convergeOne(ctx, cred)

	updated := getCredential(t, svcCtx)
	assert.Equal(t, model.BizOpOutcomeSucceeded, updated.Outcome)
	assert.Equal(t, "from-query", updated.GameReceipt)
	assert.Equal(t, 0, updated.QueryAttempts, "权威信封一次收敛，不烧计量")
}

func TestConvergeUnknown_NoQueryHintStaysUnknown(t *testing.T) {
	caller := &perFuncCaller{payloads: succeedQueryPayload()}
	converger, svcCtx := setupConverger(t, caller)
	cred := insertCredential(t, svcCtx, model.BizOpOutcomeUnknown, "")

	converger.convergeOne(scopedContext(context.Background(), cred), cred)
	updated := getCredential(t, svcCtx)
	assert.Equal(t, model.BizOpOutcomeUnknown, updated.Outcome, "未声明查询函数不得自动收敛")
	assert.Equal(t, 0, updated.QueryAttempts)
}

// The direct-call function returns a retryable_failed envelope → the convergence loop replays
// (same snapshot, same ID) → the game returns a succeeded envelope → the credential converges to a
// terminal state and the retry counter increases by 1.
func TestConvergeRetryable_ReplaySameSnapshot(t *testing.T) {
	caller := &perFuncCaller{payloads: map[string][]byte{
		"demo.query":   succeedQueryPayload()["demo.query"],
		"demo.durable": []byte(`{"operationId":"` + convergeOpID + `","outcome":"retryable_failed"}`),
	}}
	converger, svcCtx := setupConverger(t, caller)
	cred := insertCredential(t, svcCtx, model.BizOpOutcomeRetryableFailed, "")

	converger.convergeOne(scopedContext(context.Background(), cred), cred)
	updated := getCredential(t, svcCtx)
	assert.Equal(t, model.BizOpOutcomeRetryableFailed, updated.Outcome, "游戏自报可重试失败保持 retryable_failed")
	assert.Equal(t, 1, updated.RetryAttempts)

	// Once the game side is fixed, the replay returns succeeded.
	caller.payloads["demo.durable"] = []byte(`{"operationId":"` + convergeOpID + `","outcome":"succeeded","gameReceipt":"retry-ok"}`)
	require.NoError(t, svcCtx.DB.Model(&model.BusinessOperationCredential{}).
		Where("operation_id = ?", convergeOpID).
		Update("updated_at", time.Now().Add(-time.Hour)).Error)
	converger.convergeOne(scopedContext(context.Background(), cred), cred)
	updated = getCredential(t, svcCtx)
	assert.Equal(t, model.BizOpOutcomeSucceeded, updated.Outcome)
	assert.Equal(t, 2, updated.RetryAttempts)
	assert.Equal(t, "retry-ok", updated.GameReceipt)
}

// Backoff gate: attempts=1 → 2s backoff; a freshly updated updated_at means no dispatch or metering this round.
func TestConvergeRetryable_BackoffGateSkipsFreshRow(t *testing.T) {
	caller := &perFuncCaller{payloads: succeedQueryPayload()}
	converger, svcCtx := setupConverger(t, caller)
	cred := insertCredential(t, svcCtx, model.BizOpOutcomeRetryableFailed, "")
	require.NoError(t, svcCtx.DB.Model(&model.BusinessOperationCredential{}).
		Where("operation_id = ?", convergeOpID).
		Update("retry_attempts", 1).Error)
	cred.RetryAttempts = 1
	cred.UpdatedAt = time.Now() // just failed; backoff deadline not reached yet

	converger.convergeOne(scopedContext(context.Background(), cred), cred)
	updated := getCredential(t, svcCtx)
	assert.Equal(t, model.BizOpOutcomeRetryableFailed, updated.Outcome)
	assert.Equal(t, 1, updated.RetryAttempts, "退避未到点不派发不计量")
}

// Query exhaustion: all 10 rounds fail → the credential stays unknown (never invent a terminal state),
// an alert is recorded, and ListConvergeable stops returning it.
func TestConvergeExhaustion_NeverInventsTerminalAndAlerts(t *testing.T) {
	caller := &perFuncCaller{payloads: map[string][]byte{}, err: context.DeadlineExceeded}
	converger, svcCtx := setupConverger(t, caller)
	insertCredential(t, svcCtx, model.BizOpOutcomeUnknown, "demo.query")

	for i := 0; i < model.BizOpQueryAttemptsMax; i++ {
		current := getCredential(t, svcCtx)
		require.NoError(t, svcCtx.DB.Model(&model.BusinessOperationCredential{}).
			Where("operation_id = ?", convergeOpID).
			Update("updated_at", time.Now().Add(-time.Hour)).Error)
		current.UpdatedAt = time.Now().Add(-time.Hour)
		converger.convergeOne(scopedContext(context.Background(), current), current)
		after := getCredential(t, svcCtx)
		require.Equal(t, i+1, after.QueryAttempts, "每轮查询计量一次")
	}

	updated := getCredential(t, svcCtx)
	assert.Equal(t, model.BizOpOutcomeUnknown, updated.Outcome, "查询耗尽仍 unknown")
	var alerts []model.Alert
	require.NoError(t, svcCtx.DB.Where("alert_id = ?", "bizop-exhausted-"+convergeOpID).Find(&alerts).Error)
	require.Len(t, alerts, 1, "耗尽必须落告警")
	assert.Equal(t, "business_operation_converge_exhausted", alerts[0].Type)

	// Exhausted credentials are no longer converged automatically.
	rows, err := gameops.NewCredentialStore(svcCtx.DB).ListConvergeable(context.Background(), "test-game", "test-env", 10)
	require.NoError(t, err)
	assert.Empty(t, rows)
}

// tick only processes rows returned by ListConvergeable; terminal rows are left untouched.
func TestConvergeTick_TerminalRowUntouched(t *testing.T) {
	caller := &perFuncCaller{payloads: succeedQueryPayload()}
	converger, svcCtx := setupConverger(t, caller)
	// Settle a terminal envelope directly (without the convergence loop), then run tick.
	store := gameops.NewCredentialStore(svcCtx.DB)
	insertCredential(t, svcCtx, model.BizOpOutcomePending, "demo.query")
	_, _, err := store.ApplyEnvelope(context.Background(), "test-game", "test-env", convergeOpID, &gameops.GameOperationResult{
		OperationID: convergeOpID, Outcome: gameops.EnvelopeOutcomeSucceeded, GameReceipt: "original",
	})
	require.NoError(t, err)

	converger.tick(context.Background())
	updated := getCredential(t, svcCtx)
	assert.Equal(t, model.BizOpOutcomeSucceeded, updated.Outcome)
	assert.Equal(t, "original", updated.GameReceipt, "终态凭据不得被收敛循环改写")
}

func TestRetryBackoffCap(t *testing.T) {
	assert.Equal(t, time.Second, retryBackoff(0))
	assert.Equal(t, 2*time.Second, retryBackoff(1))
	assert.Equal(t, 16*time.Second, retryBackoff(4))
	assert.Equal(t, retryBackoffCap, retryBackoff(20))
}
