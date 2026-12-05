// Package fault implements demo-game's fault-injection surface: deterministic,
// rule-driven failure drills at the SDK handler boundary so platform-side
// retry / idempotency / unknown-outcome convergence drills (GAME-010,
// GAME-012 batch pause+retry) can be exercised against controlled failure
// shapes without touching store behavior.
//
// Modes:
//
//	error           handler NOT executed; caller receives a business error
//	slow            handler executed, response delayed (caller still succeeds)
//	timeout         handler executed, response delayed past the caller
//	                deadline — the caller observes a timeout while the game
//	                side has committed; this is the "sent but unconfirmed"
//	                unknown-outcome shape that query convergence must resolve
//	partial_success handler executed; individual batch items are marked
//	                failing via FaultItems (consulted by the batch handlers)
//
// Selection is deterministic — never wall-clock random — so an acceptance
// run reproduces the same fault pattern for the same rule set and call
// sequence: per-rule ordinals drive an every-N stride or a Bresenham-style
// ratio accumulator. Rules are replaced atomically (SetRules) and counters
// reset on replacement, so a fresh rule set starts a fresh sequence.
//
// Known boundary: a true TCP-level disconnect (tearing the provider session
// so even the error/timeout never reaches the caller) needs a connection
// reset hook the public SDK client does not expose; `timeout` covers the
// same caller-visible outcome class (deadline exceeded while the operation
// is committed server-side).
//
// This is a demo-side drill surface on the admin listener (default
// 127.0.0.1:8090, /fault/rules); it is not a production feature.
package fault

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Handler matches croupier.FunctionHandler without importing the SDK: the
// fault package stays dependency-free and the identical underlying function
// type assigns directly.
type Handler func(ctx context.Context, payload []byte) ([]byte, error)

// Mode selects what happens to a matching call.
type Mode string

const (
	ModeError          Mode = "error"
	ModeSlow           Mode = "slow"
	ModeTimeout        Mode = "timeout"
	ModePartialSuccess Mode = "partial_success"
)

// DefaultErrorCode is used when a rule omits errorCode.
const DefaultErrorCode = "fault_injected"

// Rule is one injection rule. Rules are evaluated in registration order and
// the first call-level rule that fires wins; item-level (partial_success)
// rules are consulted separately by FaultItems and do not consume call
// ordinals.
//
// Selection fields (all optional, combine by first-non-zero):
//
//   - EveryN: every Nth matching call faults (1-based ordinals of matching
//     calls; N=1 = always).
//   - Ratio: fraction 0<r<=1 of matching calls fault, deterministic
//     accumulator (exactly round(r*k) faults over k calls, spread evenly).
//   - FromCall/ToCall: 1-based inclusive ordinal window on matching calls
//     (0 = unbounded). Calls outside the window neither fault nor consume
//     ratio credit.
//   - TargetMatch: payload field equality filters (string comparison), e.g.
//     {"playerId":"20001"} only faults calls targeting that player.
//
// With no selector at all the rule fires on every matching call (inside the
// window).
type Rule struct {
	ID          string            `json:"id"`
	FunctionID  string            `json:"functionId"` // exact function id, or "*" for all
	Mode        Mode              `json:"mode"`
	ErrorCode   string            `json:"errorCode,omitempty"`
	DelayMs     int64             `json:"delayMs,omitempty"` // slow/timeout response delay
	EveryN      int               `json:"everyN,omitempty"`
	Ratio       float64           `json:"ratio,omitempty"`
	FromCall    int               `json:"fromCall,omitempty"`
	ToCall      int               `json:"toCall,omitempty"`
	TargetMatch map[string]string `json:"targetMatch,omitempty"`

	// partial_success item selectors: ItemEveryN/ItemRatio pick by item
	// position within the call (same deterministic semantics as the call
	// level, reset per call), ItemPrefix picks by item value — prefix
	// selection survives retries with shrunken item lists, position
	// selection does not (documented drill semantics, both are useful).
	ItemEveryN int     `json:"itemEveryN,omitempty"`
	ItemRatio  float64 `json:"itemRatio,omitempty"`
	ItemPrefix string  `json:"itemPrefix,omitempty"`

	// Disabled keeps the rule listed but inert (default false = active).
	Disabled bool `json:"disabled,omitempty"`
}

