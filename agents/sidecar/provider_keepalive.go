package sidecar

import (
	"context"
	"log/slog"
	"time"

	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/cuihairu/croupier/pkg/protocol"

	"google.golang.org/protobuf/proto"
)

// ProviderKeepalive is the transport-level keepalive probe for provider sessions:
// when a session is idle longer than interval, the agent sends the provider a
// ProviderHeartbeatRequest (the pong must come back through the SDK event loop).
// A pong timeout means the connection is down or the SDK event loop is stuck ->
// Close and remove from the pool, so call routing (callProvider) no longer picks
// a provider that is alive but not processing.
//
// Design principle: no new state machinery -- the probe frame reuses the existing
// ProviderHeartbeat message family, and removal reuses ProviderSessionStore.Remove;
// the interval is configurable and defaults to 5s.
type ProviderKeepalive struct {
	store    *ProviderSessionStore
	interval time.Duration
	logger   *slog.Logger
}

// NewProviderKeepalive creates the probe. interval <= 0 defaults to 5s (the SDK
// business heartbeat period is 30s; the probe must be noticeably shorter than the
// business heartbeat to catch a stuck loop before pruning).
func NewProviderKeepalive(store *ProviderSessionStore, interval time.Duration, logger *slog.Logger) *ProviderKeepalive {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &ProviderKeepalive{store: store, interval: interval, logger: logger}
}

// Run blocks on the probe loop (stops when ctx exits).
func (k *ProviderKeepalive) Run(ctx context.Context) {
	ticker := time.NewTicker(k.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			k.probeOnce(ctx)
		}
	}
}

// probeOnce sends one probe to every session; a pong timeout (interval) removes it.
// Probes travel over MuxConn with their own reqID and never block business calls
// (multiplexing).
func (k *ProviderKeepalive) probeOnce(ctx context.Context) {
	for _, sess := range k.store.List() {
		conn := sess.Conn()
		if conn == nil || conn.IsClosed() {
			k.store.Remove(sess.SessionID)
			continue
		}
		req, err := proto.Marshal(&sdkv1.ProviderHeartbeatRequest{
			SessionId: sess.SessionID,
			ServiceId: sess.ServiceID,
		})
		if err != nil {
			continue
		}
		probeCtx, cancel := context.WithTimeout(ctx, k.interval)
		_, _, perr := conn.Call(probeCtx, protocol.MsgProviderHeartbeatRequest, req)
		cancel()
		if perr != nil {
			// Pong timeout / dead connection: close + remove. SDK-side reconnect
			// logic will re-handshake back into the pool.
			k.logger.Warn("provider keepalive probe failed, removing session",
				"session_id", sess.SessionID, "service_id", sess.ServiceID, "error", perr)
			_ = sess.Close()
			k.store.Remove(sess.SessionID)
		}
	}
}
