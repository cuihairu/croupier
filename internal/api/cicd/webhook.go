package cicd

import (
	"context"
	"crypto/subtle"
	"fmt"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/common/response"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
)

var errBadPathID = errorx.NewBadRequest("路径 id 无效")

// WebhookPayload is the generic lightweight contract for external CI systems
// writing build status back (generic field naming; each provider's native
// webhook is normalized into this shape by the calling side — Jenkins HTTP
// Request step / GitLab / GitHub forwarding scripts — the platform does no
// full native payload parsing).
type WebhookPayload struct {
	Pipeline    string            `json:"pipeline"`
	ExternalID  string            `json:"externalId"`
	Status      string            `json:"status"`
	Version     string            `json:"version"`
	WebURL      string            `json:"webUrl"`
	ArtifactURL string            `json:"artifactUrl"`
	Checksum    string            `json:"checksum"`
	GameID      string            `json:"gameId"`
	Env         string            `json:"env"`
	Extra       map[string]string `json:"extra"`
}

// Webhook handles POST /cicd/webhooks/:id — external systems write build
// status back.
//
// Auth: the X-CICD-Token header must exactly match the Token configured on the
// integration (constant-time comparison). Integrations with no configured
// token always reject delivery (fail-closed, AUD-COV-001 P1: build status can
// forge version/artifact/checksum, and a credential-free open write-back was
// an audit-confirmed unauthorized write entry). Idempotency: upsert by
// (integration_id, external_id); duplicate deliveries only update status.
func (h *Handler) Webhook(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		response.Error(c, errBadPathID)
		return
	}
	var payload WebhookPayload
	if err := c.ShouldBindJSON(&payload); err != nil {
		response.Error(c, err)
		return
	}
	resp, err := h.service.IngestWebhook(c.Request.Context(), id, c.GetHeader("X-CICD-Token"), &payload)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}

type WebhookResponse struct {
	Build Build `json:"build"`
}

// IngestWebhook validates the token and required fields, then persists
// idempotently.
func (s *Service) IngestWebhook(ctx context.Context, integrationID uint, gotToken string, p *WebhookPayload) (*WebhookResponse, error) {
	row, err := s.integrationByID(ctx, integrationID)
	if err != nil {
		return nil, err
	}
	// fail-closed: no token configured = reject delivery, no longer degrade
	// into an open endpoint
	want := strings.TrimSpace(row.Token)
	if want == "" {
		// AUD-049: the denied path is logged too (external token surface; actor
		// records the fixed machine identity).
		audit.LogWrite(s.svcCtx.AuditService, ctx, audit.EventCicdWebhookDenied,
			audit.StateDenied, webhookActor, "cicd_integration", fmt.Sprint(row.ID),
			map[string]interface{}{"reason": "token_unconfigured", "pipeline": p.Pipeline, "externalId": p.ExternalID})
		return nil, errorx.NewUnauthorized("integration 未配置 webhook token，拒绝回写")
	}
	if !constantTimeEqual(gotToken, want) {
		audit.LogWrite(s.svcCtx.AuditService, ctx, audit.EventCicdWebhookDenied,
			audit.StateDenied, webhookActor, "cicd_integration", fmt.Sprint(row.ID),
			map[string]interface{}{"reason": "token_mismatch", "pipeline": p.Pipeline, "externalId": p.ExternalID})
		return nil, errorx.NewUnauthorized("webhook token 不匹配")
	}
	// AUD-043: the write-back payload's game/env may only confirm the
	// integration configuration, never inject. A scope self-reported by the
	// external CI is untrusted; previously, when an integration had no scope
	// configured, the payload could write into any scope (cross-domain
	// write). Uniformly fail-closed: when the payload supplies a scope it must
	// exactly match the integration, otherwise reject; when absent, the scope
	// derives solely from the integration.
	gameID, env, serr := validateWebhookScope(row.GameID, row.Env, p.GameID, p.Env)
	if serr != nil {
		// AUD-049: a cross-scope / scope-injection write-back is an external
		// write attempt; log it as denied.
		audit.LogWrite(s.svcCtx.AuditService, ctx, audit.EventCicdWebhookDenied,
			audit.StateDenied, webhookActor, "cicd_integration", fmt.Sprint(row.ID),
			map[string]interface{}{"reason": "scope_conflict", "pipeline": p.Pipeline, "externalId": p.ExternalID})
		return nil, serr
	}
	status, verr := model.ValidateCicdWebhook(p.Pipeline, p.ExternalID, p.Status)
	if verr != nil {
		audit.LogWrite(s.svcCtx.AuditService, ctx, audit.EventCicdWebhookDenied,
			audit.StateDenied, webhookActor, "cicd_integration", fmt.Sprint(row.ID),
			map[string]interface{}{"reason": "invalid_payload", "pipeline": p.Pipeline, "externalId": p.ExternalID})
		return nil, errorx.NewBadRequest(verr.Error())
	}
	now := time.Now()
	build := &model.CicdBuild{
		GameID:           gameID,
		Env:              env,
		IntegrationID:    row.ID,
		Kind:             row.Kind,
		Pipeline:         firstNonEmpty(p.Pipeline, "default"),
		ExternalID:       strings.TrimSpace(p.ExternalID),
		Status:           status,
		TriggeredBy:      "webhook",
		Version:          strings.TrimSpace(p.Version),
		WebURL:           p.WebURL,
		ArtifactURL:      p.ArtifactURL,
		ArtifactChecksum: p.Checksum,
	}
	if status == model.CicdBuildSuccess || status == model.CicdBuildFailed || status == model.CicdBuildCancelled {
		build.FinishedAt = &now
	}
	raw := datatypes.JSONMap{}
	for k, v := range p.Extra {
		raw[k] = v
	}
	build.Raw = raw
	id, err := s.svcCtx.CicdBuildModel.UpsertByExternalKey(ctx, build)
	if err != nil {
		return nil, err
	}
	saved, err := s.svcCtx.CicdBuildModel.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	// AUD-049: successful write-backs are logged (status advance is a data
	// change driven by the external CI).
	audit.LogWrite(s.svcCtx.AuditService, ctx, audit.EventCicdWebhookIngest,
		audit.StateSuccess, webhookActor, "cicd_build", fmt.Sprint(saved.ID),
		map[string]interface{}{
			"integrationId": row.ID, "pipeline": build.Pipeline, "externalId": build.ExternalID,
			"status": build.Status, "gameId": build.GameID, "env": build.Env,
		})
	return &WebhookResponse{Build: buildBuildDTO(saved)}, nil
}

