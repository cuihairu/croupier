package healthprobe

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Protocol adaptation skeleton (agent-health-recovery-review §5.5 layer 2): declarative multi-step interaction runtime.
// Responsibilities = connection lifecycle, step advancement, phase markers, expectation matching, result semantics, transport-layer retry;
// game protocol knowledge never enters this layer (one adapter per game = layer 3, see games/ and RegisterGameProtocol).
//
// The kernel is the single failure-counting authority: ProtocolChecker only implements the Checker contract; failure threshold/debounce/
// window/uplink are all reused from Probe; the skeleton must not hold its own counter or state machine.
const (
	// DefaultStepTimeout default per-step timeout (§5.5.1: Timeout<=0 uses the default 5s).
	DefaultStepTimeout = 5 * time.Second
	// DefaultDialTimeout default dial timeout (aligned with the TCP target factory default of 2s).
	DefaultDialTimeout = 2 * time.Second
)

// StepExpect step expectation: byte-level matching; three forms cover static private protocol handshakes (§5.5.1 contract).
// When multiple forms are specified, all must match (AND). Encryption, compression, challenge-response cannot be
// expressed -> upgrade to a layer 3 code adapter; the skeleton does not embed crypto primitives.
//
// Byte fields have two forms: Contains/Prefix for programmatic construction; the config surface (YAML/JSON)
// uses containsHex/prefixHex hex strings (yaml's default encoding for []byte is base64, unfriendly to
// operators writing handshake magic numbers); the factory normalizes into byte fields, double-write is an error.
type StepExpect struct {
	Contains    []byte `json:"contains,omitempty" yaml:"contains,omitempty"`
	Prefix      []byte `json:"prefix,omitempty" yaml:"prefix,omitempty"`
	ContainsHex string `json:"containsHex,omitempty" yaml:"containsHex,omitempty"`
	PrefixHex   string `json:"prefixHex,omitempty" yaml:"prefixHex,omitempty"`
	Regexp      string `json:"regexp,omitempty" yaml:"regexp,omitempty"`
}

// StepSpec one step: what to send, what to wait for, how long to wait. Name = phase marker (goes into
// Result.Details and LastReason); Send empty = pure wait (receive only); Expect empty = any response passes.
// Send/SendHex dual forms same as StepExpect (config surface uses sendHex).
type StepSpec struct {
	Name    string        `json:"name,omitempty" yaml:"name,omitempty"`
	Send    []byte        `json:"send,omitempty" yaml:"send,omitempty"`
	SendHex string        `json:"sendHex,omitempty" yaml:"sendHex,omitempty"`
	Expect  StepExpect    `json:"expect,omitempty" yaml:"expect,omitempty"`
	Timeout time.Duration `json:"timeout,omitempty" yaml:"timeout,omitempty"` // <=0 uses DefaultStepTimeout
}

// ProtocolChecker skeleton body: implements Checker — one Check = new connection, run all steps,
// close connection (rule 1: no session reuse across Checks, stateless). Error strings carry the
// phase marker (protocol failed at step 2 (login): ...) into Window.LastReason; the phase marker
// is also exported via Details (Detailing): phase=login, step=2/5, reconnect=1.
type ProtocolChecker struct {
	Address     string // host:port (L2 v1 TCP only; HTTP goes to HTTPChecker)
	Steps       []StepSpec
	DialTimeout time.Duration // dial timeout; <=0 uses DefaultDialTimeout (config side takes target.timeout)

	// dialer optional injection (for tests; nil in production). The skeleton only offers dialer injection — an
	// injected net.Conn already gives full control over read/write behavior, no separate Reader injection point.
	dialer func(ctx context.Context, network, addr string) (net.Conn, error)

	mu      sync.Mutex
	lastRun map[string]string // details of the most recent Check (Details outlet)
}

// NewProtocolChecker constructs a declarative protocol probe; step names, hex config fields and regexps
// are validated at construction (config fail-fast, bad config is not left to fail repeatedly during probing).
func NewProtocolChecker(address string, steps []StepSpec, dialTimeout time.Duration) (*ProtocolChecker, error) {
	if strings.TrimSpace(address) == "" {
		return nil, fmt.Errorf("protocol checker: address required")
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("protocol checker: at least one step required")
	}
	normalized := make([]StepSpec, len(steps))
	for i, s := range steps {
		ns, err := normalizeStepSpec(s)
		if err != nil {
			return nil, fmt.Errorf("protocol checker: step %d: %w", i+1, err)
		}
		normalized[i] = ns
	}
	return &ProtocolChecker{Address: address, Steps: normalized, DialTimeout: dialTimeout}, nil
}

