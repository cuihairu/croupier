package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"time"
)

// HubConfig holds session data-plane parameters (backpressure and limits are
// all explicit and bounded — an unbounded buffer means unbounded memory,
// which the bastion session plane does not accept).
type HubConfig struct {
	// MaxSessions is the concurrent session limit (0 = 16). Excess sessions are
	// rejected ("session limit reached") through Broker.Refuse, which records
	// the rejection.
	MaxSessions int
	// InputQueue is the bounded terminal-input queue length (0 = 256 chunks).
	InputQueue int
	// InputWait is the maximum caller wait when the queue is full (0 = 2s;
	// on timeout ErrSessionBusy is returned — keystroke data is never silently
	// dropped, the caller backs off and retries).
	InputWait time.Duration
	// AttachTimeout is the per-write timeout for consumers (0 = 2s; on timeout
	// the slow consumer is evicted, with no impact on the session or archive).
	AttachTimeout time.Duration
	// CastChunk is the maximum bytes per asciicast output event (0 = 8KiB;
	// longer data is split into chunks — playback stays equivalent and per-line
	// memory remains bounded).
	CastChunk int
}

// withDefaults fills in default values (explicit copy; the input is unchanged).
func (c HubConfig) withDefaults() HubConfig {
	if c.MaxSessions <= 0 {
		c.MaxSessions = 16
	}
	if c.InputQueue <= 0 {
		c.InputQueue = 256
	}
	if c.InputWait <= 0 {
		c.InputWait = 2 * time.Second
	}
	if c.AttachTimeout <= 0 {
		c.AttachTimeout = 2 * time.Second
	}
	if c.CastChunk <= 0 {
		c.CastChunk = 8 * 1024
	}
	return c
}

// Hub is the session data plane: on top of the establishment chain (Broker,
// whose order is fixed) it manages the active session registry, bidirectional
// data flow, window resizing, content replay archives and disconnect cleanup.
//
//   - Three backpressure mechanisms: concurrency limit (admission rejection),
//     bounded input queue with timeout (ErrSessionBusy), and consumer write
//     timeout with eviction (a slow consumer cannot stall the session or pumps).
//   - A single cleanup convergence point (closeOnce): whichever comes first —
//     remote EOF, local Close, Hub.Close, or a broken archive — triggers it,
//     idempotently. Hub deregistration, input queue closure, terminal
//     disconnection, asciicast finalization, the end archive and the
//     end-of-session audit all happen here.
type Hub struct {
	broker  *Broker
	rec     *Recorder // nil = no session start/end metadata archive (audit still has the execlog trail)
	castDir string
	cfg     HubConfig
	log     *slog.Logger
	now     func() time.Time

	mu   sync.Mutex
	live map[string]*LiveSession

	// endFn is the session finalization callback (AGENT-002 relay surface: an end
	// event is sent upstream to the server; fired exactly once from the single
	// cleanup point; nil = no callback).
	endFn func(sessionID, outcome string)
}

// NewHub wires the session plane. broker runs the full establishment chain
// (allowlist → audit admission → Open); castDir is the directory for content
// replay archives; rec handles start/end metadata (may be nil = audit only,
// no archive).
func NewHub(broker *Broker, rec *Recorder, castDir string, cfg HubConfig, log *slog.Logger) *Hub {
	if log == nil {
		log = slog.Default()
	}
	return &Hub{
		broker:  broker,
		castDir: castDir,
		cfg:     cfg.withDefaults(),
		log:     log,
		now:     time.Now,
		live:    make(map[string]*LiveSession),
		rec:     rec,
	}
}

