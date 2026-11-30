// Package runner wires the capture agent: registration/heartbeat (core/register,
// with game_id+env labels in the payload) plus unified event stream consumption
// (connector.SourceConnector, the common contract across sources), periodic
// bookmark flushing with a final flush on exit, and readiness probing of the
// data source (core/healthprobe). With `capture.enabled=false` the agent only
// registers and does not consume (visible in the dashboard, can be started and
// stopped; design §2). The gate layer is evaluated inline in the consume loop,
// with hits logged, counted, and reported asynchronously (profile §8.4).
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cuihairu/croupier/agents/capture/config"
	"github.com/cuihairu/croupier/agents/capture/connector"
	"github.com/cuihairu/croupier/agents/capture/connector/mongo"
	"github.com/cuihairu/croupier/agents/capture/connector/pg"
	"github.com/cuihairu/croupier/agents/capture/filter"
	"github.com/cuihairu/croupier/agents/capture/gate"
	"github.com/cuihairu/croupier/agents/capture/source"
	"github.com/cuihairu/croupier/agents/controlconn"
	"github.com/cuihairu/croupier/core/backoff"
	"github.com/cuihairu/croupier/core/configsync"
	"github.com/cuihairu/croupier/core/healthprobe"
	"github.com/cuihairu/croupier/core/otelrec"
	"github.com/cuihairu/croupier/core/register"
	cdcfilter "github.com/cuihairu/croupier/pkg/cdc/filter"
	cdjournal "github.com/cuihairu/croupier/pkg/cdc/journal"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// Version is the agent version carried in registration (can be overridden via ldflags).
var Version = "dev"

// GitCommit/BuildTime build metadata (injected by the Makefile agent-capture target, carried in registration).
var (
	GitCommit = "unknown"
	BuildTime = "unknown"
)

// errStreamEnded marks end of the source stream (the pump exited on a fatal error), triggering a reopen rather than process exit.
var errStreamEnded = errors.New("capture source stream ended")

// errGatesConnNotReady means the upstream connection was not ready during a config pull
// (normal during registration or a reconnect window); logged at Debug without alerting.
var errGatesConnNotReady = errors.New("control conn not ready")

// hitQueueSize is the buffered capacity of the alert reporting queue; hitSendTimeout is the
// timeout for a single report; hitMaxAttempts is the maximum send attempts per hit;
// alertSpoolLimit is the capacity of the persistent overflow queue. Enqueueing stays
// non-blocking; when the queue is full, hits go to the spool first. If the spool also
// cannot be written (disk full / capacity reached), event-context hits are no longer
// silently dropped: consume propagates a routing failure, the checkpoint does not
// advance, and after the source redelivers the event the gates re-evaluate and the hit
// is retried (AUD-059 retains this retry policy).
const (
	hitQueueSize    = 512
	hitSendTimeout  = 5 * time.Second
	hitMaxAttempts  = 3
	alertSpoolLimit = 4096
)

// defaultHitRetryInterval is the fixed retry interval for a single hit report (tests inject a faster value).
const defaultHitRetryInterval = 500 * time.Millisecond

// captureReadinessInterval is the data-source connectivity probe period (10s): the same
// frequency as the existing capture probe, so the migration to unified wiring does not
// change behavior (§12 R2 only changes the wiring path).
const captureReadinessInterval = 10 * time.Second

// Stats holds consumption counters (atomics; exposed via logs in C1, piggybacked on reports in C2).
type Stats struct {
	Total              int64
	Insert             int64
	Update             int64
	Delete             int64
	Skipped            int64 // Dropped: not on the allowlist
	FilteredNoMatch    int64 // Events dropped by coarse filtering: operation not on the allowlist (subset of filter profile §8 events_filtered_total categories)
	FilteredError      int64 // Events dropped by coarse filtering: operation shape not evaluable (invalid operation)
	Evaluated          int64 // Events entering gate evaluation (after coarse filtering; §8 events_evaluated_total)
	PolicyApplyErrors  int64 // Policy application failures (dashboard-payload parse/validation failure keeps last-good; §8 policy_apply_errors_total)
	RuleEvalErrors     int64 // Rule execution errors (gate detection failure retains the event and only counts; aggregated by sweep; §8 rule_evaluation_errors_total)
	GateHits           int64 // Cumulative gate rule hits (starting with reconcile; C2 batch hooks up the rest)
	AlertDropped       int64 // Cumulative dropped alert reports (disconnect / send retries exhausted; reconcile-hit routing failure)
	AlertPersistFailed int64 // Cumulative persistence failures for event-context hits (AUD-059: retain retries, hold the checkpoint)
	LastEventUnixMs    int64
}

// gateSet is a self-consistent snapshot of the gate layer (coarse event filter plus three
// gate instances, or nil). Hot updates swap the whole atomic.Pointer: consume/sweep runs in a
// single reading goroutine, the pull goroutine writes, so no locks are needed.
type gateSet struct {
	event     *filter.EventFilter // nil = no coarse event filter configured (allow all, zero-cost pass-through)
	reconcile *gate.ReconcileGate // nil = no reconcile rules configured (zero-cost pass-through)
	cep       *gate.CEPGate       // nil = no CEP rules configured (zero-cost pass-through)
	lineage   *gate.LineageGate   // nil = no lineage rules configured (zero-cost pass-through)
}

