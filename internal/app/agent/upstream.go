package agent

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	corelogs "github.com/cuihairu/croupier/core/logs"
	"github.com/cuihairu/croupier/core/register"
	"github.com/cuihairu/croupier/core/report"
	transportcore "github.com/cuihairu/croupier/core/transport"
	"github.com/cuihairu/croupier/internal/common/labels"
	agentlocal "github.com/cuihairu/croupier/internal/platform/agentlocal"
	"github.com/cuihairu/croupier/internal/platform/tlsutil"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"google.golang.org/protobuf/proto"
)

// UpstreamClient manages the connection to the central Croupier Server.
type UpstreamClient struct {
	serverAddr string
	agentID    string
	store      *agentlocal.LocalStore
	// reg carries the registration/heartbeat/reconnect loop (moved up to
	// core/register, K2); the connection snapshot is retrieved via reg.Conn(),
	// and extension sends (task/metrics) go through reporter.
	reg      *register.Client
	reporter *report.Reporter
	updateCh chan struct{}
	gameID   string
	env      string
	version  string
	region   string
	zone     string
	labels   map[string]string
	tlsCfg   *tlsutil.ClientTLSConfig

	// Timeouts (from config, with defaults)
	dialTimeout       time.Duration
	requestTimeout    time.Duration
	heartbeatInterval time.Duration

	// Metrics reporting
	metricsCollector *MetricsCollector
	metricsInterval  time.Duration
	metricsEnabled   bool
	metricsMu        sync.Mutex
	metricsOnce      sync.Once
	// supervisorSampler is injected during assembly via WithSupervisorSampler
	// and passed to the lazily created metricsCollector.
	supervisorSampler SupervisorSampler
	// probeSampler is injected during assembly via WithProbeSampler (the
	// normal-state aggregation face for probe statistics, section 13.1); it is
	// separate from supervisorSampler -- agents without supervised processes
	// can still report.
	probeSampler ProbeStatsSampler
	// logTailer is injected during assembly via WithLogTailer (OPS-005 log
	// collection). Its Drain output is folded into MetricsReport.logs on each
	// reporting window; nil = disabled.
	logTailer *corelogs.Tailer

	// Connection callbacks
	onConnected    func()      // Called when successfully connected to server
	onDisconnected func(error) // Called when disconnected from server
	dynamicLabels  func() map[string]string
	transportKind  string

	// localHandler processes inbound requests from Server (e.g., Invoke, StartTask)
	// when using MuxConn-based TCP transport.
	localHandler transportcore.Handler

	// pluginFunctions reports the function adapter plugins' current
	// declaration snapshot (todo.md:35 remaining wiring) merged into the
	// register payload. Closure is late-bound and read on every payload
	// build (initial sync / periodic resync / reconnect), so wiring order
	// relative to Start is irrelevant. nil = no plugin face (trimmed
	// builds or unconfigured plugins).
	pluginFunctions func() []*agentv1.FunctionDescriptor
}

// SetPluginFunctionsSource wires the plugin-declared function snapshot
// into the registration payload. The source is consulted on every payload
// build, so periodic resyncs and reconnects re-report the current
// declarations without extra plumbing.
func (c *UpstreamClient) SetPluginFunctionsSource(fn func() []*agentv1.FunctionDescriptor) {
	if c == nil {
		return
	}
	c.pluginFunctions = fn
}

func (c *UpstreamClient) Connected() bool {
	if c == nil {
		return false
	}
	cl := c.currentClient()
	return cl != nil && cl.Connected()
}

func (c *UpstreamClient) GameID() string {
	if c == nil {
		return ""
	}
	return c.gameID
}

func (c *UpstreamClient) Env() string {
	if c == nil {
		return ""
	}
	return c.env
}

func (c *UpstreamClient) SendTaskEvent(ctx context.Context, event *sdkv1.TaskEvent) error {
	if c == nil {
		return fmt.Errorf("upstream client is nil")
	}
	return c.reporter.SendTaskEvent(ctx, event)
}

func (c *UpstreamClient) ReportTaskEvent(ctx context.Context, event *sdkv1.TaskEvent) error {
	return c.SendTaskEvent(ctx, event)
}