// Open runs the full establishment chain and attaches the data plane:
// admission limit → Broker (validation → allowlist → audit admission →
// channel Open) → open the content archive → start the data pumps. If the
// archive cannot be opened, the replay trail is broken and the session is
// refused (audit already recorded success, so Refuse semantics append an end
// row; see the cast-failure branch comment).
func (h *Hub) Open(ctx context.Context, req SessionRequest) (*LiveSession, error) {
	if h.broker == nil {
		return nil, errors.New("session: hub broker not wired")
	}
	h.mu.Lock()
	if len(h.live) >= h.cfg.MaxSessions {
		h.mu.Unlock()
		h.broker.Refuse(req, "session limit reached")
		return nil, errors.New("session: session limit reached")
	}
	h.mu.Unlock()

	sess, err := h.broker.OpenSession(ctx, req)
	if err != nil {
		return nil, err
	}
	// The session id comes from the establishment chain (Broker generates one when
	// the request leaves it empty).
	id := sess.ID()
	term, ok := sess.(Terminal)
	if !ok {
		// The channel has no terminal surface (e.g. a guacd pre-batch placeholder) —
		// establishment already admitted it, so here we can only reject the data
		// plane and append an end row; we must not pretend it is interactive.
		_ = sess.Close()
		h.broker.RecordEnd(id, req.Operator, "no-terminal-channel", 0)
		return nil, fmt.Errorf("session: channel %s has no terminal surface", h.broker.Channel())
	}

	// Content replay archive (audit-first content surface: if it cannot be opened
	// the replay trail is broken and the session is refused).
	cols, rows := req.Cols, req.Rows
	if cols <= 0 {
		cols = DefaultCols
	}
	if rows <= 0 {
		rows = DefaultRows
	}
	if err := ValidateWindow(cols, rows); err != nil {
		_ = sess.Close()
		h.broker.RecordEnd(id, req.Operator, "bad-window", 0)
		return nil, err
	}
	started := h.now()
	cast, err := OpenCast(h.castDir, id, CastHeader{
		Version:   2,
		Width:     cols,
		Height:    rows,
		Timestamp: started.Unix(),
		Title:     fmt.Sprintf("%s@%s:%d", req.Operator, req.Host, req.Port),
		Env:       map[string]string{"SHELL": "/bin/sh", "TERM": sshTerm},
	}, started)
	if err != nil {
		_ = sess.Close()
		h.broker.RecordEnd(id, req.Operator, "cast-open-failed", 0)
		return nil, err
	}

	ls := &LiveSession{
		hub: h,
		meta: SessionMeta{
			SessionID:     id,
			Protocol:      string(req.Protocol),
			Host:          req.Host,
			Port:          req.Port,
			Operator:      req.Operator,
			Channel:       h.broker.Channel(),
			StartedUnixMs: started.UnixMilli(),
		},
		term:      term,
		cast:      cast,
		started:   started,
		inputCh:   make(chan []byte, h.cfg.InputQueue),
		done:      make(chan struct{}),
		consumers: make(map[int64]*consumer),
	}
	h.mu.Lock()
	h.live[id] = ls
	h.mu.Unlock()

	ls.startPumps()
	go ls.watch()
	h.log.Info("devops session opened", "sessionId", id,
		"operator", req.Operator, "target", fmt.Sprintf("%s:%d", req.Host, req.Port),
		"channel", ls.meta.Channel, "window", fmt.Sprintf("%dx%d", cols, rows))
	return ls, nil
}

// Get looks up an active session.
func (h *Hub) Get(sessionID string) (*LiveSession, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ls, ok := h.live[sessionID]
	return ls, ok
}

// List returns a snapshot of active sessions (used by the relay to reattach
// output after reconnecting; order is not guaranteed).
func (h *Hub) List() []*LiveSession {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*LiveSession, 0, len(h.live))
	for _, ls := range h.live {
		out = append(out, ls)
	}
	return out
}

// SetEndCallback wires the session finalization callback (AGENT-002 relay
// surface: sessionID/outcome; fired exactly once from the single cleanup
// point; nil = no callback). Callback failures do not affect cleanup.
func (h *Hub) SetEndCallback(fn func(sessionID, outcome string)) {
	h.mu.Lock()
	h.endFn = fn
	h.mu.Unlock()
}

// endCallback reads a snapshot of the finalization callback.
func (h *Hub) endCallback() func(sessionID, outcome string) {
	h.mu.Lock()
	fn := h.endFn
	h.mu.Unlock()
	return fn
}

// Count returns the number of active sessions.
func (h *Hub) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.live)
}