// compiledRule is a Rule plus its live counters.
type compiledRule struct {
	Rule
	matched  int
	faulted  int
	accNum   int // integer Bresenham accumulator (thousandths of a call)
	ratioNum int // Ratio quantized to thousandths (>=1 when Ratio > 0)
}

// RuleStatus is a rule snapshot with observability counters.
type RuleStatus struct {
	Rule
	Matched int `json:"matched"`
	Faulted int `json:"faulted"`
}

// Controller holds the active rule set. The zero value is usable (no rules =
// pass-through); a nil *Controller is also safe to call.
type Controller struct {
	mu    sync.Mutex
	rules []*compiledRule
}

// NewController returns an empty controller (no rules, pass-through until
// SetRules).
func NewController() *Controller { return &Controller{} }

// SetRules atomically replaces the rule set and resets all counters (a fresh
// rule set starts a fresh deterministic sequence). Returns a validation
// error describing the first invalid rule; on error the previous set is kept.
func (c *Controller) SetRules(rules []Rule) error {
	compiled := make([]*compiledRule, 0, len(rules))
	for i, r := range rules {
		if err := validateRule(i, r); err != nil {
			return err
		}
		if r.ID == "" {
			r.ID = fmt.Sprintf("rule-%d", i+1)
		}
		if r.ErrorCode == "" {
			r.ErrorCode = DefaultErrorCode
		}
		cr := &compiledRule{Rule: r}
		if cr.Ratio > 0 {
			// Quantize to thousandths and keep integer arithmetic in the
			// accumulator: float accumulation of 0.3 misses exact counts
			// (Bresenham needs an integer grid for deterministic drills).
			cr.ratioNum = int(math.Round(cr.Ratio * 1000))
			if cr.ratioNum < 1 {
				cr.ratioNum = 1
			}
		}
		compiled = append(compiled, cr)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rules = compiled
	return nil
}

// Clear removes every rule (and counters).
func (c *Controller) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rules = nil
}

// Statuses snapshots rules with counters.
func (c *Controller) Statuses() []RuleStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]RuleStatus, 0, len(c.rules))
	for _, r := range c.rules {
		out = append(out, RuleStatus{Rule: r.Rule, Matched: r.matched, Faulted: r.faulted})
	}
	return out
}

func validateRule(i int, r Rule) error {
	where := fmt.Sprintf("rules[%d]", i)
	if r.ID != "" {
		where = fmt.Sprintf("rules[%d](%s)", i, r.ID)
	}
	if strings.TrimSpace(r.FunctionID) == "" {
		return fmt.Errorf("%s: functionId is required (exact id or \"*\")", where)
	}
	switch r.Mode {
	case ModeError:
	case ModeSlow, ModeTimeout:
		if r.DelayMs <= 0 {
			return fmt.Errorf("%s: mode %s requires delayMs > 0", where, r.Mode)
		}
	case ModePartialSuccess:
		if r.ItemEveryN <= 0 && r.ItemRatio <= 0 && r.ItemPrefix == "" {
			return fmt.Errorf("%s: mode partial_success requires one of itemEveryN, itemRatio, itemPrefix", where)
		}
		if r.DelayMs > 0 {
			return fmt.Errorf("%s: mode partial_success does not take delayMs (call-level modes stay orthogonal)", where)
		}
	default:
		return fmt.Errorf("%s: unknown mode %q (error|slow|timeout|partial_success)", where, r.Mode)
	}
	if r.EveryN < 0 || r.ItemEveryN < 0 || r.FromCall < 0 || r.ToCall < 0 {
		return fmt.Errorf("%s: negative counts are invalid", where)
	}
	if r.Ratio < 0 || r.Ratio > 1 {
		return fmt.Errorf("%s: ratio must be in (0,1]", where)
	}
	if r.ItemRatio < 0 || r.ItemRatio > 1 {
		return fmt.Errorf("%s: itemRatio must be in (0,1]", where)
	}
	return nil
}

