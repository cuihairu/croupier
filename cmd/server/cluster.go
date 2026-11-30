package main

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/cuihairu/croupier/core/transport/tcp"
	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/cluster"
	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/platform/lbstats"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
	internaltcp "github.com/cuihairu/croupier/internal/transport/tcp"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
)

// startCluster starts the multi-instance HA components: membership registration, the interconnect port, and the discovery/heartbeat loop.
// Returning (nil, nil) means it is not enabled (single-instance is the default).
//
// Interconnect message handling reuses the ControlService TCP base; owner-side local execution (ForwardedInvoke → Agent session) and caller-side forwarding are both wired (SetRemoteForwarder in cmd/server/root.go plus localInvoker in this file).
// reconcileTickerInterval is the fallback period for ownership reconciliation. The package variable is a test injection point (timing branches must not align phases; drive the loop body through the injection point); in production it means 30s.
var reconcileTickerInterval = 30 * time.Second

// clusterInvokerOverride is the fault-drill injection point for owner-side local execution:
// when non-nil, startCluster uses it in place of the dispatcher-wired localInvoker (a counting test double).
var clusterInvokerOverride cluster.LocalInvoker

func startCluster(ctx context.Context, c *config.Config, svcCtx *svc.ServiceContext) (*cluster.Lifecycle, *internaltcp.Server) {
	cfg := c.Cluster
	if !cfg.Enabled {
		return nil, nil
	}
	if svcCtx == nil {
		slog.Warn("cluster: enabled but service context unavailable, running standalone")
		return nil, nil
	}
	// Coordination-plane store selection: db (default, shared relational database) | redis. Redis mode does not depend on a shared DB
	// (membership and owner tables all use Redis lease keys); the DB then only serves as the business database.
	useRedis := strings.EqualFold(strings.TrimSpace(cfg.Store), "redis")

	lcCfg, err := cluster.NormalizeConfig(struct {
		Enabled           bool
		InstanceID        string
		AdvertiseAddr     string
		HeartbeatInterval string
		LeaseTTL          string
		PeerPollInterval  string
	}{
		Enabled:           cfg.Enabled,
		InstanceID:        cfg.InstanceID,
		AdvertiseAddr:     cfg.AdvertiseAddr,
		HeartbeatInterval: cfg.HeartbeatInterval,
		LeaseTTL:          cfg.LeaseTTL,
		PeerPollInterval:  cfg.PeerPollInterval,
	})
	// NormalizeConfig only fills defaults and always returns a nil error; this branch is dead-code defense
	// (coverage-exemptions.md cmd-5). Add a standalone case if real validation is introduced.
	if err != nil {
		slog.Error("cluster: config invalid, running standalone", "error", err)
		return nil, nil
	}

	// ARCH-004 readiness surface: created when cluster.enabled (even if startup degrades to standalone),
	// for /readyz decisions and /healthz cluster-component observability. Nil only when svcCtx is unavailable.
	readiness := cluster.NewReadiness(lcCfg.HeartbeatInterval, lcCfg.LeaseTTL)
	svcCtx.ClusterReadiness = readiness
	// degrade records an unavailable coordination store/registration at startup and returns a single instance
	// (whether degradation is allowed is decided by the monitoring service via config.Cluster.AllowStandaloneDegrade;
	// this function always continues starting the process, and /readyz removes traffic from instances that require a cluster but are unavailable).
	degrade := func(reason string) (*cluster.Lifecycle, *internaltcp.Server) {
		readiness.SetJoined(false)
		readiness.RecordDegrade(reason)
		slog.Warn("cluster: "+reason+", running standalone", "error", "degraded")
		return nil, nil
	}

	if !useRedis && svcCtx.DB == nil {
		return degrade("db unavailable")
	}
	if lcCfg.AdvertiseAddr == "" {
		return degrade("advertiseAddr required")
	}

	ownerTTL := time.Duration(0)
	if cfg.OwnerTTL != "" {
		if d, perr := time.ParseDuration(cfg.OwnerTTL); perr == nil {
			ownerTTL = d
		}
	}

	var member cluster.Membership
	var resolver cluster.OwnerStore
	if useRedis {
		rdb, err := openClusterRedis(cfg, c)
		if err != nil {
			return degrade("redis store unavailable: " + err.Error())
		}
		// The client lives as long as the cluster (member/resolver hold it long-term); do not defer Close —
		// that would shut down the coordination plane the moment this function returns (member lease renewal
		// and owner resolution would all get "client is closed").
		go func() {
			<-ctx.Done()
			_ = rdb.Close()
		}()
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		pingErr := rdb.Ping(pingCtx).Err()
		cancel()
		err = pingErr
		if err != nil {
			return degrade("redis ping failed: " + err.Error())
		}
		member = cluster.NewRedisMembership(rdb, lcCfg.LeaseTTL)
		resolver = cluster.NewRedisOwnerResolver(rdb, ownerTTL)
	} else {
		dbm := cluster.NewDBMembership(svcCtx.DB, lcCfg.LeaseTTL)
		if err := dbm.EnsureTable(ctx); err != nil {
			return degrade("ensure membership table failed: " + err.Error())
		}
		member = dbm
		dbr := cluster.NewDBOwnerResolver(svcCtx.DB, ownerTTL)
		// Shares the same DB connection as the membership table; the owner-table DDL failure wing is constructed
		// via "pre-create membership table on a writable connection + reopen with mode=ro" (cluster_ddl_wings_test.go).
		if err := dbr.EnsureTable(ctx); err != nil {
			return degrade("ensure owner table failed: " + err.Error())
		}
		resolver = dbr
	}

	// Interconnect authentication (ARCH-003): a dedicated certificate surface. When cert/key/ca are all present, mTLS is enabled —
	// the server verifies the peer certificate must have the server role (dual EKU), rejecting Agent certificates;
	// with InsecureSkipTLS or any missing certificate, intranet plaintext is retained (backward compatible) and the degradation
	// is recorded on the readiness surface. The dialer and server must share the same semantics and the same Config.
	icAddr := cfg.InterconnectAddr
	if icAddr == "" {
		icAddr = cfg.AdvertiseAddr
	}
	// Shares the same predicate as ValidateInterconnectTLS: fail-closed validation and the runtime choice must come from one source,
	// avoiding drift between the two conditions that would yield "rejected by validation / plaintext at runtime".
	useInterconnectTLS := cfg.InterconnectTLSComplete()
	icCfg := &tcp.Config{
		Address:     icAddr,
		RecvTimeout: 90 * time.Second,
		SendTimeout: 30 * time.Second,
		Insecure:    !useInterconnectTLS,
	}
	if useInterconnectTLS {
		icCfg.CertFile = cfg.InterconnectTLS.CertFile
		icCfg.KeyFile = cfg.InterconnectTLS.KeyFile
		icCfg.CAFile = cfg.InterconnectTLS.CAFile
		icCfg.ServerName = cfg.InterconnectTLS.ServerName
		icCfg.InsecureSkipVerify = cfg.InterconnectTLS.InsecureSkipVerify
		icCfg.VerifyConnection = cluster.VerifyInterconnectPeer
	}
	if cfg.Enabled && !useInterconnectTLS {
		readiness.RecordDegrade("interconnect plaintext (no cert surface)")
	}

	lcCfg.Readiness = readiness
	lifecycle := cluster.Start(ctx, lcCfg, member, resolver, cluster.NewTCPDialer(icCfg))
	if lifecycle == nil {
		// Membership registration failure is already recorded by cluster.Start on readiness (SetJoined(false) + RecordDegrade);
		// when not degraded, /readyz returns 503 for "cluster required but unavailable".
		return nil, nil
	}

	// Ownership reconciliation fallback: for agents owned by this instance, as long as the local registry session is alive
	// (fresh LastSeen), periodically renew the ownership row — this prevents an occasional missed Touch in the heartbeat path
	// from freezing an active agent as expired (/ops/nodes aggregation decides liveness by TTL). Expired local sessions (zombies)
	// are not renewed; their rows decay naturally by TTL. The injection-point variable is read once in the synchronous part
	// of startCluster and the goroutine uses only a local copy: test injection/restoration of reconcileTickerInterval does not
	// race the background goroutine.
	reconcileInterval := reconcileTickerInterval
	go func() {
		ticker := time.NewTicker(reconcileInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if svcCtx.RegistryStore == nil {
					continue
				}
				now := time.Now()
				ids := make([]string, 0, 4)
				svcCtx.RegistryStore.Mu().RLock()
				for id, sess := range svcCtx.RegistryStore.AgentsUnsafe() {
					if sess != nil && now.Sub(sess.LastSeen) < time.Minute {
						ids = append(ids, id)
					}
				}
				svcCtx.RegistryStore.Mu().RUnlock()
				for _, id := range ids {
					if err := resolver.Touch(ctx, id); err != nil {
						slog.Warn("cluster: ownership touch failed", "agent_id", id, "error", err)
					}
				}

				// Remote agent snapshot refresh: for agents active in the owner table but connected to another instance, the local
				// registry snapshot's ExpireAt/function table is frozen (heartbeats only update the owning instance's memory) and after
				// expiry the in-memory cleaner deletes it — the candidate set for cross-instance function calls is lost from this
				// instance's view ("no live agent"). Read back from the shared DB to refresh (the owning instance's throttled
				// persistence keeps DB rows fresh).
				refreshRemoteSnapshots(ctx, svcCtx, resolver, lcCfg.InstanceID)
			}
		}
	}()

	svcCtx.Cluster = &svc.ClusterRuntime{
		InstanceID: lcCfg.InstanceID,
		Epoch:      lifecycle.Epoch(),
		Mesh:       lifecycle.Mesh(),
		Resolver:   resolver,
		// LB stats proxy (nil when Prometheus is not configured; /ops/lb is hidden)
		LBStats: lbstats.NewLBStatsService(cfg.LbPrometheusUrl),
	}

	// Ownership hooks: agent registration/heartbeat/disconnect → shared owner table
	// (must be injected after the control/tcp listener is wired; see wiringClusterHooks).
	ownerHooks := cluster.NewOwnerHooks(resolver, lcCfg.InstanceID, lifecycle.Epoch())
	svcCtx.Cluster.OwnerHooks = ownerHooks
	svcCtx.Cluster.Membership = member
	svcCtx.Cluster.OwnerStats = func(ctx context.Context) map[string]int64 {
		counts, err := resolver.CountAgentsByOwner(ctx)
		if err != nil {
			return map[string]int64{}
		}
		return counts
	}
	svcCtx.Cluster.ListAgentOwners = func(ctx context.Context) ([]cluster.AgentOwnerRecord, error) {
		return resolver.ListAliveOwners(ctx)
	}

	var invoker cluster.LocalInvoker
	if clusterInvokerOverride != nil {
		invoker = clusterInvokerOverride
	} else if svcCtx.Dispatcher != nil {
		invoker = localInvoker{dispatcher: svcCtx.Dispatcher, audit: svcCtx.AuditService}
	}
	handler := newInterconnectHandler(lifecycle, invoker)
	srv, err := internaltcp.NewServer(icCfg, handler)
	if err != nil {
		slog.Error("cluster: interconnect listen failed (mesh dial-out still active)", "addr", icAddr, "error", err)
		// Interconnect listen unavailable: membership registered but instances cannot reach each other —
		// under "cluster required" semantics /readyz returns 503 (whether or not standalone degradation is allowed,
		// a half-joined state cannot serve).
		readiness.SetInterconnect(false, err)
		return lifecycle, nil
	}
	readiness.SetInterconnect(true, nil)
	go func() {
		if err := srv.Serve(ctx); err != nil {
			slog.Warn("cluster: interconnect server stopped", "error", err)
		}
	}()
	slog.Info("cluster: interconnect listening", "addr", icAddr)
	return lifecycle, srv
}

