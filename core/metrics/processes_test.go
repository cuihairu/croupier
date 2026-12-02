package metrics

import (
	"context"
	"errors"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/net"
)

// TestCounterRate covers the delta-per-second rate derivation, including the
// counter-reset (interface recreated / agent reboot) guard.
func TestCounterRate(t *testing.T) {
	cases := []struct {
		name      string
		cur, prev uint64
		dt        float64
		want      float64
	}{
		{"normal", 1000, 500, 5, 100},
		{"zero dt", 1000, 500, 0, 0},
		{"negative dt", 1000, 500, -1, 0},
		{"counter reset backwards", 100, 500, 5, 0},
		{"no movement", 500, 500, 5, 0},
		{"fractional", 101, 100, 2, 0.5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := counterRate(tc.cur, tc.prev, tc.dt)
			if got != tc.want {
				t.Fatalf("counterRate(%d,%d,%v) = %v, want %v", tc.cur, tc.prev, tc.dt, got, tc.want)
			}
		})
	}
}

// TestCollector_CollectProcessAndPortFaces verifies the OPS-010 process and
// port faces ride the report. The environment may lack process enumeration
// (restricted container) — in that case both faces must be empty, never
// fabricated. When present, every process must carry a valid pid and the
// port face must only contain known protocols.
func TestCollector_CollectProcessAndPortFaces(t *testing.T) {
	c := NewCollector("test-agent")
	report := c.Collect(context.Background())

	// Faces must be non-nil (present even when empty — "no data" vs missing).
	if report.GetProcesses() == nil {
		t.Fatal("processes face is nil, want non-nil slice")
	}
	if report.GetPorts() == nil {
		t.Fatal("ports face is nil, want non-nil slice")
	}

	validProto := map[string]bool{"tcp": true, "tcp6": true, "udp": true, "udp6": true}
	for _, p := range report.GetPorts() {
		if p.GetPort() <= 0 {
			t.Fatalf("port face has invalid port %d", p.GetPort())
		}
		if !validProto[p.GetProtocol()] {
			t.Fatalf("port face has unknown protocol %q", p.GetProtocol())
		}
	}
	for _, proc := range report.GetProcesses() {
		if proc.GetPid() <= 0 {
			t.Fatalf("process face has invalid pid %d", proc.GetPid())
		}
	}
}

// TestCollector_NetworkRateNonNegative verifies network rate fields are
// present and never negative on a real scan (first scan may be 0 — no prior
// sample; a second scan yields a delta ≥ 0).
func TestCollector_NetworkRateNonNegative(t *testing.T) {
	c := NewCollector("test-agent")
	first := c.Collect(context.Background())
	for _, n := range first.GetNetworks() {
		if n.GetBytesSentRate() < 0 || n.GetBytesRecvRate() < 0 {
			t.Fatalf("first scan network rate negative on %s", n.GetInterface())
		}
	}
	// Force a second scan with a small sleep so a counter delta can register.
	time.Sleep(50 * time.Millisecond)
	second := c.Collect(context.Background())
	for _, n := range second.GetNetworks() {
		if n.GetBytesSentRate() < 0 || n.GetBytesRecvRate() < 0 {
			t.Fatalf("second scan network rate negative on %s", n.GetInterface())
		}
	}
}

// TestListenerKind pins the (family, type) → protocol label mapping the port
// face depends on since the single "inet" connections call (the per-protocol
// loop used to label sockets from the loop variable; now the label is
// derived per socket). Non-inet sockets must be dropped, never mislabeled.
func TestListenerKind(t *testing.T) {
	cases := []struct {
		name string
		cn   net.ConnectionStat
		want string
		ok   bool
	}{
		{"tcp", net.ConnectionStat{Family: syscall.AF_INET, Type: syscall.SOCK_STREAM}, "tcp", true},
		{"tcp6", net.ConnectionStat{Family: syscall.AF_INET6, Type: syscall.SOCK_STREAM}, "tcp6", true},
		{"udp", net.ConnectionStat{Family: syscall.AF_INET, Type: syscall.SOCK_DGRAM}, "udp", true},
		{"udp6", net.ConnectionStat{Family: syscall.AF_INET6, Type: syscall.SOCK_DGRAM}, "udp6", true},
		{"unix dropped", net.ConnectionStat{Family: syscall.AF_UNIX, Type: syscall.SOCK_STREAM}, "", false},
		{"raw dropped", net.ConnectionStat{Family: syscall.AF_INET, Type: syscall.SOCK_RAW}, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := listenerKind(tc.cn)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("listenerKind(%v) = (%q, %v), want (%q, %v)", tc.cn, got, ok, tc.want, tc.ok)
			}
		})
	}
}

// TestListenerConnectionsInetOnly pins the single-call contract: every socket
// the shared fetch returns must be classifiable as an inet port-face protocol
// (no unix sockets leaking into the port face through the "inet" path).
func TestListenerConnectionsInetOnly(t *testing.T) {
	for _, cn := range listenerConnections() {
		if _, ok := listenerKind(cn); !ok {
			t.Fatalf("listenerConnections returned non-inet socket family=%d type=%d", cn.Family, cn.Type)
		}
	}
}

