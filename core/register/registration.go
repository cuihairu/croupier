package register

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	corebackoff "github.com/cuihairu/croupier/core/backoff"
)

// New constructs the client (no connection is established; driven by Start).
func New(cfg Config) *Client {
	client := &Client{cfg: cfg}
	client.startMu.Lock()
	client.lifecycleCtx, client.lifecycleCancel = context.WithCancel(context.Background())
	client.startMu.Unlock()
	client.log = cfg.Logger
	if client.log == nil {
		client.log = slog.Default()
	}
	return client
}

// registerOnce builds the payload and registers; on success it records ownerInstance, publishes the
// confirmed connection as the business-visible snapshot (AUD-092: publish only after server ack), surfaces
// server-side registration warnings, and fires OnConnected.
func (c *Client) registerOnce(ctx context.Context) error {
	req, err := c.cfg.Payload(ctx)
	if err != nil {
		return fmt.Errorf("build register payload: %w", err)
	}
	// payload assembly (business hook) may replace or clear the connection; re-read it before registering.
	conn := c.current()
	if conn == nil {
		return errors.New("upstream client not connected")
	}
	resp, err := conn.Register(ctx, req)
	if err != nil {
		return err
	}
	// AUD-093: ack may arrive after Stop returns -- before consuming any side effect of the ack (ownerInstance
	// recording, business-side publish, OnConnected), re-check the stop guard; an ack must not revive a stopped client.
	if c.stopGuard.Load() {
		return ErrClientStopped
	}
	if v := resp.GetInstanceId(); v != "" {
		c.setOwnerInstance(v)
		c.log.Info("upstream owner instance reported", "instance_id", v)
	}
	if ws := resp.GetWarnings(); len(ws) > 0 {
		c.log.Warn("upstream register reported warnings", "agent_id", c.cfg.AgentID, "warnings", ws)
	}
	c.log.Info("synced with upstream server")
	// AUD-092: the business-visible connection is published only after registration confirmation (server ack) --
	// publishing precedes OnConnected, so the callback can already observe the ready state and confirmed connection.
	// AUD-093: publishRegistered re-checks the stop guard inside the mu critical section (covering the window where
	// Stop completes between the earlier check and lock acquisition); no OnConnected is fired when publication is rejected.
	if !c.publishRegistered(conn) {
		return ErrClientStopped
	}
	if c.cfg.OnConnected != nil {
		c.cfg.OnConnected()
	}
	return nil
}

// SyncOnce single registration attempt (no retry): builds payload -> Register -> records ownerInstance
// and fires OnConnected. Used inside Start/reconnect paths; exported for tests and manual sync.
// ARCH-022: like SyncAttempts, a single attempt also applies the requestTimeout bound;
// an earlier caller deadline wins (registerCtx takes the earlier one).
func (c *Client) SyncOnce(ctx context.Context) error {
	syncCtx, cancel := c.registerCtx(ctx)
	defer cancel()
	return c.registerOnce(syncCtx)
}

// SyncAttempts registers with backoff retries (each attempt has its own timeout; attempts<=0 means 1).
func (c *Client) SyncAttempts(ctx context.Context, attempts int) error {
	if attempts <= 0 {
		attempts = 1
	}
	var lastErr error
	b := c.newSyncBackoff()
	for i := 0; i < attempts; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		syncCtx, cancel := c.registerCtx(ctx)
		err := c.registerOnce(syncCtx)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
		if i == attempts-1 {
			break // no trailing wait after the last failed attempt
		}
		if !sleepBackoff(ctx, b.NextBackOff()) {
			return ctx.Err()
		}
	}
	return lastErr
}

// registerCtx sets a timeout bound for one registration call: the earlier of requestTimeout and the caller's
// deadline (context.WithTimeout semantics; the caller's deadline takes precedence).
// Without a registration response it exits on budget, preventing a hung Register from permanently blocking
// reconnect/heartbeat paths (ARCH-022).
func (c *Client) registerCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, c.requestTimeout())
}

// Sync re-registers immediately (3 backoff retries).
func (c *Client) Sync(ctx context.Context) error {
	if c == nil {
		return errors.New("register client is nil")
	}
	return c.SyncAttempts(ctx, 3)
}

// Conn returns the business-visible connection snapshot (used for business-side extra sends: task events/metrics, etc.).
// Published only after registration confirmation (server ack); revoked together on replace/registration failure/disconnect/Stop;
// returns nil when not confirmed (dial succeeded but registration not returned) or revoked.
func (c *Client) Conn() Conn {
	return c.publishedConn()
}

