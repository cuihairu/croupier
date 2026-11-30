package agent

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cuihairu/croupier/core/healthprobe"
	"github.com/cuihairu/croupier/core/report"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// ProbeManager agent-side probe assembly (R2: M1 multi-probe + M2 uplink
// wiring). Responsibilities:
//
//	configure probe.targets[] -> core/healthprobe.Manager (periodic probing of
//	multiple probes)
//	                     -> per-target report.ProbeUplink (asymmetric uplink
//	                     section 13.1)
//	                     -> DrainProbeStats folded into the MetricsReport
//	                     batch surface
//
// Hard constraint (R2 acceptance): window-event consumers **only uplink** and
// must never trigger process restart/recovery actions -- probing is the
// observation surface, recovery is the supervisor surface; coupling the two
// would turn "fault detected" into "acting on the fault". This file therefore
// references no supervisor/ops assembly.

// ProbeManagerOptions assembly parameters. When Send is nil, statistics only
// are collected and nothing is uplinked (the agent keeps running when the
// server does not consume it or the channel is not ready, the fallback
// semantics of section 13.1 M2).
type ProbeManagerOptions struct {
	AgentID string
	GameID  string
	Env     string
	// Send sends a single AlertEvent body (injected via
	// UpstreamClient.AlertEventSender).
	Send func(ctx context.Context, body []byte) error
	// MaxDetailsPerWindow is the per-target cap on failure-detail entries per
	// failure window (<=0 uses the default).
	MaxDetailsPerWindow int
	Logger              *slog.Logger
}

// ProbeConfig is the probe-surface configuration contract (the `probe:`
// section of the agent config; all keys use lowerCamelCase). Targets only
// declares "what to probe"; thresholds, semantics, intervals and uplink
// conventions have explicit defaults in this package.
type ProbeConfig struct {
	Targets []healthprobe.TargetConfig `json:"targets" yaml:"targets"`
	// MaxDetailsPerWindow is the per-target cap on failure-detail entries per
	// failure window (<=0 uses the default of 10).
	MaxDetailsPerWindow int `json:"maxDetailsPerWindow,omitempty" yaml:"maxDetailsPerWindow,omitempty"`
}

// ProbeManager is a combination of multi-target probes and uplink bridges.
type ProbeManager struct {
	manager *healthprobe.Manager
	uplinks map[string]*report.ProbeUplink
	order   []string
	logger  *slog.Logger
	opts    ProbeManagerOptions // reused for late uplink assembly of R4 dynamic targets

	// mu guards uplinks/unavailable/localInterval/order/dynamic: written once
	// by static assembly, then accessed concurrently by ApplyTargets (R4
	// downlink hot update) and the probe goroutines (read callback routing).
	mu sync.RWMutex

	// policy is the hot-update snapshot of the sampling policy (pushed via
	// probe.policy); nil = use the locally configured interval. Readers fetch
	// the value on demand, and a hot update does not rebuild probes (a
	// sampling policy is not a probe-structure change).
	policy atomic.Pointer[healthprobe.ProbePolicy]
	// unavailable tracks whether each target currently has an open failure
	// window (open window = abnormal state, used to raise the frequency).
	unavailable map[string]*atomic.Bool
	// localInterval is the locally configured base interval per target
	// (fallback when the policy does not cover it or has not been pushed).
	localInterval map[string]time.Duration
	// dynamic is the R4 set of db targets derived by the server from
	// db_sources.owner_agent_id (dynamic additions/removals outside local
	// probe.targets[], keyed by target name).
	dynamic map[string]healthprobe.TargetConfig
}