// interconnectHandler routes interconnect messages to the cluster handlers.
type interconnectHandler struct {
	lifecycle *cluster.Lifecycle
	forward   func(ctx context.Context, body []byte) []byte
	hello     func(ctx context.Context, body []byte) []byte
}

func newInterconnectHandler(lc *cluster.Lifecycle, invoker cluster.LocalInvoker) *interconnectHandler {
	h := &interconnectHandler{lifecycle: lc}
	h.forward = cluster.ServeForwardHandler(lc.Epoch(), func(ctx context.Context, req *cluster.ForwardedInvoke) (*cluster.ForwardedResult, error) {
		if invoker == nil {
			return nil, fmt.Errorf("local invoker unavailable")
		}
		return invoker.InvokeLocal(ctx, req)
	})
	h.hello = cluster.ServeHelloHandler(lc.Mesh().SelfInfo(), lc.Epoch())
	return h
}

// Handle implements transportcore.Handler.
func (h *interconnectHandler) Handle(ctx context.Context, msgID uint32, reqID uint32, body []byte) ([]byte, error) {
	switch msgID {
	case protocol.MsgServerHelloRequest:
		return h.hello(ctx, body), nil
	case protocol.MsgForwardInvokeReq:
		return h.forward(ctx, body), nil
	default:
		return nil, fmt.Errorf("cluster: unexpected msg 0x%06x", msgID)
	}
}

