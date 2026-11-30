package report

import (
	"context"
	"sync"
	"time"

	"github.com/cuihairu/croupier/core/healthprobe"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"google.golang.org/protobuf/proto"
)

// ProbeKind machine identifiers (AlertEvent.kind, §13.1 two kinds).
const (
	ProbeKindWindow = "probe.window"
	ProbeKindDetail = "probe.detail"
)

// ServerProbeAgentID marks the perspective of server-initiated probes (review §4.3: perspective is
// annotated per event; when the server is the consumer, the server perspective is the truth). The alertID derives
// probe:server:<target>, coexisting with the agent perspective.
const ServerProbeAgentID = "server"

// DefaultMaxDetailsPerWindow caps failure-detail entries per target per failure window (§13.1:
// the cap trims details, not facts — the total failure count stays truthful, excess counts as dropped_details).
const DefaultMaxDetailsPerWindow = 10

// maxDetailErrBytes truncates raw failure-detail error text (log-bomb guard, §13.1).
const maxDetailErrBytes = 2 * 1024

// ProbeSendTimeout is the per-event uplink timeout (window events are lightweight; timeouts are swallowed as send failures).
const ProbeSendTimeout = 10 * time.Second

// LatencyBucketBoundaries are latency distribution bucket edges (§13.1 explicit defaults), covering common
// magnitudes from intranet milliseconds to dial timeouts; bucket order = [<=b0, <=b1, <=b2, <=b3, >b3].
var LatencyBucketBoundaries = [4]int64{50, 200, int64(time.Second / time.Millisecond), int64(5 * time.Second / time.Millisecond)}

// ProbeUplinkConfig configures a per-target uplink bridge (wiring builds one per TargetConfig).
type ProbeUplinkConfig struct {
	AgentID string
	GameID  string
	Env     string
	Target  string
	// TargetCategory is the closed set of target ownership (game|third_party): carried with windows, details and stats snapshots.
	TargetCategory string
	Semantics      healthprobe.Semantics
	// ProbeType is the checker type (http|tcp|db|protocol), surfaced on the aggregate so consumers
	// can distinguish "protocol handshake failed" from "network unreachable" without parsing last_reason text.
	ProbeType string
	// Protocol is the game protocol adapter name (non-empty only when type=protocol and the adapter is used).
	Protocol string
	// ProtocolExpected declares the expected target protocol (§5.5.3 reachable-unverified): passed
	// through on the aggregate so consumers can mark "reachable != usable / protocol probe not wired".
	ProtocolExpected bool
	// MaxDetailsPerWindow <= 0 falls back to DefaultMaxDetailsPerWindow.
	MaxDetailsPerWindow int
}

// ProbeUplink is the probe-result uplink bridge (simple profile §13.1 asymmetric reporting):
//
//   - window events (probe.window): sent immediately, one message per window open/close with full window record;
//   - failure details (probe.detail): sent immediately but throttled per "max per target per failure window",
//     excess counts as dropped_details (the cap trims details, not facts);
//   - success samples are only counted per entry; stats are taken and reset via Drain (the sampler folds into the
//     MetricsReport batch surface, following the supervisor sampler precedent).
//
// When send is nil, packets are built but not uploaded (the agent keeps running when the server does not consume — M2 fallback semantics).
type ProbeUplink struct {
	cfg  ProbeUplinkConfig
	send func(context.Context, []byte) error

	mu         sync.Mutex
	checked    int64
	failed     int64
	buckets    [len(LatencyBucketBoundaries) + 1]int64
	lastReason string
	lastPhase  string
	openSince  time.Time
	windowOpen bool
	details    int
	dropped    int64
}

// NewProbeUplink constructs a per-target uplink bridge.
func NewProbeUplink(cfg ProbeUplinkConfig, send func(context.Context, []byte) error) *ProbeUplink {
	if cfg.MaxDetailsPerWindow <= 0 {
		cfg.MaxDetailsPerWindow = DefaultMaxDetailsPerWindow
	}
	return &ProbeUplink{cfg: cfg, send: send}
}

// OnWindow receives healthprobe.WindowListener: window events upload immediately + reset detail budget on window open
// (new failure window, new budget).
func (u *ProbeUplink) OnWindow(ev healthprobe.WindowEvent) {
	u.mu.Lock()
	if ev.Kind == healthprobe.EventUnavailable {
		u.windowOpen = true
		u.openSince = time.UnixMilli(ev.Window.StartTS)
		u.details = 0
	} else {
		u.windowOpen = false
		u.openSince = time.Time{}
		u.details = 0
	}
	body := u.marshalWindow(ev)
	u.mu.Unlock()
	u.fire(body)
}

