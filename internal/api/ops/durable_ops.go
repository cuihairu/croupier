package ops

// GAME-010 slice 4: the ops surface for business operation credentials
// (GAME-009 D4 query / D5 cancel confirmation). Scope comes from the
// X-Game-ID/X-Env headers (GameDBMiddleware injects them into ctx); a scope
// carried in the query is silently ignored -- an existing pitfall -- so it
// is not read here. The path parameter is the sole input source (bodyless
// POST, matching the in-process action surface convention from #59).

import (
	"errors"
	"net/http"
	"strings"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/common/response"
	"github.com/cuihairu/croupier/internal/platform/functioninvoke"
	"github.com/cuihairu/croupier/internal/platform/gameops"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
)

type DurableOpsHandler struct {
	svcCtx *svc.ServiceContext
}

func NewDurableOpsHandler(svcCtx *svc.ServiceContext) *DurableOpsHandler {
	return &DurableOpsHandler{svcCtx: svcCtx}
}

// newCancelInvoker produces a DispatcherCancelInvoker (dispatches the cancel
// confirmation function via the platform Dispatcher); it is a variable so
// tests can inject a stub -- the ops package has no dispatcher/agent test
// infrastructure, so D5 end-to-end semantics are verified at the HTTP layer
// with a stub invoker.
var newCancelInvoker = func(svcCtx *svc.ServiceContext) gameops.CancelInvoker {
	return functioninvoke.NewDispatcherCancelInvoker(svcCtx)
}

// DurableCredentialGet queries the credential convergence result (D4 client query by operationId).
func (h *DurableOpsHandler) DurableCredentialGet(c *gin.Context) {
	operationID := strings.TrimSpace(c.Param("operationId"))
	if operationID == "" {
		response.Error(c, errorx.NewBadRequest("operationId is required"))
		return
	}
	if h.svcCtx == nil || h.svcCtx.DB == nil {
		response.Error(c, serviceUnavailable("business operation credential store unavailable"))
		return
	}
	scope := svc.GameScopeFromContext(c.Request.Context())
	view, err := gameops.QueryCredential(c.Request.Context(), gameops.NewCredentialStore(h.svcCtx.DB), scope.GameID, scope.Env, operationID)
	if err != nil {
		response.Error(c, mapCredentialError(err, operationID))
		return
	}
	response.Success(c, view)
}

// DurableCredentialCancel confirms a cancellation (D5): the platform never
// marks canceled on its own; state only transitions after receiving the
// authoritative envelope (canceled/cancel_failed) from the game-side
// cancelHint function.
func (h *DurableOpsHandler) DurableCredentialCancel(c *gin.Context) {
	operationID := strings.TrimSpace(c.Param("operationId"))
	if operationID == "" {
		response.Error(c, errorx.NewBadRequest("operationId is required"))
		return
	}
	if h.svcCtx == nil || h.svcCtx.DB == nil {
		response.Error(c, serviceUnavailable("business operation credential store unavailable"))
		return
	}
	// A missing Dispatcher is not blocked by the upfront guard: credential
	// support/state checks run first (409), and an unavailable confirmation
	// channel surfaces as ErrCancelChannelUnavailable -> 503 at the invoker layer.
	scope := svc.GameScopeFromContext(c.Request.Context())
	view, err := gameops.ConfirmCancellation(
		c.Request.Context(),
		gameops.NewCredentialStore(h.svcCtx.DB),
		newCancelInvoker(h.svcCtx),
		scope.GameID, scope.Env, operationID,
		perfUsername(c),
	)
	if err != nil {
		response.Error(c, mapCredentialError(err, operationID))
		return
	}
	response.Success(c, view)
}

// mapCredentialError maps gameops domain errors to the HTTP contract:
//   - credential not found -> 404;
//   - no cancel confirmation function declared -> 409 cancel_not_supported (a state conflict, not a parameter error);
//   - everything else (dispatch failure, invalid envelope, unusable outcome) passes through unchanged -- the credential was not migrated,
//     so the caller may retry the confirmation.
func mapCredentialError(err error, operationID string) error {
	if errors.Is(err, gameops.ErrCredentialNotFound) {
		return errorx.NewNotFound("business operation credential not found: " + operationID)
	}
	if errors.Is(err, gameops.ErrCancelNotSupported) {
		return errorx.NewConflictWithCode("cancel_not_supported", err.Error(), map[string]any{"operationId": operationID})
	}
	if errors.Is(err, gameops.ErrCancelNotApplicable) {
		return errorx.NewConflictWithCode("cancel_not_applicable", err.Error(), map[string]any{"operationId": operationID})
	}
	if errors.Is(err, gameops.ErrCancelChannelUnavailable) {
		return serviceUnavailable(err.Error())
	}
	return err
}

func serviceUnavailable(message string) *errorx.CodeError {
	return &errorx.CodeError{Code: http.StatusServiceUnavailable, Message: message}
}