// Runner hosts a supervisable.RunFunc.
type Runner struct {
	cfg   config.Config
	log   *slog.Logger
	store *source.Store
	rec   otelrec.Recorder

	newConnector func() connector.SourceConnector

	// backoffInitial/backoffMax are the source-reopen backoff bounds (tests inject faster values; default 1s→30s ×1.5).
	backoffInitial time.Duration
	backoffMax     time.Duration

	// gates is the currently active gate-layer snapshot (startup = file rules; hot-swapped on dashboard publish).
	gates atomic.Pointer[gateSet]
	// appliedGatesRevision is the most recently applied dashboard rule version (reported via
	// appliedRevision: after applying, a re-registration piggybacks it into server session
	// labels for dashboard desired-vs-applied reconciliation; empty = file rules / no
	// dashboard publish applied yet).
	appliedGatesRevision atomic.Pointer[string]
	// reg is the registration client handle (a hot-applied rule triggers re-registration to refresh labels; wired in Run).
	reg atomic.Pointer[register.Client]

	// conn is the most recent upstream connection produced by Dial (hitSender follows reconnects).
	conn atomic.Pointer[controlconn.Conn]
	// sendAlert is the report seam (injected by tests; in production uses conn.SendAlertReport).
	sendAlert func(ctx context.Context, rep *opsv1.CaptureRuleHitReport) (*opsv1.CaptureRuleHitAck, error)
	// fetchConfig is the fetch seam (injected by tests; in production uses conn.PullCaptureGates).
	fetchConfig func(ctx context.Context) (*configsync.Versioned[[]byte], error)
	// hitCh is the async hit-to-report queue (capacity hitQueueSize; when full, event-context
	// hits propagate a routing failure through consume to hold the checkpoint, while
	// reconcile hits are counted as dropped).
	hitCh chan gate.Hit
	// hitRetryInterval is the retry interval after a send failure; tests inject a faster value after New.
	hitRetryInterval time.Duration
	hitSpool         *alertSpool
	eventJournal     *cdjournal.Journal
	journalFilter    cdcfilter.Filter

	// cepSkippedSeen is the already-aggregated skippedNoDelta baseline on the CEP gate (sweep
	// periodically samples the delta into RuleEvalErrors; a hot-swapped gate resets the counter,
	// so cur<seen is treated as a baseline reset).
	cepSkippedSeen atomic.Int64

	stats Stats
}

// New assembles a Runner. cfg must first be validated by config.Load (enabled=true requires mysql + an allowlist).
func New(cfg config.Config, log *slog.Logger) *Runner {
	if log == nil {
		log = slog.Default()
	}
	r := &Runner{
		cfg:              cfg,
		log:              log,
		rec:              otelrec.Discard(),
		store:            source.NewStore(cfg.BookmarkPath()),
		backoffInitial:   time.Second,
		backoffMax:       30 * time.Second,
		hitCh:            make(chan gate.Hit, hitQueueSize),
		hitRetryInterval: defaultHitRetryInterval,
		hitSpool:         newAlertSpool(cfg.AlertSpoolPath()),
	}
	r.sendAlert = func(ctx context.Context, rep *opsv1.CaptureRuleHitReport) (*opsv1.CaptureRuleHitAck, error) {
		c := r.conn.Load()
		if c == nil || !c.Connected() {
			return nil, errors.New("control conn not ready")
		}
		return c.SendAlertReport(ctx, rep)
	}
	r.fetchConfig = func(ctx context.Context) (*configsync.Versioned[[]byte], error) {
		c := r.conn.Load()
		if c == nil || !c.Connected() {
			return nil, errGatesConnNotReady
		}
		resp, err := c.PullCaptureGates(ctx, &opsv1.CaptureGatesConfigRequest{AgentId: r.cfg.Agent.ID})
		if err != nil {
			return nil, err
		}
		// Empty version = the server has never published rules: return a nil payload and the Puller keeps its current state.
		if strings.TrimSpace(resp.GetVersion()) == "" {
			return nil, nil
		}
		return &configsync.Versioned[[]byte]{Version: resp.GetVersion(), Payload: []byte(resp.GetGatesJson())}, nil
	}
	r.newConnector = func() connector.SourceConnector {
		if cfg.Capture.MySQL != nil {
			// Legacy capture.mysql: credentials stay in YAML, adapted through the Provider→contract bridge
			// (credentials never enter the contract or logs).
			return source.NewProviderConnector(source.NewMySQLSource(*cfg.Capture.MySQL, log), "mysql", log)
		}
		switch cfg.Capture.SourceType {
		case "postgres":
			return pg.NewPostgresConnector(cfg.Capture.SourceConfig(cfg.Agent.ID), log)
		case "mongodb":
			return mongo.NewMongoConnector(cfg.Capture.SourceConfig(cfg.Agent.ID), log)
		default:
			return source.NewMySQLConnector(cfg.Capture.SourceConfig(cfg.Agent.ID), log)
		}
	}
	if cfg.Capture.Enabled && cfg.Capture.MySQL != nil {
		log.Warn("legacy capture.mysql config in use, migrate to sourceType/dsnEnv")
	}
	gs, err := buildGateSet(cfg.Capture.Gates)
	if err != nil {
		// config.Validate already checks everything at startup, so this is unreachable; defensively degrade to full pass-through.
		log.Warn("capture gates disabled, invalid file rules", "error", err)
		gs = &gateSet{}
		atomic.AddInt64(&r.stats.PolicyApplyErrors, 1)
	}
	r.gates.Store(gs)
	// File rules are the fallback (CDC platformization phase 3, "business rules out of YAML"):
	// a published version from the center (config_versions capture.gates) overrides this block
	// wholesale once pulled and applied; without a center or a published version, file rules
	// serve as the fallback. The log states this explicitly to prevent misreading file rules as
	// permanent truth; center-side application goes through "capture gates version applied".
	log.Info("capture file rules loaded as fallback",
		"reconcile", len(cfg.Capture.Gates.Reconcile.Rules),
		"cepOffHours", len(cfg.Capture.Gates.CEP.OffHours),
		"cepBurst", len(cfg.Capture.Gates.CEP.Burst), "cepProbing", len(cfg.Capture.Gates.CEP.Probing),
		"lineage", len(cfg.Capture.Gates.Lineage.Rules))
	return r
}

