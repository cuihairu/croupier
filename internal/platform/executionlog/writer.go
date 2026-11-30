// Package executionlog provides an asynchronous writer for execution traces (R1):
// payload-level request/response rows are persisted to execution_logs for later
// review.
//
// Write guarantees (fail-open):
//   - The caller's Log() never blocks: when the queue is full the entry is
//     dropped and counted (drops only raise a warning; the execution path is unaffected)
//   - A background goroutine persists batches; Stop flushes the queue
//   - Write failures are logged only, with no retry and no blocking
package executionlog

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/model"
	"gorm.io/gorm"
)

const (
	SourceInvoke    = "invoke"
	SourcePage      = "page"
	SourceExternal  = "external"   // public REST API (external_tokens token auth surface)
	SourceAgentExec = "agent_exec" // Agent remote command execution (ops exec, §10.7 audit prerequisite)
	// SourceProcessUpdate audits managed binary updates (§10.4 fingerprint hard
	// requirement: the primary durable query entry; input/result carry the full
	// old/new fingerprints and rollback traces).
	SourceProcessUpdate = "process_update"

	StatusOK   = "ok"
	StatusFail = "error"

	DefaultMaxPayloadBytes = 64 * 1024
	defaultQueueSize       = 4096
	defaultBatchSize       = 200
	defaultFlushInterval   = 2 * time.Second
)

// Entry is the trace payload of one execution.
type Entry struct {
	GameID     string
	Env        string
	Source     string
	FunctionID string
	PageKey    string
	BindingID  string
	Actor      string
	Route      string
	Status     string
	DurationMs int64
	TraceID    string
	// Request/Response hold arbitrary JSON values; both are masked and truncated
	// to the configured limit before writing.
	Request  interface{}
	Response interface{}
}

type Config struct {
	Enabled         bool
	MaxPayloadBytes int
	QueueSize       int
	BatchSize       int
	FlushInterval   time.Duration
	// Router is the per-game DB router for multiGame mode (resolves the physical
	// DB from the entry's game+env); when nil all traces go to the meta DB
	// (single-DB mode).
	Router DBRouter
}

// DBRouter is the minimal interface resolving the physical DB by (gameID, env)
// (production impl is *router.Router; tests inject an in-memory stand-in).
type DBRouter interface {
	Resolve(ctx context.Context, gameID, env string) (context.Context, *gorm.DB, error)
}

// Writer asynchronously persists execution_logs in batches.
type Writer struct {
	model     *model.ExecutionLogModel
	router    DBRouter
	ch        chan Entry
	batchSize int
	flush     time.Duration
	maxBytes  int
	dropped   atomic.Int64
	wg        sync.WaitGroup
	stopOnce  sync.Once
	stopCh    chan struct{}
}

func NewWriter(db *gorm.DB, cfg Config) *Writer {
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = defaultQueueSize
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = defaultBatchSize
	}
	if cfg.FlushInterval <= 0 {
		cfg.FlushInterval = defaultFlushInterval
	}
	if cfg.MaxPayloadBytes <= 0 {
		cfg.MaxPayloadBytes = DefaultMaxPayloadBytes
	}
	return &Writer{
		model:     model.NewExecutionLogModel(db),
		router:    cfg.Router,
		ch:        make(chan Entry, cfg.QueueSize),
		batchSize: cfg.BatchSize,
		flush:     cfg.FlushInterval,
		maxBytes:  cfg.MaxPayloadBytes,
		stopCh:    make(chan struct{}),
	}
}

// Log delivers an entry without blocking; a full queue drops and counts it.
// Callers short-circuit when enabled=false.
func (w *Writer) Log(entry Entry) {
	if w == nil {
		return
	}
	select {
	case w.ch <- entry:
	default:
		w.dropped.Add(1)
	}
}

// Dropped returns the cumulative number of dropped entries (for monitoring/self-checks).
func (w *Writer) Dropped() int64 {
	if w == nil {
		return 0
	}
	return w.dropped.Load()
}

