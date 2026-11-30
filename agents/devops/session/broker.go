package session

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cuihairu/croupier/agents/devops/config"
	"github.com/cuihairu/croupier/core/execlog"
)

// Audit is the audit channel (session-level application of the audit-first
// gate, agent-core §7.3): Admit is the admission credential (a connection is
// rejected unless the record is persisted), and Record leaves a result trail.
// Production wiring lives in runner (execlog Gate+Logger adapter); tests
// inject a fake.
type Audit interface {
	Admit(rec *execlog.Record) error
	Record(rec *execlog.Record) error
}

// Session audit action names (in the execlog source of truth, session
// events and command-execution events are distinguished by action).
const (
	actionSessionOpen = "session.open"
	actionSessionEnd  = "session.end"
)

// ExecAudit is the execlog adapter (production wiring).
type ExecAudit struct {
	Gate *execlog.Gate
	Log  *execlog.Logger
}

func (a *ExecAudit) Admit(rec *execlog.Record) error  { return a.Gate.Admit(rec) }
func (a *ExecAudit) Record(rec *execlog.Record) error { return a.Log.Record(rec) }

// Broker implements the session establishment chain (the order is fixed,
// §7.5): request validation → allowlist → audit persistence
// (admitted credential) → Provider Open; any failure rejects the request.
// The audit scope uses the Broker identity (the agent's registration tag),
// not the requester — the requester is untrusted, so identity comes from
// configuration.
type Broker struct {
	allow     *Allowlist
	audit     Audit
	provider  Target
	recorder  *Recorder // nil = no session archive written (audit still has the execlog trail)
	agentType string
	instance  string
	gameID    string
	env       string
	now       func() time.Time // injected in tests

	// onSession is the session observation callback (OBS-AGENT-001: open/end
	// success counters; nil = no metrics).
	mu        sync.Mutex
	onSession func(event string, success bool)
}

// NewBroker wires up the session establishment chain.
func NewBroker(allow *Allowlist, audit Audit, provider Target, rec *Recorder,
	agentType, instance, gameID, env string) *Broker {
	return &Broker{
		allow:     allow,
		audit:     audit,
		provider:  provider,
		recorder:  rec,
		agentType: agentType,
		instance:  instance,
		gameID:    gameID,
		env:       env,
		now:       time.Now,
	}
}

// SetSessionObserver wires the session observation callback
// (OBS-AGENT-001: event="open"/"end", success=success or failure; nil = no
// metrics). Observation failures never block the session chain.
func (b *Broker) SetSessionObserver(fn func(event string, success bool)) {
	b.mu.Lock()
	b.onSession = fn
	b.mu.Unlock()
}

func (b *Broker) observe(event string, success bool) {
	b.mu.Lock()
	fn := b.onSession
	b.mu.Unlock()
	if fn != nil {
		fn(event, success)
	}
}

// OpenSession runs the full establishment chain; closing the returned
// Session automatically writes the end-of-session archive.
func (b *Broker) OpenSession(ctx context.Context, req SessionRequest) (Session, error) {
	if b == nil || b.allow == nil || b.audit == nil || b.provider == nil {
		return nil, fmt.Errorf("session: broker not wired")
	}
	req.Operator = strings.TrimSpace(req.Operator)
	req.Host = strings.TrimSpace(req.Host)
	if req.Operator == "" {
		return nil, fmt.Errorf("session: operator is required")
	}
	if !req.Protocol.Valid() {
		return nil, fmt.Errorf("session: protocol %q not supported", req.Protocol)
	}
	if req.Host == "" || req.Port <= 0 || req.Port > 65535 {
		return nil, fmt.Errorf("session: host/port invalid")
	}
	if req.SessionID == "" {
		req.SessionID = newSessionID()
	}

	// 1) Check the allowlist first (rejections outside it must also leave a
	// trail: who tried to reach which host).
	if err := b.allow.Check(req.Host, req.Port, req.Protocol); err != nil {
		b.result(req, execlog.StatusFailure, err.Error(), 0)
		b.observe("open", false)
		return nil, err
	}

	// 2) Audit persistence = admission credential (no connection without an
	// audit channel).
	started := b.now()
	params, _ := json.Marshal(map[string]interface{}{
		"protocol": string(req.Protocol),
		"host":     req.Host,
		"port":     req.Port,
		"channel":  b.provider.Name(),
	})
	if err := b.audit.Admit(&execlog.Record{
		TaskID:        req.SessionID,
		Operator:      req.Operator,
		AgentType:     b.agentType,
		AgentInstance: b.instance,
		Action:        "session.open",
		Params:        params,
		Status:        execlog.StatusAdmitted, // execlog.Gate.Admit sets the same value again; the test fake records it directly
		GameID:        b.gameID,
		Env:           b.env,
		TsUnixMs:      started.UnixMilli(),
	}); err != nil {
		return nil, fmt.Errorf("session: audit-first rejected (channel not persisted): %w", err)
	}

	// 3) Provider Open (protocol channel).
	sess, err := b.provider.Open(ctx, req)
	elapsed := b.now().Sub(started).Milliseconds()
	if err != nil {
		b.result(req, execlog.StatusFailure, err.Error(), elapsed)
		b.observe("open", false)
		return nil, err
	}
	b.result(req, execlog.StatusSuccess, "", elapsed)
	b.observe("open", true)

	// 4) Session archive (start/end metadata). Interactive terminal channels
	// (SSH etc.) have their lifecycle settled by Hub — the end archive (EndStats
	// carrying replay statistics) and the end-of-session audit are written in a
	// single place in cleanup, so we return the native Terminal here to avoid
	// double counting; non-terminal channels (e.g. guacd pre-batch placeholders)
	// still use the archivedSession wrapper (Close writes the end archive).
	meta := SessionMeta{
		SessionID:     req.SessionID,
		Protocol:      string(req.Protocol),
		Host:          req.Host,
		Port:          req.Port,
		Operator:      req.Operator,
		Channel:       b.provider.Name(),
		StartedUnixMs: started.UnixMilli(),
	}
	if term, ok := sess.(Terminal); ok {
		if b.recorder != nil {
			_ = b.recorder.Start(meta) // archive failure does not roll back an admitted session; the caller handles logging
		}
		return term, nil
	}
	if b.recorder != nil {
		_ = b.recorder.Start(meta) // archive failure does not roll back an admitted session; the caller handles logging
	}
	return &archivedSession{Session: sess, meta: meta, rec: b.recorder, broker: b}, nil
}

