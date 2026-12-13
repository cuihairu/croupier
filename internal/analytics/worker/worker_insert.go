package worker

import (
	"context"
	"encoding/json"
	"strings"

	chdriver "github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/cuihairu/croupier/internal/analytics/contract"
	"github.com/google/uuid"
)

func (w *Worker) insertEvent(ctx context.Context, m map[string]any, msgID string) error {
	return w.appendEventRow(ctx, msgID, eventRowArgs(m)...)
}

// eventRowArgs derives the insertEventsSQL column values from the raw wire
// payload map. Factored out for the DATA-053 retry path, which re-derives
// held rows from their wire payloads.
func eventRowArgs(m map[string]any) []any {
	// Minimal fields; props_json stays raw
	ts := normalizeTimestamp(asString(m, "ts"))
	game := asString(m, "game_id")
	env := asString(m, "env")
	uid := asString(m, "user_id")
	sid := asString(m, "session_id")
	evt := asString(m, "event")
	channel := asString(m, "channel")
	platform := asString(m, "platform")
	country := asString(m, "country")
	appv := asString(m, "app_version")
	eid := asString(m, "event_id")
	if _, err := uuid.Parse(eid); err != nil {
		// ClickHouse UUID column rejects empty/invalid values; producers that
		// do not assign event ids still get a dedup-key-grade identifier.
		// The fallback is a deterministic UUIDv5 over the payload fingerprint,
		// not a random id: a re-submitted batch or a redelivered stream
		// message re-inserts the identical fingerprint and therefore lands on
		// the same event_id, which is what the natural-key dedup contract
		// (worker_ack.go / worker_checkpoint.go) relies on.
		eid = deriveEventID(m)
	}
	propsBytes, _ := json.Marshal(m["props"]) // may be nil
	return []any{ts, game, env, uid, sid, evt, channel, platform, country, appv, eid, string(propsBytes)}
}

// eventIDDedupNamespace is the fixed UUIDv5 namespace for worker-derived
// event ids. A constant namespace keeps ids reproducible across processes,
// restarts and redelivery — the property random ids (the previous fallback)
// could never provide.
var eventIDDedupNamespace = uuid.NewSHA1(uuid.NameSpaceURL, []byte("croupier/analytics/event-id"))

// deriveEventID maps a payload fingerprint to a stable UUIDv5. Inputs are the
// raw wire values (not normalized), so re-parsing or re-submitting the same
// payload always yields the same id regardless of when the worker runs.
func deriveEventID(m map[string]any) string {
	props, _ := json.Marshal(m["props"]) // map keys marshal in sorted order
	fingerprint := strings.Join([]string{
		asString(m, "game_id"),
		asString(m, "env"),
		asString(m, "ts"),
		asString(m, "event"),
		asString(m, "user_id"),
		asString(m, "session_id"),
		asString(m, "event_id"),
		string(props),
	}, "\x1f")
	return uuid.NewSHA1(eventIDDedupNamespace, []byte(fingerprint)).String()
}

func (w *Worker) insertPayment(ctx context.Context, m map[string]any, msgID string) error {
	args, err := paymentRowArgs(m)
	if err != nil {
		return err
	}
	return w.appendPaymentRow(ctx, msgID, args...)
}

// paymentRowArgs derives the insertPaymentsSQL column values from the raw
// wire payload map. The exact integer amount parse (DATA-018) can reject the
// record; the error is the caller's dead-letter signal.
func paymentRowArgs(m map[string]any) ([]any, error) {
	ts := normalizeTimestamp(asString(m, "ts"))
	game := asString(m, "game_id")
	env := asString(m, "env")
	uid := asString(m, "user_id")
	oid := asString(m, "order_id")
	// Exact integer parse (DATA-018): no float64 conversion on the way in;
	// fractional/oversized/absent amounts error into the dead-letter path.
	amount, err := amountCentsUint64(m)
	if err != nil {
		return nil, err
	}
	curr := asString(m, "currency")
	status := asString(m, "status")
	channel := asString(m, "channel")
	platform := asString(m, "platform")
	country := asString(m, "country")
	region := asString(m, "region")
	city := asString(m, "city")
	product := asString(m, "product_id")
	reason := asString(m, "reason")
	return []any{ts, game, env, uid, oid, amount, curr, status, channel, platform, country, region, city, product, reason}, nil
}