// wireClusterHooks injects ownership hooks into the control service and TCP listener.
// controlResources is called after startControlServer (cluster.Start has already run).
func wireClusterHooks(svcCtx *svc.ServiceContext, resources *controlRuntime) {
	if svcCtx == nil || svcCtx.Cluster == nil || svcCtx.Cluster.OwnerHooks == nil {
		return
	}
	if resources != nil && resources.controlService != nil {
		resources.controlService.SetClusterHooks(svcCtx.Cluster.OwnerHooks)
	}
	if resources != nil && resources.tcpListener != nil {
		resources.tcpListener.SetClusterHooks(svcCtx.Cluster.OwnerHooks)
	}
}

// localInvoker adapts the dispatcher into a cluster-local executor: forward a request → local agent connection.
// It dispatches three call types by ForwardedInvoke.Kind (invoke/start_task/cancel_task).
type localInvoker struct {
	dispatcher interface {
		InvokeRequestOnAgent(ctx context.Context, agentID string, req *sdkv1.InvokeRequest) ([]byte, error)
		StartTaskOnAgent(ctx context.Context, agentID string, req *sdkv1.InvokeRequest) ([]byte, error)
		CancelTaskOnAgent(ctx context.Context, agentID, taskID string) ([]byte, error)
	}
	// A nil audit (AuditService not initialized, e.g. DB unavailable) skips owner-side auditing —
	// forwarded execution is unaffected.
	audit *audit.AuditService
}

