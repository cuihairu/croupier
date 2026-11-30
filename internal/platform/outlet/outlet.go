// Package outlet implements the alert outlet abstraction (plugin-mechanism design §5.1):
// event sources only emit a unified envelope (AlertEvent), and the outlet manager
// delivers it along the registration chain. The internal outlet is always first in
// the chain, emits nothing externally, and is unaffected by degradation; external
// outlets are tried in order, with Retryable failures sliding to the next one and a
// failure at the end of the chain counted and logged (silent drops are forbidden).
// herald = the default external outlet option (herald.go); noop = the default
// no-op external registration (zero config = zero outbound, a hard constraint).
package outlet

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// Alert event kind closed set (plugin-mechanism §5.2; new kinds follow the
// corresponding agent profile).
const (
	// KindCaptureRuleHit capture rule hit (capture-agent profile §4.4).
	KindCaptureRuleHit = "capture.rule_hit"
	// KindDevopsBuildFailed devops build failure (devops-agent rule).
	KindDevopsBuildFailed = "devops.build_failed"
	// KindSupervisorBreaker supervisor breaker tripped (agent supervisor S2).
	KindSupervisorBreaker = "supervisor.breaker_tripped"
	// KindProbeUnavailable healthprobe failure window starts.
	KindProbeUnavailable = "probe.unavailable"
	// KindProbeRecovered healthprobe failure window recovers.
	KindProbeRecovered = "probe.recovered"
	// KindAlertInbound alert inbound forwarded to the outlet chain (M3 inbound webhook).
	KindAlertInbound = "alert.inbound"
	// KindIncidentReport periodic incident report push (incident-reports §6 distribution chain).
	KindIncidentReport = "incident-report"
)

// Alert severity closed set (three levels; each outlet maps urgency on its own).
const (
	SeverityCritical = "critical"
	SeverityWarning  = "warning"
	SeverityInfo     = "info"
)

// Outlet registry keys (§5.1 registry; the Name() return value is the config selector key).
const (
	// OutletInternal internal (station) outlet: built-in head of the chain, always
	// present, cannot be removed, zero outbound.
	OutletInternal = "internal"
	// OutletNoop external default no-op: the silent-but-real registration used when
	// no external outlet is configured.
	OutletNoop = "noop"
)

// Delivery retry parameters: bounded retries keep a broken outlet from dragging
// down the alert chain; a fixed short backoff is enough (an unreachable outlet is
// a deployment-level event, so exponential backoff adds little).
const (
	dispatchAttempts   = 3
	dispatchRetryDelay = 2 * time.Second
	dispatchTimeout    = 15 * time.Second
)

// DefaultStationRecipient is the default recipient group for the station outlet
// (the fallback audience when an event carries no Target; notifications without a
// category land in this group so nothing is lost — incident-reports §6).
const DefaultStationRecipient = "group:gm-ops"

// Scope is the nullable scope triple (used when outlets route audiences by scope;
// v1 event sources always carry at least agentId). CategorySlug lets report shards
// carry category context (the station notice scope lands in messages.Scope and is
// filtered by category audience on read — incident-reports §6).
type Scope struct {
	GameID       string
	Env          string
	AgentID      string
	CategorySlug string
}

// Envelope annotation keys (AlertEvent.Metadata; injected by the maintenance-state
// gate, server-status provider design §5).
const (
	// MetaSourceUnknown status source unreachable/unmappable (forensic annotation
	// when reporting anyway under fail-open).
	MetaSourceUnknown = "source_unknown"
	// MetaMaintenanceSuppressed event suppressed by the maintenance-state gate
	// (the whole chain stays silent; suppressed events never reach an outlet, so
	// this key only appears in logs and gate counters).
	MetaMaintenanceSuppressed = "maintenance_suppressed"
)

// ErrSuppressedByMaintenance is returned when an event is suppressed by the
// maintenance-state gate (the closing outcome of DispatchExternal; callers should
// treat it as "not delivered, with an explainable reason").
var ErrSuppressedByMaintenance = errors.New("suppressed by maintenance gate")

