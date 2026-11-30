package dispatch

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/cuihairu/croupier/core/transport"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/platform/tlsutil"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

var ErrTaskRunNotFound = errors.New("task run not found")

func dispatchTracer() trace.Tracer {
	return otel.Tracer("croupier.dispatch")
}

// generateTaskID creates a server-side unique task identifier.
func generateTaskID() string {
	return "task-" + uuid.NewString()
}

// AgentSessionResolver finds active TCP sessions for connected Agents.
// The server package's AgentSessionStore implements this interface.
type AgentSessionResolver interface {
	ResolveAgentConn(agentID string) (transport.SessionCaller, bool)
}

// TaskEventRecord keeps the persistent event sequence alongside the wire event.
// The sequence is not part of the SDK TaskEvent protobuf, but the dispatcher
// needs it to advance polling cursors without replaying old rows.
type TaskEventRecord struct {
	Seq   int64
	Event *sdkv1.TaskEvent
}

// TaskRunState is the dispatch-side view of one task run (task domain, role
// 2 of 3: execution state machine). The persistence row it mirrors is
// model.TaskRun; events are read back through TaskEventQuery (adapted from
// model.TaskEventModel / model.TaskRunModel in task_query.go, backed by the
// internal/tasks store). State transitions belong here, storage shape in
// the model.
type TaskRunState struct {
	TaskID        string
	Status        string
	Progress      int32
	Message       string
	ResultPayload []byte
	ErrorMessage  string
}

// TaskEventQuery queries task events from persistent storage.
type TaskEventQuery interface {
	ListEvents(ctx context.Context, taskID string, afterSeq int64) ([]TaskEventRecord, error)
	GetRun(ctx context.Context, taskID string) (*TaskRunState, error)
}

// TaskRunWriter persists a task run record when a task is dispatched. It
// closes the feedback loop: the server creates a row before dispatch, so
// events coming back from the agent (keyed by the same task ID) can update
// the correct row.
type TaskRunWriter interface {
	CreateRun(ctx context.Context, taskID, functionID, agentID, gameID, env, status string, inputPayload []byte) error
	CreateRunWithMeta(ctx context.Context, taskID, functionID, agentID, gameID, env, status, actor, addr, traceID string, inputPayload []byte) error
	// MarkRunFailed marks the row of a failed failover attempt as failed: that
	// delivery never reached the agent, so no events come back to advance the
	// state; without marking it the row would stay in dispatching forever.
	MarkRunFailed(ctx context.Context, taskID, errMsg string) error
}

// TaskRoutingInfo is a minimal DTO for task routing records.

// Dispatcher routes function invocations to live agents discovered via registry store.
// Uses TCP session routing for all agent communication.
// Supports HA features: health tracking, circuit breaker, load balancing.
type Dispatcher struct {
	store          *reg.Store
	mu             sync.RWMutex
	taskRouting    map[string]string // taskID -> agentID (in-memory cache)
	taskStore      TaskRoutingStore  // persistent storage for task routing
	taskEventQuery TaskEventQuery    // task event query from persistent storage
	taskRunWriter  TaskRunWriter     // creates task_runs rows on dispatch
	dialTimeout    time.Duration
	invokeTimeout  time.Duration
	tlsCfg         *tlsutil.ClientTLSConfig

	// TCP session routing
	sessionResolver AgentSessionResolver

	// remoteForwarder forwards calls for agents without a local session to the
	// instance holding their session (HA multi-instance owner forwarding); nil
	// in single-instance mode, where a local miss is an error.
	remoteForwarder RemoteForwarder

	// remoteAgentSource supplies remote candidate agents from the ownership
	// table's perspective (held by peer instances). Used to widen the candidate
	// set: queried synchronously when local candidates are empty, and the chosen
	// one is executed through remoteForwarder. nil in single-instance mode,
	// where routing matches the local registry exactly.
	remoteAgentSource RemoteAgentSource

	// taskAgentLookup resolves task → agent from shared task_runs as a fallback.
	// task routing is a per-instance in-memory map, so a cancel request landing
	// on a non-originating instance misses in memory; this looks up the shared DB
	// (the task_runs row is written by the originating instance at dispatch time).
	taskAgentLookup TaskAgentLookup

	// HA features
	healthTracker *HealthTracker
	loadBalancer  *LoadBalancer
	haEnabled     bool
}

