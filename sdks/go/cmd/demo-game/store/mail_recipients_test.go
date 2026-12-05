package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/fault"
	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/store"
)

// DGR-005: per-recipient mail delivery credentials. The acceptance shape:
// N recipients, injected failures leave per-player failed rows, retry_failed
// redelivers exactly those players, delivered players never get a second
// credential, and the task's aggregate counters always equal the row counts.

func mustMailTask(t *testing.T, s *store.Store, targetIDs []string) string {
	t.Helper()
	payload := map[string]any{
		"type": "compensation", "receiverRange": "players",
		"targetPlayerIds": targetIDs, "perAmount": 100, "title": "ledger drill mail",
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.MailTaskCreate(context.Background(), raw)
	if err != nil {
		t.Fatalf("mail_task.create: %v", err)
	}
	var receipt map[string]any
	if err := json.Unmarshal(out, &receipt); err != nil {
		t.Fatal(err)
	}
	id, _ := receipt["id"].(string)
	if id == "" {
		t.Fatalf("mail_task.create returned no id: %s", out)
	}
	return id
}

func invokeMailSend(t *testing.T, s *store.Store, taskID string) map[string]any {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"id": taskID})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.MailTaskSend(context.Background(), raw)
	if err != nil {
		t.Fatalf("mail_task.send: %v", err)
	}
	var receipt map[string]any
	if err := json.Unmarshal(out, &receipt); err != nil {
		t.Fatalf("decode send receipt: %v (%s)", err, out)
	}
	return receipt
}

func invokeMailRetry(t *testing.T, s *store.Store, taskID string) (map[string]any, error) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"id": taskID})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.MailTaskRetryFailed(context.Background(), raw)
	if err != nil {
		return nil, err
	}
	var receipt map[string]any
	if err := json.Unmarshal(out, &receipt); err != nil {
		t.Fatalf("decode retry receipt: %v (%s)", err, out)
	}
	return receipt, nil
}

func mailRecipientsOf(t *testing.T, s *store.Store, extra map[string]any) []map[string]any {
	t.Helper()
	payload := map[string]any{"current": 1, "pageSize": 100}
	for k, v := range extra {
		payload[k] = v
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.MailTaskRecipients(context.Background(), raw)
	if err != nil {
		t.Fatalf("mail_task.recipients: %v", err)
	}
	var page map[string]any
	if err := json.Unmarshal(out, &page); err != nil {
		t.Fatalf("decode recipients page: %v (%s)", err, out)
	}
	items, ok := page["items"].([]any)
	if !ok {
		t.Fatalf("recipients page lacks items: %v", page)
	}
	rows := make([]map[string]any, 0, len(items))
	for _, it := range items {
		rows = append(rows, it.(map[string]any))
	}
	return rows
}

func mailTaskShape(t *testing.T, s *store.Store, taskID string) map[string]any {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"id": taskID})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.MailTaskGet(context.Background(), raw)
	if err != nil {
		t.Fatalf("mail_task.get: %v", err)
	}
	var task map[string]any
	if err := json.Unmarshal(out, &task); err != nil {
		t.Fatal(err)
	}
	return task
}

// mustTenRecipients builds the drill fixture: one compensation task aimed at
// exactly 10 fresh players.
func mustTenRecipients(t *testing.T, s *store.Store) (string, []string) {
	t.Helper()
	ids := make([]string, 0, 10)
	for i := 0; i < 10; i++ {
		ids = append(ids, mustPlayerCreate(t, s, fmt.Sprintf("mail-p%d", i)))
	}
	return mustMailTask(t, s, ids), ids
}