// AlertEvent is the unified alert event envelope shared between outlets
// (plugin-mechanism §5.2).
type AlertEvent struct {
	Kind             string // kind closed set
	Severity         string // severity closed set
	EventID          string // croupier's own event primary key (feeds idempotency)
	DedupKey         string // outlet-side dedup key (same key + same state folds; resend on state flip)
	Title            string // summary text (v1 passes it through directly, no templates)
	Body             string
	OccurredAtUnixMs int64             // event time
	Scope            Scope             // nullable triple
	Target           string            // audience ref (e.g. category-leader:<slug> / user:<id>); empty = outlet default audience
	Metadata         map[string]string // envelope extension slot (gate annotations; outlets render them as they see fit)
}

// DeliveryOutcome is the outlet receipt: the basis for degradation-chain decisions
// and failure counting (§5.1).
type DeliveryOutcome struct {
	Delivered bool   // whether delivery succeeded (receipt semantics defined by the implementation)
	Channel   string // actual delivery channel (herald kind / noop / internal)
	Retryable bool   // whether the failure is retryable (Permanent short-circuit classification carried over from M2)
}

// Outlet is the outlet interface slot (providers are pluggable: adding an outlet
// means one new implementation plus one config line, with zero changes to the event
// vocabulary or the alert pipeline). Deliver returns a receipt and an error: a
// non-nil error means delivery failed (the manager handles retries); implementations
// must be non-blocking-friendly (internal queue or a quick return).
type Outlet interface {
	// Name is the registry key ("internal" / "noop" / "herald" / "webhook").
	Name() string
	Deliver(ctx context.Context, ev AlertEvent) (DeliveryOutcome, error)
}

// permanentError marks a non-retryable error (rejection class: credentials/contract/
// 4xx semantics — retrying is pointless, the manager gives up immediately).
type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }

func (e *permanentError) Unwrap() error { return e.err }

// Permanent marks err as non-retryable; nil passes through unchanged.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &permanentError{err: err}
}

func isPermanent(err error) bool {
	var p *permanentError
	return errors.As(err, &p)
}

// GateFunc is the maintenance-state gate hook (server-status provider design §5):
// a pre-delivery ruling at the entry of the outlet chain. suppress=true → the whole
// chain stays silent (including the station outlet; persisted records unchanged);
// non-empty meta → merged into AlertEvent.Metadata (source_unknown etc., the
// forensic annotation when reporting anyway under fail-open). The outlet package
// does not depend on serverstatus — policy is injected by the svc wiring layer.
type GateFunc func(ctx context.Context, ev AlertEvent) (suppress bool, meta map[string]string)

// Manager delivers envelopes along the registration chain: the internal outlet is
// always delivered to and unaffected by degradation; external outlets are tried in
// order, with Retryable failures sliding to the next, success stopping the chain,
// and Permanent rejections terminating it. Counting and logging failures at the end
// of the chain is handled per-outlet by deliverOne (§5.4: silent drops forbidden).
type Manager struct {
	mu       chan struct{} // serializes outlets slice changes (Register and snapshot reads)
	outlets  []Outlet
	failures atomic.Int64             // cumulative delivery failures (for dashboard/log observation)
	gate     atomic.Pointer[GateFunc] // maintenance-state gate hook (unset = pass-through)
	sleep    func(time.Duration)
}

// NewManager creates an empty manager. Outlets take effect once registered via Register.
func NewManager() *Manager {
	return &Manager{mu: make(chan struct{}, 1), sleep: time.Sleep}
}

// Register adds one outlet; nil is ignored. Chain order = registration order
// (the config layer guarantees internal is first and externals are registered primary→backup).
func (m *Manager) Register(o Outlet) {
	if o == nil {
		return
	}
	m.mu <- struct{}{}
	m.outlets = append(m.outlets, o)
	<-m.mu
}

// Names returns the registered outlet names (diagnostics; snapshot order).
func (m *Manager) Names() []string {
	m.mu <- struct{}{}
	defer func() { <-m.mu }()
	out := make([]string, 0, len(m.outlets))
	for _, o := range m.outlets {
		out = append(out, o.Name())
	}
	return out
}

