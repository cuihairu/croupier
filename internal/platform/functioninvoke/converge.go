package functioninvoke

// GAME-009 approved protocol D4 automatic convergence loop (GAME-010 slice 3):
// scan unknown / retryable_failed rows in the credential table and run query
// convergence or same-ID same-snapshot automatic retry respectively.
//
// Dispatch policy (deliberately bypasses Govern): convergence is an internal
// platform continuation of an intent that was already authorized and executed
// once — retryable_failed means the game side executed and self-reported a
// retryable failure, and the replay uses the same operationId plus the same
// parameter snapshot (fingerprint pinned); the approval intent was fulfilled at
// first dispatch. Rerunning the full governance chain would create duplicate
// approvals on policy changes (polluting the approval queue) or strand unknown
// credentials forever after operator revocation. Convergence trusts only the
// facts already registered in the credential row (function, snapshot,
// operationId); the capability declaration (x-durable-idempotency.query) is
// itself the integrator's contract authorizing platform calls. Boundary:
// revoking the credential Actor does not affect convergence (the intent is
// already registered), and auditing is handled by execution traces (ExecutionLog).

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/gameops"
	"github.com/cuihairu/croupier/internal/svc"
)

// Convergence cadence and limits (GAME-009 D4): query every 60s ×10, retry with
// backoff from 1s up to 60s ×8.
const (
	convergeScanInterval = 60 * time.Second
	convergeBatchSize    = 50
	retryBackoffCap      = 60 * time.Second
)

// OperationConverger drives the D4 automatic convergence background loop.
type OperationConverger struct {
	svcCtx *svc.ServiceContext
	store  *gameops.CredentialStore
	log    *slog.Logger
}

func NewOperationConverger(svcCtx *svc.ServiceContext, logger *slog.Logger) *OperationConverger {
	if logger == nil {
		logger = slog.Default()
	}
	return &OperationConverger{
		svcCtx: svcCtx,
		store:  gameops.NewCredentialStore(svcCtx.DB),
		log:    logger,
	}
}

// Start runs the convergence loop synchronously (callers use go converger.Start(ctx)).
// It does not start when DB is not wired up (unit tests / trimmed builds).
func (c *OperationConverger) Start(ctx context.Context) {
	if c.svcCtx == nil || c.svcCtx.DB == nil {
		return
	}
	ticker := time.NewTicker(convergeScanInterval)
	defer ticker.Stop()
	c.log.Info("operation converge loop started", "interval", convergeScanInterval.String())
	for {
		select {
		case <-ctx.Done():
			c.log.Info("operation converge loop stopped")
			return
		case <-ticker.C:
			c.tick(ctx)
		}
	}
}

func (c *OperationConverger) tick(ctx context.Context) {
	rows, err := c.store.ListConvergeable(ctx, "", "", convergeBatchSize)
	if err != nil {
		c.log.Warn("operation converge scan failed", "error", err)
		return
	}
	for i := range rows {
		cred := rows[i]
		c.convergeOne(scopedContext(ctx, cred), cred)
	}
}

// scopedContext injects the credential's owning scope into ctx (both multiGame
// DB routing and dispatch route validation rely on the ctx scope).
func scopedContext(ctx context.Context, cred model.BusinessOperationCredential) context.Context {
	return svc.WithGameScope(ctx, svc.GameScope{GameID: cred.GameID, Env: cred.Env})
}

func (c *OperationConverger) convergeOne(ctx context.Context, cred model.BusinessOperationCredential) {
	switch cred.Outcome {
	case model.BizOpOutcomeUnknown:
		c.convergeUnknown(ctx, cred)
	case model.BizOpOutcomeRetryableFailed:
		c.convergeRetryable(ctx, cred)
	}
}