func TestMailSendDeliversPerRecipient(t *testing.T) {
	s := seededStore(t)
	taskID, ids := mustTenRecipients(t, s)

	receipt := invokeMailSend(t, s, taskID)
	if asInt(t, receipt, "attempted") != 10 || asInt(t, receipt, "delivered") != 10 || asInt(t, receipt, "failed") != 0 {
		t.Fatalf("send receipt wrong: %v", receipt)
	}

	rows := mailRecipientsOf(t, s, map[string]any{"taskId": taskID})
	if len(rows) != 10 {
		t.Fatalf("one credential row per recipient, got %d", len(rows))
	}
	seen := map[string]bool{}
	for _, r := range rows {
		pid, _ := r["playerId"].(string)
		if seen[pid] {
			t.Fatalf("duplicate credential row for %s: %v", pid, rows)
		}
		seen[pid] = true
		if r["status"] != "delivered" || r["sentAt"] == "" {
			t.Fatalf("delivered row wrong: %v", r)
		}
		if r["operationId"] == "" {
			t.Fatalf("credential row must reference its operation: %v", r)
		}
	}
	for _, id := range ids {
		if !seen[id] {
			t.Fatalf("recipient %s has no credential row", id)
		}
	}

	// Aggregates equal the row counts.
	task := mailTaskShape(t, s, taskID)
	if asInt(t, task, "sentCount") != 10 || asInt(t, task, "failedCount") != 0 || task["status"] != "sent" {
		t.Fatalf("aggregate counters must match rows: %v", task)
	}

	// Re-send converges: every player already delivered, nothing sendable.
	if _, err := invokeMailSendRaw(t, s, taskID); err == nil {
		t.Fatal("fully delivered task must refuse a re-send")
	}
}

// invokeMailSendRaw returns the raw error so guards can be asserted.
func invokeMailSendRaw(t *testing.T, s *store.Store, taskID string) (map[string]any, error) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"id": taskID})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.MailTaskSend(context.Background(), raw)
	if err != nil {
		return nil, err
	}
	var receipt map[string]any
	if err := json.Unmarshal(out, &receipt); err != nil {
		t.Fatal(err)
	}
	return receipt, nil
}

func TestMailSendPartialThenRetryExactlyOnce(t *testing.T) {
	s := seededStore(t)
	taskID, ids := mustTenRecipients(t, s)

	ctrl := fault.NewController()
	s.SetFaults(ctrl)
	// 10 candidates, every 3rd fails → exactly 3 failed (positions 3, 6, 9).
	if err := ctrl.SetRules([]fault.Rule{{
		ID: "mail-drill", FunctionID: "mail_task.send",
		Mode: fault.ModePartialSuccess, ItemEveryN: 3, ErrorCode: "simulated_delivery_failure",
	}}); err != nil {
		t.Fatal(err)
	}

	sendOp := "op-mail-send-1"
	rawSend, err := json.Marshal(map[string]any{"id": taskID, "operationId": sendOp})
	if err != nil {
		t.Fatal(err)
	}
	outSend, err := s.MailTaskSend(context.Background(), rawSend)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	var sendReceipt map[string]any
	if err := json.Unmarshal(outSend, &sendReceipt); err != nil {
		t.Fatal(err)
	}
	if asInt(t, sendReceipt, "delivered") != 7 || asInt(t, sendReceipt, "failed") != 3 {
		t.Fatalf("partial send receipt wrong: %v", sendReceipt)
	}
	wantFailed := map[string]bool{ids[2]: true, ids[5]: true, ids[8]: true}

	rows := mailRecipientsOf(t, s, map[string]any{"taskId": taskID})
	if len(rows) != 10 {
		t.Fatalf("10 rows after partial send, got %d", len(rows))
	}
	for _, r := range rows {
		pid, _ := r["playerId"].(string)
		if wantFailed[pid] {
			if r["status"] != "failed" || r["failReason"] != "simulated_delivery_failure" {
				t.Fatalf("expected failed row for %s: %v", pid, r)
			}
		} else if r["status"] != "delivered" {
			t.Fatalf("expected delivered row for %s: %v", pid, r)
		}
	}
	task := mailTaskShape(t, s, taskID)
	if asInt(t, task, "sentCount") != 7 || asInt(t, task, "failedCount") != 3 || task["status"] != "partial_failed" {
		t.Fatalf("aggregate counters must equal row counts: %v", task)
	}

	// Retry with the drill cleared: exactly the 3 failed players are
	// redelivered, the 7 delivered keep their original credential.
	retryOp := "op-mail-retry-1"
	rawRetry, err := json.Marshal(map[string]any{"id": taskID, "operationId": retryOp})
	if err != nil {
		t.Fatal(err)
	}
	ctrl.Clear()
	outRetry, err := s.MailTaskRetryFailed(context.Background(), rawRetry)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	var retryReceipt map[string]any
	if err := json.Unmarshal(outRetry, &retryReceipt); err != nil {
		t.Fatal(err)
	}
	if asInt(t, retryReceipt, "retried") != 3 || asInt(t, retryReceipt, "delivered") != 3 || asInt(t, retryReceipt, "failed") != 0 {
		t.Fatalf("retry receipt wrong: %v", retryReceipt)
	}

	rows = mailRecipientsOf(t, s, map[string]any{"taskId": taskID})
	if len(rows) != 10 {
		t.Fatalf("retry must not create rows, still 10, got %d", len(rows))
	}
	for _, r := range rows {
		pid, _ := r["playerId"].(string)
		if r["status"] != "delivered" {
			t.Fatalf("all rows delivered after retry: %v", r)
		}
		if wantFailed[pid] {
			if r["operationId"] != retryOp {
				t.Fatalf("redelivered %s must carry the retry credential: %v", pid, r)
			}
		} else if r["operationId"] != sendOp {
			t.Fatalf("originally delivered %s must keep its credential (no re-send): %v", pid, r)
		}
	}
	task = mailTaskShape(t, s, taskID)
	if asInt(t, task, "sentCount") != 10 || asInt(t, task, "failedCount") != 0 || task["status"] != "sent" {
		t.Fatalf("post-retry aggregates wrong: %v", task)
	}

	// Nothing left: another retry hits the no_failed_targets marker, a
	// re-send hits the convergence guard.
	if _, err := invokeMailRetry(t, s, taskID); err == nil {
		t.Fatal("fully delivered task must refuse further retries")
	}
}