// OnResult receives healthprobe.ResultListener: successes are only counted; failures emit a detail immediately
// (within throttle).
func (u *ProbeUplink) OnResult(res healthprobe.Result) {
	u.mu.Lock()
	u.checked++
	u.observeLatency(res.LatencyMS)
	if res.OK {
		u.mu.Unlock()
		return
	}
	u.failed++
	u.lastReason = res.Err
	// phase is stored alongside lastReason only on failure (the sole output for protocol Detailing);
	// checkers without a phase clear it — leaving a stale value would label the previous target's phase.
	u.lastPhase = res.Details["phase"]
	if res.WindowOpen {
		if u.openSince.IsZero() {
			u.openSince = res.At
		}
	} else {
		u.windowOpen = false
		u.openSince = time.Time{}
		u.details = 0
	}

	var body []byte
	if u.details < u.cfg.MaxDetailsPerWindow {
		u.details++
		body = u.marshalDetail(res)
	} else {
		u.dropped++
	}
	u.mu.Unlock()
	u.fire(body)
}

// Drain takes and resets this reporting window's stats (sampler folding entry; caller drives it on a 30s period).
func (u *ProbeUplink) Drain() *opsv1.ProbeStats {
	u.mu.Lock()
	defer u.mu.Unlock()

	successRate := 1.0
	if u.checked > 0 {
		successRate = 1 - float64(u.failed)/float64(u.checked)
	}
	var windowMS int64
	if u.windowOpen && !u.openSince.IsZero() {
		windowMS = time.Since(u.openSince).Milliseconds()
	}
	out := &opsv1.ProbeStats{
		Target:           u.cfg.Target,
		Semantics:        string(u.cfg.Semantics),
		GameId:           u.cfg.GameID,
		Env:              u.cfg.Env,
		TargetCategory:   u.cfg.TargetCategory,
		Checked:          u.checked,
		Failed:           u.failed,
		SuccessRate:      successRate,
		LatencyBuckets:   append([]int64(nil), u.buckets[:]...),
		WindowOpen:       u.windowOpen,
		WindowDurationMs: windowMS,
		LastReason:       truncateUTF8(u.lastReason, maxDetailErrBytes),
		DroppedDetails:   u.dropped,
		ProbeType:        u.cfg.ProbeType,
		Protocol:         u.cfg.Protocol,
		Phase:            u.lastPhase,
		ProtocolExpected: u.cfg.ProtocolExpected,
	}
	u.checked, u.failed, u.dropped = 0, 0, 0
	u.buckets = [len(LatencyBucketBoundaries) + 1]int64{}
	return out
}

// observeLatency records a latency bucket (caller holds the lock).
func (u *ProbeUplink) observeLatency(ms int64) {
	for i, b := range LatencyBucketBoundaries {
		if ms <= b {
			u.buckets[i]++
			return
		}
	}
	u.buckets[len(LatencyBucketBoundaries)]++
}

// fire sends one packet; if body is nil (marshal failure) or send is nil, it silently skips. Send failures are swallowed
// — the uplink bridge is best-effort and stats are already counted truthfully locally.
func (u *ProbeUplink) fire(body []byte) {
	if body == nil || u.send == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), ProbeSendTimeout)
	defer cancel()
	_ = u.send(ctx, body)
}

// marshalWindow builds a probe.window event (caller holds the lock).
func (u *ProbeUplink) marshalWindow(ev healthprobe.WindowEvent) []byte {
	w := ev.Window
	gameID, env := w.GameID, w.Env
	if gameID == "" {
		gameID = u.cfg.GameID
	}
	if env == "" {
		env = u.cfg.Env
	}
	ev2 := &opsv1.AlertEvent{
		Kind:           ProbeKindWindow,
		AgentId:        u.cfg.AgentID,
		GameId:         gameID,
		Env:            env,
		TargetCategory: firstNonEmpty(u.cfg.TargetCategory, w.Category),
		Window: &opsv1.ProbeWindow{
			Target:         w.Target,
			Semantics:      w.Semantics,
			WindowKind:     ev.Kind,
			StartTsUnixMs:  w.StartTS,
			EndTsUnixMs:    w.EndTS,
			DurationMs:     w.DurationMS,
			LastReason:     truncateUTF8(w.LastReason, maxDetailErrBytes),
			TargetCategory: w.Category,
		},
	}
	data, err := proto.Marshal(ev2)
	if err != nil {
		return nil
	}
	return data
}

// marshalDetail builds a probe.detail event (caller holds the lock).
func (u *ProbeUplink) marshalDetail(res healthprobe.Result) []byte {
	ev := &opsv1.AlertEvent{
		Kind:           ProbeKindDetail,
		AgentId:        u.cfg.AgentID,
		GameId:         u.cfg.GameID,
		Env:            u.cfg.Env,
		TargetCategory: firstNonEmpty(u.cfg.TargetCategory, res.Category),
		Detail: &opsv1.ProbeDetail{
			Target:              u.cfg.Target,
			Semantics:           string(u.cfg.Semantics),
			Ok:                  res.OK,
			Err:                 truncateUTF8(res.Err, maxDetailErrBytes),
			AtTsUnixMs:          res.At.UnixMilli(),
			LatencyMs:           res.LatencyMS,
			ConsecutiveFailures: int32(res.ConsecutiveFailures),
			WindowOpen:          res.WindowOpen,
			Details:             res.Details,
			TargetCategory:      res.Category,
		},
	}
	data, err := proto.Marshal(ev)
	if err != nil {
		return nil
	}
	return data
}

// truncateUTF8 truncates on UTF-8 character boundaries (never cuts a multibyte rune).
func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut]
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