// Connected reports whether the business side is in the confirmed-and-alive ready state. During the reconnect window
// (old connection revoked, new connection not yet acked) it is always false, with no stale ready left over.
func (c *Client) Connected() bool {
	conn := c.publishedConn()
	return conn != nil && conn.Connected()
}

// OwnerInstance is the cluster instance ID from the latest registration response (carried by heartbeat).
func (c *Client) OwnerInstance() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ownerInstance
}

// SetConn injects the current connection (for tests and advanced assembly; the normal path uses Dial, reconnect
// overwrites it). Injection is treated as a confirmed session and also installs the business-visible snapshot
// (no registration handshake to await); passing nil means disconnect (working connection and published snapshot both revoked).
func (c *Client) SetConn(conn Conn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conn = conn
	c.published = conn
}

// SetOwnerInstance directly records the cluster instance ID (for tests; the normal path comes from the registration response).
func (c *Client) SetOwnerInstance(v string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ownerInstance = v
}

// SetHeartbeatInterval adjusts the heartbeat interval at runtime (<=0 is ignored; keeps the current value).
func (c *Client) SetHeartbeatInterval(d time.Duration) {
	if c == nil || d <= 0 {
		return
	}
	c.cfg.HeartbeatInterval = d
}

// SetRequestTimeout adjusts the registration call timeout at runtime (<=0 is ignored; keeps the current value).
func (c *Client) SetRequestTimeout(d time.Duration) {
	if c == nil || d <= 0 {
		return
	}
	c.cfg.RequestTimeout = d
}

// Stop closes the current connection (the reconnect loop exits via ctx cancellation).
func (c *Client) Stop() {
	if c == nil {
		return
	}
	c.startMu.Lock()
	hasLifecycle := c.lifecycleCancel != nil
	c.startMu.Unlock()
	if !hasLifecycle {
		return
	}
	c.stopOnce.Do(func() {
		// AUD-093: set the stop guard before all teardown -- dial returns/registration acks later than Stop
		// are rejected inside the mu critical section for connection install and business-side publish; a stopped client must not be revived.
		c.stopGuard.Store(true)
		c.lifecycleCancel()
		if conn := c.current(); conn != nil {
			_ = conn.Close()
		}
		c.lifecycleWG.Wait()
		c.setConn(nil)
		// AUD-092: clear the business-visible snapshot on stop (after lifecycleWG.Wait, covering the tail
		// of an in-flight registration that just confirmed and published).
		c.clearPublished()
	})
}

func (c *Client) requestTimeout() time.Duration {
	if c.cfg.RequestTimeout > 0 {
		return c.cfg.RequestTimeout
	}
	return 10 * time.Second
}

// current returns the current connection (locked snapshot; field read/written concurrently by reconnect and send paths).
func (c *Client) current() Conn {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn
}

func (c *Client) setConn(conn Conn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conn = conn
}

func (c *Client) setOwnerInstance(v string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ownerInstance = v
}

// publishedConn returns the business-visible connection snapshot (locked read; non-nil only after registration confirmation).
func (c *Client) publishedConn() Conn {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.published
}

// installDialedConn installs the internal working connection returned by a dial; if stopped (AUD-093 stop guard set),
// it rejects and returns false, leaving the connection to be closed by the caller. The check and install are atomic
// inside the mu critical section, covering the revival window where Stop completes between the pre-dial check and install.
func (c *Client) installDialedConn(conn Conn) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopGuard.Load() {
		return false
	}
	c.conn = conn
	return true
}

// publishRegistered publishes the registration-confirmed connection as the business-visible snapshot; if stopped
// (AUD-093 stop guard set), it refuses and returns false -- the check is atomic with the install inside the mu
// critical section, so an ack later than Stop cannot revive the business-visible state.
func (c *Client) publishRegistered(conn Conn) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopGuard.Load() {
		return false
	}
	c.published = conn
	return true
}

// clearPublishedIf revokes the business-visible snapshot -- only if it still points at target (generation guard:
// an old generation's failure/close must not revoke a new generation's confirmed publish).
func (c *Client) clearPublishedIf(target Conn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.published == target {
		c.published = nil
	}
}

// clearPublished unconditionally revokes the business-visible snapshot (used in Stop teardown).
func (c *Client) clearPublished() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.published = nil
}

// sleepBackoff waits for the backoff duration or ctx cancellation (forwards to core/backoff.Sleep).
func sleepBackoff(ctx context.Context, d time.Duration) bool {
	return corebackoff.Sleep(ctx, d)
}