// NewUpstreamClient creates a new upstream client.
func NewUpstreamClient(serverAddr, agentID string, store *agentlocal.LocalStore, meta *UpstreamMetadata) *UpstreamClient {
	if meta == nil {
		meta = &UpstreamMetadata{
			GameID:  firstNonEmpty(os.Getenv("CROUPIER_GAME_ID"), os.Getenv("GAME_ID")),
			Env:     firstNonEmpty(os.Getenv("CROUPIER_ENV"), os.Getenv("ENV")),
			Version: firstNonEmpty(os.Getenv("CROUPIER_AGENT_VERSION"), os.Getenv("AGENT_VERSION")),
		}
	}
	client := &UpstreamClient{
		serverAddr:    serverAddr,
		agentID:       agentID,
		store:         store,
		transportKind: "tcp",
	}
	// Registration/heartbeat/reconnect is moved up to core/register (K2):
	// transport construction and payload assembly stay on the business side
	// (late-bound closure fields, so SetTLSConfig/SetLocalHandler/WithMetadata
	// take effect).
	client.reg = register.New(register.Config{
		AgentID:     agentID,
		Dial:        client.dialUpstream,
		Payload:     client.buildRegisterPayload,
		OnConnected: func() { client.fireOnConnected() },
	})
	client.reporter = report.New(func() report.Conn {
		if cc := client.currentClient(); cc != nil {
			return cc
		}
		return nil
	})
	if meta != nil {
		client.gameID = meta.GameID
		client.env = meta.Env
		client.version = meta.Version
		client.region = meta.Region
		client.zone = meta.Zone
		if meta.Labels != nil {
			client.labels = make(map[string]string, len(meta.Labels))
			for k, v := range meta.Labels {
				client.labels[k] = v
			}
		}
	}

	return client
}

func (c *UpstreamClient) SetTLSConfig(cfg *tlsutil.ClientTLSConfig) {
	c.tlsCfg = cfg
}

func (c *UpstreamClient) SetTransportKind(kind string) {
	// Validate: only "tcp" is supported after legacy-transport removal
	kind = strings.TrimSpace(strings.ToLower(kind))
	if kind == "" {
		kind = "tcp" // default to tcp if empty
	}
	// panic-ok: config validation during construction, only tcp is supported;
	// failing fast on bad config is better than a half-initialized upstream
	// (CR-FIX-22 exemption list).
	if kind != "tcp" {
		panic(fmt.Sprintf("unsupported transport kind: %q (only 'tcp' is supported)", kind))
	}
	c.transportKind = kind
}

// SetLocalHandler sets the handler for inbound requests from Server.
// This is used when the upstream connection uses MuxConn (bidirectional TCP).
func (c *UpstreamClient) SetLocalHandler(h transportcore.Handler) {
	c.localHandler = h
}

func (c *UpstreamClient) SetDynamicLabelsProvider(fn func() map[string]string) {
	c.dynamicLabels = fn
}

// UpstreamMetadata captures optional metadata for registering with server.
type UpstreamMetadata struct {
	GameID            string
	Env               string
	Version           string
	Region            string            // region/zone info (e.g. "us-west-1")
	Zone              string            // availability zone (e.g. "us-west-1a")
	Labels            map[string]string // system metadata (os, arch, hostname, etc.)
	DialTimeout       time.Duration     // Connection timeout (default 10s)
	RequestTimeout    time.Duration     // Request timeout (default 10s)
	HeartbeatInterval time.Duration     // Heartbeat interval (default 30s)
}

// WithMetadata applies metadata updates for the next sync.
func (c *UpstreamClient) WithMetadata(meta UpstreamMetadata) {
	c.gameID = meta.GameID
	c.env = meta.Env
	c.version = meta.Version
	c.region = meta.Region
	c.zone = meta.Zone
	if meta.Labels != nil {
		c.labels = meta.Labels
	}
	if meta.DialTimeout > 0 {
		c.dialTimeout = meta.DialTimeout
	}
	if meta.RequestTimeout > 0 {
		c.requestTimeout = meta.RequestTimeout
	}
	if meta.HeartbeatInterval > 0 {
		c.heartbeatInterval = meta.HeartbeatInterval
		c.reg.SetHeartbeatInterval(meta.HeartbeatInterval)
	}
	if meta.RequestTimeout > 0 {
		c.reg.SetRequestTimeout(meta.RequestTimeout)
	}
}