// NewProbeManager assembles the probe surface from target declarations. Any
// invalid target (including duplicate names) fails the whole assembly --
// duplicates would silently cross-wire uplink routing, so it is better not to
// start at all. When cfgs is empty, an "empty static + dynamically
// addable/removable" probe surface is assembled (R4: an owning agent may
// declare no local targets, with db targets pushed by the server; the mere
// presence of the `probe:` section in the agent config opts into the probe
// surface, and empty targets is a valid declaration).
func NewProbeManager(cfgs []healthprobe.TargetConfig, opts ProbeManagerOptions) (*ProbeManager, error) {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	seen := make(map[string]bool, len(cfgs))
	uplinks := make(map[string]*report.ProbeUplink, len(cfgs))
	order := make([]string, 0, len(cfgs))
	unavailable := make(map[string]*atomic.Bool, len(cfgs))
	localInterval := make(map[string]time.Duration, len(cfgs))
	for _, tc := range cfgs {
		name := strings.TrimSpace(tc.Name)
		if seen[name] {
			return nil, fmt.Errorf("probe manager: duplicate target name %q", name)
		}
		seen[name] = true

		sem := tc.Semantics
		if sem == "" {
			sem = healthprobe.SemanticsReadiness
		}
		uplinks[name] = report.NewProbeUplink(report.ProbeUplinkConfig{
			AgentID:             opts.AgentID,
			GameID:              opts.GameID,
			Env:                 opts.Env,
			Target:              name,
			TargetCategory:      tc.Category,
			Semantics:           sem,
			ProbeType:           string(tc.Type),
			Protocol:            tc.Protocol,
			ProtocolExpected:    tc.ProtocolExpected,
			MaxDetailsPerWindow: opts.MaxDetailsPerWindow,
		}, opts.Send)
		unavailable[name] = &atomic.Bool{}
		localInterval[name] = tc.EffectiveInterval()
		order = append(order, name)
	}

	pm := &ProbeManager{uplinks: uplinks, order: order, logger: logger,
		unavailable: unavailable, localInterval: localInterval,
		dynamic: map[string]healthprobe.TargetConfig{}, opts: opts}

	// Single-consumer router: the core Manager provides shared callbacks, which
	// are dispatched per target to the respective uplink bridges.
	routeWindow := func(ev healthprobe.WindowEvent) {
		pm.mu.RLock()
		flag, ok := pm.unavailable[ev.Window.Target]
		up, upOK := pm.uplinks[ev.Window.Target]
		pm.mu.RUnlock()
		if ok {
			// Open window = unavailable (trigger signal for raising the
			// frequency in the abnormal state, decoupled from the sampling
			// policy).
			flag.Store(ev.Kind == healthprobe.EventUnavailable)
		}
		if !upOK {
			return
		}
		up.OnWindow(ev)
	}
	routeResult := func(res healthprobe.Result) {
		pm.mu.RLock()
		up, ok := pm.uplinks[res.Target]
		pm.mu.RUnlock()
		if !ok {
			return
		}
		up.OnResult(res)
	}

	if len(cfgs) == 0 {
		pm.manager = healthprobe.NewDynamicManager(opts.GameID, opts.Env, routeWindow, routeResult)
		return pm, nil
	}
	mgr, err := healthprobe.NewManager(cfgs, opts.GameID, opts.Env, routeWindow, routeResult)
	if err != nil {
		return nil, err
	}
	pm.manager = mgr
	return pm, nil
}

// Start starts all probes and blocks until ctx is cancelled. The interval is
// fetched from the sampling-policy snapshot each round -- after a probe.policy
// downlink hot update, the next round follows it without restarting probes.
func (m *ProbeManager) Start(ctx context.Context) {
	if m == nil || m.manager == nil {
		return
	}
	m.manager.StartDynamic(ctx, m.IntervalFor)
}

// SetPolicy hot-updates the sampling-policy snapshot (pushed via probe.policy;
// review profile section 13.3 C). nil = clear the policy and fall back to the
// intervals declared in local probe.targets.
func (m *ProbeManager) SetPolicy(p *healthprobe.ProbePolicy) {
	if m == nil {
		return
	}
	m.policy.Store(p)
	if m.logger != nil {
		m.logger.Info("probe sampling policy applied",
			"targets", len(m.order), "has_policy", p != nil)
	}
}

// Policy returns the current sampling-policy snapshot (nil if not pushed).
func (m *ProbeManager) Policy() *healthprobe.ProbePolicy {
	if m == nil {
		return nil
	}
	return m.policy.Load()
}