// webhookActor is the fixed audit identity for external CI write-backs
// (external systems have no platform user, so actor cannot come from a JWT;
// records tie back to a specific integration via eventType + integrationId).
const webhookActor = "cicd-webhook"

// constantTimeEqual uses crypto/subtle to prevent timing side channels
// (empty strings are never equal).
func constantTimeEqual(a, b string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// validateWebhookScope binds the write-back payload's game/env to the
// integration configuration (AUD-043). The integration is the single source of
// scope (declared by an authorized operator at create/edit time); the external
// CI's payload may only restate/confirm it, never inject or replace it:
//
//	payload absent (empty) → allow, scope comes from the integration config;
//	payload exactly matches config → allow, scope comes from the integration
//	config;
//	payload conflicts but the integration has that scope configured → reject
//	(cross-scope write-back);
//	payload supplies a scope the integration has not configured → reject
//	(scope injection).
//
// Returns the integration-derived (gameID, env) for persisting the build
// record; payload values are never trusted for writes.
func validateWebhookScope(rowGameID, rowEnv, payloadGameID, payloadEnv string) (string, string, error) {
	rowGameID = strings.TrimSpace(rowGameID)
	rowEnv = strings.TrimSpace(rowEnv)
	if err := bindScopeField("game_id", rowGameID, strings.TrimSpace(payloadGameID)); err != nil {
		return "", "", err
	}
	if err := bindScopeField("env", rowEnv, strings.TrimSpace(payloadEnv)); err != nil {
		return "", "", err
	}
	return rowGameID, rowEnv, nil
}

// bindScopeField validates a single scope field: any mismatch between the
// payload and the integration configuration is rejected.
func bindScopeField(field, configured, fromPayload string) error {
	if fromPayload == "" || fromPayload == configured {
		return nil
	}
	if configured == "" {
		return errorx.NewBadRequestWithCode("scope_mismatch",
			fmt.Sprintf("webhook 回写 game/env 与 integration 配置不一致：该接入未配置 %s，不能由 payload 注入（请先在 integration 上声明作用域）", field),
			nil)
	}
	return errorx.NewBadRequestWithCode("scope_mismatch",
		fmt.Sprintf("webhook 回写 game/env 与 integration 配置不一致，已拒绝跨作用域回写（%s）", field),
		nil)
}