// convergeUnknown performs query convergence via the read-result function
// declared by x-durable-idempotency.query: one query plus one counter bump per
// round; an authoritative envelope migrates the credential; exhausted queries
// (10 attempts) raise an alert (alerts table, platform-level) for manual handling
// — a terminal outcome is never invented.
func (c *OperationConverger) convergeUnknown(ctx context.Context, cred model.BusinessOperationCredential) {
	if strings.TrimSpace(cred.QueryHint) == "" {
		// No declared query function: unknown can only be resolved manually (D3
		// contract) — no counter bump, no retry.
		return
	}
	payload, _ := json.Marshal(map[string]string{"operationId": cred.OperationID})
	envelope, dispatchErr := c.dispatchInternal(ctx, cred.QueryHint, payload, cred)
	if dispatchErr != nil {
		c.bumpQueryAndCheck(ctx, cred, "query dispatch failed: "+dispatchErr.Error())
		return
	}
	if envelope == nil {
		c.bumpQueryAndCheck(ctx, cred, "query returned no result")
		return
	}
	updated, _, applyErr := c.store.ApplyEnvelope(ctx, cred.GameID, cred.Env, cred.OperationID, envelope)
	if applyErr != nil {
		c.log.Warn("operation converge apply failed", "operationId", cred.OperationID, "error", applyErr)
		return
	}
	if updated != nil && gameops.IsTerminalOutcome(updated.Outcome) {
		c.log.Info("operation converged via query", "operationId", cred.OperationID, "outcome", updated.Outcome)
	}
}

// bumpQueryAndCheck records one query attempt; on reaching the limit it raises
// an alert (no invented terminal outcome — the credential stays unknown for
// manual handling).
func (c *OperationConverger) bumpQueryAndCheck(ctx context.Context, cred model.BusinessOperationCredential, reason string) {
	n, err := c.store.BumpQueryAttempts(ctx, cred.GameID, cred.Env, cred.OperationID)
	if err != nil {
		c.log.Warn("operation converge bump failed", "operationId", cred.OperationID, "error", err)
		return
	}
	c.log.Warn("operation query inconclusive", "operationId", cred.OperationID, "attempts", n, "reason", reason)
	if n >= model.BizOpQueryAttemptsMax {
		c.raiseExhaustedAlert(ctx, cred, "query", n)
	}
}

// convergeRetryable automatically retries with the same operationId and the same
// parameter snapshot (backoff 1s→60s capped, ≤8 attempts). Replay reuses the
// idempotency semantics registered in the credential: same ID and same fingerprint
// hit the same row, and the game side deduplicates by operationId (R1/R3). Rows
// whose backoff has not elapsed are skipped this round (updated_at is the
// timestamp of the last action).
func (c *OperationConverger) convergeRetryable(ctx context.Context, cred model.BusinessOperationCredential) {
	if len(cred.RequestPayload) == 0 {
		// No snapshot (registered before 0070): nothing to replay, so hand off to
		// manual handling without bumping the counter.
		return
	}
	backoff := retryBackoff(cred.RetryAttempts)
	if time.Since(cred.UpdatedAt) < backoff {
		return
	}
	envelope, invokeErr := c.dispatchInternal(ctx, cred.FunctionID, cred.RequestPayload, cred)
	if invokeErr != nil {
		c.log.Warn("operation retry dispatch failed", "operationId", cred.OperationID, "error", invokeErr)
	}
	if envelope != nil {
		if updated, _, applyErr := c.store.ApplyEnvelope(ctx, cred.GameID, cred.Env, cred.OperationID, envelope); applyErr != nil {
			c.log.Warn("operation converge apply failed", "operationId", cred.OperationID, "error", applyErr)
		} else if updated != nil && gameops.IsTerminalOutcome(updated.Outcome) {
			c.log.Info("operation converged via retry", "operationId", cred.OperationID, "outcome", updated.Outcome)
		}
	}
	// Regardless of the convergence outcome, this attempt is consumed — bump the counter.
	n, err := c.store.BumpRetryAttempts(ctx, cred.GameID, cred.Env, cred.OperationID)
	if err != nil {
		c.log.Warn("operation retry bump failed", "operationId", cred.OperationID, "error", err)
		return
	}
	if n >= model.BizOpRetryAttemptsMax {
		c.raiseExhaustedAlert(ctx, cred, "retry", n)
	}
}

