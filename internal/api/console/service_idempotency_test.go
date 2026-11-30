// Coverage target: server-side idempotency for page binding execution (D4 safe
// retry) -- the Idempotency-Key header makes the same execution intent dispatch
// exactly once inside the placeholder window: a completed run replays the stored
// result, an in-flight run yields a 409 with an unknown result, and a mis-reused
// key yields a 409; with no key the behavior is exactly that of the existing
// non-idempotent path.
// Acceptance surface: success, pending approval, failure (unknown result), success
// after a timeout (a retry picks up the landed result), repeated submission; and a
// replay writes no duplicate audit or execution trail (one action, one execution
// record).
package console

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/approvals"
)

const idemInputSchema = `{"type":"object","properties":{"keyword":{"type":"string"}}}`
const idemOutputSchema = `{"type":"object","properties":{"items":{"type":"array"},"total":{"type":"number"}}}`

// countingConsoleCaller counts calls: asserts that "a replay does not dispatch side
// effects again".
type countingConsoleCaller struct {
	payload []byte
	err     error
	calls   int
}

func (c *countingConsoleCaller) Call(ctx context.Context, msgID uint32, reqBody []byte) (uint32, []byte, error) {
	c.calls++
	inner := fakeConsoleSessionCaller{payload: c.payload, err: c.err}
	return inner.Call(ctx, msgID, reqBody)
}

// idemContext builds a renderer context for the same logical action (under the same
// key the bytes must match).
func idemContext(keyword string) ConsoleBindingExecutionContext {
	raw, _ := json.Marshal(map[string]string{"keyword": keyword})
	return ConsoleBindingExecutionContext{Form: json.RawMessage(raw)}
}

func TestExecuteBindingIdempotency_SuccessThenReplay(t *testing.T) {
	service, ctx, auditStore := newConsoleTestServiceWithAudit(t, "function:invoke", "player:query")
	w := attachExecutionLogWriter(t, service.svcCtx)
	require.NoError(t, seedConsolePublishedPageWithSchema(service.svcCtx, ctx, idemInputSchema, idemOutputSchema))
	caller := &countingConsoleCaller{payload: []byte(`{"items":[],"total":0}`)}
	service.svcCtx.Dispatcher.SetSessionResolver(fakeConsoleSessionResolver{caller: caller})

	req := &ConsoleExecuteBindingRequest{
		PageKey:        "player.manage",
		BindingID:      "player.query",
		Context:        idemContext("k1"),
		IdempotencyKey: "retry-1",
	}
	first, err := service.ExecuteBinding(ctx, req)
	require.NoError(t, err)
	assert.False(t, first.Replayed, "首次执行不是重放")
	assert.Equal(t, spec.PageExecutionKindSync, first.Result.Kind)
	require.NotEmpty(t, first.Result.RequestID)
	assert.Equal(t, 1, caller.calls)

	// Repeated submission (same key, same context): replays the stored result without
	// re-dispatching or duplicating the audit/execution trail.
	second, err := service.ExecuteBinding(ctx, req)
	require.NoError(t, err)
	assert.True(t, second.Replayed, "同 key 重复提交应重放")
	assert.Equal(t, first.Result.RequestID, second.Result.RequestID, "重放返回同一请求 id")
	assert.JSONEq(t, string(first.Result.Data), string(second.Result.Data))
	assert.Equal(t, 1, caller.calls, "重放不得再次下发执行")

	// One action, one audit record, one execution trail entry.
	records, total, err := auditStore.List(audit.AuditFilter{EventType: []audit.AuditEventType{audit.EventPageExecute}}, audit.AuditPage{PageSize: 20})
	require.NoError(t, err)
	assert.Equal(t, 1, total, "重放不得重复写审计链")
	require.Len(t, records, 1)
	assert.Equal(t, "success", records[0].Outcome)

	w.Stop()
	var logs []model.ExecutionLog
	require.NoError(t, service.svcCtx.DB.Find(&logs).Error)
	assert.Len(t, logs, 1, "重放不得重复写执行留痕")

	// The placeholder row has been updated with completed status and result JSON.
	rec, err := model.NewPageExecuteIdempotencyModel(service.svcCtx.DB).
		Find(ctx, "demo-game", "development", "player.manage", "player.query", "retry-1")
	require.NoError(t, err)
	require.NotNil(t, rec)
	assert.Equal(t, model.PageExecuteIdempotencyCompleted, rec.Status)
	assert.Equal(t, "console_tester", rec.Actor)
	assert.Equal(t, "player.query", rec.FunctionID)
	assert.NotEmpty(t, rec.RequestHash)
	var stored spec.PageExecutionResult
	require.NoError(t, json.Unmarshal(rec.Result, &stored))
	assert.Equal(t, first.Result.RequestID, stored.RequestID)
}

