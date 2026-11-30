package secguard

// Outbound security guard tests (OPEN-ISSUES #56): list parsing, the CheckURL matrix
// (scheme/port/domain/SSRF resolution interception), HTTPClient dial Control-level
// interception (TOCTOU elimination), and allow-list hits (single IP + CIDR).

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseList(t *testing.T) {
	assert.Nil(t, parseList(""))
	assert.Nil(t, parseList("  , ,"))
	assert.Equal(t, []string{"example.com", "foo.io", "bar"}, parseList("example.com, foo.io\nbar ,"))
}

func TestParsePortList(t *testing.T) {
	assert.Nil(t, parsePortList(""))
	assert.Equal(t, []int{443, 8080}, parsePortList("443, 8080"))
	assert.Equal(t, []int{443}, parsePortList("443,bad,70000,0"))
}

func TestCheckURL_AllOffPassthrough(t *testing.T) {
	s := Settings{}
	assert.NoError(t, CheckURL(context.Background(), s, "ftp://anything"))
	assert.NoError(t, CheckURL(context.Background(), s, "not-a-url"))
}

func TestCheckURL_Matrix(t *testing.T) {
	schemeOnly := Settings{SSRFProtection: true}
	// reject non-http(s)
	require.Error(t, CheckURL(context.Background(), schemeOnly, "ftp://example.com"))
	require.Error(t, CheckURL(context.Background(), schemeOnly, "example.com"))

	// port whitelist
	ports := Settings{AllowPorts: []int{443}}
	assert.NoError(t, CheckURL(context.Background(), ports, "https://example.com"))
	assert.ErrorContains(t, CheckURL(context.Background(), ports, "http://example.com:8080/x"), "端口")
	assert.NoError(t, CheckURL(context.Background(), Settings{}, "http://example.com:8080"))

	// domain suffix whitelist (subdomain match, suffix collision rejected)
	domains := Settings{AllowDomains: []string{"example.com"}}
	assert.NoError(t, CheckURL(context.Background(), domains, "https://api.example.com/v1"))
	assert.NoError(t, CheckURL(context.Background(), domains, "https://example.com"))
	assert.ErrorContains(t, CheckURL(context.Background(), domains, "https://evil-example.com"), "域名")
	assert.ErrorContains(t, CheckURL(context.Background(), domains, "https://github.com"), "域名")
}

func TestCheckURL_SSRFResolvesPrivate(t *testing.T) {
	s := Settings{SSRFProtection: true}
	// public domain (the resolution result may include v6; passing requires only one public IP - this test's domain is reliably public)
	assert.NoError(t, CheckURL(context.Background(), s, "https://example.com"))
	// localhost is rejected on static resolution
	assert.ErrorContains(t, CheckURL(context.Background(), s, "http://localhost:8080"), "受限")
}

func TestCheckURL_SSRFAllowListCIDR(t *testing.T) {
	// dual-stack allow-list: on the runner localhost may resolve to ::1 first (IPv6 loopback is also restricted),
	// so configuring only 127.0.0.0/8 fails intermittently depending on resolution order (observed in CI).
	s := Settings{SSRFProtection: true, AllowIPs: []string{"127.0.0.0/8", "::1/128"}}
	assert.NoError(t, CheckURL(context.Background(), s, "http://localhost:8080"))
}

func TestHTTPClient_DialControlInterception(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	off := Settings{}
	resp, err := HTTPClient(off, &http.Client{}).Get(srv.URL)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	// protection on: dialing 127.0.0.1 is intercepted by the Control hook
	on := Settings{SSRFProtection: true}
	client := HTTPClient(on, &http.Client{})
	_, err = client.Get(srv.URL)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "受限")

	// allow-list (single IP) hit means the dial is allowed through
	allowed := Settings{SSRFProtection: true, AllowIPs: []string{"127.0.0.1"}}
	resp, err = HTTPClient(allowed, &http.Client{}).Get(srv.URL)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	// protection off: HTTPClient returns the base client as-is
	assert.Same(t, off2Base, HTTPClient(off, off2Base))
}

var off2Base = &http.Client{}
