package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cuihairu/croupier/internal/common/labels"
	versionutil "github.com/cuihairu/croupier/internal/common/version"
	"github.com/cuihairu/croupier/internal/function/converter"
	"github.com/cuihairu/croupier/internal/function/registrationguard"
	"github.com/cuihairu/croupier/internal/function/schemadiff"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/platform/registry/sdkversion"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	"google.golang.org/protobuf/proto"
)

// maxAgentIDLen bounds the agent identifier to the agent_id columns' schema
// size (VARCHAR(64), matching agent_sessions/agent_metrics_hourly/etc.).
// VARCHAR(64) limits characters, not bytes, so the guard uses rune count.
// Registration accepts arbitrary-length IDs, but the agent_id columns are
// size:64, so a strict database (PostgreSQL) rejects an over-long ID at write
// or migration time. Rejecting at the register entry keeps over-long IDs out
// of every store and keeps migration 0063 from failing on existing rows.
const maxAgentIDLen = 64

type registerWarning struct {
	Code       string
	FunctionID string
	Version    string
	Message    string
}

// ListenAddr represents a single listen address with transport type.
type ListenAddr struct {
	Addr      string // Raw address (e.g., ":19090", "ipc://croupier-server")
	Transport string // Transport type: "tcp", "ipc", etc.
	URL       string // Full URL (e.g., "tcp://:19090", "ipc://croupier-server")
}

// ParseListenAddr parses a string address into a ListenAddr.
func ParseListenAddr(addr string) ListenAddr {
	if strings.Contains(addr, "://") {
		parts := strings.SplitN(addr, "://", 2)
		return ListenAddr{
			Addr:      parts[1],
			Transport: parts[0],
			URL:       addr,
		}
	}
	return ListenAddr{
		Addr:      addr,
		Transport: "tcp",
		URL:       "tcp://" + addr,
	}
}