// OnConnected sets a callback function to be called when successfully connected to server.
// The callback is invoked after successful registration with the server.
func (c *UpstreamClient) OnConnected(callback func()) {
	c.onConnected = callback
}

// OnDisconnected sets a callback function to be called when disconnected from server.
// The callback is invoked with the error that caused the disconnection.
func (c *UpstreamClient) OnDisconnected(callback func(error)) {
	c.onDisconnected = callback
}

// dialUpstream establishes the upstream connection (transport construction on
// the business side: MuxConn bidirectional channel when a local handler is
// present, otherwise a simple TCP client), called by the core/register Dialer.
func (c *UpstreamClient) dialUpstream(ctx context.Context) (register.Conn, error) {
	if c.localHandler != nil {
		return newMuxControlClient(c.serverAddr, c.localHandler, c.tlsCfg)
	}
	return newControlClient(c.transportKind, c.serverAddr, c.tlsCfg)
}

// dialServer establishes the connection and registers (delegates to
// core/register, shared by reconnect and heartbeat self-healing).
func (c *UpstreamClient) dialServer(ctx context.Context) error {
	return c.reg.DialAndRegister(ctx)
}

// fireOnConnected fires the business-side connection callback (called by core
// after each successful registration).
func (c *UpstreamClient) fireOnConnected() {
	if c != nil && c.onConnected != nil {
		c.onConnected()
	}
}

// notifyUpdate is the store-change callback: it sends a debounced notification
// to updateCh and drops it when the channel is full (a notification is already
// pending) -- updateLoop consumes on the debounce cycle, so changes before the
// old notification is consumed need no duplicate notification.
func (c *UpstreamClient) notifyUpdate() {
	select {
	case c.updateCh <- struct{}{}:
	default:
	}
}

// Start begins the upstream synchronization process.
// The registration/heartbeat/reconnect loop is moved up to core/register:
// initial connection registration, background reconnect on failure and
// heartbeat self-healing are all driven by reg.Start; this method only adds
// the business surface (function sync debounce loop and metrics reporting
// loop).
func (c *UpstreamClient) Start(ctx context.Context) error {
	if c.serverAddr == "" {
		slog.Info("upstream server address not configured, skipping upstream connection")
		return nil
	}

	slog.Info("connecting to upstream server", "addr", c.serverAddr, "tls", c.tlsCfg != nil)

	c.reg.Start(ctx)
	if c.reg.Connected() {
		slog.Info("✅ upstream connected and registered successfully")
		c.fireOnConnected() // keep existing behavior: callback twice on the initial success path (once on registration + once on Start)
	}

	// Register update callback
	c.updateCh = make(chan struct{}, 1)
	c.store.OnUpdate(c.notifyUpdate)
	go c.updateLoop(ctx, 500*time.Millisecond)

	// Metrics reporting loop (if enabled)
	c.metricsMu.Lock()
	if c.metricsEnabled {
		c.metricsMu.Unlock()
		go c.metricsLoop(ctx)
	} else {
		c.metricsMu.Unlock()
	}

	return nil
}

func hostFromTarget(target string) string {
	target = strings.TrimSpace(target)
	if target == "" {
		return ""
	}
	host, _, err := net.SplitHostPort(target)
	if err == nil {
		return strings.Trim(host, "[]")
	}
	// best-effort: handle "host" or "[ipv6]" without port
	return strings.Trim(strings.TrimPrefix(target, "["), "]")
}

// reconnectLoop is the background reconnect loop (delegates to core/register;
// the needDial parameter is a legacy signature-compatibility slot, core
// semantics are always "connect first, then register").
func (c *UpstreamClient) reconnectLoop(ctx context.Context, needDial bool) {
	_ = needDial
	c.reg.RunReconnectLoop(ctx)
}