func (li localInvoker) InvokeLocal(ctx context.Context, req *cluster.ForwardedInvoke) (*cluster.ForwardedResult, error) {
	if li.dispatcher == nil {
		return nil, fmt.Errorf("dispatcher unavailable")
	}
	res, err := li.dispatch(ctx, req)
	li.auditForward(ctx, req, res, err)
	return res, err
}

func (li localInvoker) dispatch(ctx context.Context, req *cluster.ForwardedInvoke) (*cluster.ForwardedResult, error) {
	switch req.Kind {
	case cluster.ForwardKindCancel:
		// Cancellation: TaskID travels in the frame; route cleanup is the caller's job (task routing lives in the caller
		// instance's memory), the owner only delivers to the local agent connection.
		if strings.TrimSpace(req.TaskID) == "" {
			return &cluster.ForwardedResult{OK: false, Error: "cancel_task forward missing taskId"}, nil
		}
		if _, err := li.dispatcher.CancelTaskOnAgent(ctx, req.AgentID, req.TaskID); err != nil {
			return &cluster.ForwardedResult{OK: false, Error: err.Error()}, nil
		}
		return &cluster.ForwardedResult{OK: true}, nil
	case cluster.ForwardKindStartTask:
		// Async tasks: both the task_runs row and the server-side task ID are the caller's responsibility
		// (the ID arrives in the frame as metadata.taskId); the owner only delivers locally.
		respBytes, err := li.dispatcher.StartTaskOnAgent(ctx, req.AgentID, forwardInvokeRequest(req))
		if err != nil {
			return &cluster.ForwardedResult{OK: false, Error: err.Error()}, nil
		}
		return &cluster.ForwardedResult{OK: true, Payload: respBytes}, nil
	default:
		// An empty Kind means invoke (the first user of the forwarding chain, for old caller compatibility).
		respBytes, err := li.dispatcher.InvokeRequestOnAgent(ctx, req.AgentID, forwardInvokeRequest(req))
		if err != nil {
			return &cluster.ForwardedResult{OK: false, Error: err.Error()}, nil
		}
		return &cluster.ForwardedResult{OK: true, Payload: respBytes}, nil
	}
}