// RemoteCall describes an agent call executed via forwarding. MsgID is the
// agent-side message type (invoke/start_task/cancel_task); the mesh layer
// translates the kind mapping from it — the dispatch layer does not depend on
// the cluster package. The returned bytes are the agent response verbatim
// (proto-encoded).
type RemoteCall struct {
	MsgID          uint32
	AgentID        string
	FunctionID     string
	Payload        []byte
	Metadata       map[string]string
	IdempotencyKey string
	// TaskID is used only by cancel_task (the target task's ID).
	TaskID string
}

// RemoteForwarder forwards an invoke for an agent whose session lives on
// another server instance. The cluster mesh wiring implements this; the
// dispatcher treats a non-nil implementation as "forward on local miss".
type RemoteForwarder interface {
	Forward(ctx context.Context, call *RemoteCall) ([]byte, error)
}

// RemoteAgentSource supplies remote candidate agents from the ownership table's
// perspective: a snapshot of sessions active within the ownership TTL and held
// by peer instances (excluding this instance's own agents), already filtered by
// scope match. Contract boundary: function registration/enabled decisions are
// made uniformly by the dispatcher (the same agentCanInvoke used for local
// candidates); the source only answers "which remote agents are alive".
// Implementations (cmd/server ownerAgentSource) read the shared ownership table
// plus the agent_sessions snapshot table; on error the dispatcher degrades to
// noLiveAgent semantics instead of amplifying the failure.
type RemoteAgentSource interface {
	RemoteAgentSessions(ctx context.Context, gameID, env string, scoped bool) ([]*reg.AgentSession, error)
}

// TaskAgentLookup resolves the agent running a task from shared task_runs rows
// (the fallback for cross-instance cancellation). task routing (in-memory map +
// local taskStore) is per-instance; when a cancel request lands on a
// non-originating instance both miss, and the only reliable source is the
// shared DB's task_runs row (AgentID written by the originating instance at
// dispatch). On error or an unknown task, callers report "task not tracked".
type TaskAgentLookup interface {
	AgentForTask(ctx context.Context, taskID string) (string, error)
}

// remoteSourceBudget bounds the synchronous cost of remote candidate lookup:
// two shared-DB queries (ownership table + snapshot table). Over budget it gives
// up (falling back to no live agent) so the hot path is not dragged down by the DB.
const remoteSourceBudget = time.Second

// errAgentUnreachable marks the agent as currently unreachable (no local session
// and forwarding failed/no route) — the error class that allows trying the next
// candidate.
var errAgentUnreachable = errors.New("agent unreachable")

func NewDispatcher(store *reg.Store) *Dispatcher {
	return NewDispatcherWithTaskStore(store, nil, nil)
}

// NewDispatcherWithTaskStore creates a new Dispatcher with optional task routing store and task event query
func NewDispatcherWithTaskStore(store *reg.Store, taskStore TaskRoutingStore, taskEventQuery TaskEventQuery) *Dispatcher {
	return NewDispatcherWithHA(store, taskStore, taskEventQuery, false, StrategyMinID, nil)
}

// NewDispatcherWithHA creates a new Dispatcher with HA features enabled
func NewDispatcherWithHA(store *reg.Store, taskStore TaskRoutingStore, taskEventQuery TaskEventQuery, haEnabled bool, strategy LoadBalanceStrategy, healthConfig *HealthCheckConfig) *Dispatcher {
	if store == nil {
		store = reg.NewStore()
	}

	// Default to memory store if none provided.
	if taskStore == nil {
		taskStore = NewMemoryTaskRoutingStore()
	}

	d := &Dispatcher{
		store:          store,
		taskRouting:    map[string]string{},
		taskStore:      taskStore,
		taskEventQuery: taskEventQuery,
		dialTimeout:    5 * time.Second,
		invokeTimeout:  15 * time.Second,
		haEnabled:      haEnabled,
	}

	// Initialize HA components if enabled
	if haEnabled {
		if healthConfig == nil {
			healthConfig = DefaultHealthCheckConfig()
		}
		d.healthTracker = NewHealthTracker(healthConfig)
		d.loadBalancer = NewLoadBalancer(strategy, d.healthTracker)
		d.healthTracker.Start()
	}

	// Load existing task routing from persistent store.
	d.loadTaskRouting()

	return d
}

