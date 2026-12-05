package store

import (
	"context"
	"encoding/json"
	"fmt"
)

// DGR-006: the operation log. Every committed write execution appends one
// OpLogEntry keyed by its resolved operationId — exactly once, like the
// mutation itself (replays return the committed receipt and append nothing).
// The ops.query view joins the entry with the audit rows and credential rows
// (ledger / mail recipients / refund credentials) that reference the same
// operationId, giving GAME-010 audits one queryable timeline per operation.
//
// report.generate is not on this path: it is the single task-mode contract
// and the platform task layer owns its idempotency (documented boundary).

// opLogSummaryLimit caps the stored input summary; payloads beyond it are
// truncated markers, full inputs stay with the caller's request.
const opLogSummaryLimit = 512

// appendOpLogLocked records the committed execution of one write. Caller
// holds the write lock, after fn succeeded and before commit — a commit
// failure rolls the entry back with the snapshot. Audit records appended by
// this execution are patched to reference the operationId, so audit rows and
// the oplog entry share the join key.
func (s *Store) appendOpLogLocked(op opKey, begun *begunTx, m map[string]any, receipt any) {
	operationID := begun.key.OperationID

	// Audit rows land at the slice front (pushOpLocked prepends); everything
	// beyond the snapshot length was appended by this execution.
	var audit *OpRecord
	if fresh := len(s.opRecords) - len(begun.snapshot.opRecords); fresh > 0 {
		for i := 0; i < fresh; i++ {
			row := &s.opRecords[i]
			if row.OperationID == row.ID {
				// Unpatched record: stamp the owning operation. A row that
				// already carries a real operation id keeps it.
				row.OperationID = operationID
			}
			if audit == nil {
				audit = row
			}
		}
	}

	operator, target, result := "admin", receiptTarget(receipt), "success"
	if audit != nil {
		operator, target, result = audit.Operator, audit.Target, audit.Result
	}

	s.opLog = append(s.opLog, OpLogEntry{
		EntryID:      string(op) + ":" + operationID,
		Op:           string(op),
		OperationID:  operationID,
		Operator:     operator,
		Target:       target,
		Result:       result,
		InputSummary: inputSummary(m),
		At:           millisISO(nowMillis()),
	})
}

// receiptTarget picks the most specific object id from a receipt map.
// Handlers without an audit row (the player.* family) get their target this
// way; "" when the receipt exposes none.
func receiptTarget(receipt any) string {
	m, ok := receipt.(map[string]any)
	if !ok {
		return ""
	}
	for _, key := range []string{"id", "taskId", "orderNo", "playerId", "activityId", "reportId"} {
		if v, ok := m[key].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

// inputSummary serializes the input without the operationId key (it is the
// entry's own key) and truncates to opLogSummaryLimit.
func inputSummary(m map[string]any) string {
	trimmed := make(map[string]any, len(m))
	for k, v := range m {
		if k != "operationId" {
			trimmed[k] = v
		}
	}
	b, err := json.Marshal(trimmed)
	if err != nil {
		// Unreachable for decoded JSON values; keep the entry writable anyway.
		return ""
	}
	if len(b) > opLogSummaryLimit {
		return string(b[:opLogSummaryLimit]) + "…"
	}
	return string(b)
}

// OpLogList pages the operation log (oplog.list), newest first, with op and
// operationId filters. Entries exist only for writes executed on a binary
// that carries the oplog (documented boundary — no backfill of history).
func (s *Store) OpLogList(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	opFilter := valueString(m, "op")
	idFilter := valueString(m, "operationId")
	s.mu.RLock()
	defer s.mu.RUnlock()
	filtered := make([]OpLogEntry, 0, len(s.opLog))
	for i := len(s.opLog) - 1; i >= 0; i-- { // newest first
		e := s.opLog[i]
		if opFilter != "" && e.Op != opFilter {
			continue
		}
		if idFilter != "" && e.OperationID != idFilter {
			continue
		}
		filtered = append(filtered, e)
	}
	pp := newPageParams(m)
	return encodeJSON(collection(slicePage(filtered, pp), len(filtered), pp))
}

// OpsQuery is the authoritative per-operation view (ops.query): the oplog
// entry plus every audit row and credential row that references the
// operationId — the GAME-010 audit chain compares platform credentials
// against this timeline.
func (s *Store) OpsQuery(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	operationID := valueString(m, "operationId")
	if operationID == "" {
		return nil, fmt.Errorf("operation_required")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries := make([]OpLogEntry, 0, 1)
	for _, e := range s.opLog {
		if e.OperationID == operationID {
			entries = append(entries, e)
		}
	}
	audit := make([]OpRecord, 0, 1)
	for _, r := range s.opRecords {
		if r.OperationID == operationID {
			audit = append(audit, r)
		}
	}
	ledger := make([]BalanceEntry, 0, 1)
	for _, e := range s.ledger {
		if e.OperationID == operationID {
			ledger = append(ledger, e)
		}
	}
	mail := make([]MailRecipient, 0, 1)
	for _, r := range s.mailRecipients {
		if r.OperationID == operationID {
			mail = append(mail, r)
		}
	}
	refunds := make([]RefundCredential, 0, 1)
	for _, o := range s.orders {
		for _, r := range o.Refunds {
			if r.OperationID == operationID {
				refunds = append(refunds, r)
			}
		}
	}
	return encodeJSON(map[string]any{
		"operationId": operationID,
		"entries":     entries,
		"audit":       audit,
		"credentials": map[string]any{
			"ledger":         ledger,
			"mailRecipients": mail,
			"refunds":        refunds,
		},
	})
}
