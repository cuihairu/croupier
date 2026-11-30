// Package healthprobe provides three-semantics health probes (k8s probe terminology), shared by the three agents:
//
//	Liveness  alive -- is self/the managed process alive (sidecar-agent game process liveness)
//	Readiness ready -- are dependencies ready (devops probing CI endpoints, capture probing DB connectivity)
//	Heartbeat heartbeat -- periodically marks the most recent alive time (supervisor event context / panel "last report")
//
// One capability, one implementation: business agents only declare "what to probe" (Checker); semantics/failure
// thresholds/failure windows/markers are all reused from this package; window recording lives in probe.go (dual channel:
// local timeline file + WindowListener reporting outlet). The core package has zero external dependencies.
package healthprobe

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"
)

// Semantics is the probe semantics.
type Semantics string

const (
	SemanticsLiveness  Semantics = "liveness"
	SemanticsReadiness Semantics = "readiness"
	// SemanticsHeartbeat is carried by the HeartbeatFile marker file (not Checker polling);
	// used only as the semantics annotation for window recording/reporting.
	SemanticsHeartbeat Semantics = "heartbeat"
)

// Checker performs a single probe: returning nil means the probe passed.
type Checker interface {
	Check(ctx context.Context) error
}

// CheckerFunc adapts a plain function.
type CheckerFunc func(ctx context.Context) error

// Check implements Checker.
func (f CheckerFunc) Check(ctx context.Context) error { return f(ctx) }

// HTTPChecker probes an HTTP endpoint: status codes 2xx/3xx count as passing.
type HTTPChecker struct {
	URL    string
	Client *http.Client
}

// NewHTTPChecker constructs an HTTP probe (timeout<=0 uses the default 5s).
func NewHTTPChecker(rawURL string, timeout time.Duration) *HTTPChecker {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &HTTPChecker{URL: rawURL, Client: &http.Client{Timeout: timeout}}
}

// Check implements Checker.
func (c *HTTPChecker) Check(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL, nil)
	if err != nil {
		return err
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return fmt.Errorf("http status %d", resp.StatusCode)
	}
	return nil
}

// TCPChecker probes TCP port reachability.
type TCPChecker struct {
	Addr        string
	DialTimeout time.Duration
}

// NewTCPChecker constructs a TCP probe (timeout<=0 uses the default 3s).
func NewTCPChecker(addr string, timeout time.Duration) *TCPChecker {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	return &TCPChecker{Addr: addr, DialTimeout: timeout}
}

// Check implements Checker.
func (c *TCPChecker) Check(ctx context.Context) error {
	timeout := c.DialTimeout
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(time.Now().Add(timeout)) {
		timeout = time.Until(deadline)
	}
	conn, err := net.DialTimeout("tcp", c.Addr, timeout)
	if err != nil {
		return err
	}
	return conn.Close()
}