func TestMailRetryFaultInjection(t *testing.T) {
	s := seededStore(t)
	taskID, _ := mustTenRecipients(t, s)

	ctrl := fault.NewController()
	s.SetFaults(ctrl)
	// First send fails every 3rd candidate; the retry pass fails every 2nd
	// remaining candidate before the drill clears.
	if err := ctrl.SetRules([]fault.Rule{{
		ID: "send-drill", FunctionID: "mail_task.send",
		Mode: fault.ModePartialSuccess, ItemEveryN: 3, ErrorCode: "send_failed",
	}}); err != nil {
		t.Fatal(err)
	}
	invokeMailSend(t, s, taskID)
	ctrl.Clear()

	if err := ctrl.SetRules([]fault.Rule{{
		ID: "retry-drill", FunctionID: "mail_task.retry_failed",
		Mode: fault.ModePartialSuccess, ItemEveryN: 2, ErrorCode: "retry_failed_too",
	}}); err != nil {
		t.Fatal(err)
	}
	receipt, err := invokeMailRetry(t, s, taskID)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if asInt(t, receipt, "delivered") != 2 || asInt(t, receipt, "failed") != 1 {
		t.Fatalf("retry must deliver 2 of 3 and fail 1: %v", receipt)
	}
	task := mailTaskShape(t, s, taskID)
	if asInt(t, task, "sentCount") != 9 || asInt(t, task, "failedCount") != 1 {
		t.Fatalf("aggregates after partial retry wrong: %v", task)
	}

	// The last straggler delivers once the drill clears; row count stays 10.
	ctrl.Clear()
	receipt, err = invokeMailRetry(t, s, taskID)
	if err != nil {
		t.Fatalf("second retry: %v", err)
	}
	if asInt(t, receipt, "retried") != 1 || asInt(t, receipt, "delivered") != 1 {
		t.Fatalf("second retry receipt wrong: %v", receipt)
	}
	if rows := mailRecipientsOf(t, s, map[string]any{"taskId": taskID}); len(rows) != 10 {
		t.Fatalf("row count must stay 10, got %d", len(rows))
	}
}

