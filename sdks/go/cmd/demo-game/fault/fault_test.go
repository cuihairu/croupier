package fault

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// counting is a handler that records invocations and echoes the payload.
type counting struct {
	calls atomic.Int64
}

func (c *counting) handler(_ context.Context, payload []byte) ([]byte, error) {
	c.calls.Add(1)
	return append([]byte(nil), payload...), nil
}

func (c *counting) n() int { return int(c.calls.Load()) }

func newController(t *testing.T, rules ...Rule) *Controller {
	t.Helper()
	c := &Controller{}
	if err := c.SetRules(rules); err != nil {
		t.Fatalf("SetRules: %v", err)
	}
	return c
}

func TestSetRulesValidation(t *testing.T) {
	cases := []struct {
		name string
		rule Rule
		want string // empty = valid
	}{
		{"missing function", Rule{Mode: ModeError}, "functionId"},
		{"unknown mode", Rule{FunctionID: "x", Mode: "zap"}, "unknown mode"},
		{"timeout without delay", Rule{FunctionID: "x", Mode: ModeTimeout}, "delayMs"},
		{"slow without delay", Rule{FunctionID: "x", Mode: ModeSlow}, "delayMs"},
		{"partial without selector", Rule{FunctionID: "x", Mode: ModePartialSuccess}, "itemEveryN"},
		{"partial with delay", Rule{FunctionID: "x", Mode: ModePartialSuccess, ItemEveryN: 2, DelayMs: 5}, "delayMs"},
		{"ratio out of range", Rule{FunctionID: "x", Mode: ModeError, Ratio: 1.5}, "ratio"},
		{"item ratio out of range", Rule{FunctionID: "x", Mode: ModePartialSuccess, ItemPrefix: "9", ItemRatio: -1}, "itemRatio"},
		{"negative every", Rule{FunctionID: "x", Mode: ModeError, EveryN: -2}, "negative"},
		{"valid minimal", Rule{FunctionID: "*", Mode: ModeError}, ""},
		{"valid timeout", Rule{FunctionID: "*", Mode: ModeTimeout, DelayMs: 100}, ""},
		{"valid partial prefix", Rule{FunctionID: "*", Mode: ModePartialSuccess, ItemPrefix: "9"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &Controller{}
			err := c.SetRules([]Rule{tc.rule})
			if tc.want == "" {
				if err != nil {
					t.Fatalf("want valid, got %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
			// Previous (empty) set must be kept on validation failure.
			if got := len(c.Statuses()); got != 0 {
				t.Fatalf("rules leaked after failed SetRules: %d", got)
			}
		})
	}
}

func TestErrorModeSkipsHandler(t *testing.T) {
	h := &counting{}
	c := newController(t, Rule{ID: "e1", FunctionID: "player.recharge", Mode: ModeError, ErrorCode: "simulated_outage"})
	wrapped := c.Wrap("player.recharge", h.handler)

	_, err := wrapped(context.Background(), []byte(`{"playerId":"20001"}`))
	if err == nil || err.Error() != "simulated_outage" {
		t.Fatalf("want simulated_outage, got %v", err)
	}
	if h.n() != 0 {
		t.Fatalf("handler must not run in error mode, ran %d times", h.n())
	}

	// A different function is untouched.
	if _, err := c.Wrap("player.get", h.handler)(context.Background(), []byte(`{}`)); err != nil || h.n() != 1 {
		t.Fatalf("other function must pass through: calls=%d err=%v", h.n(), err)
	}
	st := c.Statuses()
	if len(st) != 1 || st[0].Matched != 1 || st[0].Faulted != 1 {
		t.Fatalf("status counters wrong: %+v", st)
	}
}

func TestErrorModeDefaultCode(t *testing.T) {
	c := newController(t, Rule{FunctionID: "*", Mode: ModeError})
	_, err := c.Wrap("any.function", func(context.Context, []byte) ([]byte, error) { return nil, nil })(context.Background(), nil)
	if err == nil || err.Error() != DefaultErrorCode {
		t.Fatalf("want default code %q, got %v", DefaultErrorCode, err)
	}
}

func TestSlowModeDelaysButSucceeds(t *testing.T) {
	h := &counting{}
	c := newController(t, Rule{FunctionID: "*", Mode: ModeSlow, DelayMs: 80})
	wrapped := c.Wrap("f", h.handler)
	start := time.Now()
	res, err := wrapped(context.Background(), []byte(`{"ok":true}`))
	if err != nil {
		t.Fatalf("slow must not fail: %v", err)
	}
	if string(res) != `{"ok":true}` {
		t.Fatalf("payload must round-trip, got %s", res)
	}
	if el := time.Since(start); el < 80*time.Millisecond {
		t.Fatalf("response returned too early: %v", el)
	}
	if h.n() != 1 {
		t.Fatalf("handler must run once, ran %d", h.n())
	}
}

func TestTimeoutModeCallerDeadlineWins(t *testing.T) {
	h := &counting{}
	c := newController(t, Rule{FunctionID: "*", Mode: ModeTimeout, DelayMs: 10_000})
	wrapped := c.Wrap("f", h.handler)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	start := time.Now()
	res, err := wrapped(ctx, []byte(`{}`))
	if el := time.Since(start); el > time.Second {
		t.Fatalf("timeout mode must return when the caller deadline fires, took %v", el)
	}
	if err != nil || string(res) != `{}` {
		t.Fatalf("executed result must still be returned: res=%s err=%v", res, err)
	}
	if h.n() != 1 {
		t.Fatalf("handler must have executed (committed server-side), ran %d", h.n())
	}
}

func TestEveryNStride(t *testing.T) {
	h := &counting{}
	c := newController(t, Rule{FunctionID: "*", Mode: ModeError})
	wrapped := c.Wrap("f", h.handler)
	var faulted []int
	for i := 1; i <= 7; i++ {
		if _, err := wrapped(context.Background(), []byte(`{}`)); err != nil {
			faulted = append(faulted, i)
		}
	}
	// No selector = always-on.
	if len(faulted) != 7 {
		t.Fatalf("always-on rule must fault every call, faulted %v", faulted)
	}

	h2 := &counting{}
	c2 := newController(t, Rule{FunctionID: "*", Mode: ModeError, EveryN: 3})
	wrapped2 := c2.Wrap("f", h2.handler)
	faulted = nil
	for i := 1; i <= 9; i++ {
		if _, err := wrapped2(context.Background(), []byte(`{}`)); err != nil {
			faulted = append(faulted, i)
		}
	}
	if len(faulted) != 3 || faulted[0] != 3 || faulted[1] != 6 || faulted[2] != 9 {
		t.Fatalf("everyN=3 must fault calls 3,6,9, got %v", faulted)
	}
	if h2.n() != 6 {
		t.Fatalf("non-faulting calls must run the handler: %d", h2.n())
	}
}

func TestRatioAccumulatorExactCount(t *testing.T) {
	for _, ratio := range []float64{0.3, 0.5, 0.75} {
		c := newController(t, Rule{FunctionID: "*", Mode: ModeError, Ratio: ratio})
		wrapped := c.Wrap("f", func(context.Context, []byte) ([]byte, error) { return nil, nil })
		faults := 0
		const total = 10
		for i := 0; i < total; i++ {
			if _, err := wrapped(context.Background(), []byte(`{}`)); err != nil {
				faults++
			}
		}
		want := int(ratio * total)
		if faults != want {
			t.Fatalf("ratio %v over %d calls: want exactly %d faults, got %d", ratio, total, want, faults)
		}
	}
}

func TestCallWindow(t *testing.T) {
	h := &counting{}
	c := newController(t, Rule{FunctionID: "*", Mode: ModeError, FromCall: 2, ToCall: 3})
	wrapped := c.Wrap("f", h.handler)
	var faulted []int
	for i := 1; i <= 5; i++ {
		if _, err := wrapped(context.Background(), []byte(`{}`)); err != nil {
			faulted = append(faulted, i)
		}
	}
	if len(faulted) != 2 || faulted[0] != 2 || faulted[1] != 3 {
		t.Fatalf("window [2,3] must fault exactly calls 2,3, got %v", faulted)
	}
}

func TestTargetMatchScopesRule(t *testing.T) {
	h := &counting{}
	c := newController(t, Rule{FunctionID: "*", Mode: ModeError, TargetMatch: map[string]string{"playerId": "20001"}})
	wrapped := c.Wrap("f", h.handler)
	if _, err := wrapped(context.Background(), []byte(`{"playerId":"20001"}`)); err == nil {
		t.Fatal("matching target must fault")
	}
	if _, err := wrapped(context.Background(), []byte(`{"playerId":"20002"}`)); err != nil {
		t.Fatalf("non-matching target must pass: %v", err)
	}
	if _, err := wrapped(context.Background(), []byte(`{"other":"20001"}`)); err != nil {
		t.Fatalf("payload without the field must pass: %v", err)
	}
	if _, err := wrapped(context.Background(), []byte(`not-json`)); err != nil {
		t.Fatalf("undecodable payload must pass (no match possible): %v", err)
	}
	if h.n() != 3 {
		t.Fatalf("handler calls: %d", h.n())
	}
}

func TestNumericTargetMatch(t *testing.T) {
	h := &counting{}
	c := newController(t, Rule{FunctionID: "*", Mode: ModeError, TargetMatch: map[string]string{"amount": "100"}})
	wrapped := c.Wrap("f", h.handler)
	if _, err := wrapped(context.Background(), []byte(`{"amount":100}`)); err == nil {
		t.Fatal("numeric target must match by value")
	}
	if h.n() != 0 {
		t.Fatalf("handler must not run: %d", h.n())
	}
}

func TestFirstMatchingRuleWins(t *testing.T) {
	h := &counting{}
	c := newController(t,
		Rule{ID: "first", FunctionID: "*", Mode: ModeError, ErrorCode: "first_wins"},
		Rule{ID: "second", FunctionID: "*", Mode: ModeSlow, DelayMs: 10},
	)
	_, err := c.Wrap("f", h.handler)(context.Background(), []byte(`{}`))
	if err == nil || err.Error() != "first_wins" {
		t.Fatalf("first rule must win, got %v", err)
	}
	st := c.Statuses()
	if st[1].Matched != 0 {
		t.Fatalf("second rule must not be consulted: %+v", st[1])
	}
}

func TestDisabledRuleInert(t *testing.T) {
	h := &counting{}
	c := newController(t, Rule{FunctionID: "*", Mode: ModeError, Disabled: true})
	if _, err := c.Wrap("f", h.handler)(context.Background(), []byte(`{}`)); err != nil {
		t.Fatalf("disabled rule must be inert: %v", err)
	}
	if h.n() != 1 {
		t.Fatalf("handler must run: %d", h.n())
	}
}

func TestSetRulesReplacesAndResets(t *testing.T) {
	c := newController(t, Rule{ID: "r1", FunctionID: "*", Mode: ModeError})
	wrapped := c.Wrap("f", func(context.Context, []byte) ([]byte, error) { return nil, nil })
	_, _ = wrapped(context.Background(), []byte(`{}`))
	if st := c.Statuses(); st[0].Matched != 1 {
		t.Fatalf("counter should advance: %+v", st)
	}
	// Replace with an everyN rule: counters reset, so the first call of the
	// new sequence must not fault (matched=1, 1%3 != 0).
	if err := c.SetRules([]Rule{{ID: "r2", FunctionID: "*", Mode: ModeError, EveryN: 3}}); err != nil {
		t.Fatalf("SetRules: %v", err)
	}
	st := c.Statuses()
	if len(st) != 1 || st[0].ID != "r2" || st[0].Matched != 0 {
		t.Fatalf("replace must reset counters: %+v", st)
	}
	c.Clear()
	if got := c.Statuses(); len(got) != 0 {
		t.Fatalf("clear must empty rules: %+v", got)
	}
}

func TestFaultItemsSelectors(t *testing.T) {
	ids := []string{"20001", "20002", "20003", "20004", "20005", "20006", "20007", "20008", "20009", "20010"}

	// itemEveryN=3 → positions 3,6,9.
	c := newController(t, Rule{ID: "n", FunctionID: "mail_task.send", Mode: ModePartialSuccess, ItemEveryN: 3})
	got := c.FaultItems("mail_task.send", ids)
	if len(got) != 3 || got["20003"] == "" || got["20006"] == "" || got["20009"] == "" {
		t.Fatalf("itemEveryN=3 want 20003/20006/20009, got %v", got)
	}

	// itemRatio=0.3 over 10 → exactly 3.
	c2 := newController(t, Rule{ID: "r", FunctionID: "*", Mode: ModePartialSuccess, ItemRatio: 0.3})
	got2 := c2.FaultItems("mail_task.send", ids)
	if len(got2) != 3 {
		t.Fatalf("itemRatio 0.3 over 10 items must fail exactly 3, got %v", got2)
	}

	// itemPrefix survives shrunken retry lists (position selection does not).
	c3 := newController(t, Rule{ID: "p", FunctionID: "*", Mode: ModePartialSuccess, ItemPrefix: "9"})
	got3 := c3.FaultItems("f", []string{"9001", "9002", "20001"})
	if len(got3) != 2 || got3["9001"] == "" || got3["9002"] == "" {
		t.Fatalf("prefix must select 9001/9002, got %v", got3)
	}
	got4 := c3.FaultItems("f", []string{"9002", "20001"})
	if len(got4) != 1 || got4["9002"] == "" {
		t.Fatalf("prefix must stay stable on retry lists, got %v", got4)
	}

	// Other functions and empty lists are untouched.
	if out := c.FaultItems("other.function", ids); out != nil {
		t.Fatalf("function scoping broken: %v", out)
	}
	if out := c.FaultItems("mail_task.send", nil); out != nil {
		t.Fatalf("empty list must yield nil: %v", out)
	}
	if st := c.Statuses(); st[0].Matched != 1 || st[0].Faulted != 1 {
		t.Fatalf("item rule counters: %+v", st)
	}
}

func TestFaultItemsPartialRuleNeverBlocksCall(t *testing.T) {
	// A partial_success rule must not make Wrap fail or delay the call.
	c := newController(t, Rule{ID: "p", FunctionID: "*", Mode: ModePartialSuccess, ItemEveryN: 2})
	h := &counting{}
	res, err := c.Wrap("f", h.handler)(context.Background(), []byte(`{}`))
	if err != nil || res == nil || h.n() != 1 {
		t.Fatalf("partial rule must pass calls through: res=%s err=%v calls=%d", res, err, h.n())
	}
}

func TestNilControllerAndZeroValue(t *testing.T) {
	var c *Controller
	h := &counting{}
	if _, err := c.Wrap("f", h.handler)(context.Background(), []byte(`{}`)); err != nil || h.n() != 1 {
		t.Fatalf("nil controller must pass through: %v", err)
	}
	if out := c.FaultItems("f", []string{"a"}); out != nil {
		t.Fatalf("nil controller FaultItems must be nil: %v", out)
	}
	zero := &Controller{}
	if out := zero.FaultItems("f", []string{"a"}); out != nil {
		t.Fatalf("zero controller FaultItems must be nil: %v", out)
	}
	if err := zero.SetRules(nil); err != nil {
		t.Fatalf("empty rule set must validate: %v", err)
	}
}

func TestConcurrentWrapAndSetRules(t *testing.T) {
	c := newController(t, Rule{FunctionID: "*", Mode: ModeError, EveryN: 2})
	h := &counting{}
	wrapped := c.Wrap("f", h.handler)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_, _ = wrapped(context.Background(), []byte(`{}`))
				_ = c.Statuses()
				_ = c.FaultItems("f", []string{"a", "b", "c"})
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 20; j++ {
			_ = c.SetRules([]Rule{{FunctionID: "*", Mode: ModeSlow, DelayMs: 1}})
			c.Clear()
		}
	}()
	wg.Wait()
}

func TestWrapPropagatesHandlerError(t *testing.T) {
	boom := errors.New("boom")
	c := newController(t, Rule{FunctionID: "*", Mode: ModeSlow, DelayMs: 1})
	_, err := c.Wrap("f", func(context.Context, []byte) ([]byte, error) { return nil, boom })(context.Background(), []byte(`{}`))
	if !errors.Is(err, boom) {
		t.Fatalf("handler error must propagate: %v", err)
	}
}