// Close finalizes all active sessions (called when the runner shuts down).
func (h *Hub) Close() error {
	h.mu.Lock()
	sessions := make([]*LiveSession, 0, len(h.live))
	for _, ls := range h.live {
		sessions = append(sessions, ls)
	}
	h.mu.Unlock()
	var firstErr error
	for _, ls := range sessions {
		if err := ls.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// remove drops the registry entry (called only from the cleanup point).
func (h *Hub) remove(ls *LiveSession) {
	h.mu.Lock()
	delete(h.live, ls.meta.SessionID)
	h.mu.Unlock()
}

// LiveSession is one active interactive session: the SSH three-way data
// stream plus the replay archive and consumer fan-out.
type LiveSession struct {
	hub     *Hub
	meta    SessionMeta
	term    Terminal
	cast    *CastWriter
	started time.Time

	inputCh   chan []byte
	pumpWG    sync.WaitGroup
	done      chan struct{}
	closeOnce onceErr

	// pendOutcome/pendCause are set by a pump on fatal conditions via
	// triggerCleanup (cast-broken / stdin closed). When watch() finalizes, a
	// pump-supplied outcome takes precedence — pumps cannot call cleanup
	// directly (cleanup waits on pumpWG, which would deadlock on the calling
	// pump); they only tear down the terminal so watch() can finalize.
	pendMu      sync.Mutex
	pendOutcome string
	pendCause   error
	pendSet     bool

	conMu     sync.Mutex
	consumers map[int64]*consumer
	nextConID int64
}

// consumer is a data-plane consumer (a write sink on the dashboard/relay side).
type consumer struct {
	id      int64
	w       io.Writer
	timeout time.Duration
	mu      sync.Mutex
	evicted bool
	// cancelW is an optional low-level write cancellation surface: on the timeout
	// path, SetWriteDeadline(past) makes a blocked Write fail immediately so the
	// writing goroutine does not linger forever (C-027).
	cancelW interface{ SetWriteDeadline(time.Time) error }
}

// ID returns the session id.
func (ls *LiveSession) ID() string { return ls.meta.SessionID }

// Meta returns the session start/end metadata (snapshot of the started state).
func (ls *LiveSession) Meta() SessionMeta { return ls.meta }

// Write sends terminal input (keystroke data). Bounded queue with bounded
// wait: on a full queue and timeout, ErrSessionBusy is returned (the caller
// backs off and retries; keystroke data is never silently dropped). Writes to
// an already finalized session are rejected.
func (ls *LiveSession) Write(p []byte) error {
	select {
	case <-ls.done:
		return errors.New("session: session closed")
	default:
	}
	if len(p) == 0 {
		return nil
	}
	buf := make([]byte, len(p))
	copy(buf, p)
	select {
	case ls.inputCh <- buf:
		return nil
	case <-ls.done:
		return errors.New("session: session closed")
	case <-time.After(ls.hub.cfg.InputWait):
		return ErrSessionBusy
	}
}

// Resize adjusts the remote pty window and records an archive event so the
// replay follows along.
func (ls *LiveSession) Resize(cols, rows int) error {
	select {
	case <-ls.done:
		return errors.New("session: session closed")
	default:
	}
	if err := ls.term.Resize(cols, rows); err != nil {
		return err
	}
	ls.cast.Resize(cols, rows)
	return nil
}

// Attach adds a data-plane consumer (the hook point for server relay/dashboard
// wiring in a later batch; this batch uses it directly in tests and local
// consumption). Returns detach (idempotent). Consumers that time out on
// writes are evicted (returns false); the session and archive are unaffected.
func (ls *LiveSession) Attach(w io.Writer) (detach func(), ok bool) {
	ls.conMu.Lock()
	defer ls.conMu.Unlock()
	select {
	case <-ls.done:
		return func() {}, false
	default:
	}
	c := &consumer{id: ls.nextConID, w: w, timeout: ls.hub.cfg.AttachTimeout}
	if dw, ok := w.(interface{ SetWriteDeadline(time.Time) error }); ok {
		c.cancelW = dw
	}
	ls.nextConID++
	ls.consumers[c.id] = c
	id := c.id
	return func() {
		ls.conMu.Lock()
		defer ls.conMu.Unlock()
		if c, exist := ls.consumers[id]; exist {
			c.evicted = true
			delete(ls.consumers, id)
		}
	}, true
}

// CastPath returns the replay archive path (for ops spot checks/uploads).
func (ls *LiveSession) CastPath() string {
	return filepath.Join(ls.hub.castDir, castFileName(ls.meta.SessionID))
}

// CastStats holds archive finalization statistics (carried in the end archive row).
type CastStats struct {
	File   string
	Events int
	Bytes  int64
	Err    error
}

// Close disconnects explicitly (operator action/shutdown; idempotent) and
// triggers the entire disconnect-cleanup chain.
func (ls *LiveSession) Close() error {
	return ls.cleanup("closed", nil)
}

// watch monitors for disconnects and finalizes when the remote session ends
// (EOF/exit/error). On fatal conditions (broken cast / broken stdin) a pump
// must not call cleanup directly — cleanup waits on pumpWG and would
// deadlock on the calling pump. Pumps call triggerCleanup instead, tearing
// down the terminal so this function finalizes, and pre-setting the outcome.
func (ls *LiveSession) watch() {
	exit, err := ls.term.Wait()
	outcome := "eof"
	if err != nil {
		outcome = "error"
	}
	cause := err
	// A pump-supplied outcome takes precedence (cast-broken / broken stdin is more
	// accurate than Wait's eof).
	ls.pendMu.Lock()
	if ls.pendSet {
		outcome = ls.pendOutcome
		cause = ls.pendCause
	}
	ls.pendMu.Unlock()
	_ = exit
	_ = ls.cleanup(outcome, cause)
}

// triggerCleanup is the deadlock-free entry point for pump fatal conditions:
// record outcome/cause → close the terminal (tear down the pipe so other
// pumps finish at EOF and Wait returns to wake watch) → return immediately.
// Never call cleanup directly (cleanup waits on the calling pump via
// pumpWG.Wait). watch() and Close() go through cleanup.
func (ls *LiveSession) triggerCleanup(outcome string, cause error) {
	ls.pendMu.Lock()
	if !ls.pendSet {
		ls.pendOutcome = outcome
		ls.pendCause = cause
		ls.pendSet = true
	}
	ls.pendMu.Unlock()
	_ = ls.term.Close()
}

// cleanup is the single disconnect-cleanup convergence point (idempotent):
// drop registry → close terminal/queue → drain pumps → finalize archive →
// write the end archive row → audit session end. outcome ∈ closed|eof|error|
// cast-broken。
func (ls *LiveSession) cleanup(outcome string, cause error) error {
	return ls.closeOnce.Do(func() error {
		ls.hub.remove(ls)
		// Close the terminal first: tearing down the pipe lets input and output
		// pumps finish at EOF immediately.
		closeErr := ls.term.Close()
		close(ls.inputCh) // The input pump exits after draining any remaining data.
		ls.pumpWG.Wait()
		close(ls.done)
		// Evict all consumers (late fan-out writes no longer get through).
		ls.conMu.Lock()
		for id, c := range ls.consumers {
			c.evicted = true
			delete(ls.consumers, id)
		}
		ls.conMu.Unlock()

		castErr := ls.cast.Close()
		final := outcome
		if final == "eof" && castErr != nil {
			// A broken archive means incomplete playback; the end row records that truthfully.
			final = "cast-broken"
		}
		if ls.hub.rec != nil {
			_ = ls.hub.rec.EndStats(ls.meta.SessionID, final, CastStats{
				File:   ls.CastPath(),
				Events: ls.cast.Events(),
				Bytes:  ls.cast.written(),
			})
		}
		elapsed := ls.hub.now().Sub(ls.started).Milliseconds()
		ls.hub.broker.RecordEnd(ls.meta.SessionID, ls.meta.Operator, final, elapsed)
		if fn := ls.hub.endCallback(); fn != nil {
			fn(ls.meta.SessionID, final)
		}
		ls.hub.log.Info("devops session ended", "sessionId", ls.meta.SessionID,
			"operator", ls.meta.Operator, "outcome", final,
			"durationMs", elapsed, "castEvents", ls.cast.Events(),
			"castErr", castErrString(castErr), "cause", errorString(cause), "closeErr", errorString(closeErr))
		return closeErr
	})
}

func castErrString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// startPumps starts the two output pumps (stdout/stderr) and the input pump.
func (ls *LiveSession) startPumps() {
	ls.pumpWG.Add(3)
	go ls.outputPump("stdout", ls.term.Stdout())
	go ls.outputPump("stderr", ls.term.Stderr())
	go ls.inputPump()
}

// outputPump is the unidirectional output pump: terminal → asciicast events
// plus consumer fan-out. Cast writes are synchronous (archive integrity
// first); a broken cast means broken playback, so the session is finalized
// immediately (never continue without an archive).
func (ls *LiveSession) outputPump(name string, r io.Reader) {
	defer ls.pumpWG.Done()
	chunk := ls.hub.cfg.CastChunk
	buf := make([]byte, chunk)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			ls.cast.Output(buf[:n])
			if ls.cast.Err() != nil {
				// Archive broken (disk full/permissions): tear down the terminal so watch()
				// finalizes with cast-broken. Do not call cleanup directly — cleanup waits
				// on this pump via pumpWG.Wait and would deadlock.
				ls.triggerCleanup("cast-broken", ls.cast.Err())
				return
			}
			ls.fanOut(buf[:n])
		}
		if err != nil {
			if err != io.EOF {
				ls.hub.log.Debug("devops session output pump exit",
					"sessionId", ls.meta.SessionID, "stream", name, "error", err.Error())
			}
			return
		}
	}
}