// Run consumes the queue until Stop.
func (w *Writer) Run(ctx context.Context) {
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		batch := make([]model.ExecutionLog, 0, w.batchSize)
		flush := func() {
			if len(batch) == 0 {
				return
			}
			// multiGame: group by (game, env) and write each group to its own physical
			// DB; in single-DB mode router is nil and the whole batch goes to the meta DB.
			if w.router == nil {
				if err := w.model.CreateBatch(ctx, batch); err != nil {
					slog.WarnContext(ctx, "execution log batch write failed", "count", len(batch), "error", err)
				}
				batch = batch[:0]
				return
			}
			groups := make(map[string][]model.ExecutionLog)
			order := make([]string, 0)
			for _, item := range batch {
				key := item.GameID + "/" + item.Env
				if _, ok := groups[key]; !ok {
					order = append(order, key)
				}
				groups[key] = append(groups[key], item)
			}
			for _, key := range order {
				items := groups[key]
				parts := strings.SplitN(key, "/", 2)
				gctx, _, err := w.router.Resolve(ctx, parts[0], parts[1])
				if err != nil {
					slog.WarnContext(ctx, "execution log resolve game db failed",
						"gameId", parts[0], "env", parts[1], "count", len(items), "error", err)
					continue
				}
				if err := w.model.CreateBatch(gctx, items); err != nil {
					slog.WarnContext(ctx, "execution log batch write failed",
						"gameId", parts[0], "env", parts[1], "count", len(items), "error", err)
				}
			}
			batch = batch[:0]
		}
		ticker := time.NewTicker(w.flush)
		defer ticker.Stop()
		for {
			select {
			case entry := <-w.ch:
				batch = append(batch, w.toModel(entry))
				if len(batch) >= w.batchSize {
					flush()
				}
			case <-ticker.C:
				flush()
			case <-w.stopCh:
				// Flush the remainder
				for {
					select {
					case entry := <-w.ch:
						batch = append(batch, w.toModel(entry))
						if len(batch) >= w.batchSize {
							flush()
						}
					default:
						flush()
						return
					}
				}
			}
		}
	}()
}

// Stop stops consumption and flushes the queue; safe to call repeatedly.
func (w *Writer) Stop() {
	w.stopOnce.Do(func() {
		close(w.stopCh)
	})
	w.wg.Wait()
}

func (w *Writer) toModel(entry Entry) model.ExecutionLog {
	return model.ExecutionLog{
		GameID:         entry.GameID,
		Env:            entry.Env,
		Source:         entry.Source,
		FunctionID:     entry.FunctionID,
		PageKey:        entry.PageKey,
		BindingID:      entry.BindingID,
		Actor:          entry.Actor,
		Route:          entry.Route,
		Status:         entry.Status,
		DurationMs:     entry.DurationMs,
		TraceID:        entry.TraceID,
		RequestPayload: encodePayload(entry.Request, w.maxBytes),
		ResponseBody:   encodePayload(entry.Response, w.maxBytes),
		Truncated:      exceedsBytes(entry.Request, w.maxBytes) || exceedsBytes(entry.Response, w.maxBytes),
		CreatedAt:      time.Now().UTC(),
	}
}

// marshalPayload is the injectable seam for trace payload serialization
// (production impl is json.Marshal). normalizeJSON has already downgraded any
// input to plain JSON values, so its marshal-failure branch is reachable only
// through test injection.
var marshalPayload = json.Marshal

// encodePayload masks and then serializes; values over the limit are truncated
// to a JSON string summary (keeping the truncation marker).
func encodePayload(value interface{}, maxBytes int) model.JSON {
	if value == nil {
		return model.JSON("null")
	}
	masked := audit.MaskSensitiveValue(normalizeJSON(value))
	raw, err := marshalPayload(masked)
	if err != nil {
		return model.JSON(`{"logEncodeError":true}`)
	}
	if len(raw) > maxBytes {
		return model.JSON(`{"logTruncated":true,"bytes":` + strconv.Itoa(len(raw)) + `}`)
	}
	return model.JSON(raw)
}

func exceedsBytes(value interface{}, maxBytes int) bool {
	if value == nil {
		return false
	}
	raw, err := marshalPayload(audit.MaskSensitiveValue(normalizeJSON(value)))
	if err != nil {
		return false
	}
	return len(raw) > maxBytes
}

// normalizeJSON round-trips any value through JSON into map/slice scalar form so
// maskMap's recursive masking reaches nested fields; unserializable values are
// downgraded to their string form.
func normalizeJSON(value interface{}) interface{} {
	raw, err := json.Marshal(value)
	if err != nil {
		return map[string]interface{}{"logUnserializable": err.Error()}
	}
	var out interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]interface{}{"logUnserializable": err.Error()}
	}
	return out
}

// ctxSkipKey marks inner implementation calls so they are not traced again (the
// internal invoke of a page-bound execution is covered by the page source record).
type ctxSkipKey struct{}

// WithSkipContext marks invokes under this ctx as implementation details of an
// upper-level action, skipping tracing.
func WithSkipContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, ctxSkipKey{}, true)
}

// Skipped reports whether ctx carries the skip marker.
func Skipped(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	_, ok := ctx.Value(ctxSkipKey{}).(bool)
	return ok
}