// SetRecorder wires the OTel observability surface (nil = noop; must be called before Run).
func (r *Runner) SetRecorder(rec otelrec.Recorder) {
	if rec == nil {
		rec = otelrec.Discard()
	}
	r.rec = rec
}

// buildGateSet builds a gate-layer snapshot from a rule set: first full validation
// (config.ValidateGates, sharing the same validation truth as the center dashboard's dry-run),
// then construction as a whole — any invalid gate fails the entire build (hot-update
// semantics: keep last-good, never a partial swap).
func buildGateSet(g config.Gates) (*gateSet, error) {
	if err := config.ValidateGates(g); err != nil {
		return nil, err
	}
	gs := &gateSet{}
	if len(g.Reconcile.Rules) > 0 {
		reconcile, err := gate.NewReconcile(g.Reconcile.Rules)
		if err != nil {
			return nil, fmt.Errorf("reconcile gate: %w", err)
		}
		gs.reconcile = reconcile
	}
	if len(g.CEP.OffHours)+len(g.CEP.Burst)+len(g.CEP.Probing) > 0 {
		cep, err := gate.NewCEP(g.CEP.OffHours, g.CEP.Burst, g.CEP.Probing)
		if err != nil {
			return nil, fmt.Errorf("cep gate: %w", err)
		}
		gs.cep = cep
	}
	if len(g.Lineage.Rules) > 0 {
		lineage, err := gate.NewLineage(g.Lineage.Rules)
		if err != nil {
			return nil, fmt.Errorf("lineage gate: %w", err)
		}
		gs.lineage = lineage
	}
	if len(g.Event.Ops) > 0 {
		ev, err := filter.NewEventFilter(g.Event.Ops)
		if err != nil {
			return nil, fmt.Errorf("event filter: %w", err)
		}
		gs.event = ev
	}
	return gs, nil
}

// applyGates hot-applies dashboard-published rules: parse → validate → swap the whole
// pointer (on failure, keep the old gates). The gates_json shape matches the capture.gates
// block in the config file (the dashboard editor uses file semantics). Application failures
// count toward PolicyApplyErrors (filter profile §8 policy_apply_errors_total) — an
// observable signal of "not applied" beyond keep last-good.
func (r *Runner) applyGates(_ context.Context, raw []byte) (err error) {
	defer func() {
		if err != nil {
			atomic.AddInt64(&r.stats.PolicyApplyErrors, 1)
		}
	}()
	var g config.Gates
	if err = json.Unmarshal(raw, &g); err != nil {
		return fmt.Errorf("parse gates json: %w", err)
	}
	gs, err := buildGateSet(g)
	if err != nil {
		return err
	}
	r.gates.Store(gs)
	r.log.Info("capture gates hot-swapped",
		"reconcile", len(g.Reconcile.Rules),
		"cepOffHours", len(g.CEP.OffHours), "cepBurst", len(g.CEP.Burst), "cepProbing", len(g.CEP.Probing),
		"lineage", len(g.Lineage.Rules))
	return nil
}

// startConfigPull polls gate rules downstream (core/configsync: version comparison saves work).
// A failed fetch or invalid rules have no effect (the version cursor does not advance; retry
// next round), and an unready connection is silent at Debug (incomplete registration /
// reconnect windows are normal).
func (r *Runner) startConfigPull(ctx context.Context) {
	r.newGatesPuller().Start(ctx)
}