// TestExecuteBindingIdempotency_NoKeyUnchanged: without a key the behavior is exactly
// as before — two submissions with the same context both dispatch for real (idempotency
// is not enabled and does not block normal repeated execution).
func TestExecuteBindingIdempotency_NoKeyUnchanged(t *testing.T) {
	service, ctx, _ := newConsoleTestServiceWithAudit(t, "function:invoke", "player:query")
	require.NoError(t, seedConsolePublishedPageWithSchema(service.svcCtx, ctx, idemInputSchema, idemOutputSchema))
	caller := &countingConsoleCaller{payload: []byte(`{"items":[],"total":0}`)}
	service.svcCtx.Dispatcher.SetSessionResolver(fakeConsoleSessionResolver{caller: caller})

	req := &ConsoleExecuteBindingRequest{PageKey: "player.manage", BindingID: "player.query", Context: idemContext("k1")}
	first, err := service.ExecuteBinding(ctx, req)
	require.NoError(t, err)
	assert.False(t, first.Replayed)
	second, err := service.ExecuteBinding(ctx, req)
	require.NoError(t, err)
	assert.False(t, second.Replayed, "无 key 不启用幂等")
	assert.NotEqual(t, first.Result.RequestID, second.Result.RequestID, "两次独立执行各自产生请求 id")
	assert.Equal(t, 2, caller.calls, "无 key 时重复提交仍真实下发")

	var rows int64
	require.NoError(t, service.svcCtx.DB.Model(&model.PageExecuteIdempotency{}).Count(&rows).Error)
	assert.Zero(t, rows, "无 key 时不得写入幂等表")
}

// TestExecuteBindingIdempotency_DifferentPayloadRejected: same key but different
// request payload = key mis-reuse (409 idempotency_key_reused): no replay, no
// placeholder; executing with a different key works normally.
func TestExecuteBindingIdempotency_DifferentPayloadRejected(t *testing.T) {
	service, ctx, _ := newConsoleTestServiceWithAudit(t, "function:invoke", "player:query")
	require.NoError(t, seedConsolePublishedPageWithSchema(service.svcCtx, ctx, idemInputSchema, idemOutputSchema))
	caller := &countingConsoleCaller{payload: []byte(`{"items":[],"total":0}`)}
	service.svcCtx.Dispatcher.SetSessionResolver(fakeConsoleSessionResolver{caller: caller})

	base := &ConsoleExecuteBindingRequest{PageKey: "player.manage", BindingID: "player.query", Context: idemContext("k1"), IdempotencyKey: "dup-1"}
	_, err := service.ExecuteBinding(ctx, base)
	require.NoError(t, err)
	assert.Equal(t, 1, caller.calls)

	other := &ConsoleExecuteBindingRequest{PageKey: "player.manage", BindingID: "player.query", Context: idemContext("k2"), IdempotencyKey: "dup-1"}
	_, err = service.ExecuteBinding(ctx, other)
	require.Error(t, err)
	assert.Equal(t, "idempotency_key_reused", err.(*errorx.CodeError).ErrorCode())
	assert.Equal(t, 1, caller.calls, "键误复用不得下发执行")

	// A new key executes normally (the previous placeholder did not pollute later actions).
	next := &ConsoleExecuteBindingRequest{PageKey: "player.manage", BindingID: "player.query", Context: idemContext("k2"), IdempotencyKey: "dup-2"}
	third, err := service.ExecuteBinding(ctx, next)
	require.NoError(t, err)
	assert.False(t, third.Replayed)
	assert.Equal(t, 2, caller.calls)
}

// TestExecuteBindingIdempotency_InUseAfterFailedDispatch: when dispatch fails
// (timeout/interruption) the result is unknown — the placeholder stays running, a retry
// with the same key returns 409 idempotency_key_in_use, telling the caller to retry the
// same request later rather than blindly rerunning with a fresh key.
func TestExecuteBindingIdempotency_InUseAfterFailedDispatch(t *testing.T) {
	service, ctx, auditStore := newConsoleTestServiceWithAudit(t, "function:invoke", "player:query")
	require.NoError(t, seedConsolePublishedPageWithSchema(service.svcCtx, ctx, idemInputSchema, idemOutputSchema))
	caller := &countingConsoleCaller{err: assert.AnError}
	service.svcCtx.Dispatcher.SetSessionResolver(fakeConsoleSessionResolver{caller: caller})

	req := &ConsoleExecuteBindingRequest{PageKey: "player.manage", BindingID: "player.query", Context: idemContext("k1"), IdempotencyKey: "unknown-1"}
	_, err := service.ExecuteBinding(ctx, req)
	require.Error(t, err)
	assert.Equal(t, 1, caller.calls)

	_, err = service.ExecuteBinding(ctx, req)
	require.Error(t, err)
	assert.Equal(t, "idempotency_key_in_use", err.(*errorx.CodeError).ErrorCode())
	assert.Equal(t, 1, caller.calls, "结果未知期间不得再次下发")

	// Both attempts leave an audit record (a rejection is still a request, like a gate
	// failure), but only the first attempt dispatched side effects.
	records, total, err := auditStore.List(audit.AuditFilter{EventType: []audit.AuditEventType{audit.EventPageExecute}}, audit.AuditPage{PageSize: 20})
	require.NoError(t, err)
	assert.Equal(t, 2, total, "两次提交各留一条审计，均不重复下发")
	require.Len(t, records, 2)
	for _, record := range records {
		assert.Equal(t, "failure", record.Outcome)
	}
}

