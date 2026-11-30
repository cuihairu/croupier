package functioninvoke

// GAME-009 production invocation surface for approval protocol D5 cancel
// confirmation: wires the game-side confirmation function dispatch needed by
// gameops.ConfirmCancellation to the platform Dispatcher (the same transport
// surface as the D4 convergence loop). This layer only carries the game
// response payload back verbatim; all credential state transitions are owned
// by ConfirmCancellation — a dispatch failure records no credential state at
// all (cancel_failed can only be declared by the game envelope; R2: the
// platform never invents a cancellation result).

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/platform/dispatch"
	"github.com/cuihairu/croupier/internal/platform/gameops"
	"github.com/cuihairu/croupier/internal/svc"
)

// DispatcherCancelInvoker dispatches the cancel confirmation function through
// the platform Dispatcher.
type DispatcherCancelInvoker struct {
	dispatcher *dispatch.Dispatcher
}

// NewDispatcherCancelInvoker assembles the production invoker; when no
// dispatcher is wired, InvokeCancel returns ErrCancelChannelUnavailable
// (unavailable confirmation channel ≠ successful cancellation).
func NewDispatcherCancelInvoker(svcCtx *svc.ServiceContext) *DispatcherCancelInvoker {
	if svcCtx == nil {
		return &DispatcherCancelInvoker{}
	}
	return &DispatcherCancelInvoker{dispatcher: svcCtx.Dispatcher}
}

func (i *DispatcherCancelInvoker) InvokeCancel(ctx context.Context, functionID string, payload []byte, gameID, env, actor string) (json.RawMessage, error) {
	if i == nil || i.dispatcher == nil {
		return nil, gameops.ErrCancelChannelUnavailable
	}
	metadata := map[string]string{
		"async":         "false",
		"gameId":        gameID,
		"env":           env,
		"actor":         actor,
		"cancelConfirm": "true",
	}
	resp, err := i.dispatcher.InvokeRequest(ctx, utils.BuildInvokeRequest(strings.TrimSpace(functionID), payload, metadata))
	if err != nil {
		return nil, err
	}
	if resp == nil || len(resp.GetPayload()) == 0 {
		return nil, errors.New("cancel confirmation returned empty response")
	}
	return json.RawMessage(resp.GetPayload()), nil
}