// newGatesPuller assembles the gate-rule puller (tests can call PullOnce synchronously without starting a goroutine).
func (r *Runner) newGatesPuller() *configsync.Puller[[]byte] {
	return configsync.New[[]byte](configsync.DefaultInterval, r.fetchConfig, r.applyGates,
		configsync.WithOnError[[]byte](func(err error) {
			if errors.Is(err, errGatesConnNotReady) {
				r.log.Debug("capture gates pull skipped", "error", err)
				return
			}
			r.log.Warn("capture gates pull failed", "error", err)
		}),
		configsync.WithOnApply[[]byte](func(version string) {
			r.log.Info("capture gates version applied", "version", version)
			// appliedRevision reporting chain: record the applied version plus trigger a re-registration
			// to refresh server session labels (captureGatesRevision). Best-effort and asynchronous:
			// failure does not roll back the application (the rules are already hot-swapped); the next
			// heartbeat disconnect and re-registration naturally re-report it.
			v := version
			r.appliedGatesRevision.Store(&v)
			if reg := r.reg.Load(); reg != nil {
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					if err := reg.SyncOnce(ctx); err != nil {
						r.log.Debug("re-register after gates apply failed", "error", err)
					}
				}()
			}
		}))
}

// Stats returns a snapshot of the consumption counters.
func (r *Runner) Stats() Stats {
	return Stats{
		Total:              atomic.LoadInt64(&r.stats.Total),
		Insert:             atomic.LoadInt64(&r.stats.Insert),
		Update:             atomic.LoadInt64(&r.stats.Update),
		Delete:             atomic.LoadInt64(&r.stats.Delete),
		Skipped:            atomic.LoadInt64(&r.stats.Skipped),
		FilteredNoMatch:    atomic.LoadInt64(&r.stats.FilteredNoMatch),
		FilteredError:      atomic.LoadInt64(&r.stats.FilteredError),
		Evaluated:          atomic.LoadInt64(&r.stats.Evaluated),
		PolicyApplyErrors:  atomic.LoadInt64(&r.stats.PolicyApplyErrors),
		RuleEvalErrors:     atomic.LoadInt64(&r.stats.RuleEvalErrors),
		GateHits:           atomic.LoadInt64(&r.stats.GateHits),
		AlertDropped:       atomic.LoadInt64(&r.stats.AlertDropped),
		AlertPersistFailed: atomic.LoadInt64(&r.stats.AlertPersistFailed),
		LastEventUnixMs:    atomic.LoadInt64(&r.stats.LastEventUnixMs),
	}
}

// Run is a supervisable.RunFunc: register online + run the capture loop, wrapping up when ctx is cancelled.
func (r *Runner) Run(ctx context.Context) (runErr error) {
	r.rec.Start(ctx, map[string]string{"agent": r.cfg.Agent.ID, "role": "capture"})
	// On a clean shutdown (ctx cancelled and Run returns nil), Stop must carry no error; only
	// a real failure carries one. The named return value lets the defer see the actual exit
	// reason instead of ctx.Err() (a normal signal shutdown always equals context.Canceled and
	// would misrecord a clean shutdown as an error).
	defer func() { r.rec.Stop(ctx, runErr) }()
	reg := register.New(register.Config{
		AgentID: r.cfg.Agent.ID,
		Dial: func(context.Context) (register.Conn, error) {
			c, err := controlconn.Dial(r.cfg.Agent.ServerAddr, tlsFromCfg(r.cfg))
			if err == nil {
				// hitSender follows the latest connection (the old one is void after a reconnect).
				r.conn.Store(c)
			}
			return c, err
		},
		Payload: r.buildPayload,
		Logger:  r.log,
		OnConnected: func() {
			r.rec.Connected(ctx)
			r.log.Info("registered upstream", "agent", r.cfg.Agent.ID, "gameId", r.cfg.Agent.GameID, "env", r.cfg.Agent.Env)
		},
	})
	// Hand the handle to the runner: a hot-applied rule triggers re-registration to refresh labels (appliedRevision).
	r.reg.Store(reg)
	reg.Start(ctx)
	defer reg.Stop()

	if !r.cfg.Capture.Enabled {
		r.log.Info("capture disabled, registration only", "agent", r.cfg.Agent.ID)
		<-ctx.Done()
		return nil
	}

	r.startReadinessProbe(ctx)

	hitCtx, cancelHits := context.WithCancel(ctx)
	defer cancelHits()
	r.startHitSender(hitCtx)
	r.startConfigPull(ctx)

	bo := backoff.Exponential(r.backoffInitial, r.backoffMax, 1.5)
	for {
		err := r.runSourceOnce(ctx)
		if err != nil {
			r.rec.Disconnected(ctx, err)
		}
		if err == nil || ctx.Err() != nil {
			r.log.Info("capture loop stopped", "stats", r.Stats())
			return nil
		}
		if errors.Is(err, errBookmarkLoad) {
			// A corrupt bookmark file: silently degrading to a rescan could lose events, so hand it to operators (fail-safe).
			r.log.Error("bookmark store unusable, capture aborted", "error", err)
			return err
		}
		r.log.Warn("capture source interrupted, will reopen", "error", err)
		d := bo.NextBackOff()
		if d == backoff.Stop {
			d = r.backoffMax
		}
		if !backoff.Sleep(ctx, d) {
			r.log.Info("capture loop stopped", "stats", r.Stats())
			return nil
		}
	}
}

// errBookmarkLoad is a bookmark load failure (corrupt file, etc.): no retry, no overwrite; the process exits for the supervisor.
var errBookmarkLoad = errors.New("bookmark load failed")