// TestDraftExecuteBindingIdempotency_ApprovalOnce: the approval gate is idempotency-
// protected too — a repeated submission with the same key replays the same approval ID
// without creating a second approval (no duplicate tickets from resubmission).
func TestDraftExecuteBindingIdempotency_ApprovalOnce(t *testing.T) {
	service, ctx, _ := newConsoleTestServiceWithAudit(t, "function:invoke", "player:query")
	store := approvals.NewMemStore()
	service.svcCtx.ApprovalsStore = store
	require.NoError(t, seedDraftApprovingContract(service.svcCtx, ctx))

	req := draftTableRequest("draft--idem-approval", "player.list")
	req.IdempotencyKey = "approval-1"
	first, err := service.ExecuteDraftCompositeBinding(ctx, req)
	require.NoError(t, err)
	assert.False(t, first.Replayed)
	assert.Equal(t, spec.PageExecutionKindApproval, first.Result.Kind)
	require.NotEmpty(t, first.Result.ApprovalID)

	second, err := service.ExecuteDraftCompositeBinding(ctx, req)
	require.NoError(t, err)
	assert.True(t, second.Replayed)
	assert.Equal(t, first.Result.ApprovalID, second.Result.ApprovalID, "重放返回同一审批单号")
	assert.Equal(t, first.Result.RequestID, second.Result.RequestID)

	stored, total, err := store.List(approvals.Filter{}, approvals.Page{Page: 1, Size: 50})
	require.NoError(t, err)
	assert.Equal(t, 1, total, "重复提交不得创建第二条审批单")
	assert.Len(t, stored, 1)
}

// TestExecuteBindingHandlerIdempotencyHeader covers header wiring: the Idempotency-Key
// header is normalized by the handler and feeds server-side idempotency; an invalid
// header is treated as absent and does not block execution.
func TestExecuteBindingHandlerIdempotencyHeader(t *testing.T) {
	service, ctx, _ := newConsoleTestServiceWithAudit(t, "function:invoke", "player:query")
	require.NoError(t, seedConsolePublishedPageWithSchema(service.svcCtx, ctx, idemInputSchema, idemOutputSchema))
	caller := &countingConsoleCaller{payload: []byte(`{"items":[],"total":0}`)}
	service.svcCtx.Dispatcher.SetSessionResolver(fakeConsoleSessionResolver{caller: caller})
	handler := NewHandler(service)

	const execBody = `{"context":{"form":{"keyword":"alice"}}}`
	execute := func(idemHeader string) *httptest.ResponseRecorder {
		req := newGinRequest(http.MethodPost,
			"/api/v1/console/pages/player.manage/bindings/player.query/execute", execBody)
		if idemHeader != "" {
			req.Header.Set("Idempotency-Key", idemHeader)
		}
		ginCtx, rec := newGinContext(t, req)
		ginCtx.Params = executeBindingURIParams("player.manage", "player.query")
		handler.ExecuteBinding(ginCtx)
		return rec
	}

	first := execute("hdr-1")
	require.Equal(t, http.StatusOK, first.Code)
	assert.NotContains(t, first.Body.String(), `"replayed"`)

	second := execute("hdr-1")
	require.Equal(t, http.StatusOK, second.Code)
	assert.Contains(t, second.Body.String(), `"replayed":true`, "同 key 头重放存储结果")
	assert.Equal(t, 1, caller.calls, "同 key 不得重复下发副作用")

	// An invalid header (with spaces and symbols) is treated as absent: normal execution,
	// idempotency not enabled.
	bad := execute("bad key!@#")
	require.Equal(t, http.StatusOK, bad.Code)
	assert.NotContains(t, bad.Body.String(), `"replayed"`)
	assert.Equal(t, 2, caller.calls)
}

// TestNormalizeIdempotencyKey covers the header normalization contract: legal charset
// [A-Za-z0-9._:-], max 128; whitespace trimmed on both sides; any illegal form is treated
// as absent (empty string) and a bad header does not block execution.
func TestNormalizeIdempotencyKey(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", ""},
		{"blank", "   ", ""},
		{"trimmed", "  retry-7  ", "retry-7"},
		{"allowed charset", "abc-DEF_123.zzz:ok", "abc-DEF_123.zzz:ok"},
		{"space inside", "bad space", ""},
		{"slash", "bad/slash", ""},
		{"unicode", "键-1", ""},
		{"over long", strings.Repeat("a", idempotencyKeyMaxLen+1), ""},
		{"at limit", strings.Repeat("a", idempotencyKeyMaxLen), strings.Repeat("a", idempotencyKeyMaxLen)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, normalizeIdempotencyKey(tc.raw))
		})
	}
}
