package svc

// server local probe assembly (agent-health-recovery-review §4.2/§4.3, R3 server-side
// kernel assembly): probes targets where "only the server perspective is the ops ground truth" — the server's own
// dependencies (server database/internal API) and third-party platform APIs only the server can reach. The implementation layer is shared with the
// agents via core/healthprobe (zero second implementation); instances are assembled independently; window/detail events are
// packaged by the uplink bridge and delivered back via callback (the same Alert lifecycle as agent uplinks, perspective tag=server).

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/cuihairu/croupier/core/healthprobe"
	"github.com/cuihairu/croupier/core/report"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"google.golang.org/protobuf/proto"
)

// ProbeEventSend is the server local probe event inbound callback (production=ControlService's probe
// event entry: diagnosis loop + window→Alert lifecycle; injected in tests). Local consumption has no retransmission channel,
// failure semantics only log, hence no error return.
type ProbeEventSend func(ctx context.Context, ev *opsv1.AlertEvent)

// ServerProbeAgentID is the server perspective constant (ground truth in core/report: shared by the
// uplink bridge packaging side and the server inbound fallback).
const ServerProbeAgentID = report.ServerProbeAgentID

// ServerProbeManager is the server local probe surface: multi-target probes + uplink bridge. An empty target set is
// not assembled (nil return), zero behavior difference from the status quo.
type ServerProbeManager struct {
	manager          *healthprobe.Manager
	uplinks          map[string]*report.ProbeUplink
	order            []string
	semByTarget      map[string]string
	categoryByTarget map[string]string
	// typeByTarget/protocolByTarget are the target type and game protocol adapter names (statically
	// declared at config time, carried out with Statuses — consumers can distinguish protocol
	// probes from network/storage probes without parsing last_reason text; the §5.5.3 four-state labeling surface).
	typeByTarget     map[string]string
	protocolByTarget map[string]string
	// expectedByTarget holds the target protocol expectation declarations (§5.5.3 reachable-unverified trigger bit):
	// pure config facts, carried out with Statuses so the panel can mark "reachable ≠ available / protocol probing not wired in".
	expectedByTarget map[string]bool
	// phaseMu guards phaseByTarget: routeResult is called back concurrently by probe goroutines,
	// concurrent with the Statuses read side; the same semantics on the agent side live in ProbeUplink.lastPhase.
	phaseMu       sync.Mutex
	phaseByTarget map[string]string
	logger        *slog.Logger
}

// NewServerProbeManager assembles the server local probe surface. Invalid targets (duplicate names/unknown types/
// db Checker driver not registered) fail the whole call — a misconfigured probe surface fails startup, same policy
// as the agent probe surface (a misconfigured observability surface probing silently is more dangerous than erroring). An empty target set returns (nil, nil).
func NewServerProbeManager(cfgs []healthprobe.TargetConfig, send ProbeEventSend, maxDetailsPerWindow int, logger *slog.Logger) (*ServerProbeManager, error) {
	if len(cfgs) == 0 {
		return nil, nil
	}
	if logger == nil {
		logger = slog.Default()
	}
	if send == nil {
		send = func(context.Context, *opsv1.AlertEvent) {}
	}

	// The uplink bridge's send receives a proto-serialized body (isomorphic to agent uplinks over the wire);
	// here it is unwrapped and dispatched to the local callback — both the packaging and consumption sides are fully isomorphic to the agent path, no second implementation.
	// Unwrap failures are swallowed (logging would spam; the packaging side in the same process cannot produce a bad packet).
	wrappedSend := func(ctx context.Context, body []byte) error {
		ev := &opsv1.AlertEvent{}
		if err := proto.Unmarshal(body, ev); err != nil {
			return nil
		}
		send(ctx, ev)
		return nil
	}

	uplinks := make(map[string]*report.ProbeUplink, len(cfgs))
	semByTarget := make(map[string]string, len(cfgs))
	categoryByTarget := make(map[string]string, len(cfgs))
	typeByTarget := make(map[string]string, len(cfgs))
	protocolByTarget := make(map[string]string, len(cfgs))
	expectedByTarget := make(map[string]bool, len(cfgs))
	order := make([]string, 0, len(cfgs))
	for _, tc := range cfgs {
		name := strings.TrimSpace(tc.Name)
		if _, dup := uplinks[name]; dup {
			return nil, fmt.Errorf("server probe target %q duplicated", name)
		}
		sem := tc.Semantics
		if sem == "" {
			sem = healthprobe.SemanticsReadiness
		}
		uplinks[name] = report.NewProbeUplink(report.ProbeUplinkConfig{
			AgentID:             report.ServerProbeAgentID,
			Target:              name,
			TargetCategory:      tc.Category,
			Semantics:           sem,
			ProbeType:           string(tc.Type),
			Protocol:            tc.Protocol,
			ProtocolExpected:    tc.ProtocolExpected,
			MaxDetailsPerWindow: maxDetailsPerWindow,
		}, wrappedSend)
		semByTarget[name] = string(sem)
		categoryByTarget[name] = tc.Category
		typeByTarget[name] = string(tc.Type)
		protocolByTarget[name] = tc.Protocol
		expectedByTarget[name] = tc.ProtocolExpected
		order = append(order, name)
	}

	m := &ServerProbeManager{uplinks: uplinks, order: order, semByTarget: semByTarget,
		categoryByTarget: categoryByTarget, typeByTarget: typeByTarget, protocolByTarget: protocolByTarget,
		expectedByTarget: expectedByTarget,
		phaseByTarget:    map[string]string{}, logger: logger}
	manager, err := healthprobe.NewManager(cfgs, "", "", m.routeWindow, m.routeResult)
	if err != nil {
		return nil, err
	}
	m.manager = manager
	return m, nil
}

