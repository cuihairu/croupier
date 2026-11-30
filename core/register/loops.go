package register

import (
	"context"
	"errors"
	"sync"
	"time"

	corebackoff "github.com/cuihairu/croupier/core/backoff"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
)

// Start attempts the initial connect+register; on failure it moves to a background
// reconnect loop, then starts the heartbeat self-heal loop until ctx is cancelled.
func (c *Client) Start(ctx context.Context) {
	if c == nil || c.isStopped() {
		return
	}
	c.lifecycleWG.Add(1)
	go func() {
		defer c.lifecycleWG.Done()
		startCtx, cancel := context.WithCancel(ctx)
		stopOnLifecycleStop := context.AfterFunc(c.lifecycleContext(), cancel)
		defer stopOnLifecycleStop()
		defer cancel()

		loopWG := sync.WaitGroup{}
		if err := c.DialAndRegister(startCtx); err != nil {
			// AUD-093: when Stop has finished (or the first dial was rejected due to shutdown),
			// do not restart reconnect/heartbeat loops -- a stopped client must not revive.
			if c.isStopped() || errors.Is(err, ErrClientStopped) {
				return
			}
			c.log.Warn("failed to connect to upstream server, will keep retrying in background...", "error", err)
			loopWG.Add(1)
			go func() {
				defer loopWG.Done()
				c.RunReconnectLoop(startCtx)
			}()
		} else {
			c.log.Info("upstream connected and registered successfully")
		}
		// AUD-093: even a connection registered successfully during shutdown teardown does
		// not start a heartbeat loop (Stop already closed it and withdrew publication, so there is nothing for heartbeats to serve).
		if c.isStopped() {
			return
		}
		loopWG.Add(1)
		go func() {
			defer loopWG.Done()
			c.RunHeartbeatLoop(startCtx)
		}()
		loopWG.Wait()
	}()
}

// DialAndRegister establishes a connection and registers immediately; on failure it closes the half-open connection and cleans up (shared by reconnect/heartbeat self-heal).
func (c *Client) DialAndRegister(ctx context.Context) error {
	if c == nil {
		return errors.New("register client is nil")
	}
	if c.isStopped() {
		return ErrClientStopped
	}
	if !c.dialInflight.CompareAndSwap(false, true) {
		return ErrDialInProgress
	}
	defer c.dialInflight.Store(false)

	if old := c.current(); old != nil {
		_ = old.Close()
		c.setConn(nil)
		// AUD-092: closing the old connection synchronously withdraws the business-visible
		// snapshot -- during the swap window business-side sees not-ready, not stale ready.
		c.clearPublishedIf(old)
	}
	conn, err := c.cfg.Dial(ctx)
	if err != nil {
		c.setConn(nil)
		return err
	}
	// AUD-093: a dial may finish after Stop returns (the dialer is unaware of cancellation,
	// or the direct dial is not governed by the lifecycle ctx). Recheck under the same
	// shutdown gate before installing, with check+install atomic under mu -- covers the window
	// where Stop completes after the pre-dial check but before installation: if stopped, close the connection and refuse installation, so a stopped client cannot revive.
	if !c.installDialedConn(conn) {
		_ = conn.Close()
		return ErrClientStopped
	}
	// AUD-092: only the internal working connection is installed here (for
	// reconnect/heartbeat loops); the business-visible snapshot is not published --
	// registerOnce publishes business-side connection and readiness after registration.
	// ARCH-022: the register call also needs a requestTimeout bound (as in SyncAttempts), so
	// a missing response cannot block reconnect/heartbeat forever; an earlier caller deadline wins (registerCtx takes the earlier). Dial keeps the caller's budget.
	regCtx, cancel := c.registerCtx(ctx)
	err = c.registerOnce(regCtx)
	cancel()
	if err != nil {
		_ = conn.Close()
		c.setConn(nil)
		// AUD-092: an unconfirmed registration must not leave this connection in the
		// business-visible snapshot (the normal path does not publish on registerOnce failure; this is defensive withdrawal under the generation guard).
		c.clearPublishedIf(conn)
		return errors.Join(errors.New("register after connect"), err)
	}
	return nil
}

func (c *Client) lifecycleContext() context.Context {
	c.startMu.Lock()
	defer c.startMu.Unlock()
	if c.lifecycleCtx == nil {
		c.lifecycleCtx, c.lifecycleCancel = context.WithCancel(context.Background())
	}
	return c.lifecycleCtx
}

