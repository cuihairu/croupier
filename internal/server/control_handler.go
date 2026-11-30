// Package server provides the Server-side control plane for Croupier.
package server

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	transportcore "github.com/cuihairu/croupier/core/transport"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/devopssessions"
	"github.com/cuihairu/croupier/internal/platform/outlet"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/tasks"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/getkin/kin-openapi/openapi3"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
)

var (
	functionIDPattern = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:\.[a-z0-9]+(?:[._-][a-z0-9]+)*)+$`)
)

// AgentSessionLoader defines the interface for loading and managing agent sessions from a database.
type AgentSessionLoader interface {
	LoadActiveSessions(ctx context.Context) ([]*reg.AgentSession, error)
	Upsert(ctx context.Context, sess *reg.AgentSession) error
	DeleteExpired(ctx context.Context) (int64, error)
}

// TaskStore defines the interface for task run persistence used by handleTaskEvent.
// RecordTaskEvent performs the guarded status update and event append in a single transaction (R30-03 /
// ARCH-015): this keeps task_runs and task_events consistent; if the event write fails, everything rolls back,
// so no partial write ("status terminal but event missing") occurs (the gap of the old two-phase write).
type TaskStore interface {
	RecordTaskEvent(ctx context.Context, taskID string, blockedStatuses []string, updates map[string]interface{}, eventType tasks.EventType, progress int32, message string, payload []byte) (bool, error)
}

// TaskReaper defines the D3 watchdog reaper entry (*tasks.Store satisfies it
// structurally; nil = not wired, so the watchdog loop is a no-op). It sweeps
// active task_runs rows with no event past a budget to a target status
// (ARCH-018: timed_out).
type TaskReaper interface {
	ReapStale(ctx context.Context, budget time.Duration, status, message string) (int64, error)
}

// Handler handles control service requests.
type Handler interface {
	HandleRegister(ctx context.Context, req *agentv1.RegisterRequest) (*agentv1.RegisterResponse, error)
	HandleHeartbeat(ctx context.Context, req *agentv1.HeartbeatRequest) (*agentv1.HeartbeatResponse, error)
	HandleRegisterCapabilities(ctx context.Context, req *agentv1.RegisterCapabilitiesRequest) (*agentv1.RegisterCapabilitiesResponse, error)
}

// ControlService implements the control-plane business logic (register, heartbeat, capabilities).
// It is transport-agnostic — TCPListener delegates inbound frames to this service.
type ControlService struct {
	registry           *reg.Store
	agentSessionLoader AgentSessionLoader

	defaultSessionTTL time.Duration
	metricsStore      *reg.MetricsStore
	logStore          *reg.LogStore
	systemInfoCache   *reg.SystemInfoCache
	taskStore         TaskStore
	taskReaper        TaskReaper
	watchdogBudget    time.Duration
	watchdogInterval  time.Duration
	alertModel        *model.AlertModel
	probeEventModel   *model.ProbeEventModel
	// probeEvents probe event diagnostic ring (§13.1 R2 receiver side: detail evidence + window logging).
	probeEvents *probeEventSink
	// lifecycle probe window -> Alert lifecycle consumer (§12 R3): probe.window events
	// transition firing/resolved on window open/close. nil = not wired (diagnostic ring only).
	lifecycle     *probeLifecycle
	outletManager *outlet.Manager
	configModel   *model.ConfigVersionModel
	// dbSourceModel DB source model (meta DB db_sources; R4 derives db probe targets by ownership).
	dbSourceModel *model.DBSourceModel
	gameDBs       GameDBResolver

	upstream Handler

	// schemaDiffWarn registration-time schema compatibility check switch (on by default): breaking
	// schema changes are written as registration warnings and returned to the agent via
	// RegisterResponse.warnings, without blocking registration.
	schemaDiffWarn bool

	// sdkVersionMinimums minimum registrable SDK version per language (from
	// registry.sdkVersionMinimums, keys normalized to lowercase): providers reporting a version below the
	// configured value do not register exclusively declared functions (only a warning is produced). Absolute
	// floor, takes priority over the sliding high-water mark; nil/empty means unconfigured.
	sdkVersionMinimums map[string]string

	// upsertOpenAPI is the injection point for UpsertOpenAPI in the registration chain: nil in production
	// (uses the real registry.UpsertOpenAPI); tests inject a failure to drive the registration warning branch
	// (registry is a concrete type *reg.Store with no interface seam; the argument that this Warn branch is
	// unreachable in production is in the comment inside handleRegisterRequest).
	upsertOpenAPI func(functionID string, op *openapi3.Operation) error

	// clusterHooks cluster ownership hooks (multi-instance HA; nil = disabled, no-op).
	clusterHooks interface {
		OnAgentRegistered(ctx context.Context, agentID, gameID, env string, labels map[string]string)
		OnAgentHeartbeat(ctx context.Context, agentID string)
		OnAgentDisconnected(ctx context.Context, agentID string)
	}

	// sessionPersistMu/sessionPersistAt throttle heartbeat DB persistence: heartbeats closer than
	// sessionPersistInterval to the last write skip the async Upsert -- writing the full JSON session
	// every 30s is wasteful and amplifies write-lock contention on sqlite/small instances
	// (the real-dashboard fixture once deadlocked with the registration transaction).
	sessionPersistMu       sync.Mutex
	sessionPersistAt       map[string]time.Time
	sessionPersistInterval time.Duration

	// heartbeatOwnerLookup for heartbeat self-healing: when the local session is lost, read back the
	// real scope of this instance's agent from the shared ownership table to rebuild the session (injected at wiring time; nil = no self-healing).
	heartbeatOwnerLookup interface {
		SelfOwnerScope(ctx context.Context, agentID string) (gameID, env string, ok bool)
	}

	// activeAgentDirectory for startup recovery filtering: the full set of active agents in the shared
	// ownership table (active if any instance holds a connection; injected at wiring time; nil = single instance, full recovery unchanged).
	activeAgentDirectory interface {
		ActiveAgentIDs(ctx context.Context) ([]string, error)
	}

	// clusterInstanceID this instance's cluster identity (returned in the register response to the agent
	// for three-way reconciliation; empty for single-instance/disabled).
	clusterInstanceID string

	// devopsSessions devops session relay operations surface (AGENT-002): agent-uplinked
	// DevopsSessionEvents are fanned out to dashboard SSE consumers here. nil = not wired, events
	// are silently dropped (the event surface is not an audit source of truth; loss does not affect agent-side archiving).
	devopsSessions *devopssessions.Hub

	mu     sync.RWMutex
	ctx    context.Context
	cancel context.CancelFunc
	logger *slog.Logger

	backgroundOnce sync.Once
}

// NewControlService creates a new ControlService.
func NewControlService(registry *reg.Store, loader AgentSessionLoader) *ControlService {
	if registry == nil {
		registry = reg.NewStore()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &ControlService{
		registry:           registry,
		agentSessionLoader: loader,
		metricsStore:       reg.NewMetricsStore(),
		logStore:           reg.NewLogStore(),
		systemInfoCache:    reg.NewSystemInfoCache(),
		probeEvents:        newProbeEventSink(),
		defaultSessionTTL:  5 * time.Minute,
		schemaDiffWarn:     true,
		ctx:                ctx,
		cancel:             cancel,
		logger:             slog.Default(),
	}
}

// SetSchemaDiffWarnEnabled toggles registration-time schema compatibility warnings (on by default).
func (s *ControlService) SetSchemaDiffWarnEnabled(enabled bool) {
	s.schemaDiffWarn = enabled
}

// SetSDKVersionMinimums injects the minimum registrable SDK version per language
// (registry.sdkVersionMinimums). Language keys are normalized to lowercase; entries with
// empty version values are dropped; passing nil/an empty map means unconfigured (only the sliding high-water mark applies).
func (s *ControlService) SetSDKVersionMinimums(minimums map[string]string) {
	if len(minimums) == 0 {
		return
	}
	normalized := make(map[string]string, len(minimums))
	for language, minimum := range minimums {
		key := strings.ToLower(strings.TrimSpace(language))
		value := strings.TrimSpace(minimum)
		if key == "" || value == "" {
			continue
		}
		normalized[key] = value
	}
	if len(normalized) > 0 {
		s.sdkVersionMinimums = normalized
	}
}

func (s *ControlService) SetTaskStore(store TaskStore) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.taskStore = store
}

// SetTaskReaper injects the D3 watchdog reaper and no-event budget (budget decides the reap tick
// interval). Must be called before StartBackgroundTasks, otherwise the background loop does not start.
func (s *ControlService) SetTaskReaper(reaper TaskReaper, budget time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.taskReaper = reaper
	s.watchdogBudget = budget
	s.watchdogInterval = watchdogIntervalFor(budget)
}

// SetAlertModel sets the alert model for capture rule-hit persistence
// (nil = unconfigured, alert uplink returns an error, same semantics as the task store).
func (s *ControlService) SetAlertModel(m *model.AlertModel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.alertModel = m
}

// SetProbeEventModel configures durable probe uplink storage.
func (s *ControlService) SetProbeEventModel(m *model.ProbeEventModel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.probeEventModel = m
}

// SetOutletManager sets the alert outlet manager for capture rule-hit
// dispatch (nil = outlet not configured, persist only, no dispatch).
func (s *ControlService) SetOutletManager(m *outlet.Manager) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.outletManager = m
}

// GameDBResolver resolves the per-(gameID, env) database in multiGame sharding mode and injects
// the override into ctx (dbctx). Structurally satisfies *router.Router -- the control package does not import internal/db.
type GameDBResolver interface {
	Resolve(ctx context.Context, gameID, env string) (context.Context, *gorm.DB, error)
}

// SetConfigVersionModel sets the config-version model for capture gate-rule
// pull (nil = unconfigured, rule downlink returns an error).
func (s *ControlService) SetConfigVersionModel(m *model.ConfigVersionModel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.configModel = m
}

// SetDBSourceModel sets the DB source model for probe db-target derivation
// (R4: periodic db probes are delivered by ownership via owner_agent_id; nil = unconfigured, target
// downlink returns an error, and the agent keeps its existing targets).
func (s *ControlService) SetDBSourceModel(m *model.DBSourceModel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dbSourceModel = m
}

// SetGameDBResolver injects the game sharding resolver (required in multiGame mode; nil = single DB,
// FindLatestByScope uses the default connection).
func (s *ControlService) SetGameDBResolver(r GameDBResolver) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gameDBs = r
}

// Store returns the registry store.
func (s *ControlService) Store() *reg.Store { return s.registry }

// MetricsStore returns the metrics store.
func (s *ControlService) MetricsStore() *reg.MetricsStore { return s.metricsStore }

// LogStore returns the OPS-005 application log store.
func (s *ControlService) LogStore() *reg.LogStore { return s.logStore }

// SetMetricsDB sets the database for metrics persistence.
func (s *ControlService) SetMetricsDB(db *gorm.DB) {
	if s.metricsStore != nil {
		s.metricsStore.SetDB(db)
		s.metricsStore.StartCleanupRoutine(s.ctx, 1*time.Hour)
	}
	if s.logStore != nil {
		s.logStore.SetDB(db)
		s.logStore.StartCleanupRoutine(s.ctx, 1*time.Hour)
	}
}

// SystemInfoCache returns the system info cache.
func (s *ControlService) SystemInfoCache() *reg.SystemInfoCache { return s.systemInfoCache }

// SetDefaultSessionTTL sets the default session TTL.
func (s *ControlService) SetDefaultSessionTTL(ttl time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.defaultSessionTTL = ttl
}

// SetUpstreamHandler sets an upstream handler for forwarding requests.
func (s *ControlService) SetUpstreamHandler(h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.upstream = h
}

// SetLogger sets the logger.
func (s *ControlService) SetLogger(logger *slog.Logger) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logger = logger
}

// TransportHandler exposes the control-plane request handler for TCP transport.
func (s *ControlService) TransportHandler() transportcore.Handler {
	return transportcore.HandlerFunc(func(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
		if identity := AgentIdentityFromContext(ctx); identity != nil {
			return s.handleRequestAsAgent(ctx, msgID, body, identity)
		}
		return s.handleRequest(ctx, msgID, body)
	})
}

// StartBackgroundTasks starts background maintenance loops (DB loading, metrics pruning, etc.).
// SetClusterHooks injects cluster ownership hooks (idempotent, callable at any point during wiring).
func (s *ControlService) SetClusterHooks(h interface {
	OnAgentRegistered(ctx context.Context, agentID, gameID, env string, labels map[string]string)
	OnAgentHeartbeat(ctx context.Context, agentID string)
	OnAgentDisconnected(ctx context.Context, agentID string)
}) {
	s.mu.Lock()
	s.clusterHooks = h
	s.mu.Unlock()
}

// SetClusterInstanceID injects this instance's cluster identity (returned in the register response to the agent for three-way reconciliation).
func (s *ControlService) SetClusterInstanceID(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clusterInstanceID = id
}

// SetDevopsSessions injects the devops session relay operations surface (AGENT-002; nil = not wired).
func (s *ControlService) SetDevopsSessions(h *devopssessions.Hub) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.devopsSessions = h
}

// SetHeartbeatOwnerLookup injects shared ownership table read-back (for heartbeat self-healing).
func (s *ControlService) SetHeartbeatOwnerLookup(l interface {
	SelfOwnerScope(ctx context.Context, agentID string) (gameID, env string, ok bool)
}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heartbeatOwnerLookup = l
}

// SetActiveAgentDirectory injects a query for the full active set in the shared ownership table (for startup recovery filtering).
func (s *ControlService) SetActiveAgentDirectory(d interface {
	ActiveAgentIDs(ctx context.Context) ([]string, error)
}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.activeAgentDirectory = d
}

func (s *ControlService) StartBackgroundTasks() {
	s.backgroundOnce.Do(func() {
		if err := s.LoadAgentSessions(); err != nil {
			s.logger.Error("failed to load agent sessions from database", "error", err)
		}
		go s.pruneOldMetrics()
		if s.agentSessionLoader != nil {
			go s.cleanupLoop()
		}
		go s.contractRemovalSweepLoop()
		if s.taskReaper != nil {
			go s.taskWatchdogLoop()
		}
	})
}

// Stop cancels background goroutines.
func (s *ControlService) Stop() {
	s.cancel()
}

// GetStats returns server statistics.
func (s *ControlService) GetStats() map[string]interface{} {
	s.registry.Mu().RLock()
	defer s.registry.Mu().RUnlock()
	agents := s.registry.AgentsUnsafe()
	return map[string]interface{}{
		"agent_count": len(agents),
		"session_ttl": s.defaultSessionTTL.String(),
	}
}

// ---- internal ----

func (s *ControlService) handleRequest(ctx context.Context, msgID uint32, data []byte) ([]byte, error) {
	switch msgID {
	case protocol.MsgRegisterRequest:
		return s.handleRegister(ctx, data)
	case protocol.MsgHeartbeatRequest:
		return s.handleHeartbeat(ctx, data)
	case protocol.MsgRegisterCapabilitiesReq:
		return s.handleRegisterCapabilities(ctx, data)
	case protocol.MsgTaskEvent:
		return s.handleTaskEvent(ctx, data)
	case protocol.MsgMetricEvent:
		return s.handleMetricEvent(ctx, data)
	case protocol.MsgAlertEventRequest:
		return s.handleAlertEvent(ctx, data)
	case protocol.MsgAlertEvent:
		return s.handleProbeEvent(ctx, data)
	case protocol.MsgCaptureConfigRequest:
		return s.handleCaptureConfig(ctx, data)
	case protocol.MsgProbePolicyRequest:
		return s.handleProbePolicyConfig(ctx, data)
	case protocol.MsgProbeDBTargetsRequest:
		return s.handleProbeDBTargets(ctx, data)
	case protocol.MsgDevopsAllowlistConfigRequest:
		return s.handleDevopsAllowlistConfig(ctx, data)
	case protocol.MsgSyntheticsTargetsConfigRequest:
		return s.handleSyntheticsTargetsConfig(ctx, data)
	default:
		return nil, fmt.Errorf("unknown message type: 0x%06X", msgID)
	}
}

func (s *ControlService) handleRequestAsAgent(ctx context.Context, msgID uint32, data []byte, identity *AgentIdentity) ([]byte, error) {
	switch msgID {
	case protocol.MsgMetricEvent:
		return s.handleMetricEventAsAgent(ctx, data, identity)
	case protocol.MsgAlertEventRequest:
		return s.handleAlertEventAsAgent(ctx, data, identity)
	case protocol.MsgAlertEvent:
		return s.handleProbeEventAsAgent(ctx, data, identity)
	case protocol.MsgDevopsSessionEvent:
		// One-way event frame (agent -> server; the MuxConn event path drops the return value):
		// route to the relay operations surface and fan out to dashboard consumers; unknown sessions/not wired are silently dropped.
		s.mu.RLock()
		hub := s.devopsSessions
		s.mu.RUnlock()
		if hub != nil {
			ev := &opsv1.DevopsSessionEvent{}
			if err := proto.Unmarshal(data, ev); err == nil {
				hub.RouteEvent(identity.AgentID, ev)
			}
		}
		return nil, nil
	default:
		return s.handleRequest(ctx, msgID, data)
	}
}