// routeWindow routes window events to the target uplink bridge (the manager hands us a shared callback).
func (m *ServerProbeManager) routeWindow(ev healthprobe.WindowEvent) {
	if up, ok := m.uplinks[ev.Window.Target]; ok {
		up.OnWindow(ev)
	}
}

// routeResult routes a single result: failure details immediately (asymmetric reporting §13.1).
func (m *ServerProbeManager) routeResult(res healthprobe.Result) {
	if up, ok := m.uplinks[res.Target]; ok {
		up.OnResult(res)
	}
	// Failure phase markers are retained (same semantics as ProbeUplink.lastPhase): written only on failure,
	// success does not overwrite — the rule is "the phase of the most recent failure", consistent with lastReason.
	if !res.OK {
		m.phaseMu.Lock()
		m.phaseByTarget[res.Target] = res.Details["phase"]
		m.phaseMu.Unlock()
	}
}

// Targets returns the assembled target names (in config declaration order).
func (m *ServerProbeManager) Targets() []string {
	if m == nil {
		return nil
	}
	return append([]string(nil), m.order...)
}

// ServerProbeStatus is the current state snapshot of a single target (consumed by the ops summary page).
type ServerProbeStatus struct {
	Target     string
	Semantics  string
	Category   string
	Available  bool
	WindowOpen bool
	DurationMS int64
	LastReason string
	// ProbeType/Protocol are the target type and game protocol adapter names; Phase is the
	// phase marker of the most recent failure (the protocol Detailing outlet, empty for checkers without a phase). Together the three form
	// the §5.5.3 "protocol four-state" labeling surface: unreachable / handshake failed / verified.
	ProbeType string
	Protocol  string
	Phase     string
	// ProtocolExpected reports whether the target declared a protocol expectation (reachable-unverified trigger bit).
	ProtocolExpected bool
}

// Statuses returns current state snapshots for all server targets (the read side does not probe — it presents
// the current state without injecting new facts, the same policy as the agent side's "read the probe_stats snapshot").
func (m *ServerProbeManager) Statuses() []ServerProbeStatus {
	if m == nil || m.manager == nil {
		return nil
	}
	out := make([]ServerProbeStatus, 0, len(m.order))
	for _, p := range m.manager.Probes() {
		name := p.Target()
		m.phaseMu.Lock()
		phase := m.phaseByTarget[name]
		m.phaseMu.Unlock()
		st := ServerProbeStatus{
			Target:           name,
			Semantics:        m.semByTarget[name],
			Category:         m.categoryByTarget[name],
			Available:        p.Available(),
			ProbeType:        m.typeByTarget[name],
			Protocol:         m.protocolByTarget[name],
			Phase:            phase,
			ProtocolExpected: m.expectedByTarget[name],
		}
		if w, open := p.CurrentWindow(); open {
			st.WindowOpen = true
			st.DurationMS = w.DurationMS
			st.LastReason = w.LastReason
		}
		out = append(out, st)
	}
	return out
}

// Start starts all probes (blocks until ctx is cancelled). Intervals follow the local config declaration (probe.policy
// sampling strategy only applies to the agent-side sampling surface — the server probes its own dependencies, nothing to dispatch).
func (m *ServerProbeManager) Start(ctx context.Context) {
	if m == nil || m.manager == nil {
		return
	}
	m.manager.Start(ctx)
}

// ProbeOnceByName runs a manual diagnosis (§4.2): probes a configured target once immediately and returns the result.
// An unconfigured target returns ok=false (the 404 semantics live in the API layer). The probe result also goes through the window state
// machine and the uplink bridge — manual diagnosis and periodic probing share one source of truth.
func (m *ServerProbeManager) ProbeOnceByName(target string) (healthprobe.Result, bool) {
	if m == nil || m.manager == nil {
		return healthprobe.Result{}, false
	}
	for _, p := range m.manager.Probes() {
		if p.Target() == target {
			return p.ProbeOnce(context.Background()), true
		}
	}
	return healthprobe.Result{}, false
}
