package gameops

// GAME-010 slice 4: unit tests for D5 cancel-confirmation semantics. Platform
// invariants:
//   - canceled may only come from the game envelope (no cancelHint / no channel
//     -> refuse, never invent it);
//   - cancel_failed preserves the original result (does not erase granted results);
//   - dispatch failure / invalid envelope / untrustworthy outcome -> the
//     credential stays untouched and an error is returned.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// stubCancelInvoker replays a scripted envelope or error.
type stubCancelInvoker struct {
	payload json.RawMessage
	err     error
	calls   int
}

func (s *stubCancelInvoker) InvokeCancel(_ context.Context, _ string, _ []byte, _, _, _ string) (json.RawMessage, error) {
	s.calls++
	return s.payload, s.err
}

const cancelOpID = "cg:env-a:demo:018f3b27-5c2e-7b10-8000-0000000000aa"

// newCancelTestDB creates a standalone :memory: database plus the credential
// table (single connection prevents multi-instance drift).
func newCancelTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open("file:"+t.Name()+"?mode=memory&cache=private"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.BusinessOperationCredential{}))
	return db
}

// seedCancelCredential registers a credential and force-sets its outcome state
// (when withResult is true, also partially writes a result snapshot, simulating
// the game having partially executed before the unknown).
func seedCancelCredential(t *testing.T, db *gorm.DB, outcome, cancelHint string, withResult bool) {
	t.Helper()
	store := NewCredentialStore(db)
	_, _, err := store.Register(context.Background(), "cg", "env-a", cancelOpID, "demo.durable", "fp-cancel", []byte(`{"x":1}`), "alice", "demo.query", cancelHint)
	require.NoError(t, err)
	updates := map[string]interface{}{"outcome": outcome}
	if withResult {
		updates["game_receipt"] = "receipt-original"
		updates["result_json"] = model.JSON(`{"granted":true}`)
	}
	require.NoError(t, db.Model(&model.BusinessOperationCredential{}).Where("operation_id = ?", cancelOpID).Updates(updates).Error)
}

func cancelEnvelope(outcome string) json.RawMessage {
	return json.RawMessage(`{"operationId":"` + cancelOpID + `","requestFingerprint":"fp-cancel","outcome":"` + outcome + `","gameReceipt":"receipt-cancel"}`)
}

func TestConfirmCancellation_CanceledApplies(t *testing.T) {
	db := newCancelTestDB(t)
	store := NewCredentialStore(db)
	// Pending operation: the only target state for cancel confirmation
	// (contract §5 cancel_requested chain).
	seedCancelCredential(t, db, model.BizOpOutcomePending, "demo.cancel", false)
	invoker := &stubCancelInvoker{payload: cancelEnvelope(EnvelopeOutcomeCanceled)}

	view, err := ConfirmCancellation(context.Background(), store, invoker, "cg", "env-a", cancelOpID, "bob")
	require.NoError(t, err)
	assert.Equal(t, EnvelopeOutcomeCanceled, view.Outcome)
	assert.Equal(t, "receipt-cancel", view.GameReceipt)
	assert.Equal(t, 1, invoker.calls)

	updated := getCancelCredential(t, db)
	assert.Equal(t, model.BizOpOutcomeCanceled, updated.Outcome)
}

// cancel_failed preserves the original result: a partially written result is
// not erased by a failed cancellation (D5/R4).
func TestConfirmCancellation_CancelFailedKeepsOriginalResult(t *testing.T) {
	db := newCancelTestDB(t)
	store := NewCredentialStore(db)
	seedCancelCredential(t, db, model.BizOpOutcomeUnknown, "demo.cancel", true)
	invoker := &stubCancelInvoker{payload: cancelEnvelope(EnvelopeOutcomeCancelFailed)}

	view, err := ConfirmCancellation(context.Background(), store, invoker, "cg", "env-a", cancelOpID, "bob")
	require.NoError(t, err)
	assert.Equal(t, EnvelopeOutcomeCancelFailed, view.Outcome)

	updated := getCancelCredential(t, db)
	assert.Equal(t, model.BizOpOutcomeCancelFailed, updated.Outcome)
	assert.Equal(t, "receipt-original", updated.GameReceipt, "原回执保留")
	assert.JSONEq(t, `{"granted":true}`, string(updated.ResultJSON), "原 result 保留")
}