// Failures returns the cumulative delivery failure count.
func (m *Manager) Failures() int64 { return m.failures.Load() }

// SetGate installs the maintenance-state gate hook (wired once at startup; nil unmounts = pass-through).
func (m *Manager) SetGate(fn GateFunc) {
	if fn == nil {
		m.gate.Store(nil)
		return
	}
	m.gate.Store(&fn)
}

// applyGate evaluates the gate before delivery (design §1.2): it only applies to
// events that carry server location (non-empty Scope.AgentID) — events that cannot
// locate a server skip the gate and are delivered as usual (prefer over-reporting
// to missing reports). Merging meta into the event is copy-on-write and does not
// mutate the caller's envelope.
func (m *Manager) applyGate(ctx context.Context, ev AlertEvent) (AlertEvent, bool) {
	p := m.gate.Load()
	if p == nil || *p == nil || ev.Scope.AgentID == "" {
		return ev, false
	}
	suppress, meta := (*p)(ctx, ev)
	if len(meta) == 0 {
		return ev, suppress
	}
	out := ev
	// Capacity only uses len(ev.Metadata) to avoid the len+len overflow warning
	// surface; extra meta entries are absorbed by the map's natural growth
	// (meta is usually a handful of items, so the rehash cost is negligible).
	out.Metadata = make(map[string]string, len(ev.Metadata))
	for k, v := range ev.Metadata {
		out.Metadata[k] = v
	}
	for k, v := range meta {
		out.Metadata[k] = v
	}
	return out, suppress
}

// Dispatch delivers one envelope asynchronously: a single goroutine runs the whole
// chain (station always delivered + external chain degradation) with a panic recover
// as the last line of defense — an unavailable outlet must never block the alert
// chain; failures are only counted and logged. Inside the goroutine the maintenance
// gate runs first (suppressed = the whole chain stays silent including the station,
// persisted records unchanged; the gate already leaves counters and logs behind).
func (m *Manager) Dispatch(ev AlertEvent) {
	m.mu <- struct{}{}
	snapshot := make([]Outlet, len(m.outlets))
	copy(snapshot, m.outlets)
	<-m.mu
	go func() {
		defer func() { _ = recover() }()
		ev, suppress := m.applyGate(context.Background(), ev)
		if suppress {
			return
		}
		m.deliverChain(snapshot, ev)
	}()
}

// DispatchExternal synchronously delivers to the external chain only (used by
// incident-reports §6 distribution): station notifications are written directly by
// the caller via MessageSink (report shard recipients are leader accounts, and the
// outlet chain cannot know the category→leader mapping), so this path skips the
// station outlet. External chain semantics match deliverChain: stop on success,
// slide to the next outlet on Retryable failure, terminate on Permanent. Returns the
// receipt of the outlet that actually finalized delivery (the basis for persisting
// the report PushStatus). Events with server location pass through the maintenance
// gate first: suppression returns ErrSuppressedByMaintenance (v1 report events have
// no agentId and skip the gate; this branch is reserved for agent-located external events).
func (m *Manager) DispatchExternal(ctx context.Context, ev AlertEvent) (DeliveryOutcome, error) {
	m.mu <- struct{}{}
	snapshot := make([]Outlet, len(m.outlets))
	copy(snapshot, m.outlets)
	<-m.mu
	defer func() { _ = recover() }()
	ev, suppress := m.applyGate(ctx, ev)
	if suppress {
		return DeliveryOutcome{}, ErrSuppressedByMaintenance
	}
	var lastOutcome DeliveryOutcome
	var lastErr error
	for _, o := range snapshot {
		if o.Name() == OutletInternal {
			continue
		}
		outcome, err := m.deliverOne(o, ev)
		lastOutcome, lastErr = outcome, err
		if err == nil && outcome.Delivered {
			return outcome, nil
		}
		if err != nil && isPermanent(err) {
			return outcome, err
		}
		// No error but not delivered (outlet self-reported as undelivered) or Retryable failure: slide to the next outlet.
	}
	// Chain exhausted: return the closing receipt of the last external outlet (basis for persisting PushStatus).
	return lastOutcome, lastErr
}

