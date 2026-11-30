package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/cuihairu/croupier/core/healthprobe"
	"github.com/cuihairu/croupier/core/report"
	"github.com/cuihairu/croupier/internal/model"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
)

// probePolicyConfigKey is the probe sampling policy key in config_versions
// (namespace=ops; dashboard and agent share the same key, review brief §13.3 C). The policy is
// mostly opaque to the server: publish precheck and agent apply share the ParseProbePolicy check.
const probePolicyConfigKey = "probe.policy"

// handleProbePolicyConfig answers the agent's downstream sampling-policy pull (same channel
// semantics as capture gates): take the scope from the registered session and return the latest
// config_versions version. Missing record, read failure, or game-db resolution failure all return
// an empty version (agent semantics = keep status quo, falling back to the last known policy or
// local config interval); one bad read must not escalate into a cadence-breaking channel error.
func (s *ControlService) handleProbePolicyConfig(ctx context.Context, data []byte) ([]byte, error) {
	req := &opsv1.ProbePolicyConfigRequest{}
	if err := proto.Unmarshal(data, req); err != nil {
		return nil, fmt.Errorf("unmarshal ProbePolicyConfigRequest: %w", err)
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
			s.logger.Warn("probe policy: resolve game db failed", "agent", agentID,
				"gameId", gameID, "env", env, "error", err)
			return proto.Marshal(&opsv1.ProbePolicyConfigResponse{})
		}
		dbCtx = resolved
	}

	rec, err := configModel.FindLatestByScope(dbCtx, probePolicyConfigKey, gameID, env)
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			s.logger.Warn("probe policy: read config_versions failed", "agent", agentID,
				"gameId", gameID, "env", env, "error", err)
		}
		return proto.Marshal(&opsv1.ProbePolicyConfigResponse{})
	}
	return proto.Marshal(&opsv1.ProbePolicyConfigResponse{
		Version:    strconv.Itoa(rec.Version),
		PolicyJson: rec.Value,
	})
}

// syntheticsTargetsConfigKey is the synthetics targets key in config_versions
// (namespace=ops; same shape as the agent-local synthetics.targets[], with
// internal/api/ops on the publish side and agents/synthetics/runner on pull).
const syntheticsTargetsConfigKey = "synthetics.targets"

// handleSyntheticsTargetsConfig answers the agent's synthetics targets pull
// (same channel semantics as capture gates/probe policy/devops allowlist): take scope
// from the registered session and return the latest config_versions version. Missing record,
// read failure, or game-db resolution failure all return an empty version (agent semantics =
// keep status quo, keep last-good); one bad read must not escalate into a cadence-breaking error.
func (s *ControlService) handleSyntheticsTargetsConfig(ctx context.Context, data []byte) ([]byte, error) {
	req := &opsv1.SyntheticsTargetsConfigRequest{}
	if err := proto.Unmarshal(data, req); err != nil {
		return nil, fmt.Errorf("unmarshal SyntheticsTargetsConfigRequest: %w", err)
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
			s.logger.Warn("synthetics targets: resolve game db failed", "agent", agentID,
				"gameId", gameID, "env", env, "error", err)
			return proto.Marshal(&opsv1.SyntheticsTargetsConfigResponse{})
		}
		dbCtx = resolved
	}

	rec, err := configModel.FindLatestByScope(dbCtx, syntheticsTargetsConfigKey, gameID, env)
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			s.logger.Warn("synthetics targets: read config_versions failed", "agent", agentID,
				"gameId", gameID, "env", env, "error", err)
		}
		return proto.Marshal(&opsv1.SyntheticsTargetsConfigResponse{})
	}
	return proto.Marshal(&opsv1.SyntheticsTargetsConfigResponse{
		Version:     strconv.Itoa(rec.Version),
		TargetsJson: rec.Value,
	})
}

// dbProbeTargetPrefix is the name prefix for derived owned DB targets, isolating them
// from local probe.targets[] names so ApplyTargets does not reject the set on collision.
const dbProbeTargetPrefix = "db:"

