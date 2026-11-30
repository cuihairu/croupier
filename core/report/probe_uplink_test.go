package report

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/cuihairu/croupier/core/healthprobe"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// nowForTest is a fixed time baseline (window timestamp assertions ignore the real clock).
var nowForTest = time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)

// sink collects the raw AlertEvent payloads sent by ProbeUplink (safe: uplink runs in the probe goroutine).
type sink struct {
	mu  sync.Mutex
	buf [][]byte
	err error
}

func (s *sink) send(_ context.Context, body []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.buf = append(s.buf, append([]byte(nil), body...))
	return nil
}

func (s *sink) events(t *testing.T) []*opsv1.AlertEvent {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*opsv1.AlertEvent, 0, len(s.buf))
	for _, b := range s.buf {
		ev := &opsv1.AlertEvent{}
		require.NoError(t, proto.Unmarshal(b, ev))
		out = append(out, ev)
	}
	return out
}

func testUplink(s *sink, maxDetails int) *ProbeUplink {
	return NewProbeUplink(ProbeUplinkConfig{
		AgentID:             "agent-1",
		GameID:              "demo",
		Env:                 "prod",
		Target:              "redis:6379",
		TargetCategory:      healthprobe.TargetCategoryThirdParty,
		Semantics:           healthprobe.SemanticsReadiness,
		MaxDetailsPerWindow: maxDetails,
	}, s.send)
}

// phaseResult is a failure result tagged with a protocol phase (Detailing exit, phase by skeleton).
func phaseResult(err, phase string, latency, streak int64, windowOpen bool) healthprobe.Result {
	r := failResult(err, latency, streak, windowOpen)
	r.Details = map[string]string{"probeType": "protocol", "phase": phase}
	return r
}

func okResult(latency int64) healthprobe.Result {
	return healthprobe.Result{OK: true, LatencyMS: latency}
}

func failResult(err string, latency, streak int64, windowOpen bool) healthprobe.Result {
	return healthprobe.Result{
		OK:                  false,
		Err:                 err,
		LatencyMS:           latency,
		ConsecutiveFailures: int(streak),
		WindowOpen:          windowOpen,
		At:                  nowForTest,
		Details:             map[string]string{"probeType": "tcp"},
	}
}

func TestProbeUplinkSuccessOnlyCounts(t *testing.T) {
	s := &sink{}
	u := testUplink(s, 0)

	u.OnResult(okResult(10))
	u.OnResult(okResult(30))

	// successful samples are not uplinked individually (asymmetric: healthy state only counts).
	assert.Empty(t, s.events(t))

	st := u.Drain()
	assert.EqualValues(t, 2, st.Checked)
	assert.EqualValues(t, 0, st.Failed)
	assert.Equal(t, 1.0, st.SuccessRate)
	assert.EqualValues(t, 2, st.LatencyBuckets[0])
	assert.Equal(t, "redis:6379", st.Target)
	assert.Equal(t, string(healthprobe.SemanticsReadiness), st.Semantics)
	assert.Equal(t, "demo", st.GameId)
	assert.Equal(t, "prod", st.Env)
	assert.Equal(t, healthprobe.TargetCategoryThirdParty, st.TargetCategory)
}

func TestProbeUplinkDrainResets(t *testing.T) {
	u := testUplink(&sink{}, 0)
	u.OnResult(okResult(5))
	first := u.Drain()
	require.EqualValues(t, 1, first.Checked)

	second := u.Drain()
	assert.EqualValues(t, 0, second.Checked, "Drain must reset counters")
}

// TestProbeUplinkDrainCarriesTypeProtocolPhase: the aggregate surface exposes
// the target type, adapter name and recent failure phase (§5.5.3 annotation
// surface), so consumers need not parse lastReason to tell failures apart.
func TestProbeUplinkDrainCarriesTypeProtocolPhase(t *testing.T) {
	u := NewProbeUplink(ProbeUplinkConfig{
		AgentID:   "agent-1",
		Target:    "mc-slp",
		Semantics: healthprobe.SemanticsReadiness,
		ProbeType: string(healthprobe.TargetTypeProtocol),
		Protocol:  "minecraft",
	}, nil)

	// targets without a phase concept (tcp/http/db or pre-dial failure) clear it, not keep the old value.
	u.OnResult(failResult("dial tcp: i/o timeout", 12, 1, true))
	st := u.Drain()
	assert.Equal(t, "protocol", st.ProbeType)
	assert.Equal(t, "minecraft", st.Protocol)
	assert.Empty(t, st.Phase)

	// protocol checker failure: phase is carried out from the Detailing exit.
	u.OnResult(phaseResult("protocol failed at step 2 (login): timeout", "login", 30, 2, true))
	st = u.Drain()
	assert.Equal(t, "login", st.Phase)

	// phase shares lastReason semantics: Drain resets counts but keeps the most recent failure.
	st = u.Drain()
	assert.Equal(t, "login", st.Phase)
	assert.EqualValues(t, 0, st.Checked, "Drain must reset counters")
	assert.NotEmpty(t, st.LastReason)

	// a later phase-less failure must clear the old phase marker (keeping the
	// old value would attribute the previous failure's phase to the current fault).
	u.OnResult(failResult("connection refused", 12, 3, true))
	st = u.Drain()
	assert.Empty(t, st.Phase)
}