// deliverChain degrades down the chain (§5.1): the station outlet is delivered first
// (always present, zero outbound, unaffected by degradation); external outlets are
// tried in order — stop on success, slide to the next on Retryable failure, and a
// Permanent rejection terminates the chain (retrying is pointless).
func (m *Manager) deliverChain(outlets []Outlet, ev AlertEvent) {
	defer func() { _ = recover() }()
	for _, o := range outlets {
		if o.Name() == OutletInternal {
			m.deliverOne(o, ev)
		}
	}
	for _, o := range outlets {
		if o.Name() == OutletInternal {
			continue
		}
		outcome, err := m.deliverOne(o, ev)
		if err == nil && outcome.Delivered {
			return
		}
		if err != nil && isPermanent(err) {
			return
		}
	}
}

// deliverOne delivers to a single outlet: bounded retries + Permanent short circuit;
// ultimate failure is counted and logged.
func (m *Manager) deliverOne(o Outlet, ev AlertEvent) (DeliveryOutcome, error) {
	defer func() { _ = recover() }()
	var lastErr error
	var lastOutcome DeliveryOutcome
	for attempt := 0; attempt < dispatchAttempts; attempt++ {
		if attempt > 0 {
			m.sleep(dispatchRetryDelay)
		}
		ctx, cancel := context.WithTimeout(context.Background(), dispatchTimeout)
		outcome, err := o.Deliver(ctx, ev)
		cancel()
		lastOutcome, lastErr = outcome, err
		if err == nil {
			return outcome, nil
		}
		if isPermanent(err) {
			break
		}
	}
	m.failures.Add(1)
	slog.WarnContext(context.Background(), "outlet: deliver failed after retries",
		"outlet", o.Name(), "kind", ev.Kind, "eventId", ev.EventID, "error", lastErr)
	return lastOutcome, lastErr
}

// StationNotice is the persistence payload for a station notification (messages row
// semantics; the outlet package does not depend on model — persistence is injected
// via MessageSink by the svc wiring).
type StationNotice struct {
	To      string // recipient (user:<id> with prefix stripped / group ref)
	Type    string // notification type: alert|report|system
	Title   string
	Content string
	Level   string         // info|warn|critical (mapped from event severity)
	Source  string         // producer (agentId / incident_report / system)
	RefType string         // association type: alert|report|event
	RefID   string         // associated object ID (EventID)
	Scope   map[string]any // visibility context (non-empty gameId/env/agentId entries)
}

// MessageSink is the message persistence surface for the station outlet (injected
// by svc wiring; the outlet package has zero persistence dependencies).
type MessageSink interface {
	Create(ctx context.Context, n StationNotice) error
}

// InternalOutlet is the station outlet (§5.1 built-in head of the chain): envelope
// → StationNotice → messages table, with the full set of level/type/source/ref/scope
// fields; zero outbound.
type InternalOutlet struct {
	sink             MessageSink
	defaultRecipient string
}

// NewInternalOutlet builds the station outlet. An empty defaultRecipient falls back
// to DefaultStationRecipient.
func NewInternalOutlet(sink MessageSink, defaultRecipient string) *InternalOutlet {
	if defaultRecipient == "" {
		defaultRecipient = DefaultStationRecipient
	}
	return &InternalOutlet{sink: sink, defaultRecipient: defaultRecipient}
}

// Name implements Outlet.
func (o *InternalOutlet) Name() string { return OutletInternal }