// stopAndResetTimer safely resets the debounce timer. Since Go 1.23 the
// time.Timer channel is unbuffered and officially guarantees no stale trigger
// value after Stop/Reset, so the classic "drain timer.C when Stop returns
// false" pattern is unnecessary: the old drain select always took the default
// branch (this repo uses go 1.26), and was removed as dead code.
func stopAndResetTimer(timer *time.Timer, debounce time.Duration) {
	timer.Stop()
	timer.Reset(debounce)
}

func (c *UpstreamClient) updateLoop(ctx context.Context, debounce time.Duration) {
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case <-c.updateCh:
			if timer == nil {
				timer = time.NewTimer(debounce)
			} else {
				stopAndResetTimer(timer, debounce)
			}
		case <-func() <-chan time.Time {
			if timer == nil {
				return nil
			}
			return timer.C
		}():
			timer = nil
			if err := c.syncWithRetry(ctx, 3); err != nil {
				slog.Error("sync failed", "error", err)
			}
		}
	}
}

// heartbeatLoop is the heartbeat self-healing loop (delegates to
// core/register: actively reconnect on disconnect, reconnect after a failure
// threshold, re-register after recovery; interval defaults to 3s and is
// adjustable via WithMetadata).
func (c *UpstreamClient) heartbeatLoop(ctx context.Context) {
	c.reg.RunHeartbeatLoop(ctx)
}

// syncWithRetry registers with backoff retries (delegates to core/register;
// attempts<=0 is treated as 1).
func (c *UpstreamClient) syncWithRetry(ctx context.Context, attempts int) error {
	return c.reg.SyncAttempts(ctx, attempts)
}

// buildRegisterPayload assembles the RegisterRequest (business surface: local
// function library snapshot -> FunctionDescriptor -> AgentProcess list).
// Connection validation and the Register call live in core/register (the
// connection snapshot is re-fetched before registration, covering the window
// where the connection is cleared during assembly).
func (c *UpstreamClient) buildRegisterPayload(_ context.Context) (*agentv1.RegisterRequest, error) {
	// Snapshot local store
	localData := c.store.List()
	versionSnapshot := c.store.FunctionVersions()
	metaSnapshot := c.store.FunctionMetadata()

	slog.Info("[upstream] syncing functions", "function_count", len(localData), "agent_id", c.agentID)

	// Convert to FunctionDescriptors with complete information
	var funcs []*agentv1.FunctionDescriptor
	for fid, instances := range localData {
		meta := metaSnapshot[fid]
		desc := &agentv1.FunctionDescriptor{
			Id:      fid,
			Enabled: len(instances) > 0,
			Version: pickVersion(versionSnapshot[fid]),
		}
		// Copy all metadata fields if available
		if meta != nil {
			desc.Resource = meta.Resource
			desc.Risk = meta.Risk
			desc.Operation = meta.Operation
			desc.Capability = meta.Capability
			desc.Execution = meta.Execution
			desc.ApprovalRequired = meta.ApprovalRequired
			desc.ApprovalPolicyKey = meta.ApprovalPolicyKey
			desc.Permission = meta.Permission
			desc.DurableQuery = meta.DurableQuery
			desc.DurableCancel = meta.DurableCancel
			desc.DurableUndo = meta.DurableUndo
			desc.InputSchema = meta.InputSchema
			desc.OutputSchema = meta.OutputSchema
			// Ensure tags is never nil
			if meta.Tags != nil {
				desc.Tags = meta.Tags
			} else {
				desc.Tags = []string{}
			}
			desc.Summary = meta.Summary
			desc.Description = meta.Description
			desc.Deprecated = meta.Deprecated
		}
		funcs = append(funcs, desc)
	}

	providers := buildProviders(localData, versionSnapshot)

	// Merge plugin-declared functions (todo.md:35 remaining wiring) after
	// the store snapshot: the payload then carries plugin functions
	// through the same server-side registry/approval/audit chain as SDK
	// functions. A live SDK/provider registration with the same id always
	// wins — plugin declarations never shadow a running provider function.
	if c.pluginFunctions != nil {
		for _, pf := range c.pluginFunctions() {
			if pf == nil || pf.GetId() == "" {
				continue
			}
			if _, exists := localData[pf.GetId()]; exists {
				slog.Warn("[upstream] plugin function id collides with a registered SDK function; plugin declaration skipped",
					"function_id", pf.GetId())
				continue
			}
			pf.Enabled = true
			funcs = append(funcs, pf)
		}
	}

	req := &agentv1.RegisterRequest{
		AgentId:   c.agentID,
		Version:   c.version,
		GameId:    c.gameID,
		Env:       c.env,
		Region:    c.region,
		Zone:      c.zone,
		Labels:    c.composeLabels(),
		Functions: funcs,
		Processes: providers,
	}
	return req, nil
}

