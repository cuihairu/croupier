package ops

// ops online summary (agent-health-recovery-review §13.2, R3): a status
// matrix + evidence, never a single composite score (the weights have no
// real-data backing). Data semantics:
//   - probe result = each agent's most recent MetricsReport probe_stats
//     snapshot (30s batch-surface freshness) + the current state of the
//     server's local probe surface;
//   - online trend = gray-state "online data not integrated" (the SDK metric
//     entry is unscheduled; §13.4 lands with the first real game; reuses the
//     §5.5.3 not-integrated first-class state).
//   - protocol annotation = row-level probeType/protocol/phase pass-through
//     (the annotation surface of the §5.5.3 four protocol states): protocol
//     rows use it to distinguish unreachable / handshake failed / verified.
//
// The scope dimension comes from the X-Game-ID/X-Env headers
// (GameScopeFromContext): with a scope, same-scope rows plus platform-level
// rows (empty game/env) are shown; without a scope, everything is shown — the
// same semantics as the alert list (4862).

import (
	"context"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cuihairu/croupier/internal/common/response"
	"github.com/cuihairu/croupier/internal/svc"
)

// ProbeSummaryRequest is the summary query request (scope comes from the
// X-Game-ID/X-Env headers). TargetCategory is the category filter (target
// taxonomy design §4.4): empty = all; game|third_party rows are filtered by
// the server by scope+category (server-side aggregation, not frontend
// filtering); unknown values are rejected with 400. Unclassified legacy rows
// (old agents that did not carry a category) serve as authorized diagnostics
// only — they count toward neither category filter and are visible only
// under "all".
type ProbeSummaryRequest struct {
	TargetCategory string `form:"targetCategory"`
}

// Closed set of target categories (same semantics as
// core/healthprobe.TargetCategory*; the API surface validates its own closed
// set rather than importing the shared package).
const (
	probeCategoryAll     = ""
	probeCategoryGame    = "game"
	probeCategoryPartner = "third_party"
)

// probeCategoryValid validates the category filter value; empty = all.
func probeCategoryValid(v string) bool {
	switch v {
	case probeCategoryAll, probeCategoryGame, probeCategoryPartner:
		return true
	}
	return false
}

// probeCategoryMatches matches the row-level category: always true with no
// filter; with a filter, strict equality against the execution-time snapshot
// — unclassified rows (empty category) count toward neither category (no
// default to game).
func probeCategoryMatches(filter, category string) bool {
	if filter == probeCategoryAll {
		return true
	}
	return category == filter
}

// ProbeSummaryRow is one row of the status matrix (target × execution site).
type ProbeSummaryRow struct {
	AgentID string `json:"agentId"`
	Target  string `json:"target"`
	// Semantics declares the perspective (readiness, etc.).
	Semantics string `json:"semantics"`
	// GameID/Env is the target scope (empty = platform-level).
	GameID string `json:"gameId,omitempty"`
	Env    string `json:"env,omitempty"`
	// TargetCategory is the target's affiliation (game|third_party), carried
	// through from the config snapshot alongside the stats.
	TargetCategory string `json:"targetCategory,omitempty"`
	// Available is the probe result (kernel is binary: probing is a fact, not
	// a graduated score).
	Available bool `json:"available"`
	// WindowOpen reports whether the failure window was open at report time.
	WindowOpen bool `json:"windowOpen"`
	// WindowDurationMs is how long the open window has lasted so far.
	WindowDurationMs int64 `json:"windowDurationMs,omitempty"`
	// Checked/Failed/SuccessRate are the aggregated counts over the recent
	// window (normal-state aggregation semantics §13.1).
	Checked     int64   `json:"checked"`
	Failed      int64   `json:"failed"`
	SuccessRate float64 `json:"successRate"`
	// LastReason is the most recent failure reason (abnormal-state evidence).
	LastReason string `json:"lastReason,omitempty"`
	// LastReportAt is the freshness anchor of the row's data (RFC3339; for
	// server-local rows it is the snapshot moment).
	LastReportAt string `json:"lastReportAt,omitempty"`
	// ProbeType is the checker type (http|tcp|db|protocol); Protocol is the
	// game-protocol adapter name (only for type=protocol going through the
	// adapter); Phase is the stage marker of the most recent failure (the
	// protocol Detailing exit). The three carry the §5.5.3 "four protocol
	// states" onto the panel: protocol rows can distinguish unreachable (no
	// phase) / handshake failed (phase=login, etc.) / verified
	// (Available=true) without parsing the lastReason text.
	ProbeType string `json:"probeType,omitempty"`
	Protocol  string `json:"protocol,omitempty"`
	Phase     string `json:"phase,omitempty"`
	// ProtocolExpected marks a target that declared a protocol expectation but
	// only landed on the http/tcp/db layer (the §5.5.3
	// reachable-unverified trigger; the panel uses it for the
	// "reachable ≠ usable" gray state).
	ProtocolExpected bool `json:"protocolExpected,omitempty"`
}