// runSourceOnce opens the source → consumes → periodically flushes the bookmark; end of
// stream returns errStreamEnded (reopenable), ctx cancellation returns nil, and a corrupt
// bookmark returns a wrapped errBookmarkLoad (unrecoverable).
func (r *Runner) runSourceOnce(ctx context.Context) error {
	pos, err := r.loadPosition()
	if err != nil {
		return fmt.Errorf("%w: %v", errBookmarkLoad, err)
	}
	if pos.Valid() {
		r.log.Info("resuming from bookmark", "kind", pos.Kind, "value", pos.Value)
	}

	cn := r.newConnector()
	if err := cn.Open(ctx, r.cfg.Capture.SourceConfig(r.cfg.Agent.ID)); err != nil {
		return fmt.Errorf("open connector: %w", err)
	}
	if r.cfg.Capture.Journal.Enabled {
		selection, err := r.cfg.Capture.JournalFilter(r.cfg.Agent.ID)
		if err != nil {
			_ = cn.Close(context.Background())
			return fmt.Errorf("compile journal filter: %w", err)
		}
		log, err := cdjournal.OpenWithLimit(r.cfg.Capture.JournalPath(), r.cfg.Capture.Journal.MaxBytes)
		if err != nil {
			_ = cn.Close(context.Background())
			return fmt.Errorf("open event journal: %w", err)
		}
		r.eventJournal = log
		r.journalFilter = selection
		defer func() {
			if err := log.Close(); err != nil {
				r.log.Error("close event journal", "error", err)
			}
			r.eventJournal = nil
			r.journalFilter = cdcfilter.Filter{}
		}()
	}
	events, err := cn.Poll(ctx, connector.PollRequest{From: pos, Tables: r.cfg.Capture.Tables()})
	if err != nil {
		// A startup failure must also release the connection surface (the repl is discarded inside
		// the connector; c.conn is finalized here), otherwise each reopen round leaks an ordinary
		// backend connection.
		_ = cn.Close(context.Background())
		return fmt.Errorf("poll connector: %w", err)
	}

	tick := time.NewTicker(r.cfg.FlushInterval())
	defer tick.Stop()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				// Flush the bookmark before the stream ends (so a reopen resumes without duplicates or gaps), then release the connection.
				r.flushBookmark(context.Background(), cn, false)
				_ = cn.Close(context.Background())
				return errStreamEnded
			}
			if err := r.consumeDurable(context.WithoutCancel(ctx), ev, cn); err != nil {
				_ = cn.Close(context.Background())
				return fmt.Errorf("advance checkpoint: %w", err)
			}
		case <-tick.C:
			r.sweepGates(time.Now().UnixMilli())
			r.flushBookmark(ctx, cn, false)
		case <-ctx.Done():
			r.flushBookmark(context.Background(), cn, true)
			_ = cn.Close(context.Background())
			return nil
		}
	}
}

// loadPosition reads back the bookmark (stored as kind:value; a legacy bare-value string
// falls back to a source-derived kind — old bookmark files keep working without a forced
// migration). A corrupt bookmark file returns an error (runSourceOnce wraps it as
// errBookmarkLoad: silently degrading to a rescan could lose events, so it is handed to operators).
func (r *Runner) loadPosition() (connector.Position, error) {
	bm, err := r.store.Load()
	if err != nil {
		return connector.Position{}, err
	}
	if bm.Position == "" {
		return connector.Position{}, nil
	}
	if pos, perr := connector.ParsePosition(bm.Position); perr == nil && pos.Value != "" {
		return pos, nil
	}
	kind := source.PositionKindOf(r.cfg.Capture.SourceType)
	r.log.Warn("legacy bookmark format, kind inferred from sourceType", "kind", kind)
	return connector.Position{Kind: kind, Value: bm.Position}, nil
}

// consume counts the event and evaluates the gate layer (hits are logged). Row images have
// already passed source-side allowlist filtering (double protection), and contract events
// carry positional row images (ColumnsMapped=false) — the gate layer's data access is
// independent of the data source. A hit-routing failure (AUD-059) is propagated as an error:
// consumeDurable does not advance the checkpoint, and after the source redelivers, the event
// is re-evaluated by the gates and the hit is regenerated and retried.
func (r *Runner) consume(ev connector.ChangeEvent) error {
	now := time.Now().UnixMilli()
	atomic.StoreInt64(&r.stats.LastEventUnixMs, now)
	atomic.AddInt64(&r.stats.Total, 1)
	r.rec.Count(context.Background(), "events", 1, map[string]string{"op": string(ev.Operation)})
	switch ev.Operation {
	case connector.OpInsert:
		atomic.AddInt64(&r.stats.Insert, 1)
	case connector.OpUpdate:
		atomic.AddInt64(&r.stats.Update, 1)
	case connector.OpDelete:
		atomic.AddInt64(&r.stats.Delete, 1)
	default:
		atomic.AddInt64(&r.stats.Skipped, 1)
	}
	r.log.Debug("change event", "sourceType", ev.SourceType, "database", ev.Database,
		"table", ev.Table, "op", ev.Operation, "gtid", ev.Position.Value)
	gs := r.gates.Load()
	if gs == nil {
		return nil
	}
	// Coarse event filtering (EventFilterPolicy v1): valid operations not on the allowlist are
	// dropped before the gates (FilteredNoMatch), while invalid operations whose shape cannot be
	// evaluated count as FilteredError — drops are observable via counters, never silent
	// (filter profile §5/§8).
	if gs.event != nil {
		switch gs.event.Evaluate(string(ev.Operation)) {
		case filter.ResultNoMatch:
			atomic.AddInt64(&r.stats.FilteredNoMatch, 1)
			return nil
		case filter.ResultError:
			atomic.AddInt64(&r.stats.FilteredError, 1)
			return nil
		}
	}
	if gs.reconcile == nil && gs.cep == nil && gs.lineage == nil {
		return nil
	}
	// Events entering gate evaluation (filter profile §8 events_evaluated_total): after coarse
	// filtering, before the three gates; pass-throughs with no gate instances are not counted.
	atomic.AddInt64(&r.stats.Evaluated, 1)
	var routeErr error
	if gs.reconcile != nil {
		if err := r.recordHits(gs.reconcile.Evaluate(&ev), true); err != nil && routeErr == nil {
			routeErr = err
		}
	}
	if gs.cep != nil {
		if err := r.recordHits(gs.cep.Evaluate(&ev), true); err != nil && routeErr == nil {
			routeErr = err
		}
	}
	if gs.lineage != nil {
		if err := r.recordHits(gs.lineage.Evaluate(&ev), true); err != nil && routeErr == nil {
			routeErr = err
		}
	}
	return routeErr
}

