// Package secguard outbound security guard (OPEN-ISSUES #56).
//
// The four L3 keys (sec.*) converge here into executable semantics:
//   - sec.allowPorts (string, comma-separated port allowlist; empty = no limit)
//   - sec.allowIPs (string, comma-separated IP/CIDR allowlist, paired with SSRF protection)
//   - sec.domainFilter (string, comma-separated domain suffix allowlist; empty = no limit)
//   - sec.ssrfProtection (bool; true = outbound calls reject private/loopback/link-local
//     addresses unless they hit sec.allowIPs)
//
// Boundary (honest): the guard only covers outbound HTTP with user-configurable URLs -
// notification webhooks (DingTalk/Feishu/WeCom/generic) and update checks; agent/DB/SDK
// channels bypass this package. All off by default (zero behavior change); when enabled,
// enforcement is two-layer: CheckURL static validation + HTTPClient dial Control hook (removes DNS-resolution TOCTOU).
//
// This package also carries the outbound call policy (OPEN-ISSUES #57): the three net.*
// keys (timeout/retry/backoff) wire webhooks and update checks via DoWithRetry, and
// Probe/ProbeSMTP back the ops "third-party service probe" endpoint.
package secguard

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cuihairu/croupier/internal/platform/settings"
)

// Settings resolved values of the four sec.* keys + three net.* keys (OPEN-ISSUES #57) (L3 ∧ L2 ∧ defaults).
type Settings struct {
	AllowPorts     []int
	AllowIPs       []string
	AllowDomains   []string
	SSRFProtection bool
	// outbound call policy: 0 = keep each caller's default (zero behavior change)
	RequestTimeoutMs int
	MaxRetries       int
	RetryBackoffMs   int
}

// Resolve parses guard parameters from layered settings (returns all-off zero values
// when l is nil - passthrough for tests/early-startup paths without initialized settings).
func Resolve(l *settings.Layered) Settings {
	if l == nil {
		return Settings{}
	}
	str := func(key string) string {
		v, _, _ := l.GetString(context.Background(), key)
		return v
	}
	i := func(key string) int {
		return l.GetInt(key, 0)
	}
	return Settings{
		AllowPorts:       parsePortList(str(settings.KeySecAllowPorts)),
		AllowIPs:         parseList(str(settings.KeySecAllowIPs)),
		AllowDomains:     parseList(str(settings.KeySecDomainFilter)),
		SSRFProtection:   l.GetBool(settings.KeySecSSRFProtection, false),
		RequestTimeoutMs: i(settings.KeyNetRequestTimeoutMs),
		MaxRetries:       i(settings.KeyNetMaxRetries),
		RetryBackoffMs:   i(settings.KeyNetRetryBackoffMs),
	}
}

// parseList splits on commas/whitespace -> trims and drops empty segments.
func parseList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// parseHTTPLike parses and requires an http(s) URL.
func parseHTTPLike(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("secguard: 仅允许 http(s) URL，收到 %q", raw)
	}
	return u, nil
}

// portOf returns the explicit port or the scheme default port.
func portOf(u *url.URL) int {
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err == nil {
			return n
		}
	}
	if u.Scheme == "https" {
		return 443
	}
	return 80
}

// parsePortList port allowlist: invalid segments are skipped (validated on write, tolerant on read).
func parsePortList(raw string) []int {
	var out []int
	for _, p := range parseList(raw) {
		if n, err := strconv.Atoi(p); err == nil && n >= 1 && n <= 65535 {
			out = append(out, n)
		}
	}
	return out
}

// CheckURL static validation: scheme / port allowlist / domain allowlist / (when
// enabled) DNS-resolution-level private address blocking. nil return = allowed.
func CheckURL(ctx context.Context, s Settings, rawURL string) error {
	if !s.SSRFProtection && len(s.AllowPorts) == 0 && len(s.AllowDomains) == 0 {
		return nil // all off: zero-overhead passthrough
	}
	u, err := parseHTTPLike(rawURL)
	if err != nil {
		return err
	}
	port := portOf(u)
	if len(s.AllowPorts) > 0 && !containsInt(s.AllowPorts, port) {
		return fmt.Errorf("secguard: 端口 %d 不在允许清单内", port)
	}
	if len(s.AllowDomains) > 0 && !domainAllowed(s.AllowDomains, u.Hostname()) {
		return fmt.Errorf("secguard: 域名 %s 不在允许清单内", u.Hostname())
	}
	if s.SSRFProtection {
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, u.Hostname())
		if err != nil {
			return fmt.Errorf("secguard: 域名解析失败 %s: %w", u.Hostname(), err)
		}
		for _, ip := range ips {
			if isRestricted(ip.IP) && !ipAllowed(ip.IP, s) {
				return fmt.Errorf("secguard: %s 解析到受限地址 %s（SSRF 保护）", u.Hostname(), ip.IP)
			}
		}
	}
	return nil
}