func (w *Worker) ensureEventBatch(ctx context.Context) (chdriver.Batch, error) {
	w.batchMu.Lock()
	defer w.batchMu.Unlock()
	return w.ensureEventBatchLocked(ctx)
}

func (w *Worker) ensureEventBatchLocked(ctx context.Context) (chdriver.Batch, error) {
	if w.eventBatch != nil {
		return w.eventBatch, nil
	}
	batch, err := w.ch.PrepareBatch(ctx, insertEventsSQL)
	if err != nil {
		return nil, err
	}
	w.eventBatch = batch
	w.eventBatchRows = 0
	return batch, nil
}

func (w *Worker) ensurePaymentBatch(ctx context.Context) (chdriver.Batch, error) {
	w.batchMu.Lock()
	defer w.batchMu.Unlock()
	return w.ensurePaymentBatchLocked(ctx)
}

func (w *Worker) ensurePaymentBatchLocked(ctx context.Context) (chdriver.Batch, error) {
	if w.paymentBatch != nil {
		return w.paymentBatch, nil
	}
	batch, err := w.ch.PrepareBatch(ctx, insertPaymentsSQL)
	if err != nil {
		return nil, err
	}
	w.paymentBatch = batch
	w.paymentBatchRows = 0
	return batch, nil
}

// appendEventRow appends one row to the event batch and records the source
// message in eventAcks so it is ACKed only when the batch durably Send()s
// (ARCH-011). The msgID is the Redis stream message the row came from.
func (w *Worker) appendEventRow(ctx context.Context, msgID string, args ...any) error {
	w.batchMu.Lock()
	defer w.batchMu.Unlock()
	return w.appendEventRowLocked(ctx, msgID, args...)
}

// appendEventRowLocked is appendEventRow for callers already holding batchMu
// (the DATA-053 flush retry path).
func (w *Worker) appendEventRowLocked(ctx context.Context, msgID string, args ...any) error {
	batch, err := w.ensureEventBatchLocked(ctx)
	if err != nil {
		return err
	}
	if err := batch.Append(args...); err != nil {
		return err
	}
	w.eventBatchRows++
	w.eventAcks = append(w.eventAcks, ackRef{stream: w.streamEvents, id: msgID})
	if w.clickBatchSize > 0 && w.eventBatchRows >= w.clickBatchSize {
		return w.flushEventBatchLocked(ctx)
	}
	return nil
}

// appendPaymentRow appends one row to the payment batch and records the
// source message in paymentAcks so it is ACKed only when the batch durably
// Send()s (ARCH-011).
func (w *Worker) appendPaymentRow(ctx context.Context, msgID string, args ...any) error {
	w.batchMu.Lock()
	defer w.batchMu.Unlock()
	return w.appendPaymentRowLocked(ctx, msgID, args...)
}

// appendPaymentRowLocked is appendPaymentRow for callers already holding
// batchMu (the DATA-053 flush retry path).
func (w *Worker) appendPaymentRowLocked(ctx context.Context, msgID string, args ...any) error {
	batch, err := w.ensurePaymentBatchLocked(ctx)
	if err != nil {
		return err
	}
	if err := batch.Append(args...); err != nil {
		return err
	}
	w.paymentBatchRows++
	ref := ackRef{stream: w.streamPayments, id: msgID}
	if key, delta, ok := w.revenueDeltaFromPaymentArgsScoped(args); ok {
		ref.revKey = key
		ref.rev = delta
		if len(args) >= 8 {
			game, _ := args[1].(string)
			env, _ := args[2].(string)
			orderID, _ := args[4].(string)
			status, _ := args[7].(string)
			if canonical, valid := contract.NormalizePaymentStatus(status); valid && orderID != "" {
				ref.orderSet = "analytics:rev:orders:" + game + ":" + env
				ref.orderKey = orderID + "|" + canonical
			}
		}
	}
	w.paymentAcks = append(w.paymentAcks, ref)
	if w.clickBatchSize > 0 && w.paymentBatchRows >= w.clickBatchSize {
		return w.flushPaymentBatchLocked(ctx)
	}
	return nil
}
