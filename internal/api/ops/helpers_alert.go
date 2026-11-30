package ops

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
)

func opsAlerts(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsAlertsRequest) (*OpsAlertsResponse, error) {
	// Only infrastructure alerts are listed; business alerts (e.g. schema
	// breaking changes) surface through the function-domain diagnostics.
	// 4862: filter by request scope (current-scope alerts + platform-level alerts).
	scope := svc.GameScopeFromContext(ctx)
	opts := model.ListAlertsOptions{
		PaginationOptions: model.NewPagination(1, 1000),
		ExcludeSources:    []string{alertSourceContract},
		ScopeGameID:       scope.GameID,
		ScopeEnv:          scope.Env,
	}
	if req != nil {
		opts.HandleStatus = strings.TrimSpace(req.HandleStatus)
	}
	alerts, _, err := svcCtx.AlertModel.List(ctx, opts)
	if err != nil {
		return nil, err
	}

	items := make([]OpsAlert, 0, len(alerts))
	for _, a := range alerts {
		items = append(items, OpsAlert{
			Severity:      a.Level,
			Service:       a.Type,
			Summary:       a.Message,
			StartsAt:      utils.FormatTimestamp(a.CreatedAt),
			Labels:        map[string]interface{}{"id": fmt.Sprintf("%d", a.ID)},
			Annotations:   map[string]interface{}{"status": a.Status},
			HandleStatus:  a.HandleStatus,
			HandledBy:     a.HandledBy,
			HandledRemark: a.HandledRemark,
			HandledAt:     utils.FormatTimestampPtr(a.HandledAt),
		})
	}

	return &OpsAlertsResponse{
		Alerts: items,
	}, nil
}

// alertHandleActions workflow action -> status (risk-event extension v1: transitions
// kept simple — any valid action may move the alert to a different target status, and
// the audit fields are enough for accountability; approval hooks for high-risk
// transitions (escalation/ban) are deferred to a later batch).
var alertHandleActions = map[string]string{
	"acknowledge": model.AlertHandleAcknowledged,
	"ignore":      model.AlertHandleIgnored,
	"escalate":    model.AlertHandleEscalated,
}

func opsAlertHandle(ctx context.Context, svcCtx *svc.ServiceContext, alertIDStr string, req *OpsAlertHandleRequest) (*OpsAlertHandleResponse, error) {
	if req == nil {
		return nil, errorx.NewValidationError("request is required")
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	target, ok := alertHandleActions[action]
	if !ok {
		return nil, errorx.NewValidationError("action must be one of: acknowledge, ignore, escalate")
	}

	var alertID uint
	if _, err := fmt.Sscanf(strings.TrimSpace(alertIDStr), "%d", &alertID); err != nil || alertID == 0 {
		return nil, errorx.NewBadRequest("invalid alert id")
	}

	// Existence check: transitions never implicitly create; return 404 instead of silently succeeding.
	foundAlerts, err := svcCtx.AlertModel.FindByIDs(ctx, []uint{alertID})
	if err != nil {
		return nil, err
	}
	storedAlert, ok := foundAlerts[alertID]
	if !ok {
		return nil, errorx.NewNotFound(fmt.Sprintf("alert %d not found", alertID))
	}
	scope := svc.GameScopeFromContext(ctx)
	if scope.GameID != "" && storedAlert.GameID != scope.GameID {
		return nil, fmt.Errorf("alert %d does not belong to game %q", alertID, scope.GameID)
	}
	if scope.Env != "" && storedAlert.Env != scope.Env {
		return nil, fmt.Errorf("alert %d does not belong to env %q", alertID, scope.Env)
	}

	remark := strings.TrimSpace(req.Remark)
	if err := svcCtx.AlertModel.UpdateHandling(ctx, alertID, model.HandleTransition{
		HandleStatus:  target,
		HandledBy:     captureGatesAuthor(ctx),
		HandledRemark: remark,
	}); err != nil {
		return nil, err
	}

	return &OpsAlertHandleResponse{
		AlertID:      fmt.Sprintf("%d", alertID),
		HandleStatus: target,
		HandledBy:    captureGatesAuthor(ctx),
		HandledAt:    utils.FormatTimestamp(time.Now()),
	}, nil
}

func opsAlertSilence(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsAlertSilenceRequest) (*OpsAlertSilenceResponse, error) {
	// Parse alertID to uint
	var alertID uint
	if _, err := fmt.Sscanf(req.AlertID, "%d", &alertID); err != nil {
		return nil, err
	}
	// Create a silence for this alert
	silence := &model.AlertSilence{
		AlertID:        alertID,
		DurationMinute: req.Duration,
	}
	if err := svcCtx.AlertModel.CreateSilence(ctx, silence); err != nil {
		return nil, err
	}

	return &OpsAlertSilenceResponse{
		SilenceID: fmt.Sprintf("%d", silence.ID),
	}, nil
}

func opsSilenceDelete(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsAlertSilenceRequest) (*OpsSilenceDeleteResponse, error) {
	// Parse the silence ID as uint
	var silenceID uint
	if _, err := fmt.Sscanf(req.AlertID, "%d", &silenceID); err != nil {
		return nil, errorx.NewBadRequest("Invalid silence ID")
	}
	if err := svcCtx.AlertModel.DeleteSilence(ctx, silenceID); err != nil {
		return nil, err
	}

	return &OpsSilenceDeleteResponse{
		Deleted: true,
	}, nil
}

func opsSilences(ctx context.Context, svcCtx *svc.ServiceContext, req *OpsSilencesRequest) (*OpsSilencesResponse, error) {
	silences, err := svcCtx.AlertModel.ListSilences(ctx, model.ListSilencesOptions{})
	if err != nil {
		return nil, err
	}

	items := make([]Silence, 0, len(silences))
	for _, s := range silences {
		items = append(items, Silence{
			Id:        fmt.Sprintf("%d", s.ID),
			AlertType: fmt.Sprintf("%d", s.AlertID),
			StartAt:   utils.FormatTimestamp(s.CreatedAt),
			EndAt:     utils.FormatTimestamp(s.ExpiresAt),
			CreatedBy: s.CreatedBy,
		})
	}

	return &OpsSilencesResponse{
		Silences: items,
	}, nil
}

// Node operations implementations