// ProbeSummaryResponse is the online summary response.
type ProbeSummaryResponse struct {
	// OnlineDataIntegrated reports whether the online data entry is integrated
	// (§13.2 B#2: the source is the game servers' own reporting; the SDK
	// metric entry is unscheduled — a gray-state first-class status, no
	// second implementation invented).
	OnlineDataIntegrated bool              `json:"onlineDataIntegrated"`
	Rows                 []ProbeSummaryRow `json:"rows"`
}

// ProbeSummary GET /api/v1/ops/probe/summary。
func (s *Service) ProbeSummary(ctx context.Context, req *ProbeSummaryRequest) (*ProbeSummaryResponse, error) {
	if req == nil {
		req = &ProbeSummaryRequest{}
	}
	if !probeCategoryValid(req.TargetCategory) {
		return nil, fmt.Errorf("targetCategory must be game|third_party (got %q)", req.TargetCategory)
	}
	category := req.TargetCategory
	scope := svc.GameScopeFromContext(ctx)
	resp := &ProbeSummaryResponse{OnlineDataIntegrated: false, Rows: []ProbeSummaryRow{}}

	// Agent view: the most recently reported probe_stats snapshot.
	if s.svcCtx != nil && s.svcCtx.MetricsStore != nil {
		for _, agentID := range s.svcCtx.MetricsStore.ListAgents() {
			entry, ok := s.svcCtx.MetricsStore.GetLatest(agentID)
			if !ok || entry == nil || entry.Report == nil {
				continue
			}
			for _, st := range entry.Report.GetProbeStats() {
				if st == nil {
					continue
				}
				if !scopeMatches(scope, st.GetGameId(), st.GetEnv()) {
					continue
				}
				if !probeCategoryMatches(category, st.GetTargetCategory()) {
					continue
				}
				resp.Rows = append(resp.Rows, ProbeSummaryRow{
					AgentID:          agentID,
					Target:           st.GetTarget(),
					Semantics:        st.GetSemantics(),
					GameID:           st.GetGameId(),
					Env:              st.GetEnv(),
					TargetCategory:   st.GetTargetCategory(),
					Available:        !st.GetWindowOpen(),
					WindowOpen:       st.GetWindowOpen(),
					WindowDurationMs: st.GetWindowDurationMs(),
					Checked:          st.GetChecked(),
					Failed:           st.GetFailed(),
					SuccessRate:      st.GetSuccessRate(),
					LastReason:       st.GetLastReason(),
					LastReportAt:     entry.Received.UTC().Format(time.RFC3339),
					ProbeType:        st.GetProbeType(),
					Protocol:         st.GetProtocol(),
					Phase:            st.GetPhase(),
					ProtocolExpected: st.GetProtocolExpected(),
				})
			}
		}
	}

	// Server view: the current state of the local probe surface (§4.3 keeps
	// multiple perspectives side by side, agentID=server).
	if s.svcCtx != nil && s.svcCtx.ServerProbes != nil {
		now := time.Now().UTC().Format(time.RFC3339)
		for _, st := range s.svcCtx.ServerProbes.Statuses() {
			// Server-local targets are inherently platform-level (no game/env
			// affiliation).
			if !scopeMatches(scope, "", "") {
				continue
			}
			if !probeCategoryMatches(category, st.Category) {
				continue
			}
			resp.Rows = append(resp.Rows, ProbeSummaryRow{
				AgentID:          svc.ServerProbeAgentID,
				Target:           st.Target,
				Semantics:        st.Semantics,
				TargetCategory:   st.Category,
				Available:        st.Available,
				WindowOpen:       st.WindowOpen,
				WindowDurationMs: st.DurationMS,
				LastReason:       st.LastReason,
				LastReportAt:     now,
				ProbeType:        st.ProbeType,
				Protocol:         st.Protocol,
				Phase:            st.Phase,
				ProtocolExpected: st.ProtocolExpected,
			})
		}
	}
	return resp, nil
}

// scopeMatches: a ctx with an empty scope shows everything; a scoped ctx
// shows same-scope rows plus platform-level rows (empty game/env; the same
// semantics as the alert list, 4862).
func scopeMatches(scope svc.GameScope, gameID, env string) bool {
	if scope.GameID == "" && scope.Env == "" {
		return true
	}
	if gameID == "" && env == "" {
		return true
	}
	if scope.GameID != "" && gameID != scope.GameID {
		return false
	}
	if scope.Env != "" && env != scope.Env {
		return false
	}
	return true
}

// ProbeSummaryHandler handles GET /api/v1/ops/probe/summary?targetCategory=…
// The closed-set validation of the category filter value is rejected with 400
// at the handler surface (target taxonomy design §4.4: reject unknown
// values).
func (h *Handler) ProbeSummaryHandler(c *gin.Context) {
	var req ProbeSummaryRequest
	if err := bindOpsRequest(c, &req); err != nil {
		response.Error(c, err)
		return
	}
	if !probeCategoryValid(req.TargetCategory) {
		response.BadRequest(c, fmt.Sprintf("targetCategory must be game|third_party (got %q)", req.TargetCategory))
		return
	}
	resp, err := h.service.ProbeSummary(c.Request.Context(), &req)
	if err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, resp)
}