// TestListenerConnectionsEmptyInetSkipsFallbackOnLinux pins the trust-empty
// contract: on Linux an error-free empty "inet" scan means the /proc tables
// were read and there simply are no sockets — the per-protocol fallback must
// NOT run (it would re-read the same tables four times).
func TestListenerConnectionsEmptyInetSkipsFallbackOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("trust-empty contract is linux-specific")
	}
	orig := fetchConnections
	t.Cleanup(func() { fetchConnections = orig })

	var kinds []string
	fetchConnections = func(kind string) ([]net.ConnectionStat, error) {
		kinds = append(kinds, kind)
		if kind == "inet" {
			return nil, nil
		}
		return nil, errors.New("fallback must not be reached on empty inet scan")
	}
	conns := listenerConnections()
	if len(conns) != 0 {
		t.Fatalf("expected empty result, got %d sockets", len(conns))
	}
	if len(kinds) != 1 {
		t.Fatalf("expected exactly one inet scan, got %d calls: %v", len(kinds), kinds)
	}
}

// TestListenerConnectionsFallbackOnError pins the fallback contract: when the
// single "inet" scan errors, the per-protocol calls run and their per-call
// errors are absorbed (a kind that errors contributes nothing).
func TestListenerConnectionsFallbackOnError(t *testing.T) {
	orig := fetchConnections
	t.Cleanup(func() { fetchConnections = orig })

	fetchConnections = func(kind string) ([]net.ConnectionStat, error) {
		switch kind {
		case "inet":
			return nil, errors.New("inet unavailable")
		case "tcp":
			return []net.ConnectionStat{{Family: syscall.AF_INET, Type: syscall.SOCK_STREAM}}, nil
		}
		return nil, errors.New(kind + " unavailable")
	}
	conns := listenerConnections()
	if len(conns) != 1 {
		t.Fatalf("expected 1 socket from the tcp fallback, got %d", len(conns))
	}
}

// stubPids replaces the process-table seam (listPids) for one test.
func stubPids(t *testing.T, pids []int32) {
	t.Helper()
	orig := listPids
	listPids = func() ([]int32, error) { return pids, nil }
	t.Cleanup(func() { listPids = orig })
}

// stubNoSockets silences the listener scan (the one /proc read in
// collectProcesses without ctx awareness) for one test, so timing budgets
// measure only the walk-cancellation protocol rather than the host's real
// socket tables.
func stubNoSockets(t *testing.T) {
	t.Helper()
	orig := fetchConnections
	fetchConnections = func(string) ([]net.ConnectionStat, error) { return nil, nil }
	t.Cleanup(func() { fetchConnections = orig })
}

// syntheticPids fabricates n pids in a range that does not exist on test
// hosts: per-pid reads fail fast (ENOENT) but still cost a real /proc
// attempt, which is what makes an uncanceled walk of this list measurable.
func syntheticPids(n int) []int32 {
	pids := make([]int32, 0, n)
	for i := int32(0); i < int32(n); i++ {
		pids = append(pids, 100000+i)
	}
	return pids
}

// TestCollectProcessesCancelledStopsTheWalk pins the cancellation protocol:
// an already-cancelled context must stop the walk before any per-pid /proc
// work (a full walk of this synthetic table takes >1s; honoring the stop is
// two orders of magnitude faster), and every walk goroutine — feeder,
// workers, closer — must have exited by the time the call returns.
func TestCollectProcessesCancelledStopsTheWalk(t *testing.T) {
	stubPids(t, syntheticPids(300000))
	stubNoSockets(t)
	c := NewCollector("agent")

	base := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	procs, _ := c.collectProcesses(ctx)
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Fatalf("cancelled walk still ran the table: %v (procs=%d)", elapsed, len(procs))
	}
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > base+2 {
		if time.Now().After(deadline) {
			t.Fatalf("walk goroutines leaked: base=%d now=%d", base, runtime.NumGoroutine())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestCollectProcessesCancelMidWalkStopsPromptly pins the mid-walk variant:
// a context that expires while the walk is running stops it promptly
// instead of walking all remaining pids to completion in the background.
func TestCollectProcessesCancelMidWalkStopsPromptly(t *testing.T) {
	stubPids(t, syntheticPids(300000))
	stubNoSockets(t)
	c := NewCollector("agent")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	procs, _ := c.collectProcesses(ctx)
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("mid-walk cancel not honored: %v (procs=%d)", elapsed, len(procs))
	}
}

// TestCollectProcessesCancelledSkipsListenerScan pins the second half of
// the cancellation contract: once the ctx is dead the collect returns before
// the (uncancellable) socket-table scan — the listener seam must not be
// touched at all.
func TestCollectProcessesCancelledSkipsListenerScan(t *testing.T) {
	stubPids(t, syntheticPids(1000))
	c := NewCollector("agent")

	scanCalls := 0
	orig := fetchConnections
	fetchConnections = func(string) ([]net.ConnectionStat, error) {
		scanCalls++
		return nil, nil
	}
	t.Cleanup(func() { fetchConnections = orig })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	procs, ports := c.collectProcesses(ctx)
	if scanCalls != 0 {
		t.Fatalf("cancelled collect still scanned listeners %d time(s)", scanCalls)
	}
	if len(procs) != 0 || len(ports) != 0 {
		t.Fatalf("cancelled collect returned rows: procs=%d ports=%d", len(procs), len(ports))
	}
}

// TestCollectProcessesHappyPathUnaffected pins that the ctx plumbing does
// not disturb the live walk: every stubbed pid yields a snapshot (fallback
// names for nonexistent pids) and the top-N cap still applies.
func TestCollectProcessesHappyPathUnaffected(t *testing.T) {
	stubPids(t, syntheticPids(500))
	c := NewCollector("agent")

	procs, _ := c.collectProcesses(context.Background())
	if len(procs) != maxProcesses {
		t.Fatalf("got %d process rows, want the top-N cap %d", len(procs), maxProcesses)
	}
}