// TestProbeUplinkDrainCarriesProtocolExpected: the aggregate surface passes
// through the protocol-expected bit (§5.5.3 reachable-unverified): declared
// means included, undeclared omitted; a pure declaration bit (no counting).
func TestProbeUplinkDrainCarriesProtocolExpected(t *testing.T) {
	u := NewProbeUplink(ProbeUplinkConfig{
		AgentID:          "agent-1",
		Target:           "gw-tcp",
		Semantics:        healthprobe.SemanticsReadiness,
		ProbeType:        string(healthprobe.TargetTypeTCP),
		ProtocolExpected: true,
	}, nil)
	u.OnResult(okResult(3))

	st := u.Drain()
	assert.True(t, st.ProtocolExpected)
	assert.Equal(t, "tcp", st.ProbeType, "声明位不改写实际探测类型")

	// undeclared targets do not carry the bit (zero value false on the wire).
	u2 := NewProbeUplink(ProbeUplinkConfig{
		AgentID:   "agent-1",
		Target:    "gw-http",
		Semantics: healthprobe.SemanticsReadiness,
		ProbeType: string(healthprobe.TargetTypeHTTP),
	}, nil)
	u2.OnResult(okResult(3))
	assert.False(t, u2.Drain().ProtocolExpected)
}

func TestProbeUplinkFailureDetailUplink(t *testing.T) {
	s := &sink{}
	u := testUplink(s, 0)

	u.OnResult(failResult("connection refused", 12, 1, true))

	evs := s.events(t)
	require.Len(t, evs, 1)
	assert.Equal(t, ProbeKindDetail, evs[0].Kind)
	assert.Equal(t, "agent-1", evs[0].AgentId)
	assert.Equal(t, "demo", evs[0].GameId)
	assert.Equal(t, healthprobe.TargetCategoryThirdParty, evs[0].TargetCategory)
	require.NotNil(t, evs[0].Detail)
	assert.Equal(t, "redis:6379", evs[0].Detail.Target)
	assert.Equal(t, "connection refused", evs[0].Detail.Err)
	assert.EqualValues(t, 12, evs[0].Detail.LatencyMs)
	assert.True(t, evs[0].Detail.WindowOpen)
	assert.Equal(t, "tcp", evs[0].Detail.Details["probeType"])

	st := u.Drain()
	assert.EqualValues(t, 1, st.Checked)
	assert.EqualValues(t, 1, st.Failed)
	assert.Equal(t, 0.0, st.SuccessRate)
	assert.Equal(t, "connection refused", st.LastReason)
}

func TestProbeUplinkDetailThrottleKeepsFacts(t *testing.T) {
	s := &sink{}
	u := testUplink(s, 2)

	u.OnResult(failResult("r1", 1, 1, true))
	u.OnResult(failResult("r2", 1, 2, true))
	u.OnResult(failResult("r3", 1, 3, true))
	u.OnResult(failResult("r4", 1, 4, true))

	// details are trimmed by the cap, but the failure total stays truthful.
	assert.Len(t, s.events(t), 2)
	st := u.Drain()
	assert.EqualValues(t, 4, st.Failed, "failure facts must never be trimmed")
	assert.EqualValues(t, 2, st.DroppedDetails)
}

func TestProbeUplinkWindowOpensResetsDetailQuota(t *testing.T) {
	s := &sink{}
	u := testUplink(s, 1)

	// pre-threshold failures also flow back immediately (waiting for window open/close drowns early facts).
	u.OnResult(failResult("pre-window", 1, 1, false))
	// reaching threshold opens the window: event uplink + detail quota reset.
	// The open time is a real past instant; Drain's duration uses wall clock.
	openedTS := time.Now().Add(-3 * time.Second).UnixMilli()
	u.OnWindow(healthprobe.WindowEvent{
		Kind: healthprobe.EventUnavailable,
		Window: healthprobe.Window{
			Target:     "redis:6379",
			Semantics:  string(healthprobe.SemanticsReadiness),
			StartTS:    openedTS,
			LastReason: "pre-window",
		},
	})
	u.OnResult(failResult("in-window", 1, 4, true))

	evs := s.events(t)
	require.Len(t, evs, 3)
	assert.Equal(t, ProbeKindDetail, evs[0].Kind)
	assert.Equal(t, ProbeKindWindow, evs[1].Kind)
	require.NotNil(t, evs[1].Window)
	assert.Equal(t, healthprobe.TargetCategoryThirdParty, evs[1].TargetCategory)
	assert.Equal(t, "redis:6379", evs[1].Window.Target)
	assert.Equal(t, healthprobe.EventUnavailable, evs[1].Window.WindowKind)
	assert.Equal(t, openedTS, evs[1].Window.StartTsUnixMs)
	assert.Zero(t, evs[1].Window.EndTsUnixMs, "open window has no end")
	// new fault window -> new detail quota (else in-window details are squeezed out).
	assert.Equal(t, ProbeKindDetail, evs[2].Kind)
	assert.Equal(t, "in-window", evs[2].Detail.Err)

	st := u.Drain()
	assert.True(t, st.WindowOpen)
	assert.GreaterOrEqual(t, st.WindowDurationMs, int64(3000))
}