// HTTPClient returns a client with dial-level SSRF interception (the Control hook checks
// the peer address before the real connect, removing static-resolution TOCTOU).
// net.requestTimeoutMs > 0 overrides the timeout - a new instance is derived even with
// the guard off (shared base, possibly http.DefaultClient, never mutated); both off = base as-is.
func HTTPClient(s Settings, base *http.Client) *http.Client {
	client := base
	if s.SSRFProtection {
		dialer := &net.Dialer{Timeout: 10 * time.Second, Control: dialControl(s)}
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.DialContext = dialer.DialContext
		client = &http.Client{Transport: tr}
		if base != nil {
			client.Timeout = base.Timeout
			client.CheckRedirect = base.CheckRedirect
		}
	}
	if s.RequestTimeoutMs > 0 {
		if client == base {
			// base may be a package-level shared instance (http.DefaultClient); never mutate in place
			derived := &http.Client{}
			if base != nil {
				*derived = *base
			}
			client = derived
		}
		client.Timeout = time.Duration(s.RequestTimeoutMs) * time.Millisecond
	}
	return client
}

// TimeoutOrDefault outbound per-request timeout: net.requestTimeoutMs overrides, otherwise the caller's default.
func (s Settings) TimeoutOrDefault(def time.Duration) time.Duration {
	if s.RequestTimeoutMs > 0 {
		return time.Duration(s.RequestTimeoutMs) * time.Millisecond
	}
	return def
}

// maxRetries server-side hard cap: the L3 write path only bounds it at 65535 (generic int
// validation); too many retries amplify failures (retries x timeout hangs), clamp to 10.
const maxRetries = 10

// Retries retry count (0-10, 0 = no retry).
func (s Settings) Retries() int {
	if s.MaxRetries < 0 {
		return 0
	}
	if s.MaxRetries > maxRetries {
		return maxRetries
	}
	return s.MaxRetries
}

// DefaultRetryBackoff default backoff base (when net.retryBackoffMs is unset).
const DefaultRetryBackoff = 500 * time.Millisecond

// Backoff exponential backoff base.
func (s Settings) Backoff() time.Duration {
	if s.RetryBackoffMs > 0 {
		return time.Duration(s.RetryBackoffMs) * time.Millisecond
	}
	return DefaultRetryBackoff
}

// dialControl returns the dial Control hook: validate the peer IP before connecting.
func dialControl(s Settings) func(network, address string, c syscall.RawConn) error {
	return func(network, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return fmt.Errorf("secguard: 非法地址 %q", address)
		}
		ip := net.ParseIP(host)
		if ip == nil {
			return fmt.Errorf("secguard: 非法 IP %q", host)
		}
		if isRestricted(ip) && !ipAllowed(ip, s) {
			return fmt.Errorf("secguard: 拒绝连接受限地址 %s（SSRF 保护）", address)
		}
		return nil
	}
}

// isRestricted checks private/loopback/link-local/unspecified addresses (IPv4+IPv6).
func isRestricted(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

// ipAllowed matches the allowlist (single IP or CIDR).
func ipAllowed(ip net.IP, s Settings) bool {
	for _, entry := range s.AllowIPs {
		if strings.Contains(entry, "/") {
			if _, cidr, err := net.ParseCIDR(entry); err == nil && cidr.Contains(ip) {
				return true
			}
			continue
		}
		if parsed := net.ParseIP(entry); parsed != nil && parsed.Equal(ip) {
			return true
		}
	}
	return false
}

// domainAllowed suffix allowlist: host equals the entry or ends with "."+entry (subdomain
// match; "evil-example.com" must not collide with the "example.com" suffix).
func domainAllowed(entries []string, host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, e := range entries {
		e = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(e), "."))
		if host == e || strings.HasSuffix(host, "."+e) {
			return true
		}
	}
	return false
}

func containsInt(list []int, v int) bool {
	for _, n := range list {
		if n == v {
			return true
		}
	}
	return false
}