// devopsAllowlistConfigKey is the devops session allowlist key in config_versions
// (namespace=ops; internal/api/ops on the publish side and agents/devops/runner
// on the pull side share the key; identical keys on both sides are a wire contract).
const devopsAllowlistConfigKey = "devops.allowlist"

// handleDevopsAllowlistConfig answers the agent's devops allowlist pull
// (same channel semantics as capture gates/probe policy): take scope from
// the registered session and return the latest config_versions version. Missing record,
// read failure, or game-db resolution failure all return an empty version (agent semantics =
// keep status quo, keep last-good); one bad read must not escalate into a cadence-breaking error.
func (s *ControlService) handleDevopsAllowlistConfig(ctx context.Context, data []byte) ([]byte, error) {
	req := &opsv1.DevopsAllowlistConfigRequest{}
	if err := proto.Unmarshal(data, req); err != nil {
		return nil, fmt.Errorf("unmarshal DevopsAllowlistConfigRequest: %w", err)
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
			s.logger.Warn("devops allowlist: resolve game db failed", "agent", agentID,
				"gameId", gameID, "env", env, "error", err)
			return proto.Marshal(&opsv1.DevopsAllowlistConfigResponse{})
		}
		dbCtx = resolved
	}

	rec, err := configModel.FindLatestByScope(dbCtx, devopsAllowlistConfigKey, gameID, env)
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			s.logger.Warn("devops allowlist: read config_versions failed", "agent", agentID,
				"gameId", gameID, "env", env, "error", err)
		}
		return proto.Marshal(&opsv1.DevopsAllowlistConfigResponse{})
	}
	return proto.Marshal(&opsv1.DevopsAllowlistConfigResponse{
		Version:       strconv.Itoa(rec.Version),
		AllowlistJson: rec.Value,
	})
}

// dbProbeDriverName maps a DB source's logical driver to a driver name usable with sql.Open
// (same mapping as dbmon: postgres -> the pgx stdlib driver; the agent binary blank-imports
// mysql/pgx to register them).
func dbProbeDriverName(driver string) string {
	driver = strings.ToLower(strings.TrimSpace(driver))
	if driver == "postgres" {
		return "pgx"
	}
	return driver
}