// syncOnce performs a single registration (delegates to core/register).
func (c *UpstreamClient) syncOnce(ctx context.Context) error {
	return c.reg.SyncOnce(ctx)
}

func buildProviders(localData map[string][]agentlocal.Instance, versionSnapshot map[string]map[string]string) []*agentv1.AgentProcess {
	byServiceID := map[string]*agentv1.AgentProcess{}
	fnSeen := map[string]map[string]struct{}{} // service_id -> function_id set

	for fid, instances := range localData {
		fid = strings.TrimSpace(fid)
		if fid == "" {
			continue
		}
		for _, inst := range instances {
			sid := strings.TrimSpace(inst.ProviderID)
			if sid == "" {
				continue
			}
			p := byServiceID[sid]
			if p == nil {
				p = &agentv1.AgentProcess{
					ServiceId: sid,
					Addr:      strings.TrimSpace(inst.Addr),
					Version:   strings.TrimSpace(inst.Version),
				}
				// Fill in SDK information from Instance.Metadata (cf. Nacos metadata)
				if inst.Metadata != nil {
					p.SdkLanguage = strings.TrimSpace(inst.Metadata["sdkLanguage"])
					p.SdkVersion = strings.TrimSpace(inst.Metadata["sdkVersion"])
					p.SdkName = strings.TrimSpace(inst.Metadata["sdkName"])
					p.GameId = strings.TrimSpace(inst.Metadata["gameId"])
					p.Env = strings.TrimSpace(inst.Metadata["env"])
					// Report user-defined instance metadata (multiple KVs such as
					// serverId) verbatim (reserved keys are stripped during merge)
					// for display/search on the server-side SDK distribution page.
					p.Metadata = agentlocal.UserMetadata(inst.Metadata)
				}
				byServiceID[sid] = p
				fnSeen[sid] = map[string]struct{}{}
			}

			// best-effort: keep the freshest addr/version/last_seen.
			if p.Addr == "" && inst.Addr != "" {
				p.Addr = strings.TrimSpace(inst.Addr)
			}
			if p.Version == "" && inst.Version != "" {
				p.Version = strings.TrimSpace(inst.Version)
			}
			seenUnix := inst.LastSeen.Unix()
			if seenUnix > p.LastSeenUnix {
				p.LastSeenUnix = seenUnix
			}

			if _, ok := fnSeen[sid][fid]; ok {
				continue
			}
			fnSeen[sid][fid] = struct{}{}
			p.FunctionIds = append(p.FunctionIds, fid)

			// If service version isn't set, try function-version snapshot as fallback.
			if strings.TrimSpace(p.Version) == "" {
				if ver := pickVersion(versionSnapshot[fid]); ver != "" {
					p.Version = ver
				}
			}
		}
	}

	out := make([]*agentv1.AgentProcess, 0, len(byServiceID))
	for _, p := range byServiceID {
		out = append(out, p)
	}
	return out
}

// Sync forces a best-effort Register call to the control server.
func (c *UpstreamClient) Sync(ctx context.Context) error {
	if c == nil {
		return fmt.Errorf("upstream client is nil")
	}
	return c.reg.Sync(ctx)
}

// Heartbeat sends a single heartbeat to the control server.
func (c *UpstreamClient) Heartbeat(ctx context.Context) error {
	if c == nil {
		return fmt.Errorf("upstream client is nil")
	}
	hbClient := c.currentClient()
	if hbClient == nil {
		return fmt.Errorf("upstream client not connected")
	}
	_, err := hbClient.Heartbeat(ctx, &agentv1.HeartbeatRequest{AgentId: c.agentID})
	return err
}

