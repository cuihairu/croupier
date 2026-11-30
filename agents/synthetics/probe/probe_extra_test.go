package probe

// Supplemental tests for probe.go: Run's configuration errors, network
// error classification, status mismatch, body assertion mismatch/hit,
// HEAD skipping the body assertion, body read failure (truncated hijack
// response), and direct tests of the three classify families
// (timeout/dns/network).
//
// Honest skips: none (every Run branch is reachable via httptest/hijack).

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/agents/synthetics/config"
	"github.com/stretchr/testify/require"
)

func TestRunConfigurationError(t *testing.T) {
	// Invalid method (contains a control character) -> NewRequest fails directly
	r := Run(context.Background(), config.Target{
		Name: "bad", URL: "http://127.0.0.1:1", Method: "GE\nT", Timeout: time.Second,
	})
	require.False(t, r.OK)
	require.Contains(t, r.Error, "configuration: ")
}

func TestRunNetworkErrorClassified(t *testing.T) {
	// Closed port -> connection refused -> network classification
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := s.URL
	s.Close()
	r := Run(context.Background(), config.Target{Name: "down", URL: url, Method: "GET", Timeout: time.Second})
	require.False(t, r.OK)
	require.Contains(t, r.Error, "network: ")
}

func TestRunStatusMismatch(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer s.Close()
	r := Run(context.Background(), config.Target{
		Name: "s500", URL: s.URL, Method: "GET", Timeout: time.Second, ExpectedStatus: 200,
	})
	require.False(t, r.OK)
	require.Contains(t, r.Error, "http_status: got 503 want 200")
}

func TestRunBodyContainsMismatch(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("maintenance page"))
	}))
	defer s.Close()
	r := Run(context.Background(), config.Target{
		Name: "body", URL: s.URL, Method: "GET", Timeout: time.Second,
		ExpectedStatus: 200, BodyContains: "healthy",
	})
	require.False(t, r.OK)
	require.Contains(t, r.Error, "content_assertion: expected configured text not found")
}

func TestRunHeadSkipsBodyAssertion(t *testing.T) {
	// HEAD + BodyContains -> body assertion skipped; a status hit is success
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer s.Close()
	r := Run(context.Background(), config.Target{
		Name: "head", URL: s.URL, Method: "HEAD", Timeout: time.Second,
		ExpectedStatus: 200, BodyContains: "unreachable-text",
	})
	require.True(t, r.OK)
	require.Equal(t, 200, r.Status)
}

func TestRunBodyReadError(t *testing.T) {
	// Truncated response: Content-Length claims 100, only 5 bytes are written
	// before the connection drops -> read failure
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		require.NoError(t, err)
		_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nshort"))
		_ = conn.Close()
	}))
	defer s.Close()
	r := Run(context.Background(), config.Target{
		Name: "trunc", URL: s.URL, Method: "GET", Timeout: 3 * time.Second,
		ExpectedStatus: 200, BodyContains: "healthy",
	})
	require.False(t, r.OK)
	require.True(t, strings.HasPrefix(r.Error, "response_read: "), "got %q", r.Error)
}

func TestClassifyErrorFamilies(t *testing.T) {
	// timeout: an error implementing Timeout() bool
	var timeoutErr timeoutBoolError
	require.Contains(t, classify(timeoutErr), "timeout: ")
	require.Contains(t, classify(errors.New("lookup xyz: no such host")), "dns: ")
	require.Contains(t, classify(errors.New("connection refused")), "network: ")
}

// timeoutBoolError exists only for the classify branch of errors
// implementing Timeout() bool.
type timeoutBoolError struct{}

func (timeoutBoolError) Error() string   { return "context deadline exceeded" }
func (timeoutBoolError) Timeout() bool   { return true }
func (timeoutBoolError) Temporary() bool { return false }