// IntervalFor returns the effective sampling interval for target at now: when
// a policy snapshot has been pushed, the policy is the single source of truth
// (section 13.3 C: "frequency is a policy pushed by the server, not hardcoded
// locally in the agent" -- no hidden "local-value fallback" layer; undeclared
// targets inherit the policy base interval); otherwise it falls back to the
// interval declared in local probe.targets. When the target has an open
// failure window and the policy allows it, the frequency is raised as in C#5
// (halved, floor of 5s, never slower than the original value).
func (m *ProbeManager) IntervalFor(target string, now time.Time) time.Duration {
	policy := m.Policy()
	if policy == nil {
		if m == nil {
			return healthprobe.DefaultInterval
		}
		m.mu.RLock()
		d, ok := m.localInterval[target]
		m.mu.RUnlock()
		if ok {
			return d
		}
		return healthprobe.DefaultInterval
	}
	unavailable := false
	if m != nil {
		m.mu.RLock()
		flag, ok := m.unavailable[target]
		m.mu.RUnlock()
		if ok {
			unavailable = flag.Load()
		}
	}
	return policy.EffectiveIntervalFor(target, now, unavailable)
}

// DrainProbeStats is for the metrics sampler to fold in (the normal-state
// aggregation surface). Target order is stable for assertions and diagnosis.
func (m *ProbeManager) DrainProbeStats() []*opsv1.ProbeStats {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*opsv1.ProbeStats, 0, len(m.uplinks))
	names := append([]string(nil), m.order...)
	sort.Strings(names)
	for _, name := range names {
		if st := m.uplinks[name].Drain(); st != nil && st.Checked > 0 {
			out = append(out, st)
		}
	}
	return out
}

// Probes returns the assembled probes (read-only view for internal
// diagnostics/tests).
func (m *ProbeManager) Probes() []*healthprobe.Probe {
	if m == nil || m.manager == nil {
		return nil
	}
	return m.manager.Probes()
}

// currentWindow reports all currently open failure windows (for startup logs
// and troubleshooting).
func (m *ProbeManager) currentWindow() []healthprobe.Window {
	var out []healthprobe.Window
	for _, p := range m.Probes() {
		if w, ok := p.CurrentWindow(); ok {
			out = append(out, w)
		}
	}
	return out
}

// ProbeManagerOnce starts the probes and returns immediately after the first
// probe (for one-shot diagnostics; use Start for periodic probing). Window
// event consumers likewise only uplink.
func (m *ProbeManager) ProbeManagerOnce(ctx context.Context) {
	if m == nil {
		return
	}
	var wg sync.WaitGroup
	probes := m.Probes()
	m.mu.RLock()
	orderLen := len(m.order)
	m.mu.RUnlock()
	for i, p := range probes {
		if i >= orderLen {
			break
		}
		wg.Add(1)
		go func(p *healthprobe.Probe) {
			defer wg.Done()
			p.ProbeOnce(ctx)
		}(p)
	}
	wg.Wait()
	if open := m.currentWindow(); len(open) > 0 && m.logger != nil {
		m.logger.Info("probe diagnostic run finished", "open_windows", len(open))
	}
}