// normalizeStepSpec normalizes one step: hex config fields are decoded into byte fields (double-write
// is an error), step name and regexp validated. Done once at construction, zero parsing cost on the probe path.
func normalizeStepSpec(s StepSpec) (StepSpec, error) {
	if strings.TrimSpace(s.Name) == "" {
		return s, fmt.Errorf("name required (phase marker)")
	}
	if h := strings.TrimSpace(s.SendHex); h != "" {
		if len(s.Send) > 0 {
			return s, fmt.Errorf("(%s): send and sendHex are mutually exclusive", s.Name)
		}
		b, err := hex.DecodeString(h)
		if err != nil {
			return s, fmt.Errorf("(%s): invalid sendHex: %w", s.Name, err)
		}
		s.Send, s.SendHex = b, ""
	}
	e := &s.Expect
	if h := strings.TrimSpace(e.ContainsHex); h != "" {
		if len(e.Contains) > 0 {
			return s, fmt.Errorf("(%s): contains and containsHex are mutually exclusive", s.Name)
		}
		b, err := hex.DecodeString(h)
		if err != nil {
			return s, fmt.Errorf("(%s): invalid containsHex: %w", s.Name, err)
		}
		e.Contains, e.ContainsHex = b, ""
	}
	if h := strings.TrimSpace(e.PrefixHex); h != "" {
		if len(e.Prefix) > 0 {
			return s, fmt.Errorf("(%s): prefix and prefixHex are mutually exclusive", s.Name)
		}
		b, err := hex.DecodeString(h)
		if err != nil {
			return s, fmt.Errorf("(%s): invalid prefixHex: %w", s.Name, err)
		}
		e.Prefix, e.PrefixHex = b, ""
	}
	if e.Regexp != "" {
		if _, err := regexp.Compile(e.Regexp); err != nil {
			return s, fmt.Errorf("(%s): invalid regexp: %w", s.Name, err)
		}
	}
	return s, nil
}

// Check implements Checker: new connection -> step-by-step send/receive -> match -> close connection.
func (c *ProtocolChecker) Check(ctx context.Context) error {
	details := map[string]string{"probeType": "protocol", "address": c.Address}
	defer func() {
		c.mu.Lock()
		c.lastRun = details
		c.mu.Unlock()
	}()

	// Rule 4: transport-layer retry is limited to a single retry for transient errors during dial (no bytes sent yet).
	conn, retried, dialErr := c.dial(ctx)
	if retried {
		details["reconnect"] = "1"
	}
	if conn == nil {
		details["phase"] = "dial"
		return fmt.Errorf("dial tcp %s: %w", c.Address, dialErr)
	}
	defer func() { _ = conn.Close() }()

	for i, step := range c.Steps {
		stepTimeout := step.Timeout
		if stepTimeout <= 0 {
			stepTimeout = DefaultStepTimeout
		}
		if err := c.runStep(ctx, conn, step, stepTimeout); err != nil {
			// Rules 2/3: phase marker goes into the error string (-> LastReason) and Details. No retry
			// mid-handshake (non-idempotent: half-login state); failure fails the whole Check.
			details["phase"] = step.Name
			details["step"] = fmt.Sprintf("%d/%d", i+1, len(c.Steps))
			return fmt.Errorf("protocol failed at step %d (%s): %w", i+1, step.Name, err)
		}
	}
	details["phase"] = "done"
	details["step"] = fmt.Sprintf("%d/%d", len(c.Steps), len(c.Steps))
	return nil
}

// Details implements Detailing: phase marker details of the most recent Check (ProbeOnce writes
// to Result.Details as soon as detected, then uplinks with failure details). Before any Check,
// only the probe config surface is present (no phase).
func (c *ProtocolChecker) Details() map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]string{"probeType": "protocol", "address": c.Address}
	for k, v := range c.lastRun {
		out[k] = v
	}
	return out
}

// dial connects: single retry on transient failure (rule 4). retried=true means a retry happened
// (success or not); caller records reconnect=1; err is the final failure reason (from the retry if retried).
func (c *ProtocolChecker) dial(ctx context.Context) (net.Conn, bool, error) {
	dial := c.dialer
	if dial == nil {
		d := &net.Dialer{Timeout: c.dialTimeout()}
		dial = d.DialContext
	}
	conn, err := dial(ctx, "tcp", c.Address)
	if err == nil {
		return conn, false, nil
	}
	if ctx.Err() != nil {
		return nil, false, err // caller cancellation is not a transient error; retry would only increase cancel latency
	}
	conn, err = dial(ctx, "tcp", c.Address)
	if err != nil {
		return nil, true, err
	}
	return conn, true, nil
}

func (c *ProtocolChecker) dialTimeout() time.Duration {
	if c.DialTimeout > 0 {
		return c.DialTimeout
	}
	return DefaultDialTimeout
}