// consumeDurable applies a delivered event and only then advances the
// connector checkpoint; a failed save cannot make an event invisible. Hit
// routing failures likewise hold the checkpoint (AUD-059): the source
// redelivers after reopen, gates re-evaluate, and the hit retries — with
// the event journal the entry is already durably appended and Append is
// idempotent on replay.
func (r *Runner) consumeDurable(ctx context.Context, ev connector.ChangeEvent, cn connector.SourceConnector) error {
	if r.eventJournal != nil {
		_, err := cdjournal.CaptureEvent(ctx, cn, r.eventJournal, r.journalFilter, ev, func(event connector.ChangeEvent) error {
			return r.consume(event)
		})
		return err
	}
	if err := r.consume(ev); err != nil {
		return err
	}
	return cn.AckCheckpoint(ctx, ev.Position)
}

// sweepGates periodically reconciles and clears buckets (at the bookmark tick frequency;
// pass-through when no gates). Reconcile hits have no source event to redeliver, so a
// routing failure is counted as dropped (AlertDropped) and does not block the sweep
// (AUD-059 only holds the checkpoint for event-context hits).
func (r *Runner) sweepGates(nowMs int64) {
	gs := r.gates.Load()
	if gs == nil {
		return
	}
	if gs.reconcile != nil {
		_ = r.recordHits(gs.reconcile.Sweep(nowMs), false)
	}
	if gs.cep != nil {
		gs.cep.Sweep(nowMs)
		// Observable aggregation of detection failures (§8 rule_evaluation_errors_total): detection
		// failures inside the CEP gate, such as a non-numeric delta, retain the event and only count
		// on the gate (SkippedNoDelta semantics); sweep periodically samples the delta into the
		// unified stats. A hot-swapped gate resets the counter, so cur < seen is treated as a
		// baseline reset, producing no negative or inflated delta.
		cur := gs.cep.SkippedNoDelta()
		if last := r.cepSkippedSeen.Load(); cur > last {
			atomic.AddInt64(&r.stats.RuleEvalErrors, cur-last)
		}
		r.cepSkippedSeen.Store(cur)
	}
}

// recordHits is the hit exit: logging + GateHits counting + routing. When the queue is full,
// hits are written to the persistent spool. If persistence also fails, replayable
// (event-context) hits are not dropped: count AlertPersistFailed and return the first error,
// consume propagates it to hold the checkpoint, and the source redelivers for a retry
// (AUD-059). Non-replayable (reconcile-cycle) hits have no source event to redeliver, so a
// failure is counted as dropped (AlertDropped).
func (r *Runner) recordHits(hits []gate.Hit, replayable bool) error {
	var firstErr error
	for _, h := range hits {
		atomic.AddInt64(&r.stats.GateHits, 1)
		r.log.Warn("capture gate hit", "rule", h.Rule, "severity", h.Severity,
			"table", h.Table, "key", h.Key, "detail", h.Detail,
			"gtid", h.Event.Position.Value, "tsUnixMs", h.Event.TsUnixMs)
		if err := r.routeHit(h); err != nil {
			r.log.Warn("capture alert persistence failed", "rule", h.Rule, "error", err)
			if replayable {
				atomic.AddInt64(&r.stats.AlertPersistFailed, 1)
				if firstErr == nil {
					firstErr = err
				}
			} else {
				atomic.AddInt64(&r.stats.AlertDropped, 1)
			}
		}
	}
	return firstErr
}

func (r *Runner) routeHit(h gate.Hit) error {
	if r.hitSpool == nil {
		select {
		case r.hitCh <- h:
			return nil
		default:
			return errors.New("capture alert queue full")
		}
	}
	if err := r.hitSpool.enqueue(h); err != nil {
		return err
	}
	return nil
}