// DynamicTargets returns the current dynamic target names (ascending snapshot;
// the diagnostics/test surface of R4 downlink assembly).
func (m *ProbeManager) DynamicTargets() []string {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.dynamic))
	for name := range m.dynamic {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// ApplyTargets applies the db target set pushed by the server (R4: derived
// from db_sources.owner_agent_id ownership; the caller does not enter when
// version is unchanged). Diff by target name:
//
//   - Added -> assemble probes and uplink bridges and start immediately (when
//     the manager has been Started);
//   - Missing -> stop the probe and remove the uplink bridge (unload semantics:
//     ownership removed/source deleted);
//   - Present and unchanged -> keep the original probe (window state not
//     cleared);
//   - Present but changed -> rebuild the probe (DSN/driver etc. changed, old
//     window state no longer holds).
//
// Duplicates, collisions with local probe.targets[], or any invalid target are
// rejected wholesale -- an error is returned and the existing assembly is
// untouched (better to reject than silently probe less; the caller's version
// cursor is not advanced, so it retries next round).
func (m *ProbeManager) ApplyTargets(cfgs []healthprobe.TargetConfig) error {
	if m == nil || m.manager == nil {
		return fmt.Errorf("probe manager: not initialized")
	}
	want := make(map[string]healthprobe.TargetConfig, len(cfgs))
	for _, tc := range cfgs {
		name := strings.TrimSpace(tc.Name)
		if name == "" {
			return fmt.Errorf("probe targets: empty target name")
		}
		if _, dup := want[name]; dup {
			return fmt.Errorf("probe targets: duplicate target name %q", name)
		}
		tc.Name = name
		want[name] = tc
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	// Validate everything before touching the assembly: collisions with local
	// static target names (uplink routing dispatches by name, so collisions
	// silently cross-wire) or checker construction failures are rejected, to
	// avoid a half-assembled state.
	for name := range want {
		if _, occupied := m.uplinks[name]; occupied {
			if _, isDynamic := m.dynamic[name]; !isDynamic {
				return fmt.Errorf("probe targets: name %q collides with local probe.targets", name)
			}
		}
	}
	for _, tc := range want {
		if _, err := healthprobe.NewChecker(tc); err != nil {
			return err
		}
	}

	// Unload: dynamic targets not in the new set.
	for name := range m.dynamic {
		if _, keep := want[name]; !keep {
			m.removeDynamicLocked(name)
		}
	}
	// Install/replace: newly added and configuration-changed targets.
	for name, tc := range want {
		if old, ok := m.dynamic[name]; ok {
			// Once steps are enqueued, TargetConfig is not comparable (it
			// contains slices), so config-change detection uses DeepEqual
			// instead -- the semantics remain "if every field is identical,
			// do not rebuild the probe".
			if reflect.DeepEqual(old, tc) {
				continue // unchanged config, keep the original probe (window state not cleared)
			}
			m.removeDynamicLocked(name)
		}
		if err := m.addDynamicLocked(tc); err != nil {
			return err
		}
	}
	return nil
}

// removeDynamicLocked removes a dynamic target: stops the probe goroutine and
// deletes the uplink bridge and bookkeeping (caller holds the write lock).
func (m *ProbeManager) removeDynamicLocked(name string) {
	// An error from manager.Remove for an unknown name is an idempotent case;
	// ignore it -- the bookkeeping surface (dynamic map) is the source of truth
	// for additions/removals.
	_ = m.manager.Remove(name)
	delete(m.uplinks, name)
	delete(m.unavailable, name)
	delete(m.localInterval, name)
	delete(m.dynamic, name)
	for i, n := range m.order {
		if n == name {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
}

// addDynamicLocked assembles a dynamic target: uplink bridge + frequency-raise
// flag + local interval + probe. If manager.Add fails, all bookkeeping for the
// target is rolled back (caller holds the write lock).
func (m *ProbeManager) addDynamicLocked(tc healthprobe.TargetConfig) error {
	name := tc.Name
	sem := tc.Semantics
	if sem == "" {
		sem = healthprobe.SemanticsReadiness
	}
	m.uplinks[name] = report.NewProbeUplink(report.ProbeUplinkConfig{
		AgentID:             m.opts.AgentID,
		GameID:              m.opts.GameID,
		Env:                 m.opts.Env,
		Target:              name,
		TargetCategory:      tc.Category,
		Semantics:           sem,
		ProbeType:           string(tc.Type),
		Protocol:            tc.Protocol,
		ProtocolExpected:    tc.ProtocolExpected,
		MaxDetailsPerWindow: m.opts.MaxDetailsPerWindow,
	}, m.opts.Send)
	m.unavailable[name] = &atomic.Bool{}
	m.localInterval[name] = tc.EffectiveInterval()
	m.order = append(m.order, name)
	if err := m.manager.Add(tc); err != nil {
		delete(m.uplinks, name)
		delete(m.unavailable, name)
		delete(m.localInterval, name)
		for i, n := range m.order {
			if n == name {
				m.order = append(m.order[:i], m.order[i+1:]...)
				break
			}
		}
		return err
	}
	m.dynamic[name] = tc
	return nil
}