// runStep executes one step: Send (if any) -> stream reads until match or timeout/EOF.
// Expectation matching is byte-level only (rule 5): Contains/Prefix/Regexp judged over the
// full buffer, AND when multiple forms are given. Empty expectation = any >=1 byte received passes.
// Each step's read buffer is independent (leftover bytes do not carry across steps — multi-packet protocols are layer 3).
func (c *ProtocolChecker) runStep(ctx context.Context, conn net.Conn, step StepSpec, stepTimeout time.Duration) error {
	deadline := time.Now().Add(stepTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d // tighter of the two wins when the caller ctx expires earlier
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return fmt.Errorf("set deadline: %w", err)
	}
	if len(step.Send) > 0 {
		if _, err := conn.Write(step.Send); err != nil {
			return fmt.Errorf("write %d bytes: %w", len(step.Send), err)
		}
	}
	matcher, err := newStepMatcher(step.Expect)
	if err != nil {
		return err
	}
	buf := make([]byte, 0, 512)
	tmp := make([]byte, 4096)
	for {
		n, rerr := conn.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			if matcher(buf) {
				return nil
			}
		}
		if rerr != nil {
			// timeout/EOF are both terminal: no more bytes can arrive, report the current buffer state.
			if isTimeoutErr(rerr) {
				if len(buf) == 0 {
					return fmt.Errorf("timeout waiting for response")
				}
				return fmt.Errorf("timeout waiting for match (got %d bytes: %q)", len(buf), clipBytes(buf))
			}
			if errors.Is(rerr, io.EOF) {
				if len(buf) == 0 {
					return fmt.Errorf("connection closed without response")
				}
				return fmt.Errorf("connection closed while waiting (got %d bytes: %q)", len(buf), clipBytes(buf))
			}
			return fmt.Errorf("read: %w", rerr)
		}
	}
}

// stepMatcher returns a full-buffer matcher function; an invalid regexp fails at probe time (config path already rejected at construction).
func newStepMatcher(e StepExpect) (func([]byte) bool, error) {
	var re *regexp.Regexp
	if e.Regexp != "" {
		var err error
		re, err = regexp.Compile(e.Regexp)
		if err != nil {
			return nil, fmt.Errorf("invalid regexp: %w", err)
		}
	}
	return func(buf []byte) bool {
		if len(e.Contains) > 0 && !bytes.Contains(buf, e.Contains) {
			return false
		}
		if len(e.Prefix) > 0 && !bytes.HasPrefix(buf, e.Prefix) {
			return false
		}
		if re != nil && !re.Match(buf) {
			return false
		}
		// All forms empty = any response passes (caller guarantees buf is non-empty).
		return true
	}, nil
}

// isTimeoutErr detects read timeout: net.Error with Timeout()=true (read failures triggered
// via deadline by os.ErrDeadlineExceeded also implement that interface; unified interface check instead of error string matching).
func isTimeoutErr(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// clipBytes keeps at most 64 bytes of evidence in diagnostics, preventing large responses from flooding LastReason.
func clipBytes(buf []byte) []byte {
	if len(buf) > 64 {
		return buf[:64]
	}
	return buf
}

// GameProtocolMaker game protocol adapter constructor (layer 3 entry point): builds
// a Checker from a target declaration. Adapter packages register in init(); assembly side blank-imports (db driver precedent).
type GameProtocolMaker func(t TargetConfig) (Checker, error)

var (
	gameProtocolMu     sync.RWMutex
	gameProtocolMakers = map[string]GameProtocolMaker{}
)

// RegisterGameProtocol registers a game protocol adapter (layer 3 entry point). Duplicate registration
// = assembly error, panic directly (same policy as database/sql driver registration). panic-ok: init-time
// registration invariant (CR-FIX-22 exemption list).
func RegisterGameProtocol(name string, maker GameProtocolMaker) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		panic("healthprobe: RegisterGameProtocol name is required")
	}
	if maker == nil {
		panic("healthprobe: RegisterGameProtocol maker is nil")
	}
	gameProtocolMu.Lock()
	defer gameProtocolMu.Unlock()
	if _, dup := gameProtocolMakers[name]; dup {
		// panic-ok: duplicate registration = assembly error, same policy as database/sql driver
		// registration (CR-FIX-22 exemption list).
		panic("healthprobe: RegisterGameProtocol called twice for " + name)
	}
	gameProtocolMakers[name] = maker
}

// RegisteredGameProtocols returns the registered game protocol names (for diagnostics).
func RegisteredGameProtocols() []string {
	gameProtocolMu.RLock()
	defer gameProtocolMu.RUnlock()
	out := make([]string, 0, len(gameProtocolMakers))
	for name := range gameProtocolMakers {
		out = append(out, name)
	}
	return out
}

func lookupGameProtocol(name string) (GameProtocolMaker, bool) {
	gameProtocolMu.RLock()
	defer gameProtocolMu.RUnlock()
	maker, ok := gameProtocolMakers[strings.ToLower(strings.TrimSpace(name))]
	return maker, ok
}
