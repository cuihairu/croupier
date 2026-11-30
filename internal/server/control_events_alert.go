package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/outlet"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
)

// handleAlertEvent persists a capture rule-hit alert (idempotent: alertID is
// derived from the agent|rule|gtid|table|key|ts hash, so a re-push folds into
// a duplicate), then optionally dispatches through outlets (Manager nil =
// persist only). Severity is validated at the gate layer to only be
// warn/critical, but is still defensively normalized: unknown values are
// treated as warning.
func (s *ControlService) handleAlertEvent(ctx context.Context, data []byte) ([]byte, error) {
	req := &opsv1.CaptureRuleHitReport{}
	if err := proto.Unmarshal(data, req); err != nil {
		return nil, fmt.Errorf("unmarshal CaptureRuleHitReport: %w", err)
	}

	s.mu.RLock()
	alertModel := s.alertModel
	outletManager := s.outletManager
	s.mu.RUnlock()
	if alertModel == nil {
		return nil, fmt.Errorf("alert model not configured")
	}

	rule := strings.TrimSpace(req.GetRule())
	table := strings.TrimSpace(req.GetTable())
	if rule == "" || table == "" {
		return nil, fmt.Errorf("rule and table are required")
	}
	severity := strings.ToLower(strings.TrimSpace(req.GetSeverity()))
	switch severity {
	case "critical":
		severity = outlet.SeverityCritical
	case "warn", "warning":
		severity = outlet.SeverityWarning
	default:
		severity = outlet.SeverityWarning
	}

	detail := req.GetDetail()
	occurredAt := req.GetEventTsUnixMs()
	if occurredAt <= 0 {
		occurredAt = time.Now().UnixMilli()
	}
	alertID := captureAlertID(req.GetAgentId(), rule, req.GetGtid(), table, req.GetKey(), occurredAt)
	title := fmt.Sprintf("[%s] %s", rule, table)

	alert := &model.Alert{
		AlertID: alertID,
		Type:    outlet.KindCaptureRuleHit,
		Level:   severity,
		Message: strings.TrimSpace(title + ": " + detail),
		Source:  "capture",
		Status:  "firing",
		Details: map[string]interface{}{
			"kind":             outlet.KindCaptureRuleHit,
			"rule":             rule,
			"table":            table,
			"key":              req.GetKey(),
			"detail":           detail,
			"gtid":             req.GetGtid(),
			"eventOp":          req.GetEventOp(),
			"occurredAtUnixMs": occurredAt,
			"scope": map[string]interface{}{
				"gameId":  req.GetGameId(),
				"env":     req.GetEnv(),
				"agentId": req.GetAgentId(),
			},
		},
		// 4862: capture alert ownership = request scope (game/env are already
		// inside Details.scope).
		GameID: req.GetGameId(),
		Env:    req.GetEnv(),
	}
	_, created, err := alertModel.UpsertByAlertID(ctx, alert)
	if err != nil {
		return nil, fmt.Errorf("persist capture alert: %w", err)
	}

	if outletManager != nil {
		outletManager.Dispatch(outlet.AlertEvent{
			Kind:             outlet.KindCaptureRuleHit,
			Severity:         severity,
			EventID:          alertID,
			DedupKey:         alertID,
			Title:            title,
			Body:             detail,
			OccurredAtUnixMs: occurredAt,
			Scope: outlet.Scope{
				GameID:  req.GetGameId(),
				Env:     req.GetEnv(),
				AgentID: req.GetAgentId(),
			},
			Metadata: map[string]string{
				"rule":  rule,
				"table": table,
			},
		})
	}

	resp := &opsv1.CaptureRuleHitAck{Accepted: true, Duplicate: !created}
	return proto.Marshal(resp)
}

