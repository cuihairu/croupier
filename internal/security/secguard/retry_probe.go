// Outbound call policy and third-party service probes (OPEN-ISSUES #57).
//
// DoWithRetry: retries network errors and 5xx with exponential backoff (at-least-once semantics;
// POST retries may cause duplicate processing on the peer; 4xx client errors are not retried).
// Probe/ProbeSMTP: ops probe endpoint implementations - HTTP GET connectivity probing and
// SMTP TCP+EHLO liveness probing (sends no email, produces no business side effects).

package secguard

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/smtp"
	"time"
)

// DoWithRetry executes the request and retries on network errors or 5xx (exponential backoff backoff<<attempt).
// When body is non-nil it is rebuilt each round; 4xx is not retried; ctx cancellation (including the overall timeout budget) exits.
// Returns the last response/error: when retries are exhausted a 5xx response is handed back as-is (body unread).
func DoWithRetry(ctx context.Context, client *http.Client, method, rawURL string, body []byte, headers map[string]string, retries int, backoff time.Duration) (*http.Response, error) {
	if backoff <= 0 {
		backoff = DefaultRetryBackoff
	}
	var resp *http.Response
	var err error
	for attempt := 0; ; attempt++ {
		req, reqErr := http.NewRequestWithContext(ctx, method, rawURL, nil)
		if reqErr != nil {
			return nil, reqErr
		}
		if body != nil {
			req.Body = io.NopCloser(bytes.NewReader(body))
			req.ContentLength = int64(len(body))
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err = client.Do(req)
		if err == nil && resp.StatusCode < 500 {
			return resp, nil
		}
		if attempt >= retries {
			return resp, err
		}
		if resp != nil {
			// Drain and close the body of a retryable failed response so the connection returns to the pool for reuse
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(backoff << attempt):
		}
	}
}

// ProbeResult is a third-party service probe result (probe endpoint response body).
type ProbeResult struct {
	OK        bool   `json:"ok"`
	Status    int    `json:"status"`    // HTTP status code (0 for SMTP probes)
	LatencyMs int64  `json:"latencyMs"` // end-to-end latency
	Error     string `json:"error,omitempty"`
}

// Probe does a connectivity probe against an http(s) URL: guard validation (CheckURL + dial
// interception) -> GET (at most 3 hops) -> status <400 means healthy. Read-only; no POSTs.
func Probe(ctx context.Context, s Settings, rawURL string) ProbeResult {
	start := time.Now()
	fail := func(err error) ProbeResult {
		return ProbeResult{LatencyMs: time.Since(start).Milliseconds(), Error: err.Error()}
	}
	if err := CheckURL(ctx, s, rawURL); err != nil {
		return fail(err)
	}
	client := HTTPClient(s, &http.Client{Timeout: s.TimeoutOrDefault(10 * time.Second)})
	client.CheckRedirect = func(_ *http.Request, via []*http.Request) error {
		if len(via) > 3 {
			return fmt.Errorf("secguard: 重定向超过 3 跳")
		}
		return nil
	}
	resp, err := client.Get(rawURL)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	res := ProbeResult{
		OK:        resp.StatusCode < 400,
		Status:    resp.StatusCode,
		LatencyMs: time.Since(start).Milliseconds(),
	}
	if !res.OK {
		res.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	return res
}

// ProbeSMTP does a TCP+EHLO liveness probe against an SMTP service: dial -> 220 greeting ->
// EHLO -> NOOP -> QUIT. With SSRF protection on the dial also goes through the Control hook. No auth, no mail.
func ProbeSMTP(ctx context.Context, s Settings, host string, port int) ProbeResult {
	start := time.Now()
	fail := func(err error) ProbeResult {
		return ProbeResult{LatencyMs: time.Since(start).Milliseconds(), Error: err.Error()}
	}
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	// Same semantics as HTTPClient: no dial hook when SSRF protection is off (loopback liveness probing is allowed)
	dialer := &net.Dialer{Timeout: s.TimeoutOrDefault(10 * time.Second)}
	if s.SSRFProtection {
		dialer.Control = dialControl(s)
	}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = conn.Close() }()
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = client.Quit() }()
	if err = client.Hello("croupier"); err != nil {
		return fail(err)
	}
	if err = client.Noop(); err != nil {
		return fail(err)
	}
	return ProbeResult{OK: true, LatencyMs: time.Since(start).Milliseconds()}
}