// Deliver maps the envelope onto one station notice. Persistence errors are
// classified as retryable (retrying a transient DB hiccup is meaningful). Gate
// annotations (source_unknown etc.) trail the body.
func (o *InternalOutlet) Deliver(ctx context.Context, ev AlertEvent) (DeliveryOutcome, error) {
	n := StationNotice{
		To:      stationRecipient(ev.Target, o.defaultRecipient),
		Type:    noticeTypeForKind(ev.Kind),
		Title:   ev.Title,
		Content: ev.Body + metadataSuffix(ev.Metadata),
		Level:   noticeLevelForSeverity(ev.Severity),
		Source:  noticeSource(ev),
		RefType: noticeRefTypeForKind(ev.Kind),
		RefID:   ev.EventID,
		Scope:   scopeMap(ev),
	}
	if err := o.sink.Create(ctx, n); err != nil {
		return DeliveryOutcome{Delivered: false, Channel: OutletInternal, Retryable: true}, err
	}
	return DeliveryOutcome{Delivered: true, Channel: OutletInternal}, nil
}

// stationRecipient resolves Target: user:<id> / category-leader:<slug> strip the
// prefix and deliver straight to the account; anything else (including empty) falls
// to the default recipient group.
func stationRecipient(target, def string) string {
	for _, prefix := range []string{"user:", "category-leader:"} {
		if len(target) > len(prefix) && target[:len(prefix)] == prefix {
			return target[len(prefix):]
		}
	}
	return def
}

// noticeTypeForKind maps kind → notification type (closed-set mapping; unknown kinds fall back to system).
func noticeTypeForKind(kind string) string {
	switch kind {
	case KindIncidentReport:
		return "report"
	case KindAlertInbound, KindCaptureRuleHit, KindDevopsBuildFailed,
		KindSupervisorBreaker, KindProbeUnavailable, KindProbeRecovered:
		return "alert"
	default:
		return "system"
	}
}

// noticeRefTypeForKind maps kind → association type.
func noticeRefTypeForKind(kind string) string {
	switch kind {
	case KindIncidentReport:
		return "report"
	case KindAlertInbound:
		return "alert"
	default:
		return "event"
	}
}

// noticeLevelForSeverity maps event severity → notification level (§5.1 leveling map).
func noticeLevelForSeverity(severity string) string {
	switch severity {
	case SeverityCritical:
		return "critical"
	case SeverityWarning:
		return "warn"
	default:
		return "info"
	}
}

// noticeSource is the notification producer: agent events carry AgentID; report
// pushes are always incident_report; the rest are system.
func noticeSource(ev AlertEvent) string {
	if ev.Scope.AgentID != "" {
		return ev.Scope.AgentID
	}
	if ev.Kind == KindIncidentReport {
		return "incident_report"
	}
	return "system"
}

// metadataSuffix renders envelope annotations into a trailing note on the body
// (lexicographic order, deterministic output): when reporting anyway under fail-open
// it tells the recipient the status source is unreachable (source_unknown) — the
// minimal surface for the annotation to reach a human (station body tail + herald
// body tail), without touching the messages schema.
func metadataSuffix(meta map[string]string) string {
	if len(meta) == 0 {
		return ""
	}
	keys := make([]string, 0, len(meta))
	for k := range meta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return " [" + strings.Join(keys, " ") + "]"
}

// scopeMap maps envelope scope → visibility map (only non-empty entries are included).
func scopeMap(ev AlertEvent) map[string]any {
	out := make(map[string]any, 4)
	if ev.Scope.GameID != "" {
		out["gameId"] = ev.Scope.GameID
	}
	if ev.Scope.Env != "" {
		out["env"] = ev.Scope.Env
	}
	if ev.Scope.AgentID != "" {
		out["agentId"] = ev.Scope.AgentID
	}
	if ev.Scope.CategorySlug != "" {
		out["categorySlug"] = ev.Scope.CategorySlug
	}
	return out
}

// NoopOutlet is the default external outlet (§5.1 first principle): a real
// registration used when no external outlet is configured — zero config = zero
// outbound, with a success receipt (the chain ends in silence).
type NoopOutlet struct{}

// NewNoopOutlet builds the no-op outlet.
func NewNoopOutlet() *NoopOutlet { return &NoopOutlet{} }

// Name implements Outlet.
func (NoopOutlet) Name() string { return OutletNoop }

// Deliver implements Outlet.
func (NoopOutlet) Deliver(context.Context, AlertEvent) (DeliveryOutcome, error) {
	return DeliveryOutcome{Delivered: true, Channel: OutletNoop}, nil
}