// inputPump is the input pump: bounded queue → terminal stdin (SSH flow
// control provides natural backpressure; there is always a single writing
// goroutine, preserving io.Writer concurrency discipline).
func (ls *LiveSession) inputPump() {
	defer ls.pumpWG.Done()
	for chunk := range ls.inputCh {
		if _, err := ls.term.Stdin().Write(chunk); err != nil {
			// Broken stdin = dead session: tear down the terminal so watch() finalizes
			// (do not call cleanup directly, to avoid pumpWG.Wait deadlocking on this
			// pump).
			ls.triggerCleanup("error", err)
			return
		}
	}
}

// fanOut broadcasts to all consumers (per-write timeout; on timeout the
// consumer is evicted — slow consumers cannot stall the pump).
func (ls *LiveSession) fanOut(p []byte) {
	ls.conMu.Lock()
	consumers := make([]*consumer, 0, len(ls.consumers))
	for _, c := range ls.consumers {
		consumers = append(consumers, c)
	}
	ls.conMu.Unlock()
	for _, c := range consumers {
		c.write(p, ls)
	}
}

// write performs a consumer write with a timeout (on timeout or write error
// the consumer is evicted; the session and archive are unaffected).
func (c *consumer) write(p []byte, ls *LiveSession) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.evicted {
		return
	}
	done := make(chan error, 1)
	go func() {
		_, err := c.w.Write(p)
		done <- err
	}()
	timer := time.NewTimer(c.timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		if err != nil {
			ls.evict(c, "write error")
		}
	case <-timer.C:
		// C-027: on timeout, first cancel the underlying write (for writers that
		// support deadlines), then evict the consumer. Nothing can be done for an
		// uncancellable writer, but done still completes when the write returns; we
		// do one non-blocking read of done here so the blocked goroutine's channel
		// send is not left pending (the write has already returned).
		if c.cancelW != nil {
			_ = c.cancelW.SetWriteDeadline(time.Now())
		}
		ls.evict(c, "write timeout")
		select {
		case <-done:
			// The write returned (interrupted by the deadline or completed naturally); the
			// goroutine has finished.
		default:
			// The write is still blocked (uncancellable writer); the goroutine will send
			// on done after the write returns. done has capacity 1 so the send never
			// blocks and the goroutine does not leak the channel itself.
		}
	}
}

// evict removes a consumer (idempotent; the audit trail goes to the hub log,
// the session itself is unaffected).
func (ls *LiveSession) evict(c *consumer, why string) {
	ls.conMu.Lock()
	if _, exist := ls.consumers[c.id]; !exist {
		ls.conMu.Unlock()
		return
	}
	c.evicted = true
	delete(ls.consumers, c.id)
	ls.conMu.Unlock()
	ls.hub.log.Info("devops session consumer detached",
		"sessionId", ls.meta.SessionID, "reason", why)
}

// written returns the cumulative archive bytes (readable even after Close).
func (w *CastWriter) written() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.bytes
}