func TestProbeUplinkWindowRecovers(t *testing.T) {
	s := &sink{}
	u := testUplink(s, 0)

	u.OnWindow(healthprobe.WindowEvent{
		Kind: healthprobe.EventUnavailable,
		Window: healthprobe.Window{
			Target:  "redis:6379",
			StartTS: nowForTest.UnixMilli() - 5000,
		},
	})
	u.OnWindow(healthprobe.WindowEvent{
		Kind: healthprobe.EventRecovered,
		Window: healthprobe.Window{
			Target:     "redis:6379",
			StartTS:    nowForTest.UnixMilli() - 5000,
			EndTS:      nowForTest.UnixMilli(),
			DurationMS: 5000,
		},
	})

	evs := s.events(t)
	require.Len(t, evs, 2)
	assert.Equal(t, healthprobe.EventRecovered, evs[1].Window.WindowKind)
	assert.EqualValues(t, 5000, evs[1].Window.DurationMs)

	st := u.Drain()
	assert.False(t, st.WindowOpen)
	assert.Zero(t, st.WindowDurationMs)
}

func TestProbeUplinkNilSendStillCounts(t *testing.T) {
	// the agent still runs when the server does not consume (M2 fallback): counts survive a missing channel.
	u := NewProbeUplink(ProbeUplinkConfig{Target: "t"}, nil)
	u.OnResult(okResult(5))
	u.OnResult(failResult("boom", 5, 1, true))
	st := u.Drain()
	assert.EqualValues(t, 2, st.Checked)
	assert.EqualValues(t, 1, st.Failed)
}

func TestProbeUplinkSendFailureSwallowed(t *testing.T) {
	s := &sink{err: errors.New("not connected")}
	u := testUplink(s, 0)
	u.OnResult(failResult("boom", 5, 1, true))
	st := u.Drain()
	assert.EqualValues(t, 1, st.Failed, "local counting survives uplink failure")
}

func TestProbeUplinkLatencyBuckets(t *testing.T) {
	u := testUplink(&sink{}, 0)
	for _, ms := range []int64{10, 150, 900, 3000, 9000} {
		u.OnResult(okResult(ms))
	}
	st := u.Drain()
	require.Len(t, st.LatencyBuckets, len(LatencyBucketBoundaries)+1)
	for i, want := range []int64{1, 1, 1, 1, 1} {
		assert.Equalf(t, want, st.LatencyBuckets[i], "bucket %d", i)
	}
}

func TestProbeUplinkTruncatesLongError(t *testing.T) {
	long := make([]byte, maxDetailErrBytes+500)
	for i := range long {
		long[i] = 'e'
	}
	s := &sink{}
	u := testUplink(s, 0)
	u.OnResult(failResult(string(long), 1, 1, true))
	evs := s.events(t)
	require.Len(t, evs, 1)
	assert.LessOrEqual(t, len(evs[0].Detail.Err), maxDetailErrBytes)
}

func TestTruncateUTF8KeepsRuneBoundary(t *testing.T) {
	s := "探测失败" // 4 runes = 12 bytes
	assert.Equal(t, "探测失败", truncateUTF8(s, 1024))
	// 7 bytes would cut the second rune in half -> back off to the 2-rune boundary.
	assert.Equal(t, "探测", truncateUTF8(s, 7))
	assert.True(t, utf8.ValidString(truncateUTF8(s, 7)), "truncation must not split a multi-byte rune")
	// Exact rune boundaries are kept as-is.
	assert.Equal(t, "探测失", truncateUTF8(s, 9))
}

func TestProbeUplinkConcurrentDrain(t *testing.T) {
	u := testUplink(&sink{}, 0)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				u.OnResult(okResult(7))
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 10; j++ {
			_ = u.Drain()
		}
	}()
	wg.Wait()
}