// SwapAllowlist atomically replaces the whole allowlist (hot-effective when
// pushed down by configsync; Check readers always see one complete,
// consistent list). Returns (prev, cur) entry counts for logging.
func (b *Broker) SwapAllowlist(entries []config.AllowHost) (prev, cur int) {
	return b.allow.Swap(entries)
}

// Channel returns the session channel name (for identifying archives and logs).
func (b *Broker) Channel() string {
	if b == nil || b.provider == nil {
		return ""
	}
	return b.provider.Name()
}

// Refuse records rejections outside the establishment chain (Hub-side gates
// such as admission limits) — who tried to reach which host and why it was
// rejected also goes to audit (allowlist rejections are already recorded
// inside the chain; this fills the gap for outside gates).
func (b *Broker) Refuse(req SessionRequest, reason string) {
	if b == nil || b.audit == nil {
		return
	}
	if req.SessionID == "" {
		req.SessionID = newSessionID()
	}
	params, _ := json.Marshal(map[string]interface{}{
		"protocol": string(req.Protocol),
		"host":     req.Host,
		"port":     req.Port,
	})
	_ = b.audit.Record(&execlog.Record{
		TaskID:        req.SessionID,
		Operator:      req.Operator,
		AgentType:     b.agentType,
		AgentInstance: b.instance,
		Action:        actionSessionOpen,
		Params:        params,
		Status:        execlog.StatusFailure,
		Summary:       reason,
		GameID:        b.gameID,
		Env:           b.env,
		TsUnixMs:      b.now().UnixMilli(),
	})
}

// RecordEnd records the end-of-session audit trail (duration completes the
// four elements of a bastion-host audit record; called from Hub's single
// disconnect-cleanup point). outcome ∈ closed|eof|error|cast-broken|no-terminal-channel|…
func (b *Broker) RecordEnd(sessionID, operator, outcome string, elapsedMs int64) {
	if b == nil || b.audit == nil {
		return
	}
	status := execlog.StatusSuccess
	if outcome == "error" || outcome == "cast-broken" {
		status = execlog.StatusFailure
	}
	b.observe("end", status == execlog.StatusSuccess)
	_ = b.audit.Record(&execlog.Record{
		TaskID:        sessionID,
		Operator:      operator,
		AgentType:     b.agentType,
		AgentInstance: b.instance,
		Action:        actionSessionEnd,
		Status:        status,
		Summary:       outcome,
		DurationMs:    elapsedMs,
		GameID:        b.gameID,
		Env:           b.env,
		TsUnixMs:      b.now().UnixMilli(),
	})
}

// result writes one result record (observability trail, best effort —
// failure does not block the main flow).
func (b *Broker) result(req SessionRequest, status execlog.Status, summary string, elapsedMs int64) {
	rec := &execlog.Record{
		TaskID:        req.SessionID,
		Operator:      req.Operator,
		AgentType:     b.agentType,
		AgentInstance: b.instance,
		Action:        actionSessionOpen,
		Status:        status,
		Summary:       summary,
		DurationMs:    elapsedMs,
		GameID:        b.gameID,
		Env:           b.env,
		TsUnixMs:      b.now().UnixMilli(),
	}
	_ = b.audit.Record(rec)
}

// archivedSession wraps a session: Close writes the end-of-session archive
// (duration is the last of the four bastion-host audit elements).
type archivedSession struct {
	Session
	meta   SessionMeta
	rec    *Recorder
	broker *Broker
}

func (s *archivedSession) Close() error {
	err := s.Session.Close()
	outcome := "closed"
	if err != nil {
		outcome = "close-error"
	}
	if s.rec != nil {
		_ = s.rec.End(s.meta.SessionID, outcome)
	}
	return err
}