// Stop closes the current upstream connection (core/register holds the
// connection state).
func (c *UpstreamClient) Stop() {
	if c == nil {
		return
	}
	c.reg.Stop()
}

// currentClient returns the current upstream connection snapshot (held by
// core/register; extension sends assert it back to the full business-side
// controlClient face).
func (c *UpstreamClient) currentClient() controlClient {
	if c == nil {
		return nil
	}
	if conn := c.reg.Conn(); conn != nil {
		if cc, ok := conn.(controlClient); ok {
			return cc
		}
	}
	return nil
}

// setClient injects the current connection (tests/advanced assembly; the
// normal path establishes it via core reconnect).
func (c *UpstreamClient) setClient(cl controlClient) {
	if cl == nil {
		c.reg.SetConn(nil)
		return
	}
	c.reg.SetConn(cl)
}

// setOwnerInstance records the cluster instance ID from the latest registration
// response (tests/advanced assembly; the normal path takes it from the
// registration response).
func (c *UpstreamClient) setOwnerInstance(v string) {
	c.reg.SetOwnerInstance(v)
}

// ownerInstance returns the cluster instance ID from the latest registration
// response (carried in heartbeats for three-way reconciliation).
func (c *UpstreamClient) ownerInstance() string {
	return c.reg.OwnerInstance()
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func pickVersion(versions map[string]string) string {
	best := ""
	for _, ver := range versions {
		if ver == "" {
			continue
		}
		if best == "" || ver > best {
			best = ver
		}
	}
	return best
}

// metricsLoop periodically reports metrics to the upstream server.
func (c *UpstreamClient) metricsLoop(ctx context.Context) {
	interval := c.metricsInterval
	if interval <= 0 {
		interval = 30 * time.Second
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// The first report waits for the connection to be ready (reg.Start is
	// async: reporting immediately races with connection establishment;
	// SendMetricEvent fails silently when not connected, and metrics are lost
	// before the connection is up). Wait is bounded; if the connection is not
	// ready, fall back to the ticker loop retrying on the period; exit on ctx
	// cancellation.
	deadline := time.Now().Add(interval)
	for !c.Connected() && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
	c.reportMetrics(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.reportMetrics(ctx)
		}
	}
}

// SendMetricEvent serialises a MetricsReport and pushes it to the server as
// a one-way MetricEvent. Returns an error if the client is nil, not connected,
// or the underlying transport rejects the send.
func (c *UpstreamClient) SendMetricEvent(ctx context.Context, metricsReport *opsv1.MetricsReport) error {
	if c == nil {
		return fmt.Errorf("upstream client is nil")
	}
	return c.reporter.SendMetrics(ctx, metricsReport)
}

// SendAlertEvent serialises an AlertEvent and pushes it to the server on the
// one-way alert lane (review §11 decision 2). Probe window/detail events ride
// this face; normal-state statistics ride the metrics batch lane instead
// (asymmetric uplink §13.1).
func (c *UpstreamClient) SendAlertEvent(ctx context.Context, event *opsv1.AlertEvent) error {
	if c == nil {
		return fmt.Errorf("upstream client is nil")
	}
	return c.reporter.SendAlertEvent(ctx, event)
}

// PullProbePolicy fetches the downlink sampling-policy config (the server
// reads probe.policy from config_versions). An empty version string in the
// response = unpublished, and the caller keeps the current state. The
// connection snapshot is resolved per call, so no reassembly is needed after a
// reconnect.
func (c *UpstreamClient) PullProbePolicy(ctx context.Context) (*opsv1.ProbePolicyConfigResponse, error) {
	if c == nil {
		return nil, fmt.Errorf("upstream client is nil")
	}
	conn := c.currentClient()
	if conn == nil {
		return nil, fmt.Errorf("upstream client not connected")
	}
	req, err := proto.Marshal(&opsv1.ProbePolicyConfigRequest{AgentId: c.agentID})
	if err != nil {
		return nil, fmt.Errorf("marshal ProbePolicyConfigRequest: %w", err)
	}
	respData, err := conn.PullProbePolicy(ctx, req)
	if err != nil {
		return nil, err
	}
	resp := &opsv1.ProbePolicyConfigResponse{}
	if err := proto.Unmarshal(respData, resp); err != nil {
		return nil, fmt.Errorf("unmarshal ProbePolicyConfigResponse: %w", err)
	}
	return resp, nil
}

// PullProbeDBTargets fetches the server-derived db probe targets (R4: derived
// at fetch time from db_sources.owner_agent_id ownership; what is fetched is
// the truth; version = hash of the target-set content, and even the empty set
// has a hash -- the empty-set semantics are "no more owned sources"). The
// connection snapshot is resolved per call, so no reassembly is needed after a
// reconnect.
func (c *UpstreamClient) PullProbeDBTargets(ctx context.Context) (*opsv1.ProbeDBTargetsConfigResponse, error) {
	if c == nil {
		return nil, fmt.Errorf("upstream client is nil")
	}
	conn := c.currentClient()
	if conn == nil {
		return nil, fmt.Errorf("upstream client not connected")
	}
	req, err := proto.Marshal(&opsv1.ProbeDBTargetsConfigRequest{AgentId: c.agentID})
	if err != nil {
		return nil, fmt.Errorf("marshal ProbeDBTargetsConfigRequest: %w", err)
	}
	respData, err := conn.PullProbeDBTargets(ctx, req)
	if err != nil {
		return nil, err
	}
	resp := &opsv1.ProbeDBTargetsConfigResponse{}
	if err := proto.Unmarshal(respData, resp); err != nil {
		return nil, fmt.Errorf("unmarshal ProbeDBTargetsConfigResponse: %w", err)
	}
	return resp, nil
}

// AlertEventSender returns the byte-level send function the probe uplink
// bridge needs. The connection snapshot is resolved per call so a reconnect
// is picked up without re-assembly.
func (c *UpstreamClient) AlertEventSender() func(context.Context, []byte) error {
	return func(ctx context.Context, body []byte) error {
		if c == nil {
			return fmt.Errorf("upstream client is nil")
		}
		conn := c.currentClient()
		if conn == nil {
			return fmt.Errorf("upstream client not connected")
		}
		return conn.SendAlertEvent(ctx, body)
	}
}

// WithProbeSampler attaches a probe-stats sampler folded into every metrics
// report (normal-state aggregate face, review §13.1). Call during assembly,
// before the reporting loop starts.
func (c *UpstreamClient) WithProbeSampler(s ProbeStatsSampler) {
	if c == nil {
		return
	}
	c.metricsMu.Lock()
	defer c.metricsMu.Unlock()

	c.probeSampler = s
	if c.metricsCollector != nil {
		c.metricsCollector.WithProbeSampler(s)
	}
}

// WithLogTailer attaches an application log tailer (OPS-005). Call during
// assembly, before the reporting loop starts. The tailer's Drain output is
// folded into every metrics report's logs field.
func (c *UpstreamClient) WithLogTailer(t *corelogs.Tailer) {
	if c == nil {
		return
	}
	c.metricsMu.Lock()
	defer c.metricsMu.Unlock()
	c.logTailer = t
}

// reportMetrics collects a single snapshot and pushes it upstream. Errors
// are logged but not returned because this runs from the periodic ticker
// loop where a single failed cycle should not stop reporting.
func (c *UpstreamClient) reportMetrics(ctx context.Context) {
	c.metricsOnce.Do(func() {
		if c.metricsCollector == nil {
			c.metricsCollector = NewMetricsCollector(c.agentID)
		}
		c.metricsCollector.WithSampler(c.supervisorSampler)
		c.metricsCollector.WithProbeSampler(c.probeSampler)
	})

	report := c.metricsCollector.Collect(ctx)
	// OPS-005: fold the application log tail into the same reporting batch
	// (empty when there are no new lines; no column is written).
	c.metricsMu.Lock()
	tailer := c.logTailer
	c.metricsMu.Unlock()
	if tailer != nil {
		if entries := tailer.Drain(); len(entries) > 0 {
			report.Logs = entries
		}
	}
	if err := c.SendMetricEvent(ctx, report); err != nil {
		slog.Debug("metrics report failed", "agent_id", c.agentID, "err", err)
	}
}

// WithMetricsReporting enables and configures periodic metrics reporting.
// interval: reporting interval (default 30s if 0)
func (c *UpstreamClient) WithMetricsReporting(interval time.Duration) {
	if c == nil {
		return
	}
	c.metricsMu.Lock()
	defer c.metricsMu.Unlock()

	c.metricsEnabled = true
	c.metricsInterval = interval
	if c.metricsCollector == nil {
		c.metricsCollector = NewMetricsCollector(c.agentID)
	}
	c.metricsCollector.WithSampler(c.supervisorSampler)
	c.metricsCollector.WithProbeSampler(c.probeSampler)
}

// WithSupervisorSampler attaches a supervised-process sampler that is folded
// into every metrics report. Call during assembly, before the reporting loop
// starts.
func (c *UpstreamClient) WithSupervisorSampler(s SupervisorSampler) {
	if c == nil {
		return
	}
	c.metricsMu.Lock()
	defer c.metricsMu.Unlock()

	c.supervisorSampler = s
	if c.metricsCollector != nil {
		c.metricsCollector.WithSampler(s)
	}
}

// ReportMetricsOnce collects the current metrics snapshot and pushes it
// upstream as a single MetricEvent. Use this for manual / on-demand reporting;
// the periodic loop driven by startMetricsLoop calls reportMetrics directly.
func (c *UpstreamClient) ReportMetricsOnce(ctx context.Context) error {
	if c == nil {
		return fmt.Errorf("upstream client is nil")
	}

	c.metricsOnce.Do(func() {
		if c.metricsCollector == nil {
			c.metricsCollector = NewMetricsCollector(c.agentID)
		}
		c.metricsCollector.WithSampler(c.supervisorSampler)
		c.metricsCollector.WithProbeSampler(c.probeSampler)
	})

	report := c.metricsCollector.Collect(ctx)
	return c.SendMetricEvent(ctx, report)
}

// toTitle converts a string to title case (first letter uppercase)
func sanitizeNodeKey(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, " ", "_")
	s = strings.ReplaceAll(s, "/", "_")
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			out = append(out, r)
		}
	}
	return strings.Trim(string(out), "._-")
}