func (c *Client) isStopped() bool {
	c.startMu.Lock()
	defer c.startMu.Unlock()
	return c.lifecycleCancel == nil || c.lifecycleCtx.Err() != nil
}

// RunReconnectLoop keeps retrying connect+register with backoff, exiting on success or ctx
// cancellation; it drives NextBackOff manually and never gives up from cumulative duration
// (only ctx cancellation or success triggers exit). Start drives it in a background goroutine after the first dial fails; exported for tests/custom assembly reuse.
func (c *Client) RunReconnectLoop(ctx context.Context) {
	b := c.newDialBackoff()
	var attempt int
	for {
		if ctx.Err() != nil {
			c.log.Info("upstream reconnect cancelled, exiting retry loop")
			return
		}
		attempt++
		c.log.Info("waiting for upstream server to be ready...", "attempt", attempt)
		if err := c.DialAndRegister(ctx); err != nil {
			c.log.Debug("upstream dial attempt failed", "attempt", attempt, "error", err)
			if !corebackoff.Sleep(ctx, b.NextBackOff()) {
				c.log.Info("upstream reconnect cancelled, exiting retry loop")
				return
			}
			continue
		}
		c.log.Info("upstream reconnected and registered successfully", "attempt", attempt)
		return
	}
}

// heartbeatLoop self-heal: reconnect proactively on disconnect (not skip the heartbeat --
// otherwise there is no recovery path); reconnect after reaching the failure threshold;
// re-register immediately on recovery to keep the session fresh.
// RunHeartbeatLoop is the heartbeat self-heal loop: reconnect proactively on disconnect
// (rather than skipping heartbeats -- otherwise no recovery path); reconnect when failures reach the threshold; re-register immediately on recovery. Start drives the exported background loop; exported for tests/custom assembly reuse.
func (c *Client) RunHeartbeatLoop(ctx context.Context) {
	interval := c.cfg.HeartbeatInterval
	if interval <= 0 {
		interval = 3 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	consecutiveFailures := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			conn := c.current()
			if conn == nil || !conn.Connected() {
				c.log.Warn("upstream disconnected, attempting re-connect and register...")
				if err := c.DialAndRegister(ctx); err != nil {
					c.log.Error("re-connect dial failed", "error", err)
				}
				continue
			}
			hbCtx, cancel := context.WithTimeout(ctx, c.heartbeatTimeout())
			_, err := conn.Heartbeat(hbCtx, &agentv1.HeartbeatRequest{
				AgentId:         c.cfg.AgentID,
				OwnerInstanceId: c.OwnerInstance(),
			})
			cancel()
			if err != nil {
				consecutiveFailures++
				c.log.Error("heartbeat failed", "error", err, "consecutive_failures", consecutiveFailures)
				if consecutiveFailures >= c.maxHeartbeatFailures() {
					c.log.Warn("heartbeat failed, attempting re-connect and register...", "failures", consecutiveFailures)
					if err := c.DialAndRegister(ctx); err != nil {
						c.log.Error("re-connect dial failed", "error", err)
						continue // connection failed; keep trying heartbeats
					}
					consecutiveFailures = 0
				}
			} else if consecutiveFailures > 0 {
				c.log.Info("heartbeat recovered, re-registering to ensure session is active...", "previous_failures", consecutiveFailures)
				if err := c.SyncAttempts(ctx, 1); err != nil {
					c.log.Warn("re-register after recovery failed", "error", err)
				} else {
					c.log.Info("re-registered successfully after recovery")
				}
				consecutiveFailures = 0
			}
		}
	}
}

func (c *Client) newDialBackoff() corebackoff.BackOff {
	if c.cfg.NewDialBackoff != nil {
		return c.cfg.NewDialBackoff()
	}
	return corebackoff.Exponential(5*time.Second, 60*time.Second, 1.5)
}

func (c *Client) newSyncBackoff() corebackoff.BackOff {
	if c.cfg.NewSyncBackoff != nil {
		return c.cfg.NewSyncBackoff()
	}
	return corebackoff.Exponential(200*time.Millisecond, 2*time.Second, 0)
}

func (c *Client) heartbeatTimeout() time.Duration {
	if c.cfg.HeartbeatTimeout > 0 {
		return c.cfg.HeartbeatTimeout
	}
	return 3 * time.Second
}

func (c *Client) maxHeartbeatFailures() int {
	if c.cfg.MaxHeartbeatFailures > 0 {
		return c.cfg.MaxHeartbeatFailures
	}
	return 2
}