// retryBackoff goes 1s→2s→4s… capped at 60s (D4: 1s→60s backoff, doubling per
// retry attempt).
func retryBackoff(attempts int) time.Duration {
	if attempts < 0 {
		attempts = 0
	}
	if attempts > 10 {
		return retryBackoffCap
	}
	d := time.Second << uint(attempts)
	if d > retryBackoffCap {
		return retryBackoffCap
	}
	return d
}

// dispatchInternal is the platform-internal convergence dispatch (direct to
// Dispatcher, bypassing Govern — see the file header for the rationale). The
// returned game-side envelope is persisted once by the caller (ApplyEnvelope's
// terminal-state protection lives in the store); on transport failure or a
// non-envelope response the credential goes to unknown (R2: never invent a
// terminal outcome).
func (c *OperationConverger) dispatchInternal(ctx context.Context, functionID string, payload []byte, cred model.BusinessOperationCredential) (*gameops.GameOperationResult, error) {
	metadata := map[string]string{
		"async":       "false",
		"operationId": cred.OperationID,
		"gameId":      cred.GameID,
		"env":         cred.Env,
		"actor":       cred.Actor,
		"converge":    "true",
	}
	resp, err := c.svcCtx.Dispatcher.InvokeRequest(ctx, utils.BuildInvokeRequest(strings.TrimSpace(functionID), payload, metadata))
	if err != nil {
		// Transport failure → credential goes to unknown (R2: never failed),
		// awaiting query convergence.
		if _, markErr := c.store.MarkUnknownOnTransportFailure(ctx, cred.GameID, cred.Env, cred.OperationID, cred.FunctionID, cred.RequestFingerprint, cred.RequestPayload, cred.Actor); markErr != nil {
			c.log.Warn("operation converge mark-unknown failed", "operationId", cred.OperationID, "error", markErr)
		}
		return nil, err
	}
	if resp == nil || len(resp.GetPayload()) == 0 {
		return nil, nil
	}
	envelope, parseErr := gameops.ParseEnvelope(cred.OperationID, cred.RequestFingerprint, resp.GetPayload())
	if parseErr != nil {
		// A response that is not a valid envelope: treat as unknown convergence
		// (the platform never invents a terminal outcome).
		if _, markErr := c.store.MarkUnknownOnTransportFailure(ctx, cred.GameID, cred.Env, cred.OperationID, cred.FunctionID, cred.RequestFingerprint, cred.RequestPayload, cred.Actor); markErr != nil {
			c.log.Warn("operation converge mark-unknown failed", "operationId", cred.OperationID, "error", markErr)
		}
		return nil, parseErr
	}
	return envelope, nil
}

// raiseExhaustedAlert raises a query/retry exhaustion alert (alerts table,
// platform-level — the credential scope travels in Details). An alert failure
// is logged only and does not affect the credential state.
func (c *OperationConverger) raiseExhaustedAlert(ctx context.Context, cred model.BusinessOperationCredential, kind string, attempts int) {
	if c.svcCtx.AlertModel == nil {
		return
	}
	alertID := "bizop-exhausted-" + cred.OperationID
	if existing, err := c.svcCtx.AlertModel.FindByAlertID(ctx, alertID); err == nil && existing != nil {
		return
	}
	err := c.svcCtx.AlertModel.Create(ctx, &model.Alert{
		AlertID: alertID,
		Type:    "business_operation_converge_exhausted",
		Level:   "warning",
		Message: "业务操作凭据自动收敛耗尽，需人工处理（" + kind + " " + itoa(attempts) + " 次）",
		Source:  "gameops",
		Status:  "firing",
		Details: map[string]interface{}{
			"operationId": cred.OperationID,
			"functionId":  cred.FunctionID,
			"outcome":     cred.Outcome,
			"kind":        kind,
			"attempts":    attempts,
		},
		GameID: cred.GameID,
		Env:    cred.Env,
	})
	if err != nil {
		c.log.Warn("operation converge alert create failed", "operationId", cred.OperationID, "error", err)
	}
}

func itoa(n int) string {
	return strconv.Itoa(n)
}