// deriveProbeDBTargets derives db probe target declarations from enabled DB sources owned by an
// agent (R4: derived at pull time, no config_versions writes, no new tables, no hidden
// auto-publisher; the pull response is the truth). version hashes the target set: unchanged targets
// keep the hash so agent configsync skips no-op rounds; even an empty set has a hash (meaning
// "agent owns nothing") and must make the agent remove dynamic probes. Sources sort by id for a
// stable hash; duplicate names get a "#<id>" suffix (first use keeps the bare name).
func deriveProbeDBTargets(items []model.DBSource) ([]healthprobe.TargetConfig, string) {
	sorted := append([]model.DBSource(nil), items...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	targets := make([]healthprobe.TargetConfig, 0, len(sorted))
	seen := make(map[string]int, len(sorted))
	for _, src := range sorted {
		base := dbProbeTargetPrefix + strings.TrimSpace(src.Name)
		name := base
		if n := seen[base]; n > 0 {
			name = fmt.Sprintf("%s#%d", base, src.ID)
		}
		seen[base]++
		targets = append(targets, healthprobe.TargetConfig{
			Name:     name,
			Category: healthprobe.TargetCategoryGame,
			Type:     healthprobe.TargetTypeDB,
			DSN:      src.DSN,
			Driver:   dbProbeDriverName(src.Driver),
			// Connectivity hard timeout aligned with the DBChecker default (read-only); an
			// empty Query = the read-only SELECT 1 assertion.
			Timeout: healthprobe.DefaultDBTimeout,
		})
	}
	body, err := json.Marshal(targets)
	if err != nil {
		// TargetConfig only holds scalar fields so marshal cannot fail; defensive empty-set hash.
		body = []byte("[]")
	}
	sum := sha256.Sum256(body)
	return targets, hex.EncodeToString(sum[:])
}

// handleProbeDBTargets answers the agent's db probe targets pull (R4: periodic db probing is
// delegated to the owning agent). Targets are derived from enabled sources where owner_agent_id
// = caller and (game_id, env) match the Agent registration scope; owner assignment cannot
// replace the ownership check and cross-scope sources are never silently pushed. Read failure
// returns an error (agent semantics = keep current targets, retry next round); a successful
// derivation always carries a non-empty version. DSN plaintext only returns to the owning agent
// over the control conn (same trust boundary as agent-local probe.targets); no DSN is logged.
func (s *ControlService) handleProbeDBTargets(ctx context.Context, data []byte) ([]byte, error) {
	req := &opsv1.ProbeDBTargetsConfigRequest{}
	if err := proto.Unmarshal(data, req); err != nil {
		return nil, fmt.Errorf("unmarshal ProbeDBTargetsConfigRequest: %w", err)
	}

	s.mu.RLock()
	dbModel := s.dbSourceModel
	s.mu.RUnlock()
	if dbModel == nil {
		return nil, fmt.Errorf("db source model not configured")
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

	items, err := dbModel.ListByOwnerAndScope(ctx, agentID, sess.GameID, sess.Env)
	if err != nil {
		s.logger.Warn("probe db targets: read db_sources failed", "agent", agentID, "error", err)
		return nil, fmt.Errorf("read db sources: %w", err)
	}
	targets, version := deriveProbeDBTargets(items)
	body, err := json.Marshal(targets)
	if err != nil {
		return nil, fmt.Errorf("marshal derived db targets: %w", err)
	}
	return proto.Marshal(&opsv1.ProbeDBTargetsConfigResponse{
		Version:     version,
		TargetsJson: string(body),
	})
}

// handleProbeEvent receives agent probe/alert stream events (MsgAlertEvent, review §11 decision 2).
// Receive: validate session identity -> persist and keep ring evidence -> consume window events as
// the Alert lifecycle (§12 R3; still persisted without lifecycle) -> log by kind.
//
// Unknown kind or body/kind mismatch is rejected: stream events have no response channel to fall
// back on, so errors only surface in logs and drop counters; under-receive over polluting diagnostics.
func (s *ControlService) handleProbeEvent(ctx context.Context, data []byte) ([]byte, error) {
	ev := &opsv1.AlertEvent{}
	if err := proto.Unmarshal(data, ev); err != nil {
		return nil, fmt.Errorf("unmarshal AlertEvent: %w", err)
	}

	agentID := strings.TrimSpace(ev.GetAgentId())
	if agentID == "" {
		return nil, fmt.Errorf("agent_id is required")
	}

	kind := strings.TrimSpace(ev.GetKind())
	switch kind {
	case "probe.window":
		if ev.GetWindow() == nil {
			return nil, fmt.Errorf("probe.window requires window payload")
		}
	case "probe.detail":
		if ev.GetDetail() == nil {
			return nil, fmt.Errorf("probe.detail requires detail payload")
		}
	default:
		return nil, fmt.Errorf("unsupported alert event kind %q", kind)
	}

	s.mu.RLock()
	sink := s.probeEvents
	probeModel := s.probeEventModel
	logger := s.logger
	s.mu.RUnlock()
	if probeModel != nil {
		if err := probeModel.Create(ctx, agentID, ev.GetGameId(), ev.GetEnv(), ev); err != nil {
			return nil, fmt.Errorf("persist probe event: %w", err)
		}
	}

	sink.add(agentID, ev)

	// R3: consume window events into the Alert lifecycle (ring evidence first; lifecycle
	// failures only warn and never fail reception - no response channel, receive is final).
	if kind == "probe.window" {
		s.mu.RLock()
		lifecycle := s.lifecycle
		s.mu.RUnlock()
		if lifecycle != nil {
			lifecycle.onWindow(ctx, agentID, ev)
		}
	}

	if logger != nil {
		switch kind {
		case "probe.window":
			w := ev.GetWindow()
			logger.Info("probe window event",
				"agent_id", agentID,
				"game_id", ev.GetGameId(),
				"env", ev.GetEnv(),
				"target", w.GetTarget(),
				"semantics", w.GetSemantics(),
				"window_kind", w.GetWindowKind(),
				"duration_ms", w.GetDurationMs(),
				"last_reason", w.GetLastReason(),
			)
		case "probe.detail":
			d := ev.GetDetail()
			logger.Info("probe failure detail",
				"agent_id", agentID,
				"game_id", ev.GetGameId(),
				"env", ev.GetEnv(),
				"target", d.GetTarget(),
				"semantics", d.GetSemantics(),
				"err", d.GetErr(),
				"latency_ms", d.GetLatencyMs(),
				"consecutive_failures", d.GetConsecutiveFailures(),
				"window_open", d.GetWindowOpen(),
				"details", d.GetDetails(),
			)
		}
	}
	return nil, nil
}

func (s *ControlService) normalizeProbeEvent(data []byte, identity *AgentIdentity) (*opsv1.AlertEvent, error) {
	ev := &opsv1.AlertEvent{}
	if err := proto.Unmarshal(data, ev); err != nil {
		return nil, fmt.Errorf("unmarshal AlertEvent: %w", err)
	}
	ev.AgentId = identity.AgentID
	ev.GameId = identity.GameID
	ev.Env = identity.Env
	return ev, nil
}

func (s *ControlService) handleProbeEventAsAgent(ctx context.Context, data []byte, identity *AgentIdentity) ([]byte, error) {
	ev, err := s.normalizeProbeEvent(data, identity)
	if err != nil {
		return nil, err
	}
	normalized, err := proto.Marshal(ev)
	if err != nil {
		return nil, fmt.Errorf("marshal AlertEvent: %w", err)
	}
	return s.handleProbeEvent(ctx, normalized)
}

// ProbeEventSink exposes read-only diagnostic ring access (for investigating "service
// was unavailable during this period"). Safe on a nil receiver.
func (s *ControlService) ProbeEventSink() *probeEventSink {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.probeEvents
}

// ServerProbeAgentID marks the server-initiated probe perspective (§4.3); the truth lives in
// core/report (upstream bridge packing side); this alias serves in-package fallback and tests.
const ServerProbeAgentID = report.ServerProbeAgentID

// HandleServerProbeEvent takes inbound server-local probe events (R3 server-side kernel
// wiring, §4.2/§4.3): mirrors the agent upstream - diagnostic-ring evidence first, then window
// events run the Alert lifecycle (agentID from the payload, server if empty); evidence only otherwise.
func (s *ControlService) HandleServerProbeEvent(ctx context.Context, ev *opsv1.AlertEvent) {
	if s == nil || ev == nil {
		return
	}
	agentID := strings.TrimSpace(ev.GetAgentId())
	if agentID == "" {
		agentID = ServerProbeAgentID
	}
	s.mu.RLock()
	sink := s.probeEvents
	lifecycle := s.lifecycle
	logger := s.logger
	s.mu.RUnlock()

	sink.add(agentID, ev)
	if ev.GetKind() == "probe.window" && lifecycle != nil {
		lifecycle.onWindow(ctx, agentID, ev)
	}
	if logger != nil {
		logger.Info("server probe window event",
			"agent_id", agentID,
			"kind", ev.GetKind(),
			"target", ev.GetWindow().GetTarget(),
		)
	}
}

// SetProbeLifecycleModel wires the window -> Alert lifecycle consumer (§12 R3): the sink is
// this service's own diagnostic ring; nil alertModel means no wiring (evidence only).
func (s *ControlService) SetProbeLifecycleModel(m *model.AlertModel) {
	if s == nil || m == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lifecycle = newProbeLifecycle(m, s.probeEvents, s.logger)
}