// IsLocalTCP checks if an address is a local TCP address.
func IsLocalTCP(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.Trim(host, "[]")
	switch strings.ToLower(host) {
	case "", "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func (s *ControlService) handleRegister(ctx context.Context, data []byte) ([]byte, error) {
	req := &agentv1.RegisterRequest{}
	if err := proto.Unmarshal(data, req); err != nil {
		return nil, fmt.Errorf("unmarshal RegisterRequest: %w", err)
	}
	resp, err := s.handleRegisterRequest(ctx, req, "")
	if err != nil {
		return nil, err
	}
	return proto.Marshal(resp)
}

func (s *ControlService) handleHeartbeat(ctx context.Context, data []byte) ([]byte, error) {
	req := &agentv1.HeartbeatRequest{}
	if err := proto.Unmarshal(data, req); err != nil {
		return nil, fmt.Errorf("unmarshal HeartbeatRequest: %w", err)
	}
	resp, err := s.handleHeartbeatRequest(ctx, req)
	if err != nil {
		return nil, err
	}
	return proto.Marshal(resp)
}

func (s *ControlService) handleRegisterCapabilities(ctx context.Context, data []byte) ([]byte, error) {
	req := &agentv1.RegisterCapabilitiesRequest{}
	if err := proto.Unmarshal(data, req); err != nil {
		return nil, fmt.Errorf("unmarshal RegisterCapabilitiesRequest: %w", err)
	}
	resp, err := s.handleRegisterCapabilitiesRequest(ctx, req)
	if err != nil {
		return nil, err
	}
	return proto.Marshal(resp)
}

// handleRegisterRequest implements the actual Register logic.
func (s *ControlService) handleRegisterRequest(ctx context.Context, req *agentv1.RegisterRequest, remoteAddr string) (*agentv1.RegisterResponse, error) {
	if s.upstream != nil {
		return s.upstream.HandleRegister(ctx, req)
	}

	ttl := 24 * time.Hour
	if req.TtlSeconds > 0 {
		ttl = time.Duration(req.TtlSeconds) * time.Second
	}

	agentID := strings.TrimSpace(req.GetAgentId())
	gameID := strings.TrimSpace(req.GetGameId())
	env := strings.TrimSpace(req.GetEnv())
	if agentID == "" || gameID == "" || env == "" {
		return nil, fmt.Errorf("agent_id, game_id and env are required")
	}
	if utf8.RuneCountInString(agentID) > maxAgentIDLen {
		return nil, fmt.Errorf("agent_id too long: max %d chars, got %d", maxAgentIDLen, utf8.RuneCountInString(agentID))
	}
	if previous := s.registry.PreviousAgentSession(agentID); previous != nil {
		if previous.GameID != gameID || previous.Env != env {
			return nil, fmt.Errorf("agent %q is already bound to game_id=%q env=%q", agentID, previous.GameID, previous.Env)
		}
	}
	req.AgentId = agentID
	req.GameId = gameID
	req.Env = env

	functions, warnings := validateAndNormalizeFunctions(req.GetFunctions())
	warningTexts := make([]string, 0, len(warnings))
	for _, warnMsg := range warnings {
		warningTexts = append(warningTexts, warnMsg.Message)
		s.logger.Warn("register validation warning", "agent_id", req.AgentId, "warning", warnMsg.Message, "code", warnMsg.Code, "function_id", warnMsg.FunctionID, "version", warnMsg.Version)
		s.registry.UpsertRegistrationWarning(ctx, reg.FunctionRegistrationWarning{
			GameID:     req.GameId,
			Env:        req.Env,
			AgentID:    req.AgentId,
			FunctionID: warnMsg.FunctionID,
			Version:    warnMsg.Version,
			Code:       warnMsg.Code,
			Message:    warnMsg.Message,
		})
	}

	// SDK sliding version floor (applies to function registration): evaluate
	// each provider process against the historical highest SDK version for
	// (game_id, env, sdk_language); functions from processes behind by more
	// than the tolerance window (2+ minors or 1+ major) do not enter this
	// registration. The verdict completes before sess.Functions is built;
	// the high watermark is raised after UpsertAgent succeeds.
	sdkFloor := s.evaluateSDKVersionFloor(ctx, req, &warningTexts)

	sess := &reg.AgentSession{
		AgentID: req.AgentId,
		GameID:  req.GameId,
		Env:     req.Env,
		Addr:    remoteAddr,
		Version: req.Version,
		Region:  "",
		Zone:    "",
		// Keep agent-reported system labels (os/arch/hostname/ip etc.): the IP
		// column shows the TCP peer as seen by the server (all LB addresses
		// when going through an LB), so self-reported ip/hostname is the key
		// information for telling agents apart. reportedOwner from the
		// heartbeat path is written by later heartbeats.
		Labels:    sanitizeAgentLabels(req.GetLabels()),
		ExpireAt:  time.Now().Add(ttl),
		LastSeen:  time.Now(),
		Functions: map[string]reg.FunctionMeta{},
	}

	// Postcondition of validateAndNormalizeFunctions: every f in the output
	// slice is non-nil and its Id is non-empty after trim+lower and passes
	// functionIDPattern (nil entries and empty Ids are all continue-skipped
	// and converted to warnings inside that function), so the original
	// `if f == nil || f.Id == "" { continue }` guard here was dead code
	// and has been removed.
	for _, f := range functions {
		if sdkFloor.rejected[f.Id] {
			continue
		}
		sess.Functions[f.Id] = reg.FunctionMeta{
			Enabled:           f.Enabled,
			Version:           f.Version,
			Tags:              append([]string(nil), f.Tags...),
			Summary:           f.GetSummary(),
			Description:       f.GetDescription(),
			OperationID:       f.Id,
			Deprecated:        f.GetDeprecated(),
			InputSchema:       f.GetInputSchema(),
			OutputSchema:      f.GetOutputSchema(),
			Resource:          f.GetResource(),
			Operation:         f.GetOperation(),
			Capability:        f.GetCapability(),
			Execution:         f.GetExecution(),
			ApprovalRequired:  f.GetApprovalRequired(),
			ApprovalPolicyKey: f.GetApprovalPolicyKey(),
			Risk:              f.GetRisk(),
			Permission:        f.GetPermission(),
		}
		if op, err := converter.ToOpenAPIOperation(converter.ProviderFunctionDescriptorDesc{
			ID:            f.Id,
			Version:       f.Version,
			Tags:          f.Tags,
			Summary:       f.GetSummary(),
			Description:   f.GetDescription(),
			OperationID:   f.Id,
			Deprecated:    f.GetDeprecated(),
			InputSchema:   f.GetInputSchema(),
			OutputSchema:  f.GetOutputSchema(),
			Resource:      f.GetResource(),
			Operation:     f.GetOperation(),
			Capability:    f.GetCapability(),
			Execution:     f.GetExecution(),
			Risk:          f.GetRisk(),
			Permission:    f.GetPermission(),
			DurableQuery:  f.GetDurableQuery(),
			DurableCancel: f.GetDurableCancel(),
			DurableUndo:   f.GetDurableUndo(),
		}); err == nil {
			// UpsertOpenAPI errors are unreachable for valid input (class C):
			// non-empty functionID is guaranteed by the
			// validateAndNormalizeFunctions postcondition (empty Ids are
			// skipped); op is non-nil because the converter's success path
			// always returns a literal-built value; cloneOpenAPIOperation's
			// MarshalJSON always succeeds on "a product of a successful
			// Unmarshal" — essentially different from the scenario versioning
			// once mishandled (unvalidated raw JSONSchema text passed straight
			// into Marshal, breakable by "{invalid"): an invalid InputSchema is
			// rejected at the converter's first json.Unmarshal (taking the else
			// Warn branch below), and the Schema reaching clone holds
			// kin-openapi typed fields + Extensions (only string literals like
			// x-resource/x-risk), whose json.Unmarshal value types are
			// unconditionally serializable for Marshal. Verified with 28
			// malicious InputSchemas (2000-level deep nesting, lone surrogates,
			// arbitrary x- extension maps, big integers, mixed enums, $ref,
			// etc.) that UpsertOpenAPI failure cannot be constructed. This Warn
			// is kept as defensive error handling and driven by the
			// upsertOpenAPI injection-point test.
			upsert := s.upsertOpenAPI
			if upsert == nil {
				upsert = s.registry.UpsertOpenAPI
			}
			if err := upsert(f.Id, op); err != nil {
				s.logger.Warn("failed to upsert openapi operation from register request", "function_id", f.Id, "error", err)
			}
		} else {
			s.logger.Warn("failed to convert function descriptor to openapi operation", "function_id", f.Id, "error", err)
		}
	}

	// F12: schema compatibility check at registration — diff against the
	// schema from the previous registration in the session; breaking changes
	// are written as registration warnings and returned to the agent via
	// RegisterResponse.warnings. Warn-only, no blocking; must run before
	// UpsertAgent overwrites the session.
	if s.schemaDiffWarn {
		// Same as above: functions are non-nil with non-empty Ids per the
		// validateAndNormalizeFunctions postcondition; the original guard was
		// dead code and has been removed. Functions rejected by the floor do
		// not enter this registration, and diffing their schemas is pointless
		// noise, so skip them.
		for _, f := range functions {
			if sdkFloor.rejected[f.Id] {
				continue
			}
			oldInput, oldOutput, ok := s.registry.PreviousFunctionSchema(req.AgentId, req.GameId, req.Env, f.Id)
			if !ok {
				continue
			}
			findings := schemadiff.DiffSchemas("inputSchema", json.RawMessage(oldInput), json.RawMessage(f.GetInputSchema()))
			findings = append(findings,
				schemadiff.DiffSchemas("outputSchema", json.RawMessage(oldOutput), json.RawMessage(f.GetOutputSchema()))...)
			for _, finding := range findings {
				if finding.Severity != schemadiff.SeverityBreaking {
					continue
				}
				warning := fmt.Sprintf("function %s %s%s: %s", f.Id, finding.Source, finding.Path, finding.Reason)
				warningTexts = append(warningTexts, warning)
				s.logger.Warn("register schema breaking change", "agent_id", req.AgentId, "function_id", f.Id, "source", finding.Source, "path", finding.Path, "reason", finding.Reason)
				s.registry.UpsertRegistrationWarning(ctx, reg.FunctionRegistrationWarning{
					GameID:     req.GameId,
					Env:        req.Env,
					AgentID:    req.AgentId,
					FunctionID: f.Id,
					Version:    f.Version,
					Code:       "schema_breaking_change",
					Message:    warning,
				})
			}
		}
	}

	if len(req.Processes) > 0 {
		providers := make([]reg.ProviderSession, 0, len(req.Processes))
		for _, p := range req.Processes {
			if p == nil || p.ServiceId == "" {
				continue
			}
			// Provider (SDK/custom game server) scope validation (scope spec
			// §14.5): an agent session is bound to a single (game_id, env), and
			// the scope a provider reports must match — empty values count as
			// mismatch too, no compatibility branch. A mismatch means an SDK
			// misconfiguration: raises a business-layer registration warning
			// (routing stays stable per the agent scope).
			s.validateProviderScope(ctx, req, p, &warningTexts)
			// Provider session version follows the same gate as function
			// slots: non-semver values (empty/"unknown"/a mis-passed
			// providerID) do not enter the version slot — that column is the
			// "contract version" on the function instance page; letting dirty
			// values through would skew the downstream sdkversion gate and
			// triage.
			providerVersion := strings.TrimSpace(p.Version)
			if !versionutil.IsValid(providerVersion) {
				normalized := versionutil.ValidOrDefault(providerVersion)
				if providerVersion != "" {
					warningTexts = append(warningTexts, fmt.Sprintf("provider_version_invalid: service=%s version=%q is not valid semver; normalized to %s", p.ServiceId, p.Version, normalized))
				}
				providerVersion = normalized
			}
			providers = append(providers, reg.ProviderSession{
				ProviderID:   p.ServiceId,
				GameID:       req.GameId,
				Env:          req.Env,
				Addr:         p.Addr,
				Version:      providerVersion,
				SDKLanguage:  p.SdkLanguage,
				SDKVersion:   p.SdkVersion,
				SDKName:      p.SdkName,
				Metadata:     p.GetMetadata(),
				LastSeenUnix: p.LastSeenUnix,
				FunctionIDs:  p.FunctionIds,
			})
		}
		sess.Providers = providers
	}

	if err := s.registry.UpsertAgent(sess); err != nil {
		return nil, fmt.Errorf("register agent dashboard contract rebuild failed: %w", err)
	}

	// After an allowed provider's registration succeeds, raise the
	// (game_id, env, sdk_language) high watermark, which becomes the sliding
	// floor for later registrations. Allowed != raised: a low version allowed
	// (within the tolerance window) does not raise; an unparseable version
	// ("unknown") does not raise.
	for _, raise := range sdkFloor.raises {
		s.registry.ObserveSDKVersion(req.GameId, req.Env, raise.language, raise.version)
	}

	// Cluster ownership: this instance holds the agent connection (basis for
	// multi-instance HA forwarding/routing).
	s.mu.RLock()
	hooks := s.clusterHooks
	s.mu.RUnlock()
	if hooks != nil {
		hooks.OnAgentRegistered(ctx, req.AgentId, req.GameId, req.Env, sess.Labels)
	}

	// NewStoreWithDB persists the session only after contract/proposal
	// materialization succeeds. Do not duplicate that write through the loader;
	// the loader remains the persistence path for memory-only registries and is
	// still used by heartbeat/expiry maintenance.
	if s.agentSessionLoader != nil && !s.registry.SessionPersistenceEnabled() {
		if err := s.agentSessionLoader.Upsert(ctx, sess); err != nil {
			s.logger.Error("failed to write agent session to database", "agent_id", req.AgentId, "error", err)
		}
	}

	s.logger.Info("Agent registered", "agent_id", req.AgentId, "game_id", req.GameId, "functions", len(functions), "warnings", len(warnings))

	s.mu.RLock()
	selfID := s.clusterInstanceID
	s.mu.RUnlock()
	return &agentv1.RegisterResponse{
		Warnings:   warningTexts,
		InstanceId: selfID,
	}, nil
}

func (s *ControlService) handleHeartbeatRequest(ctx context.Context, req *agentv1.HeartbeatRequest) (*agentv1.HeartbeatResponse, error) {
	if s.upstream != nil {
		return s.upstream.HandleHeartbeat(ctx, req)
	}

	if req.AgentId == "" {
		return &agentv1.HeartbeatResponse{}, nil
	}

	s.registry.Mu().Lock()
	agent := s.registry.AgentsUnsafe()[req.AgentId]
	// Agent-reported owner (three-way reconciliation, agent's view): stored
	// in session labels for the nodes/cluster views, ownership-table claims,
	// and LB session cross-checks (half-open/drift probing).
	if agent != nil && req.OwnerInstanceId != "" {
		if agent.Labels == nil {
			agent.Labels = map[string]string{}
		}
		agent.Labels["reportedOwner"] = req.OwnerInstanceId
	}
	if agent == nil {
		s.registry.Mu().Unlock()
		// Zombie defense: the session vanished from the local registry
		// unexpectedly (expiry cleanup/replacement race) while the TCP
		// connection is still alive — the heartbeat must not silently
		// succeed, or the ownership row freezes and the agent never
		// self-heals. Rebuild a minimal session from the real scope read back
		// from the shared ownership table and re-Claim.
		var gameID, env string
		var owns bool
		s.mu.RLock()
		lookup := s.heartbeatOwnerLookup
		s.mu.RUnlock()
		if lookup != nil {
			gameID, env, owns = lookup.SelfOwnerScope(ctx, req.AgentId)
		}
		if !owns {
			s.logger.Error("heartbeat for unknown agent session; cannot self-heal (not this instance's claim or no owner record)", "agent_id", req.AgentId)
			return &agentv1.HeartbeatResponse{}, nil
		}
		ttl := s.defaultSessionTTL
		if ttl <= 0 {
			ttl = 24 * time.Hour
		}
		reseed := &reg.AgentSession{
			AgentID:   req.AgentId,
			GameID:    gameID,
			Env:       env,
			ExpireAt:  time.Now().Add(ttl),
			LastSeen:  time.Now(),
			Labels:    map[string]string{"reseeded": "true"},
			Functions: map[string]reg.FunctionMeta{},
			Providers: []reg.ProviderSession{},
		}
		if err := s.registry.UpsertAgent(reseed); err != nil {
			s.logger.Error("heartbeat self-heal reseed failed", "agent_id", req.AgentId, "error", err)
			return &agentv1.HeartbeatResponse{}, nil
		}
		s.mu.RLock()
		hooks := s.clusterHooks
		s.mu.RUnlock()
		if hooks != nil {
			hooks.OnAgentRegistered(ctx, req.AgentId, gameID, env, reseed.Labels)
		}
		s.logger.Warn("heartbeat self-healed: session was missing, re-seeded from ownership table",
			"agent_id", req.AgentId, "game_id", gameID, "env", env)
		return &agentv1.HeartbeatResponse{}, nil
	}
	if agent != nil {
		agent.ExpireAt = time.Now().Add(s.defaultSessionTTL)
		agent.LastSeen = time.Now()
		s.registry.Mu().Unlock()
		s.mu.RLock()
		hooks := s.clusterHooks
		s.mu.RUnlock()
		if hooks != nil {
			hooks.OnAgentHeartbeat(ctx, req.AgentId)
		}
		s.registry.Mu().Lock()
		if s.agentSessionLoader != nil && s.shouldPersistSession(req.AgentId) {
			// Snapshot first, then persist asynchronously: the agent pointer
			// stays attached to the registry, and later heartbeats keep
			// writing ExpireAt/LastSeen and Labels["reportedOwner"] under the
			// registry lock; an async Upsert reading the live pointer would be
			// a data race.
			agentToUpdate := snapshotAgentSession(agent)
			go func() {
				if err := s.agentSessionLoader.Upsert(context.Background(), agentToUpdate); err != nil {
					s.logger.Error("failed to update agent session in database", "agent_id", req.AgentId, "error", err)
				}
			}()
		}
	}
	s.registry.Mu().Unlock()

	return &agentv1.HeartbeatResponse{}, nil
}

// sanitizeAgentLabels copies the system labels an agent reports at
// registration. It caps count and key/value lengths to keep the registration
// path from being stuffed with arbitrarily large label sets; empty keys or
// values are dropped and over-long values truncated. The platform contract
// key (agentBinarySha256) is exempt from the count cap: map iteration order
// is random, and a full-cap break would silently drop the sole source of the
// fingerprint anchor by luck — the cap constrains user-chosen labels; there
// is exactly 1 platform key and it does not consume quota.
func sanitizeAgentLabels(agentLabels map[string]string) map[string]string {
	const (
		maxLabels = 32
		maxKeyLen = 64
		maxValLen = 256
	)
	sysVal := ""
	if fp := strings.TrimSpace(agentLabels[labels.AgentBinarySHA256]); fp != "" {
		if len(fp) > maxValLen {
			fp = fp[:maxValLen]
		}
		sysVal = fp
	}
	out := make(map[string]string, min(len(agentLabels), maxLabels))
	for k, v := range agentLabels {
		if k == labels.AgentBinarySHA256 {
			continue // platform key takes the exemption path: no quota use, immune to random order
		}
		if len(out) >= maxLabels {
			break
		}
		k = strings.TrimSpace(k)
		if k == "" || len(k) > maxKeyLen {
			continue
		}
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if len(v) > maxValLen {
			v = v[:maxValLen]
		}
		out[k] = v
	}
	if sysVal != "" {
		out[labels.AgentBinarySHA256] = sysVal
	}
	return out
}

// snapshotAgentSession copies a session snapshot under the registry lock
// (for async persistence). The value copy covers scalars and map references:
// Functions/Providers are replace-semantics (re-registration swaps in a new
// map and the old one is no longer written), so copying the reference is
// safe; Labels is merge-in-place semantics (heartbeats write reportedOwner,
// registration merges labels), so it must be deep-copied.
func snapshotAgentSession(a *reg.AgentSession) *reg.AgentSession {
	if a == nil {
		return nil
	}
	snap := *a
	if a.Labels != nil {
		snap.Labels = make(map[string]string, len(a.Labels))
		for k, v := range a.Labels {
			snap.Labels[k] = v
		}
	}
	return &snap
}

// shouldPersistSession throttles heartbeat persistence: at most one write
// per interval (the registration path is not throttled).
func (s *ControlService) shouldPersistSession(agentID string) bool {
	s.sessionPersistMu.Lock()
	defer s.sessionPersistMu.Unlock()
	now := time.Now()
	if s.sessionPersistInterval <= 0 {
		s.sessionPersistInterval = time.Minute
	}
	if s.sessionPersistAt == nil {
		s.sessionPersistAt = map[string]time.Time{}
	}
	if last, ok := s.sessionPersistAt[agentID]; ok && now.Sub(last) < s.sessionPersistInterval {
		return false
	}
	s.sessionPersistAt[agentID] = now
	return true
}

// validateProviderScope checks that the game/env a provider reports matches
// the agent session scope. Warnings go only to business-layer registration
// warnings (/system/functions/warnings, developer view) — layering
// principle: business layer (access contract) and support layer (ops
// alerts, resources/infrastructure) stay separate; ops does not care about
// business access issues and developers do not care about support-layer
// info. The fix loop is also business-layer: a consistent registration
// clears the provider's historical mismatch warnings (lifecycle follows
// registration behavior). Hard cut, no compatibility: an empty scope is a
// mismatch.
func (s *ControlService) validateProviderScope(ctx context.Context, req *agentv1.RegisterRequest, p *agentv1.AgentProcess, warningTexts *[]string) {
	// Hard cut, no compatibility (scope spec §14): the provider must report
	// a scope matching the agent session — empty values count as mismatch
	// too (the SDK must carry the scope explicitly).
	mismatches := make([]string, 0, 2)
	if p.GameId != req.GameId {
		mismatches = append(mismatches, fmt.Sprintf("game_id mismatch: provider=%q agent=%q", p.GameId, req.GameId))
	}
	if p.Env != req.Env {
		mismatches = append(mismatches, fmt.Sprintf("env mismatch: provider=%q agent=%q", p.Env, req.Env))
	}

	if len(mismatches) == 0 {
		// Consistent registration: clear this agent's historical scope
		// mismatch warnings (fix loop).
		s.registry.RemoveRegistrationWarnings(reg.RegistrationWarningFilter{
			GameID:  req.GameId,
			Env:     req.Env,
			AgentID: req.AgentId,
			Code:    "provider_scope_mismatch",
		})
		return
	}

	msg := fmt.Sprintf("service_id=%s: %s", p.ServiceId, strings.Join(mismatches, "; "))
	*warningTexts = append(*warningTexts, msg)
	s.logger.Warn("provider scope mismatch", "agent_id", req.AgentId, "service_id", p.ServiceId, "detail", msg)
	s.registry.UpsertRegistrationWarning(ctx, reg.FunctionRegistrationWarning{
		GameID:  req.GameId,
		Env:     req.Env,
		AgentID: req.AgentId,
		Code:    "provider_scope_mismatch",
		Message: msg,
	})
}

// sdkFloorRaise is one version observation that passed the floor and needs
// to raise the high watermark.
type sdkFloorRaise struct {
	language string
	version  string
}

// sdkFloorOutcome is the SDK sliding version floor verdict for one
// registration request: rejected holds the rejected function set (excluded
// from sess.Functions and contract materialization); raises holds the
// (language, version) observations to raise after registration succeeds.
type sdkFloorOutcome struct {
	rejected map[string]bool
	raises   []sdkFloorRaise
}

// evaluateSDKVersionFloor applies two gates:
//
//  1. Function-level minimum function version (function_version_floors):
//     compares against the descriptor's own version; older function
//     declarations are not materialized (prevents contract regression) with
//     a per-function warning;
//
//  2. Evaluates provider processes in the registration request against the
//     historical highest SDK version (high watermark) per
//     (game_id, env, sdk_language) (three-way sdkversion verdict):
//
//     - For languages with registry.sdkVersionMinimums configured, a process
//     whose self-reported version is below the configured value is rejected
//     outright (absolute floor, takes precedence over the high watermark,
//     and applies even without a watermark);
//     - Processes without self-reported sdk_language/sdk_version (custom
//     game servers dialing directly) do not join the floor; their functions
//     pass as usual and do not raise the watermark;
//     - Processes whose version fails to parse are always allowed (the
//     floor only applies when both ends parse);
//     - Processes behind by more than the tolerance window (2+ minors or
//     1+ major) have their exclusively-declared functions removed from this
//     registration — when multiple processes cross-provide the same
//     function, it is not removed as long as any allowed process also
//     declares it (avoids collateral damage), even if some of its declarers
//     are rejected.
//
// Removal only affects the function surface (sess.Functions and the
// materialization path); provider process records and their self-reported
// function_ids stay in the session (the process exists as a fact, and the
// first scheduling-candidate gate is agent.Functions, so no misrouting).
// The connection stays up; rejection is conveyed via registration warnings +
// RegisterResponse.warnings into the agent log.
func (s *ControlService) evaluateSDKVersionFloor(ctx context.Context, req *agentv1.RegisterRequest, warningTexts *[]string) sdkFloorOutcome {
	outcome := sdkFloorOutcome{rejected: map[string]bool{}}
	rejectedByProc := map[string][]string{} // service_id -> functions whose declarations were rejected
	allowedDeclared := map[string]bool{}    // functions declared by any allowed process
	// Function-level minimum version floor (function_version_floors table,
	// configured per function in the UI): fetched once in bulk, judged per
	// function — declarations below the function's configured value are
	// rejected individually (other qualifying functions in the same process
	// are unaffected), with priority above the language-level yaml and the
	// high watermark (the latter two are process-level verdicts; the
	// function-level gate adds another layer on the allowed path). For
	// processes that do not self-report a version (empty SdkVersion), Below
	// is always false and the function-level floor does not apply
	// (consistently conservative).
	// Function-level minimum version floor (function_version_floors table,
	// configured per function in the UI): what is compared is the function
	// descriptor's own version, independent of the SDK version — within a
	// rolling upgrade window, re-registration from an old game server would
	// flush the materialized contract back to the old version (contract
	// regression/oscillation); old function declarations below the
	// configured value are not materialized (warning only), so the contract
	// never regresses. Unparseable versions (empty/"unknown") do not trigger
	// it (consistently conservative, Below always false).
	fnFloors := s.registry.GetFunctionVersionFloors(req.GameId, req.Env)
	for _, f := range req.Functions {
		if f == nil || f.Id == "" {
			continue
		}
		min, ok := fnFloors[f.Id]
		if !ok || min == "" {
			continue
		}
		if sdkversion.Below(f.Version, min) {
			outcome.rejected[f.Id] = true
			msg := fmt.Sprintf("function_id=%s version=%s below configured minimum %s: function registration rejected", f.Id, f.Version, min)
			*warningTexts = append(*warningTexts, msg)
			s.logger.Warn("function version floor rejected registration", "agent_id", req.AgentId, "function_id", f.Id, "function_version", f.Version, "configured_minimum", min)
			s.registry.UpsertRegistrationWarning(ctx, reg.FunctionRegistrationWarning{
				GameID:     req.GameId,
				Env:        req.Env,
				AgentID:    req.AgentId,
				FunctionID: f.Id,
				Version:    f.Version,
				Code:       reg.WarningCodeFunctionVersionBelowMinimum,
				Message:    msg,
			})
		} else {
			// Fix loop (lifecycle follows registration behavior, aligned
			// with provider_scope_mismatch): a successful registration at a
			// qualifying version clears the function's historical rejection
			// warning — the execution-side floor interception verdict
			// (dispatcher.noLiveAgentError) relies on "warning exists
			// ⟹ the most recent registration is still intercepted"; without
			// clearing, a recovered function would be misreported as
			// floor-intercepted.
			s.registry.RemoveRegistrationWarnings(reg.RegistrationWarningFilter{
				GameID:     req.GameId,
				Env:        req.Env,
				FunctionID: f.Id,
				Code:       reg.WarningCodeFunctionVersionBelowMinimum,
			})
		}
	}
	if len(req.Processes) == 0 {
		return outcome
	}
	for _, p := range req.Processes {
		if p == nil || p.ServiceId == "" {
			continue
		}
		language := strings.TrimSpace(p.SdkLanguage)
		if language == "" || strings.TrimSpace(p.SdkVersion) == "" {
			for _, fid := range p.FunctionIds {
				allowedDeclared[fid] = true
			}
			continue
		}
		// Configured minimum version floor (registry.sdkVersionMinimums):
		// absolute floor, takes precedence over the sliding high watermark —
		// registration is rejected below the configured value even with no
		// watermark observation yet. Unparseable versions do not trigger it
		// (Below always false, as conservative as the watermark floor).
		if minimum, ok := s.sdkVersionMinimums[strings.ToLower(language)]; ok && sdkversion.Below(p.SdkVersion, minimum) {
			rejectedByProc[p.ServiceId] = p.FunctionIds
			msg := fmt.Sprintf("service_id=%s sdk=%s/%s below configured minimum %s: function registration rejected (%d functions)", p.ServiceId, language, p.SdkVersion, minimum, len(p.FunctionIds))
			*warningTexts = append(*warningTexts, msg)
			s.logger.Warn("sdk version below configured minimum", "agent_id", req.AgentId, "service_id", p.ServiceId, "sdk_language", language, "sdk_version", p.SdkVersion, "configured_minimum", minimum, "functions", len(p.FunctionIds))
			s.registry.UpsertRegistrationWarning(ctx, reg.FunctionRegistrationWarning{
				GameID:  req.GameId,
				Env:     req.Env,
				AgentID: req.AgentId,
				Code:    reg.WarningCodeSDKVersionBelowMinimum,
				Message: msg,
			})
			continue
		}
		floor := s.registry.GetSDKVersionFloor(req.GameId, req.Env, language)
		switch sdkversion.Compare(p.SdkVersion, floor) {
		case sdkversion.VerdictAllow:
			for _, fid := range p.FunctionIds {
				allowedDeclared[fid] = true
			}
			// Unparseable versions always Compare to Allow, but only
			// parseable versions are recorded in the high watermark.
			if sdkversion.Parseable(p.SdkVersion) {
				outcome.raises = append(outcome.raises, sdkFloorRaise{language: language, version: p.SdkVersion})
			}
		case sdkversion.VerdictAllowWithWarning:
			for _, fid := range p.FunctionIds {
				allowedDeclared[fid] = true
			}
			msg := fmt.Sprintf("service_id=%s sdk=%s/%s behind high watermark %s: registration accepted, upgrade the SDK", p.ServiceId, language, p.SdkVersion, floor)
			*warningTexts = append(*warningTexts, msg)
			s.logger.Warn("sdk version behind high watermark", "agent_id", req.AgentId, "service_id", p.ServiceId, "sdk_language", language, "sdk_version", p.SdkVersion, "high_watermark", floor)
			s.registry.UpsertRegistrationWarning(ctx, reg.FunctionRegistrationWarning{
				GameID:  req.GameId,
				Env:     req.Env,
				AgentID: req.AgentId,
				Code:    reg.WarningCodeSDKVersionBehind,
				Message: msg,
			})
		case sdkversion.VerdictReject:
			rejectedByProc[p.ServiceId] = p.FunctionIds
			msg := fmt.Sprintf("service_id=%s sdk=%s/%s behind high watermark %s by 2+ minors or 1+ major: function registration rejected (%d functions)", p.ServiceId, language, p.SdkVersion, floor, len(p.FunctionIds))
			*warningTexts = append(*warningTexts, msg)
			s.logger.Warn("sdk version floor rejected registration", "agent_id", req.AgentId, "service_id", p.ServiceId, "sdk_language", language, "sdk_version", p.SdkVersion, "high_watermark", floor, "functions", len(p.FunctionIds))
			s.registry.UpsertRegistrationWarning(ctx, reg.FunctionRegistrationWarning{
				GameID:  req.GameId,
				Env:     req.Env,
				AgentID: req.AgentId,
				Code:    reg.WarningCodeSDKVersionFloorRejected,
				Message: msg,
			})
		}
	}
	for _, fids := range rejectedByProc {
		for _, fid := range fids {
			// Cross-provision protection: do not remove the function if any
			// allowed process (or a process without SDK self-report) also
			// declares it — allowed providers can still serve it, and
			// rejection must not create an availability gap.
			if !allowedDeclared[fid] {
				outcome.rejected[fid] = true
			}
		}
	}
	return outcome
}

func (s *ControlService) handleRegisterCapabilitiesRequest(ctx context.Context, req *agentv1.RegisterCapabilitiesRequest) (*agentv1.RegisterCapabilitiesResponse, error) {
	if s.upstream != nil {
		return s.upstream.HandleRegisterCapabilities(ctx, req)
	}

	if req.Provider == nil || req.Provider.Id == "" {
		return nil, fmt.Errorf("provider metadata is required")
	}

	manifestData, err := decompressManifest(req.ManifestJsonGz)
	if err != nil {
		return nil, fmt.Errorf("invalid manifest (gzip): %w", err)
	}

	providerCaps := reg.OpenAPIProviderCaps{
		ID:         req.Provider.Id,
		Version:    req.Provider.Version,
		Lang:       req.Provider.Lang,
		SDK:        req.Provider.Sdk,
		OpenAPIDoc: manifestData,
		UpdatedAt:  time.Now(),
	}
	// Upsert only errors on an empty ID; the ID is guaranteed non-empty by
	// the upstream provider registration validation.
	_ = s.registry.UpsertOpenAPIProvider(providerCaps)

	s.logger.Info("Provider capabilities registered", "provider_id", req.Provider.Id)

	return &agentv1.RegisterCapabilitiesResponse{}, nil
}

func validateAndNormalizeFunctions(items []*agentv1.FunctionDescriptor) ([]*agentv1.FunctionDescriptor, []registerWarning) {
	if len(items) == 0 {
		return nil, nil
	}
	byID := make(map[string]*agentv1.FunctionDescriptor, len(items))
	warnings := make([]registerWarning, 0)
	for idx, f := range items {
		if f == nil {
			warnings = append(warnings, registerWarning{Code: "nil_function", Message: fmt.Sprintf("functions[%d] is nil and skipped", idx)})
			continue
		}
		fid := strings.TrimSpace(strings.ToLower(f.GetId()))
		if fid == "" {
			warnings = append(warnings, registerWarning{Code: "empty_function_id", Message: fmt.Sprintf("functions[%d] has empty function_id and skipped", idx)})
			continue
		}
		if !functionIDPattern.MatchString(fid) {
			warnings = append(warnings, registerWarning{Code: "invalid_function_id", FunctionID: fid, Version: f.GetVersion(), Message: fmt.Sprintf("function_id=%s invalid format (expected lowercase dotted id) and skipped", fid)})
			continue
		}
		version := strings.TrimSpace(f.GetVersion())
		if !isValidSemver(version) {
			warnings = append(warnings, registerWarning{Code: "invalid_version", FunctionID: fid, Version: version, Message: fmt.Sprintf("function_id=%s version=%s invalid semver and skipped", fid, version)})
			continue
		}
		if forbiddenKey, ok := descriptorPresentationField(f); ok {
			warnings = append(warnings, registerWarning{Code: "function_presentation_field_not_allowed", FunctionID: fid, Version: version, Message: fmt.Sprintf("function_id=%s registers presentation field %q; function registration only accepts executable capability contract and is skipped", fid, forbiddenKey)})
			continue
		}
		f.Id = fid
		f.Resource = strings.TrimSpace(strings.ToLower(f.GetResource()))
		f.Operation = strings.TrimSpace(strings.ToLower(f.GetOperation()))
		if prev, ok := byID[fid]; ok {
			compare := compareSemver(f.GetVersion(), prev.GetVersion())
			if compare > 0 {
				warnings = append(warnings, registerWarning{Code: "duplicate_function_id", FunctionID: fid, Version: f.GetVersion(), Message: fmt.Sprintf("duplicate function_id=%s detected; keep higher version %s over %s", fid, f.GetVersion(), prev.GetVersion())})
				byID[fid] = f
			} else {
				warnings = append(warnings, registerWarning{Code: "duplicate_function_id", FunctionID: fid, Version: prev.GetVersion(), Message: fmt.Sprintf("duplicate function_id=%s detected; keep higher version %s over %s", fid, prev.GetVersion(), f.GetVersion())})
			}
			continue
		}
		byID[fid] = f
	}
	out := make([]*agentv1.FunctionDescriptor, 0, len(byID))
	for _, f := range byID {
		out = append(out, f)
	}
	return out, warnings
}

func descriptorPresentationField(f *agentv1.FunctionDescriptor) (string, bool) {
	if f == nil {
		return "", false
	}
	// FunctionDescriptor has no presentation fields. Reject unknown protobuf
	// fields at the registration boundary instead of silently carrying an old
	// page/UI extension into FunctionContract.
	if unknown := f.ProtoReflect().GetUnknown(); len(unknown) > 0 {
		return "unknown_proto_fields", true
	}
	// Schemas belong to the executable capability contract, but they must not
	// carry dashboard presentation extensions (x-menu, x-table-columns,
	// formily, ...). Reject the whole descriptor instead of silently
	// persisting a smuggled UI hint.
	if field, _, ok := registrationguard.ScanJSON(f.GetInputSchema()); ok {
		return "inputSchema." + field, true
	}
	if field, _, ok := registrationguard.ScanJSON(f.GetOutputSchema()); ok {
		return "outputSchema." + field, true
	}
	return "", false
}

func isValidSemver(v string) bool {
	return versionutil.IsValid(v)
}

func compareSemver(a, b string) int {
	parse := func(raw string) [3]int {
		s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
		parts := strings.SplitN(s, "-", 2)
		num := parts[0]
		p := strings.Split(num, ".")
		out := [3]int{0, 0, 0}
		for i := 0; i < len(p) && i < 3; i++ {
			n, err := strconv.Atoi(p[i])
			if err != nil {
				return out
			}
			out[i] = n
		}
		return out
	}
	va := parse(a)
	vb := parse(b)
	for i := 0; i < 3; i++ {
		if va[i] > vb[i] {
			return 1
		}
		if va[i] < vb[i] {
			return -1
		}
	}
	return 0
}

func decompressManifest(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("manifest data is empty")
	}
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to create gzip reader: %w", err)
	}
	defer func() { _ = reader.Close() }()
	return io.ReadAll(reader)
}

func cloneStringMap(input map[string]string) map[string]string {
	if len(input) == 0 {
		return nil
	}
	out := make(map[string]string, len(input))
	for key, value := range input {
		out[key] = value
	}
	return out
}

// ControlHandler wraps ControlService to implement the Handler interface.
type ControlHandler struct {
	service *ControlService
}

// NewControlHandler creates a new control handler.
func NewControlHandler(service *ControlService) *ControlHandler {
	return &ControlHandler{service: service}
}

func (h *ControlHandler) HandleRegister(ctx context.Context, req *agentv1.RegisterRequest) (*agentv1.RegisterResponse, error) {
	return h.service.handleRegisterRequest(ctx, req, "")
}

func (h *ControlHandler) HandleHeartbeat(ctx context.Context, req *agentv1.HeartbeatRequest) (*agentv1.HeartbeatResponse, error) {
	return h.service.handleHeartbeatRequest(ctx, req)
}

func (h *ControlHandler) HandleRegisterCapabilities(ctx context.Context, req *agentv1.RegisterCapabilitiesRequest) (*agentv1.RegisterCapabilitiesResponse, error) {
	return h.service.handleRegisterCapabilitiesRequest(ctx, req)
}