// auditForward writes the owner-side audit for forwarded execution (one semantic entry for success and one for failure;
// this method is called once per delivery).
//
// Trust boundary: the interconnect mesh is intranet plaintext TCP and hello only checks the role string; Caller identity
// is injected by the caller instance, and the owner **does not re-check** policy/approval — the caller has already completed
// the full authorization chain (policy + approval), and a re-check would block approval continuation. This design assumes
// the interconnect port is reachable only from the cluster intranet; do not expose it to the public internet before mTLS
// is enabled (docs/architecture/server-ha-multi-instance.md §5.3).
func (li localInvoker) auditForward(ctx context.Context, req *cluster.ForwardedInvoke, res *cluster.ForwardedResult, err error) {
	if li.audit == nil {
		return
	}
	// The ForwardKindInvoke constant itself is an empty string (wire compatibility with old callers), so an explicit literal
	// is recorded in the audit details for searchability.
	kind := req.Kind
	if kind == "" {
		kind = "invoke"
	}
	// The actor uses the same key as caller-side auditing (internal/api/function): username as the id,
	// falling back to system for background dispatch (scheduler, no identity).
	actor := req.Caller.Username
	if actor == "" {
		actor = "system"
	}
	outcome, errMsg := "success", ""
	if err != nil {
		outcome, errMsg = "failure", err.Error()
	} else if res != nil && !res.OK {
		outcome, errMsg = "failure", res.Error
	}
	details := map[string]interface{}{
		"agent_id":  req.AgentID,
		"kind":      kind,
		"forwarded": true,
		"gameId":    req.Caller.GameID,
		"env":       req.Caller.Env,
		"traceId":   req.Caller.TraceID,
	}
	if req.Caller.AdminID != 0 {
		details["admin_id"] = req.Caller.AdminID
	}
	if req.TaskID != "" {
		details["task_id"] = req.TaskID
	}
	// Audit failure does not affect the main forwarding path (same policy as caller-side auditing), but it must leave a trace:
	// silently swallowing a DB write failure such as exhausted retries on a two-instance chain sequence collision leaves
	// troubleshooting dependent on postgres logs (this was the production path on 2026-09-11).
	if _, err := li.audit.Log(ctx, audit.EventFunctionInvoke,
		audit.WithActorID(actor, "user", actor),
		audit.WithResourceID("function", req.FunctionID),
		audit.WithDetails(details),
		audit.WithOutcome(outcome, errMsg),
	); err != nil {
		slog.Default().Warn("cluster: owner-side forward audit failed",
			"function", req.FunctionID, "agent", req.AgentID, "kind", kind, "error", err)
	}
}

// forwardInvokeRequest rebuilds an InvokeRequest from a forwarded frame (shared by invoke/start_task): the forwarding
// marker is not passed through to the Agent; caller information goes into metadata for auditing and scope routing.
func forwardInvokeRequest(req *cluster.ForwardedInvoke) *sdkv1.InvokeRequest {
	invokeReq := &sdkv1.InvokeRequest{
		FunctionId:     req.FunctionID,
		Payload:        req.Payload,
		Metadata:       req.Metadata,
		IdempotencyKey: req.IdempotencyKey,
	}
	if invokeReq.Metadata == nil {
		invokeReq.Metadata = map[string]string{}
	}
	invokeReq.Metadata["forwarded_by"] = req.Caller.Username
	if req.Caller.GameID != "" {
		invokeReq.Metadata["gameId"] = req.Caller.GameID
	}
	if req.Caller.Env != "" {
		invokeReq.Metadata["env"] = req.Caller.Env
	}
	return invokeReq
}