func TestMailRecipientsSurviveRestart(t *testing.T) {
	path := t.TempDir() + "/mail-demo.db"
	sb, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.NewStore("demo-game", "demo", sb)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := mustTenRecipients(t, s)
	ctrl := fault.NewController()
	s.SetFaults(ctrl)
	if err := ctrl.SetRules([]fault.Rule{{
		ID: "d", FunctionID: "mail_task.send",
		Mode: fault.ModePartialSuccess, ItemEveryN: 3, ErrorCode: "send_failed",
	}}); err != nil {
		t.Fatal(err)
	}
	invokeMailSend(t, s, taskID)
	_ = s.Close()

	sb2, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := store.NewStore("demo-game", "demo", sb2)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()

	rows := mailRecipientsOf(t, s2, map[string]any{"taskId": taskID})
	if len(rows) != 10 {
		t.Fatalf("credential rows lost across restart: %d", len(rows))
	}
	delivered := 0
	for _, r := range rows {
		switch r["status"] {
		case "delivered":
			delivered++
		case "failed":
			if r["failReason"] != "send_failed" {
				t.Fatalf("fail reason lost across restart: %v", r)
			}
		default:
			t.Fatalf("unexpected status after restart: %v", r)
		}
	}
	if delivered != 7 {
		t.Fatalf("delivered rows across restart: %d, want 7", delivered)
	}
	// Retry works on the restored rows.
	ctrl2 := fault.NewController()
	s2.SetFaults(ctrl2)
	receipt, err := invokeMailRetry(t, s2, taskID)
	if err != nil {
		t.Fatalf("retry after restart: %v", err)
	}
	if asInt(t, receipt, "retried") != 3 {
		t.Fatalf("retry after restart must target the 3 failed rows: %v", receipt)
	}
	task := mailTaskShape(t, s2, taskID)
	if asInt(t, task, "sentCount") != 10 || task["status"] != "sent" {
		t.Fatalf("post-restart aggregates wrong: %v", task)
	}
}

func TestMailRecipientsFiltersAndEnvelope(t *testing.T) {
	s := seededStore(t)
	taskID, _ := mustTenRecipients(t, s)
	ctrl := fault.NewController()
	s.SetFaults(ctrl)
	if err := ctrl.SetRules([]fault.Rule{{
		ID: "d", FunctionID: "mail_task.send",
		Mode: fault.ModePartialSuccess, ItemEveryN: 3, ErrorCode: "send_failed",
	}}); err != nil {
		t.Fatal(err)
	}
	invokeMailSend(t, s, taskID)

	if got := len(mailRecipientsOf(t, s, map[string]any{"taskId": taskID, "status": "failed"})); got != 3 {
		t.Fatalf("status=failed filter must return 3, got %d", got)
	}
	if got := len(mailRecipientsOf(t, s, map[string]any{"taskId": taskID, "status": "delivered"})); got != 7 {
		t.Fatalf("status=delivered filter must return 7, got %d", got)
	}
	if got := len(mailRecipientsOf(t, s, map[string]any{"taskId": "no-such-task"})); got != 0 {
		t.Fatalf("unknown task must return no rows, got %d", got)
	}

	// Pagination envelope.
	raw, err := json.Marshal(map[string]any{"taskId": taskID, "current": 2, "pageSize": 4})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.MailTaskRecipients(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	var page map[string]any
	if err := json.Unmarshal(out, &page); err != nil {
		t.Fatal(err)
	}
	if asInt(t, page, "total") != 10 || asInt(t, page, "page") != 2 || asInt(t, page, "pageSize") != 4 {
		t.Fatalf("recipients envelope wrong: %v", page)
	}
	if items := page["items"].([]any); len(items) != 4 {
		t.Fatalf("pageSize 4 must cap items, got %d", len(items))
	}

	// Seed fixtures keep aggregate-only shape: no recipient rows until a
	// per-recipient send runs on the task.
	if got := len(mailRecipientsOf(t, s, map[string]any{"taskId": "task-mail-1001"})); got != 0 {
		t.Fatalf("seeded task must start with no credential rows, got %d", got)
	}
}