func (s *ControlService) normalizeAlertEventRequest(data []byte, identity *AgentIdentity) (*opsv1.CaptureRuleHitReport, error) {
	req := &opsv1.CaptureRuleHitReport{}
	if err := proto.Unmarshal(data, req); err != nil {
		return nil, fmt.Errorf("unmarshal CaptureRuleHitReport: %w", err)
	}
	req.AgentId = identity.AgentID
	req.GameId = identity.GameID
	req.Env = identity.Env
	return req, nil
}

func (s *ControlService) handleAlertEventAsAgent(ctx context.Context, data []byte, identity *AgentIdentity) ([]byte, error) {
	req, err := s.normalizeAlertEventRequest(data, identity)
	if err != nil {
		return nil, err
	}
	normalized, err := proto.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal CaptureRuleHitReport: %w", err)
	}
	return s.handleAlertEvent(ctx, normalized)
}

// captureAlertID derives an idempotency key of <=64 chars
// (model.Alert.AlertID is a size:64 unique index): "capture." + the first 16
// hex chars of the digest.
func captureAlertID(agentID, rule, gtid, table, key string, occurredAt int64) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		agentID, rule, gtid, table, key, strconv.FormatInt(occurredAt, 10),
	}, "|")))
	return "capture." + hex.EncodeToString(sum[:])[:16]
}

// captureConfigKey is the gate rules key in config_versions (namespace=ops;
// the same key on both the panel and the agent). gates_json is opaque to the
// server — the gate structure is fully validated by the agent at apply time
// (validator of last resort).
const captureConfigKey = "capture.gates"

// handleCaptureConfig serves the capture-agent's downstream gate-rule pull:
// takes the scope (game/env) from the registration session, reads the latest
// config_versions entry and returns it to the agent. Missing record / read
// failure / per-game DB resolution failure all return an empty version
// (agent semantics = keep current) — the pull is periodic polling, and a
// single failed read must not escalate into a channel error that breaks the
// cadence.
func (s *ControlService) handleCaptureConfig(ctx context.Context, data []byte) ([]byte, error) {
	req := &opsv1.CaptureGatesConfigRequest{}
	if err := proto.Unmarshal(data, req); err != nil {
		return nil, fmt.Errorf("unmarshal CaptureGatesConfigRequest: %w", err)
	}

	s.mu.RLock()
	configModel := s.configModel
	gameDBs := s.gameDBs
	s.mu.RUnlock()
	if configModel == nil {
		return nil, fmt.Errorf("config model not configured")
	}

	agentID := strings.TrimSpace(req.GetAgentId())
	if agentID == "" {
		return nil, fmt.Errorf("agent_id is required")
	}
	s.registry.Mu().RLock()
	sess := s.registry.AgentsUnsafe()[agentID]
	s.registry.Mu().RUnlock()
	if sess == nil {
		return nil, fmt.Errorf("agent session not found: %s", agentID)
	}
	gameID, env := strings.TrimSpace(sess.GameID), strings.TrimSpace(sess.Env)
	if gameID == "" || env == "" {
		return nil, fmt.Errorf("agent %s missing game scope", agentID)
	}

	dbCtx := ctx
	if gameDBs != nil {
		resolved, _, err := gameDBs.Resolve(ctx, gameID, env)
		if err != nil {
			s.logger.Warn("capture config: resolve game db failed", "agent", agentID,
				"gameId", gameID, "env", env, "error", err)
			return proto.Marshal(&opsv1.CaptureGatesConfigResponse{})
		}
		dbCtx = resolved
	}

	rec, err := configModel.FindLatestByScope(dbCtx, captureConfigKey, gameID, env)
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			s.logger.Warn("capture config: read config_versions failed", "agent", agentID,
				"gameId", gameID, "env", env, "error", err)
		}
		return proto.Marshal(&opsv1.CaptureGatesConfigResponse{})
	}
	return proto.Marshal(&opsv1.CaptureGatesConfigResponse{
		Version:   strconv.Itoa(rec.Version),
		GatesJson: rec.Value,
	})
}