// refreshRemoteSnapshots refreshes the local registry from DB sessions of agents that are active in the owner table but
// connected to another instance (function table + ExpireAt), maintaining the cross-instance call candidate set; it also
// reconciles in reverse — local entries with no owner row (a back-filled snapshot copy after a peer disconnect, or residue
// from this instance's disconnect) are cleaned up after a grace window instead of remaining zombies until ExpireAt (24h).
func refreshRemoteSnapshots(ctx context.Context, svcCtx *svc.ServiceContext, resolver cluster.OwnerStore, selfID string) {
	owners, err := resolver.ListAliveOwners(ctx)
	if err != nil {
		// Owner table unreachable: neither back-fill nor reconcile (liveness cannot be determined).
		return
	}
	pruneOrphanSnapshots(svcCtx, owners)
	if len(owners) == 0 {
		return
	}
	remoteIDs := make([]string, 0, len(owners))
	for _, rec := range owners {
		if rec.InstanceID != selfID {
			remoteIDs = append(remoteIDs, rec.AgentID)
		}
	}
	if len(remoteIDs) == 0 || svcCtx.DB == nil || svcCtx.RegistryStore == nil {
		return
	}
	sessions, err := reg.NewAgentSessionModel(svcCtx.DB).LoadActiveSessions(ctx)
	if err != nil {
		return
	}
	store := svcCtx.RegistryStore
	store.Mu().RLock()
	local := store.AgentsUnsafe()
	store.Mu().RUnlock()
	for i := range sessions {
		sess := sessions[i]
		if sess == nil {
			continue
		}
		need := false
		for _, id := range remoteIDs {
			if id == sess.AgentID {
				need = true
				break
			}
		}
		if !need {
			continue
		}
		cur, ok := local[sess.AgentID]
		// Refresh if there is no local snapshot (cleaned up), or the snapshot is near expiry / its function or Provider table lags.
		// The instance holding the connection always uses the live local session, so the Upsert here never overwrites an active
		// local view (the need set excludes agents owned by this instance). Functions and Providers are "monotonically increasing":
		// shrinkage (provider disconnect) is not back-filled here; it is left to the ExpireAt-near expiry fallback, avoiding
		// flapping within the DB write-throttling window.
		if !ok || cur == nil || len(sess.Functions) > len(cur.Functions) || len(sess.Providers) > len(cur.Providers) || time.Until(cur.ExpireAt) < 10*time.Minute {
			if err := store.UpsertAgent(sess); err == nil && (!ok || cur == nil) {
				slog.Info("cluster: refreshed remote agent snapshot", "agent_id", sess.AgentID, "owner", ownerInstance(owners, sess.AgentID))
			}
		}
	}
}

// orphanSnapshotGrace is the reconciliation cleanup grace window: larger than the ownership lease TTL (3min), preventing
// accidental deletion when a failed Touch / DB blip momentarily removes the owner row while the connection is alive — a
// live connection's heartbeat refreshes in-memory LastSeen directly, so it is always fresh; truly no owner row plus a stale
// LastSeen means the agent is dead from every instance's view, making cleanup safe.
const orphanSnapshotGrace = 5 * time.Minute

// pruneOrphanSnapshots cleans local registry entries that have no owner row and a LastSeen older than the grace window.
// Selection happens under the read lock; deletion goes through RemoveAgentIfStale one by one (which rechecks LastSeen
// under the write lock), so a new registration between selection and deletion is not accidentally removed.
func pruneOrphanSnapshots(svcCtx *svc.ServiceContext, owners []cluster.AgentOwnerRecord) {
	store := svcCtx.RegistryStore
	if store == nil {
		return
	}
	alive := make(map[string]bool, len(owners))
	for _, rec := range owners {
		alive[rec.AgentID] = true
	}
	staleBefore := time.Now().Add(-orphanSnapshotGrace)
	store.Mu().RLock()
	local := store.AgentsUnsafe()
	stale := make([]string, 0, len(local))
	for agentID, sess := range local {
		if sess == nil || alive[agentID] || !sess.LastSeen.Before(staleBefore) {
			continue
		}
		stale = append(stale, agentID)
	}
	store.Mu().RUnlock()
	for _, agentID := range stale {
		if store.RemoveAgentIfStale(agentID, staleBefore) {
			slog.Info("cluster: pruned orphan agent snapshot", "agent_id", agentID)
		}
	}
}

func ownerInstance(owners []cluster.AgentOwnerRecord, agentID string) string {
	for _, rec := range owners {
		if rec.AgentID == agentID {
			return rec.InstanceID
		}
	}
	return ""
}

// openClusterRedis resolves the coordination-plane Redis connection: cluster.redisAddr takes precedence; if empty,
// fall back to the redis config in the cache section (reuse the same instance rather than adding another store).
func openClusterRedis(cfg config.ClusterConfig, c *config.Config) (*redis.Client, error) {
	addr := strings.TrimSpace(cfg.RedisAddr)
	password := cfg.RedisPassword
	db := cfg.RedisDB
	if addr == "" && c != nil && strings.EqualFold(strings.TrimSpace(c.Cache.Type), "redis") {
		addr = strings.TrimSpace(c.Cache.Addr)
		if password == "" {
			password = c.Cache.Password
		}
		if db == 0 {
			db = c.Cache.DB
		}
	}
	if addr == "" {
		return nil, fmt.Errorf("cluster.store=redis 但未配置 redisAddr，且 cache 段非 redis，无可用连接")
	}
	return redis.NewClient(&redis.Options{
		Addr:         addr,
		Password:     password,
		DB:           db,
		DialTimeout:  3 * time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
	}), nil
}
