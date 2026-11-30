package healthprobe

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Manager assembles multiple target probes (M1): a per-agent probe.targets[]
// declaration maps to multiple Probe instances, each probing on its own
// EffectiveInterval. Window events and result callbacks are injected by the
// assembly (the caller decides the uplink exit — capture uses local logs +
// event uplink, sidecar uses report.ProbeUplink).
//
// Dynamic target set (R4): db targets derived by the server from
// db_sources.owner_agent_id are added/removed via Add/Remove — probes added
// after Start begin running immediately (with their own derived per-probe
// ctx), and Remove cancels the corresponding probe goroutine by target name.
// Sampling policy and window state belong to the probes and the assembly;
// add/remove does not affect surviving targets.
type Manager struct {
	mu        sync.Mutex
	items     []managerItem
	scopeGame string
	scopeEnv  string
	onWindow  WindowListener
	onResult  ResultListener

	// Dynamic assembly bookkeeping: StartDynamic stores ctx/intervalFn and
	// sets running; targets added afterwards start immediately. On shutdown
	// (ctx canceled) all probes are stopped via their per-probe cancels.
	ctx        context.Context
	intervalFn func(target string, now time.Time) time.Duration
	running    bool
	wg         sync.WaitGroup
}

type managerItem struct {
	cfg    TargetConfig
	probe  *Probe
	cancel context.CancelFunc // per-probe cancel (used by Remove and full shutdown)
}

// newManagerBase builds an empty assembly base: targets come in either in
// bulk via NewManager or one by one via Add.
func newManagerBase(scopeGame, scopeEnv string, onWindow WindowListener, onResult ResultListener) *Manager {
	return &Manager{scopeGame: scopeGame, scopeEnv: scopeEnv, onWindow: onWindow, onResult: onResult}
}

// NewManager builds multiple probes from target declarations. Any target
// validation failure fails the whole assembly (better not to start the
// assembly than to silently drop a target — the same philosophy as capture
// config validation).
func NewManager(cfgs []TargetConfig, scopeGame, scopeEnv string, onWindow WindowListener, onResult ResultListener) (*Manager, error) {
	if len(cfgs) == 0 {
		return nil, fmt.Errorf("probe manager: no targets configured")
	}
	m := newManagerBase(scopeGame, scopeEnv, onWindow, onResult)
	for _, tc := range cfgs {
		if err := m.addItemLocked(tc, false); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// NewDynamicManager builds an empty assembly base with no local target
// declarations (R4: server-derived db targets all come in via Add; use this
// constructor for owning agents whose local probe.targets[] is empty).
func NewDynamicManager(scopeGame, scopeEnv string, onWindow WindowListener, onResult ResultListener) *Manager {
	return newManagerBase(scopeGame, scopeEnv, onWindow, onResult)
}

// Add appends a target. A duplicate name or failed target validation returns
// an error without changing the existing assembly; if the manager has
// already been started, the new probe starts immediately, otherwise a later
// Start brings it up.
func (m *Manager) Add(cfg TargetConfig) error {
	if m == nil {
		return fmt.Errorf("probe manager: nil manager")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.addItemLocked(cfg, m.running && m.ctx != nil)
}

// addItemLocked validates and registers a target; if startNow is set it
// starts immediately (caller holds the lock).
func (m *Manager) addItemLocked(cfg TargetConfig, startNow bool) error {
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		return fmt.Errorf("probe manager: target name is required")
	}
	cfg.Name = name
	for _, it := range m.items {
		if it.cfg.Name == name {
			return fmt.Errorf("probe manager: duplicate target name %q", name)
		}
	}
	p, err := ProbeFromTarget(cfg, m.scopeGame, m.scopeEnv, m.onWindow, m.onResult)
	if err != nil {
		return err
	}
	m.items = append(m.items, managerItem{cfg: cfg, probe: p})
	if startNow {
		m.startPendingLocked()
	}
	return nil
}

// startPendingLocked starts all targets not yet running (writes the derived
// per-probe ctx back into items so Remove/shutdown can cancel them). Caller
// holds the lock; the manager is already marked running with ctx ready.
func (m *Manager) startPendingLocked() {
	for i := range m.items {
		if m.items[i].cancel != nil {
			continue
		}
		cctx, cancel := context.WithCancel(m.ctx)
		m.items[i].cancel = cancel
		fn := m.intervalFn
		m.wg.Add(1)
		go func(it managerItem) {
			defer m.wg.Done()
			it.probe.RunDynamic(cctx, managerIntervalFunc(fn, it.cfg))
		}(m.items[i])
	}
}

// managerIntervalFunc is the interval function for a single target: when
// intervalFn is nil, the target's declared EffectiveInterval drives it.
func managerIntervalFunc(intervalFn func(target string, now time.Time) time.Duration, cfg TargetConfig) func(time.Time) time.Duration {
	return func(now time.Time) time.Duration {
		if intervalFn == nil {
			return cfg.EffectiveInterval()
		}
		return intervalFn(cfg.Name, now)
	}
}

// Remove removes a target by name and stops its probe goroutine; an unknown
// name returns an error (the assembly side may ignore it for idempotence).
func (m *Manager) Remove(name string) error {
	if m == nil {
		return fmt.Errorf("probe manager: nil manager")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, it := range m.items {
		if it.cfg.Name != name {
			continue
		}
		if it.cancel != nil {
			it.cancel()
		}
		m.items = append(m.items[:i], m.items[i+1:]...)
		return nil
	}
	return fmt.Errorf("probe manager: target %q not found", name)
}

// Probes returns the assembled probes (read-only view).
func (m *Manager) Probes() []*Probe {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Probe, 0, len(m.items))
	for _, it := range m.items {
		out = append(out, it.probe)
	}
	return out
}

// Start starts periodic probing for all probes; canceling ctx stops them all
// (including targets added later). One goroutine per target, driven by its
// own EffectiveInterval (default 30s). Blocks until ctx is canceled and all
// probes have exited.
func (m *Manager) Start(ctx context.Context) {
	m.StartDynamic(ctx, nil)
}

// StartDynamic drives all probes with a dynamic interval: intervalFn returns
// the next interval for a target name (read side of a sampling-policy
// snapshot — a hot reload swaps the snapshot and probes follow it on their
// next round; raising frequency in an abnormal state is layered by the
// caller inside fn using the probe's own state). A nil fn is equivalent to
// Start. Targets added after Start begin running immediately with the same
// fn.
func (m *Manager) StartDynamic(ctx context.Context, intervalFn func(target string, now time.Time) time.Duration) {
	m.mu.Lock()
	m.ctx = ctx
	m.intervalFn = intervalFn
	m.running = true
	m.startPendingLocked()
	m.mu.Unlock()

	<-ctx.Done()
	m.stopAll()
	m.wg.Wait()
}

// stopAll cancels all per-probe ctx values and leaves the running state
// (later Add calls no longer start automatically).
func (m *Manager) stopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.running = false
	for i := range m.items {
		if m.items[i].cancel != nil {
			m.items[i].cancel()
		}
	}
}