// Credentials already carrying an authoritative terminal state (succeeded)
// cannot be canceled again: per contract §5, terminal states can only be
// corrected by game query results; revoking an existing result goes through
// compensation/reversal (new approval + new operationId), not a cancel
// confirmation dispatch.
func TestConfirmCancellation_TerminalCredentialRefused(t *testing.T) {
	for _, outcome := range []string{model.BizOpOutcomeSucceeded, model.BizOpOutcomeFailed, model.BizOpOutcomeCanceled, model.BizOpOutcomeCancelFailed} {
		db := newCancelTestDB(t)
		store := NewCredentialStore(db)
		seedCancelCredential(t, db, outcome, "demo.cancel", true)
		invoker := &stubCancelInvoker{payload: cancelEnvelope(EnvelopeOutcomeCanceled)}

		_, err := ConfirmCancellation(context.Background(), store, invoker, "cg", "env-a", cancelOpID, "bob")
		require.ErrorIs(t, err, ErrCancelNotApplicable, "outcome %s", outcome)
		assert.Equal(t, 0, invoker.calls, "终态凭据不得派发取消确认")
		updated := getCancelCredential(t, db)
		assert.Equal(t, outcome, updated.Outcome)
	}
}

// The game replies with a non-cancel outcome (e.g. succeeded) -> untrustworthy;
// the credential stays untouched and an error is returned.
func TestConfirmCancellation_RejectsNonCancelOutcome(t *testing.T) {
	db := newCancelTestDB(t)
	store := NewCredentialStore(db)
	seedCancelCredential(t, db, model.BizOpOutcomePending, "demo.cancel", false)
	invoker := &stubCancelInvoker{payload: cancelEnvelope(EnvelopeOutcomeSucceeded)}

	_, err := ConfirmCancellation(context.Background(), store, invoker, "cg", "env-a", cancelOpID, "bob")
	require.Error(t, err)
	updated := getCancelCredential(t, db)
	assert.Equal(t, model.BizOpOutcomePending, updated.Outcome)
}

// Dispatch failure -> the credential stays untouched (no false cancel_failed
// report); confirmation can be retried.
func TestConfirmCancellation_DispatchFailureLeavesCredentialIntact(t *testing.T) {
	db := newCancelTestDB(t)
	store := NewCredentialStore(db)
	seedCancelCredential(t, db, model.BizOpOutcomePending, "demo.cancel", false)
	invoker := &stubCancelInvoker{err: context.DeadlineExceeded}

	_, err := ConfirmCancellation(context.Background(), store, invoker, "cg", "env-a", cancelOpID, "bob")
	require.Error(t, err)
	updated := getCancelCredential(t, db)
	assert.Equal(t, model.BizOpOutcomePending, updated.Outcome)
}

func TestConfirmCancellation_RequiresCancelHint(t *testing.T) {
	db := newCancelTestDB(t)
	store := NewCredentialStore(db)
	seedCancelCredential(t, db, model.BizOpOutcomePending, "", false)
	invoker := &stubCancelInvoker{payload: cancelEnvelope(EnvelopeOutcomeCanceled)}

	_, err := ConfirmCancellation(context.Background(), store, invoker, "cg", "env-a", cancelOpID, "bob")
	require.ErrorIs(t, err, ErrCancelNotSupported)
	assert.Equal(t, 0, invoker.calls, "未声明取消函数不得派发")
}

func TestConfirmCancellation_NotFoundAndNilGuard(t *testing.T) {
	db := newCancelTestDB(t)
	store := NewCredentialStore(db)
	_, err := ConfirmCancellation(context.Background(), store, &stubCancelInvoker{}, "cg", "env-a", cancelOpID, "bob")
	require.ErrorIs(t, err, ErrCredentialNotFound)

	_, err = ConfirmCancellation(context.Background(), store, nil, "cg", "env-a", cancelOpID, "bob")
	require.ErrorIs(t, err, ErrCancelChannelUnavailable)
}

// QueryCredential read-only view: returns the credential's current
// outcome/result without changing state.
func TestQueryCredentialView(t *testing.T) {
	db := newCancelTestDB(t)
	store := NewCredentialStore(db)
	seedCancelCredential(t, db, model.BizOpOutcomeUnknown, "demo.cancel", true)

	view, err := QueryCredential(context.Background(), store, "cg", "env-a", cancelOpID)
	require.NoError(t, err)
	assert.Equal(t, model.BizOpOutcomeUnknown, view.Outcome)
	assert.Equal(t, "receipt-original", view.GameReceipt)
	assert.JSONEq(t, `{"granted":true}`, string(view.Result))

	updated := getCancelCredential(t, db)
	assert.Equal(t, model.BizOpOutcomeUnknown, updated.Outcome)
}

func getCancelCredential(t *testing.T, db *gorm.DB) *model.BusinessOperationCredential {
	t.Helper()
	store := NewCredentialStore(db)
	cred, err := store.Get(context.Background(), "cg", "env-a", cancelOpID)
	require.NoError(t, err)
	return cred
}