// startHitSender is the alert reporting loop: it takes hits from the queue and sends them
// upstream asynchronously; it exits on ctx cancellation (tied to Run's lifecycle, in-flight
// sends are aborted with ctx).
func (r *Runner) startHitSender(ctx context.Context) {
	if r.hitSpool != nil {
		go r.drainSpool(ctx)
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case h := <-r.hitCh:
				r.sendHit(ctx, h)
			}
		}
	}()
}

// drainSpool replays durable pending alerts in order and retries until ACKed
// or the sender context is cancelled.
func (r *Runner) drainSpool(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		h, ok := r.hitSpool.next()
		if !ok {
			if !backoff.Sleep(ctx, r.hitRetryInterval) {
				return
			}
			continue
		}
		_ = r.sendHit(ctx, h)
		if ctx.Err() != nil {
			return
		}
		backoff.Sleep(ctx, r.hitRetryInterval)
	}
}

// sendHit reports a single hit (via the sendAlert seam). Send failures are retried a bounded
// number of times at a fixed interval; when the retry cycle is exhausted it returns an error
// to the caller, the persistent queue keeps the head entry and triggers the next round, and a
// successful ACK (including duplicate) removes it from the queue.
func (r *Runner) sendHit(ctx context.Context, h gate.Hit) error {
	var spoolKey string
	if r.hitSpool != nil {
		spoolKey = r.hitSpool.key(h)
		if err := r.hitSpool.enqueue(h); err != nil {
			r.log.Warn("capture alert spool write failed", "rule", h.Rule, "error", err)
			atomic.AddInt64(&r.stats.AlertDropped, 1)
			return err
		}
	}
	var lastErr error
	for attempt := 1; attempt <= hitMaxAttempts; attempt++ {
		sendCtx, cancel := context.WithTimeout(ctx, hitSendTimeout)
		ack, err := r.sendAlert(sendCtx, r.buildHitReport(h))
		cancel()
		if err == nil && ack.GetAccepted() {
			if ack.GetDuplicate() {
				r.log.Debug("capture alert duplicate suppressed", "rule", h.Rule, "key", h.Key)
			}
			if r.hitSpool != nil {
				if ackErr := r.hitSpool.ack(spoolKey); ackErr != nil {
					r.log.Warn("capture alert ack cleanup failed", "rule", h.Rule, "error", ackErr)
				}
			}
			return nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
		if attempt < hitMaxAttempts {
			if !backoff.Sleep(ctx, r.hitRetryInterval) {
				break
			}
		}
	}
	atomic.AddInt64(&r.stats.AlertDropped, 1)
	r.log.Warn("capture alert send failed", "rule", h.Rule, "attempts", hitMaxAttempts, "error", lastErr)
	return lastErr
}

// buildHitReport assembles the report payload (game/env identity comes from registration config).
func (r *Runner) buildHitReport(h gate.Hit) *opsv1.CaptureRuleHitReport {
	return &opsv1.CaptureRuleHitReport{
		AgentId:       r.cfg.Agent.ID,
		GameId:        r.cfg.Agent.GameID,
		Env:           r.cfg.Agent.Env,
		Rule:          h.Rule,
		Severity:      h.Severity,
		Table:         h.Table,
		Key:           h.Key,
		Detail:        h.Detail,
		Gtid:          h.Event.Position.Value,
		EventOp:       string(h.Event.Operation),
		EventTsUnixMs: h.Event.TsUnixMs,
	}
}

// flushBookmark periodically flushes the bookmark; with final=true it always writes
// (the final flush on exit). The position comes from the connector's Checkpoint and is stored
// as kind:value (legacy bare-value files remain compatible via loadPosition's fallback).
func (r *Runner) flushBookmark(ctx context.Context, cn connector.SourceConnector, final bool) {
	pos, err := cn.Checkpoint(ctx)
	if err != nil {
		r.log.Warn("checkpoint read failed", "final", final, "error", err)
		return
	}
	if !pos.Valid() || pos.Value == "" {
		return
	}
	bm := source.Bookmark{Position: pos.String(), UpdatedAtUnixMs: time.Now().UnixMilli()}
	if err := r.store.Save(bm); err != nil {
		r.log.Warn("bookmark save failed", "final", final, "error", err)
		return
	}
	if final {
		r.log.Info("bookmark flushed on exit", "kind", pos.Kind, "value", pos.Value)
	}
}

// sourceTypeName is the source type name on the config surface (legacy capture.mysql is always mysql).
func (r *Runner) sourceTypeName() string {
	if r.cfg.Capture.MySQL != nil {
		return "mysql"
	}
	return r.cfg.Capture.SourceType
}

// probeTarget is the readiness probe address (host:port, not credentials): legacy config
// reads host/port directly; canonical config parses the DSN environment variable (error
// messages mention only the variable name). If it cannot be resolved (unix socket / missing
// env var), return false — skip probing and log it, rather than fabricating an unreachable
// target.
func (r *Runner) probeTarget() (string, bool) {
	if m := r.cfg.Capture.MySQL; m != nil {
		return net.JoinHostPort(m.Host, strconv.Itoa(int(m.Port))), true
	}
	if r.cfg.Capture.DSNEnv == "" {
		return "", false
	}
	var addr string
	var err error
	switch {
	case r.cfg.Capture.SourceType == "postgres":
		addr, err = pg.AddressFromDSN(r.cfg.Capture.DSNEnv)
	case r.cfg.Capture.SourceType == "mongodb" && r.cfg.Capture.MySQL == nil:
		addr, err = mongo.AddressFromDSN(r.cfg.Capture.DSNEnv)
	default:
		addr, err = source.AddressFromDSN(r.cfg.Capture.DSNEnv)
	}
	if err != nil || addr == "" {
		return "", false
	}
	return addr, true
}

// startReadinessProbe checks data-source connectivity (readiness semantics): availability
// windows open and close on a local timeline, and window events are logged at warn (C2
// piggybacks them on alert reports).
//
// It uses core/healthprobe's declarative wiring (TargetConfig → Manager), the same wiring
// path as devops/sidecar's `probe.targets[]` — capture no longer hand-wires a Checker
// (§12 R2, "capture moves to unified wiring"). The window-event consumer only logs: it
// triggers no recovery action, keeping the observability surface isolated from the supervisor.
func (r *Runner) startReadinessProbe(ctx context.Context) {
	addr, ok := r.probeTarget()
	if !ok {
		r.log.Warn("readiness probe skipped, source address not resolvable from config",
			"sourceType", r.sourceTypeName())
		return
	}
	target := r.sourceTypeName() + ":" + addr
	mgr, err := healthprobe.NewManager(
		[]healthprobe.TargetConfig{{
			Name:      target,
			Type:      healthprobe.TargetTypeTCP,
			Category:  healthprobe.TargetCategoryGame,
			Address:   addr,
			Timeout:   2 * time.Second,
			Interval:  captureReadinessInterval,
			Semantics: healthprobe.SemanticsReadiness,
		}},
		"", "",
		func(ev healthprobe.WindowEvent) {
			r.log.Warn("readiness window", "kind", ev.Kind, "target", ev.Window.Target,
				"reason", ev.Window.LastReason)
		},
		nil,
	)
	if err != nil {
		// A wiring failure is a config error: if it cannot start, report it at startup rather than silently having no probe.
		r.log.Error("readiness probe setup failed", "target", target, "error", err)
		return
	}
	go mgr.Start(ctx)
}

// buildPayload assembles the RegisterRequest (registration identity: game_id/env labels plus
// role=capture; no function surface — core-series agents have no function registration
// capability by design, not by defect). captureLineage=degraded: the lineage gate is enabled
// but the source has no session account (profile §8.3 degraded state); the dashboard renders
// a degraded badge accordingly (labels are already exposed via OpsAgentInfo).
func (r *Runner) buildPayload(context.Context) (*agentv1.RegisterRequest, error) {
	host, _ := os.Hostname()
	labels := map[string]string{
		"role":      "capture",
		"hostname":  host,
		"os":        runtime.GOOS,
		"arch":      runtime.GOARCH,
		"gitCommit": GitCommit,
		"buildTime": BuildTime,
	}
	if gs := r.gates.Load(); gs != nil && gs.lineage != nil {
		labels["captureLineage"] = "degraded"
	}
	// appliedRevision reporting surface (one source of truth for dashboard desired-vs-applied
	// reconciliation; an empty value means the key is omitted = file rules or no dashboard
	// publish applied yet).
	if v := r.appliedGatesRevision.Load(); v != nil && *v != "" {
		labels["captureGatesRevision"] = *v
	}
	// Self-reported collection scope and connector capabilities (publish validation moved
	// server-side: a source for dependency/capability-aware lint, on the same channel as
	// captureGatesRevision — labels piggyback with zero proto changes; staleness is tolerated,
	// and server-side lint fail-soft skips when it cannot know the facts). Capabilities are
	// declared by source type (legacy and canonical mysql both use MySQLCapabilities).
	tables := r.cfg.Capture.Tables()
	if r.cfg.Capture.Enabled && len(tables) > 0 {
		labels["captureTables"] = strings.Join(tables, ",")
		var caps connector.Capabilities
		switch {
		case r.cfg.Capture.SourceType == "mongodb" && r.cfg.Capture.MySQL == nil:
			caps = mongo.MongoCapabilities()
		case r.cfg.Capture.SourceType == "postgres" && r.cfg.Capture.MySQL == nil:
			caps = pg.PostgresCapabilities()
		default:
			caps = source.MySQLCapabilities()
		}
		keys := make([]string, 0, 6)
		for _, cap := range caps.Enabled() {
			keys = append(keys, string(cap))
		}
		labels["captureConnectorCapabilities"] = strings.Join(keys, ",")
	}
	return &agentv1.RegisterRequest{
		AgentId: r.cfg.Agent.ID,
		Version: Version,
		GameId:  r.cfg.Agent.GameID,
		Env:     r.cfg.Agent.Env,
		Labels:  labels,
	}, nil
}

func tlsFromCfg(cfg config.Config) *controlconn.TLS {
	t := cfg.OutboundTLS
	if !t.Enabled {
		return nil
	}
	return &controlconn.TLS{
		Enabled:            true,
		CertFile:           t.CertFile,
		KeyFile:            t.KeyFile,
		CAFile:             t.CAFile,
		ServerName:         t.ServerName,
		InsecureSkipVerify: t.InsecureSkipVerify,
	}
}