// Wrap wraps a handler with the call-level fault rules (error/slow/timeout).
// partial_success rules are ignored here — their effect is item-level via
// FaultItems. With no matching rule the handler runs unchanged.
func (c *Controller) Wrap(functionID string, h Handler) Handler {
	if c == nil {
		return h
	}
	return func(ctx context.Context, payload []byte) ([]byte, error) {
		rule := c.pickCallRule(functionID, payload)
		if rule == nil {
			return h(ctx, payload)
		}
		if rule.Mode == ModeError {
			c.record(rule)
			return nil, fmt.Errorf("%s", rule.ErrorCode)
		}
		res, err := h(ctx, payload)
		c.record(rule)
		if rule.Mode == ModeSlow || rule.Mode == ModeTimeout {
			wait := time.NewTimer(time.Duration(rule.DelayMs) * time.Millisecond)
			select {
			case <-wait.C:
			case <-ctx.Done():
				wait.Stop()
				// Caller deadline already elapsed (or the caller walked
				// away): the answer would never be read — return without
				// holding the goroutine for the full delay.
				return res, err
			}
		}
		return res, err
	}
}

// FaultItems returns id→errorCode for the batch items the partial_success
// rules mark as failing for functionID. nil/empty result = no injection.
// Consulted by store batch handlers inside the exactly-once mutation, so the
// partial application is committed with the call.
func (c *Controller) FaultItems(functionID string, ids []string) map[string]string {
	if c == nil || len(ids) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var out map[string]string
	anyFault := false
	for _, r := range c.rules {
		if r.Disabled || r.Mode != ModePartialSuccess || !matchFunction(r.FunctionID, functionID) {
			continue
		}
		r.matched++
		accNum := 0
		itemRatioNum := 0
		if r.ItemRatio > 0 {
			itemRatioNum = int(math.Round(r.ItemRatio * 1000))
			if itemRatioNum < 1 {
				itemRatioNum = 1
			}
		}
		for i, id := range ids {
			var hit bool
			switch {
			case r.ItemEveryN > 0:
				hit = (i+1)%r.ItemEveryN == 0
			case itemRatioNum > 0:
				accNum += itemRatioNum
				if accNum >= 1000 {
					accNum -= 1000
					hit = true
				}
			default: // ItemPrefix (validated non-empty)
				hit = strings.HasPrefix(id, r.ItemPrefix)
			}
			if hit {
				anyFault = true
				if out == nil {
					out = make(map[string]string, len(ids))
				}
				out[id] = r.ErrorCode
			}
		}
	}
	if anyFault {
		// Faulted counters for item rules track "this call injected at
		// least one failed item", keeping stats comparable across modes.
		for _, r := range c.rules {
			if !r.Disabled && r.Mode == ModePartialSuccess && matchFunction(r.FunctionID, functionID) {
				r.faulted++
			}
		}
	}
	return out
}

// pickCallRule evaluates call-level rules in order; the first that fires
// wins. Matched ordinals advance for every filter-passing call even when the
// window rejects it.
func (c *Controller) pickCallRule(functionID string, payload []byte) *compiledRule {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.rules) == 0 {
		return nil
	}
	var decoded map[string]any
	decodedTry := false
	for _, r := range c.rules {
		if r.Disabled || r.Mode == ModePartialSuccess || !matchFunction(r.FunctionID, functionID) {
			continue
		}
		if len(r.TargetMatch) > 0 {
			if !decodedTry {
				decodedTry = true
				_ = json.Unmarshal(payload, &decoded)
			}
			if !matchTarget(r.TargetMatch, decoded) {
				continue
			}
		}
		r.matched++
		if r.FromCall > 0 && r.matched < r.FromCall {
			continue
		}
		if r.ToCall > 0 && r.matched > r.ToCall {
			continue
		}
		if c.decideLocked(r) {
			return r
		}
	}
	return nil
}

func (c *Controller) decideLocked(r *compiledRule) bool {
	if r.EveryN > 0 {
		return r.matched%r.EveryN == 0
	}
	if r.ratioNum > 0 {
		r.accNum += r.ratioNum
		if r.accNum >= 1000 {
			r.accNum -= 1000
			return true
		}
		return false
	}
	return true
}

func (c *Controller) record(r *compiledRule) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r.faulted++
}

func matchFunction(pattern, functionID string) bool {
	return pattern == "*" || pattern == functionID
}

func matchTarget(want map[string]string, payload map[string]any) bool {
	for k, v := range want {
		if plainString(payload[k]) != v {
			return false
		}
	}
	return true
}

// plainString renders a decoded JSON scalar as a comparison string.
func plainString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return ""
		}
		return string(b)
	}
}