// SetHAEnabled enables or disables HA features at runtime
func (d *Dispatcher) SetHAEnabled(enabled bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.haEnabled == enabled {
		return
	}

	if enabled && d.healthTracker == nil {
		healthConfig := DefaultHealthCheckConfig()
		d.healthTracker = NewHealthTracker(healthConfig)
		d.loadBalancer = NewLoadBalancer(StrategyMinID, d.healthTracker)
		d.healthTracker.Start()
	} else if !enabled && d.healthTracker != nil {
		d.healthTracker.Stop()
		d.healthTracker = nil
		d.loadBalancer = nil
	}

	d.haEnabled = enabled
}

// SetTaskRunWriter injects a TaskRunWriter so the Dispatcher can persist
// task_runs rows when dispatching tasks. When set, StartTaskRequest generates
// a server-side task ID, creates a row, and passes the ID to the agent.
func (d *Dispatcher) SetTaskRunWriter(w TaskRunWriter) {
	d.mu.Lock()
	d.taskRunWriter = w
	d.mu.Unlock()
}

// SetLoadBalanceStrategy changes the load balancing strategy
func (d *Dispatcher) SetLoadBalanceStrategy(strategy LoadBalanceStrategy) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.loadBalancer != nil {
		d.loadBalancer.SetStrategy(strategy)
	}
}

// GetLoadBalanceStrategy returns the current load balancing strategy
func (d *Dispatcher) GetLoadBalanceStrategy() LoadBalanceStrategy {
	d.mu.RLock()
	defer d.mu.RUnlock()

	if d.loadBalancer != nil {
		return d.loadBalancer.GetStrategy()
	}
	return StrategyMinID
}

// GetHealthTracker returns the health tracker (for monitoring/inspection)
func (d *Dispatcher) GetHealthTracker() *HealthTracker {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.healthTracker
}

// GetLoadBalancer returns the load balancer (for monitoring/inspection)
func (d *Dispatcher) GetLoadBalancer() *LoadBalancer {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.loadBalancer
}

func (d *Dispatcher) SetTLSConfig(cfg *tlsutil.ClientTLSConfig) {
	d.tlsCfg = cfg
}

// SetSessionResolver sets the TCP session resolver for routing requests over
// established Agent sessions.
func (d *Dispatcher) SetSessionResolver(resolver AgentSessionResolver) {
	d.sessionResolver = resolver
}

// SessionResolver returns the configured TCP session resolver, or nil.
func (d *Dispatcher) SessionResolver() AgentSessionResolver {
	return d.sessionResolver
}

// SetRemoteForwarder wires the HA owner-forward path: local session miss
// falls back to forwarding the invoke to the instance owning the agent.
func (d *Dispatcher) SetRemoteForwarder(f RemoteForwarder) {
	d.remoteForwarder = f
}

// SetRemoteAgentSource wires the remote candidate source (cluster mode only).
func (d *Dispatcher) SetRemoteAgentSource(s RemoteAgentSource) {
	d.remoteAgentSource = s
}

// SetTaskAgentLookup wires the shared task_runs lookup used to resolve a
// task's agent when local routing misses (cross-instance cancel).
func (d *Dispatcher) SetTaskAgentLookup(l TaskAgentLookup) {
	d.taskAgentLookup = l
}

// SetTaskEventQuery sets the task event query for persistent storage access.
func (d *Dispatcher) SetTaskEventQuery(query TaskEventQuery) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.taskEventQuery = query
}

func (d *Dispatcher) Store() *reg.Store {
	return d.store
}