func defaultAgentMenuPath(fid, entity string) string {
	if e := sanitizeNodeKey(entity); e != "" {
		return "/game/entities/" + e
	}
	return "/game/functions/invoke?fid=" + fid
}

// operationToVerbs converts an operation type to permission verbs
func operationToVerbs(operation string) []string {
	switch operation {
	case "create":
		return []string{"create", "write"}
	case "read", "get", "list":
		return []string{"read", "view"}
	case "update", "edit":
		return []string{"update", "edit", "write"}
	case "delete", "remove":
		return []string{"delete", "remove"}
	case "invoke", "execute":
		return []string{"invoke", "execute"}
	case "custom":
		return []string{"invoke"}
	default:
		return []string{"invoke"}
	}
}

// selfFingerprint is the package-level seam for SelfBinaryFingerprint (same
// pattern as runtimeGOOS in sysinfo.go): in production it is always the real
// implementation; tests inject a fixed value to avoid hashing the real test
// binary (path is not fixed, value cannot be asserted).
var selfFingerprint = SelfBinaryFingerprint

func (c *UpstreamClient) composeLabels() map[string]string {
	if c == nil {
		return nil
	}
	base := cloneLabels(c.labels)
	if c.dynamicLabels != nil {
		dynamic := c.dynamicLabels()
		if len(dynamic) > 0 {
			if base == nil {
				base = map[string]string{}
			}
			for k, v := range dynamic {
				key := strings.TrimSpace(k)
				if key == "" {
					continue
				}
				base[key] = strings.TrimSpace(v)
			}
		}
	}
	// Section 10.5 fingerprint persistence anchor: report the running binary
	// fingerprint at every registration (cached once per process lifetime).
	// A fingerprint is a computed fact, not config -- injected after the
	// config/dynamic label merge, so it cannot be overridden or spoofed via
	// the labels config; empty if unreadable (no fabricated value, anchor
	// absent).
	if fp := selfFingerprint(); fp != "" {
		if base == nil {
			base = map[string]string{}
		}
		base[labels.AgentBinarySHA256] = fp
	}
	return base
}

func cloneLabels(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}
