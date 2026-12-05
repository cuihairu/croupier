package store

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The 34 game functions, ported from examples/gameops-demo executors.go.
// Read handlers keep the original RLock bodies; every mutation routes through
// (*Store).write for exactly-once semantics. Guard chains, error strings,
// receipt shapes and the {items,total,page,pageSize} list envelope are
// contract surface — keep them byte-identical to gameops-demo.

type pageParams struct {
	current  int
	pageSize int
	value    map[string]any
}

func newPageParams(m map[string]any) pageParams {
	return pageParams{
		current:  valueInt(m, "current"),
		pageSize: valueInt(m, "pageSize"),
		value:    m,
	}
}

func (p pageParams) normalized() (int, int) {
	cur := p.current
	if cur < 1 {
		cur = 1
	}
	size := p.pageSize
	if size < 1 {
		size = 10
	}
	return cur, size
}

func (p pageParams) start() int {
	cur, size := p.normalized()
	return (cur - 1) * size
}

func (p pageParams) size() int {
	_, size := p.normalized()
	return size
}

func slicePage[T any](items []T, p pageParams) []T {
	start := p.start()
	if start >= len(items) {
		return []T{}
	}
	end := start + p.size()
	if end > len(items) {
		end = len(items)
	}
	return items[start:end]
}

func collection(items any, total int, p pageParams) map[string]any {
	cur, size := p.normalized()
	return map[string]any{"items": items, "total": total, "page": cur, "pageSize": size}
}

// --- player.* ---------------------------------------------------------------

func (s *Store) PlayerList(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	pp := newPageParams(m)
	filtered := make([]Player, 0, len(s.players))
	for _, p := range s.players {
		if q := valueString(m, "nickname"); q != "" && !strings.Contains(p.Nickname, q) {
			continue
		}
		if q := valueString(m, "status"); q != "" && p.Status != q {
			continue
		}
		filtered = append(filtered, p)
	}
	sortSliceBy(m, filtered)
	return encodeJSON(collection(slicePage(filtered, pp), len(filtered), pp))
}

func (s *Store) PlayerGet(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	p := s.playerByIDLocked(valueString(m, "id"))
	if p == nil {
		return []byte("null"), nil
	}
	return encodeJSON(*p)
}

func (s *Store) PlayerCreate(_ context.Context, payload []byte) ([]byte, error) {
	var newID, newServer string
	out, err := s.write(opPlayerCreate, payload, func(m map[string]any) (any, error) {
		maxID := 10000
		for _, p := range s.players {
			if n := atoi(p.ID); n > maxID {
				maxID = n
			}
		}
		id := intStr(maxID + 1)
		server := strOr(valueString(m, "serverId"), "s1")
		s.players = append([]Player{{
			ID:          id,
			Nickname:    strOr(valueString(m, "nickname"), "玩家"+id),
			Character:   strOr(valueString(m, "character"), "角色"+id),
			ServerID:    server,
			RoleID:      id, // created roles default to roleId == playerId, no account
			Level:       valueInt(m, "level"),
			VIP:         valueInt(m, "vip"),
			Status:      "active",
			BalanceGold: 0,
			LastLoginAt: millisISO(nowMillis()),
			CreatedAt:   millisISO(nowMillis()),
		}}, s.players...)
		if s.players[0].Level == 0 {
			s.players[0].Level = 1
		}
		newID, newServer = id, server
		return map[string]any{"id": id}, nil
	})
	// The demo's login touch is creation time (LastLoginAt is stamped here;
	// the base surface has no separate login contract).
	if err == nil && newID != "" {
		s.emitAsync("player_login", map[string]any{"playerId": newID, "serverId": newServer})
	}
	return out, err
}

func (s *Store) PlayerUpdate(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opPlayerUpdate, payload, func(m map[string]any) (any, error) {
		p := s.playerByIDLocked(valueString(m, "id"))
		if p == nil {
			return nil, fmt.Errorf("player_not_found")
		}
		if q := valueString(m, "nickname"); q != "" {
			p.Nickname = q
		}
		if q := valueInt(m, "level"); q != 0 {
			p.Level = q
		}
		if q := valueInt(m, "vip"); q != 0 {
			p.VIP = q
		}
		return map[string]any{"success": true}, nil
	})
}

func (s *Store) PlayerDelete(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opPlayerDelete, payload, func(m map[string]any) (any, error) {
		id := valueString(m, "id")
		for i := range s.players {
			if s.players[i].ID == id {
				s.players = append(s.players[:i], s.players[i+1:]...)
				break
			}
		}
		return map[string]any{"success": true}, nil
	})
}

func (s *Store) PlayerBan(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opPlayerBan, payload, func(m map[string]any) (any, error) {
		p := s.playerByIDLocked(valueString(m, "playerId"))
		if p == nil {
			return nil, fmt.Errorf("player_not_found")
		}
		p.Status = "banned"
		return map[string]any{"success": true}, nil
	})
}

func (s *Store) PlayerRecharge(_ context.Context, payload []byte) ([]byte, error) {
	var payPlayer, payOp string
	var payAmount int64
	out, err := s.write(opPlayerRecharge, payload, func(m map[string]any) (any, error) {
		p := s.playerByIDLocked(valueString(m, "playerId"))
		if p == nil {
			return nil, fmt.Errorf("player_not_found")
		}
		amount := valueInt64(m, "amount")
		p.BalanceGold += amount
		opID := valueString(m, "operationId")
		s.appendLedgerLocked(p, amount, string(opPlayerRecharge), opID)
		payPlayer, payAmount, payOp = p.ID, amount, opID
		// playerId rides the receipt so the oplog entry derives its target
		// (DGR-006) — the player.* family pushes no audit rows to fall back on.
		return map[string]any{"success": true, "amount": amount, "playerId": p.ID}, nil
	})
	if err == nil && payPlayer != "" {
		s.emitAsync("player_pay", map[string]any{
			"playerId": payPlayer, "amount": payAmount, "operationId": payOp,
		})
	}
	return out, err
}

func (s *Store) PlayerBatchRecharge(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opPlayerBatchRecharge, payload, func(m map[string]any) (any, error) {
		ids := stringSlice(toAnySlice(m["playerIds"]))
		amount := valueInt64(m, "amount")
		if amount < 0 {
			return nil, fmt.Errorf("invalid_amount")
		}
		fail := newBatchFailure(s, string(opPlayerBatchRecharge), ids)
		credited := 0
		for i := range s.players {
			if contains(ids, s.players[i].ID) {
				if _, skip := fail.fail(s.players[i].ID); skip {
					continue
				}
				s.players[i].BalanceGold += amount
				s.appendLedgerLocked(&s.players[i], amount, string(opPlayerBatchRecharge), valueString(m, "operationId"))
				credited++
			}
		}
		return fail.response(map[string]any{
			"success": true,
			"amount":  amount,
			"count":   len(ids),
			"total":   amount * int64(len(ids)),
		}, credited), nil
	})
}

func (s *Store) PlayerMail(_ context.Context, payload []byte) ([]byte, error) {
	// Only record the operation; the mail body is delivered by the real mail
	// service (the demo does not model a separate inbox).
	return s.write(opPlayerMail, payload, func(m map[string]any) (any, error) {
		s.pushOpLocked("admin", "player.mail", valueString(m, "playerId"), "success", nil)
		return map[string]any{"success": true}, nil
	})
}

func (s *Store) PlayerBatchBan(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opPlayerBatchBan, payload, func(m map[string]any) (any, error) {
		ids := stringSlice(toAnySlice(m["playerIds"]))
		fail := newBatchFailure(s, string(opPlayerBatchBan), ids)
		banned := 0
		for i := range s.players {
			if contains(ids, s.players[i].ID) {
				if _, skip := fail.fail(s.players[i].ID); skip {
					continue
				}
				s.players[i].Status = "banned"
				banned++
			}
		}
		return fail.response(map[string]any{"success": true, "count": len(ids)}, banned), nil
	})
}

func (s *Store) PlayerBatchUnban(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opPlayerBatchUnban, payload, func(m map[string]any) (any, error) {
		ids := stringSlice(toAnySlice(m["playerIds"]))
		fail := newBatchFailure(s, string(opPlayerBatchUnban), ids)
		unbanned := 0
		for i := range s.players {
			if contains(ids, s.players[i].ID) {
				if _, skip := fail.fail(s.players[i].ID); skip {
					continue
				}
				s.players[i].Status = "active"
				unbanned++
			}
		}
		return fail.response(map[string]any{"success": true, "count": len(ids)}, unbanned), nil
	})
}

// BalanceHistory is the DGR-003 read-back contract (player.balance_history):
// one player's ledger rows, newest first. The authoritative reconciliation is
// SUM(change) == current BalanceGold (DATA-004 drills page through this).
func (s *Store) BalanceHistory(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	playerID := valueString(m, "playerId")
	currency := valueString(m, "currency")
	// The in-memory ledger is chronological (append order); walk it backwards
	// so page 1 shows the latest movements.
	filtered := make([]BalanceEntry, 0, len(s.ledger))
	for i := len(s.ledger) - 1; i >= 0; i-- {
		e := s.ledger[i]
		if e.PlayerID != playerID {
			continue
		}
		if currency != "" && e.Currency != currency {
			continue
		}
		filtered = append(filtered, e)
	}
	pp := newPageParams(m)
	return encodeJSON(collection(slicePage(filtered, pp), len(filtered), pp))
}

// RolesByAccount is the DGR-004 account-dimension read (player.roles_by_account):
// one account's characters across every server — the cross-server full set the
// GAME-008 TargetRef drill starts from.
func (s *Store) RolesByAccount(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	accountID := valueString(m, "accountId")
	if accountID == "" {
		return nil, fmt.Errorf("account_required")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	filtered := make([]Player, 0, 4)
	for _, p := range s.players {
		if p.AccountID == accountID {
			filtered = append(filtered, p)
		}
	}
	sortSliceBy(m, filtered)
	pp := newPageParams(m)
	return encodeJSON(collection(slicePage(filtered, pp), len(filtered), pp))
}

// ResolveRole is the DGR-004 identity resolution read (player.resolve_role):
// one role number resolves to exactly one of current / merged / ambiguous /
// not_found. Live matches win over redirects, so a merged-away number that
// two servers still host reads ambiguous first. The optional serverId narrows
// both the live scan and the redirect lookup — the GAME-008 TargetRef chain
// exercises all three states against this dataset.
func (s *Store) ResolveRole(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	roleID := valueString(m, "roleId")
	if roleID == "" {
		return nil, fmt.Errorf("role_required")
	}
	serverID := valueString(m, "serverId")
	s.mu.RLock()
	defer s.mu.RUnlock()

	matches := make([]Player, 0, 2)
	for _, p := range s.players {
		if p.RoleID != roleID {
			continue
		}
		if serverID != "" && p.ServerID != serverID {
			continue
		}
		matches = append(matches, p)
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].ID < matches[j].ID })

	res := map[string]any{"resolution": "not_found", "players": matches, "redirect": nil}
	switch {
	case len(matches) == 1:
		res["resolution"] = "current"
	case len(matches) > 1:
		res["resolution"] = "ambiguous"
	default:
		if r := s.identityRedirectLocked(roleID, serverID); r != nil {
			res["resolution"] = "merged"
			res["redirect"] = *r
			if p := s.playerByIDLocked(r.NewPlayerID); p != nil {
				res["players"] = []Player{*p}
			}
		}
	}
	return encodeJSON(res)
}

// --- mail_task.* ------------------------------------------------------------

func (s *Store) MailTaskList(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	pp := newPageParams(m)
	filtered := make([]Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		if q := valueString(m, "type"); q != "" && t.Type != q {
			continue
		}
		if q := valueString(m, "status"); q != "" && t.Status != q {
			continue
		}
		filtered = append(filtered, t)
	}
	sortSliceBy(m, filtered)
	return encodeJSON(collection(slicePage(filtered, pp), len(filtered), pp))
}

func (s *Store) MailTaskGet(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	t := s.taskByIDLocked(valueString(m, "id"))
	if t == nil {
		return []byte("null"), nil
	}
	return encodeJSON(*t)
}

func (s *Store) MailTaskCreate(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opMailTaskCreate, payload, func(m map[string]any) (any, error) {
		taskType := valueString(m, "type")
		if taskType != "compensation" {
			taskType = "mail"
		}
		// Compensation defaults to a single target (matching Web demo convention 1),
		// mail to 26; multi-player compensation is overridden by the unique count of
		// targetPlayerIds below (D2 batch scenario).
		targetCount := 26
		if taskType == "compensation" {
			targetCount = 1
		}
		var perAmount *int64
		if taskType == "compensation" {
			perAmount = int64Ptr(valueInt64(m, "perAmount"))
		}
		id := "task-demo-" + intStr(len(s.tasks)+1)
		var approvalID *string
		if taskType == "compensation" {
			approvalID = strPtr("approval-" + id)
		}
		status := "sent"
		if taskType == "compensation" {
			status = "pending_approval"
		}
		receiverRange := valueString(m, "receiverRange")
		if receiverRange == "" {
			receiverRange = "all"
		}
		// Named-player compensation supports multiple targets (D2 batch
		// compensation scenario): targetPlayerIds is the target snapshot array, and
		// the target count and total compensation are computed from the unique
		// player count; the single-value targetPlayerId is kept for compatibility.
		// Review finding: when the range is players but no target identifier exists
		// (both the array and the single value are empty), fail closed — no
		// distorted snapshot claiming 1 target with no target identifier.
		// Mail keeps the existing convention of 26 (all servers/server), and
		// compensation defaults to a single target of 1 (Web demo convention).
		targetPlayerIDs := make([]string, 0)
		if taskType == "compensation" && receiverRange == "players" {
			if ids := valueStringSlice(m, "targetPlayerIds"); len(ids) > 0 {
				targetPlayerIDs = uniqueStrings(ids)
			} else if pid := valueString(m, "targetPlayerId"); pid != "" {
				targetPlayerIDs = []string{pid}
			}
			if len(targetPlayerIDs) > 0 {
				targetCount = len(targetPlayerIDs)
			}
			if len(targetPlayerIDs) == 0 {
				return nil, fmt.Errorf("指定玩家补偿必须选择至少一名玩家")
			}
		}
		task := Task{
			ID: id, Type: taskType,
			Title:           strOr(valueString(m, "title"), "未命名任务"),
			Detail:          valueString(m, "detail"),
			ReceiverRange:   receiverRange,
			TargetServerID:  optionalString(receiverRange == "server", valueString(m, "targetServerId"), "s1"),
			TargetPlayerID:  optionalString(receiverRange == "players" && valueString(m, "targetPlayerId") != "", valueString(m, "targetPlayerId"), ""),
			TargetPlayerIDs: targetPlayerIDs,
			TargetOrderNo:   optionalString(valueString(m, "targetOrderNo") != "", valueString(m, "targetOrderNo"), ""),
			TargetCount:     targetCount,
			PerAmount:       perAmount,
			TotalAmount:     multiplyPtr(perAmount, targetCount),
			Currency:        optionalString(taskType == "compensation", "金", ""),
			Status:          status,
			SentCount:       ternaryInt(taskType == "mail", targetCount, 0),
			Operator:        "admin",
			ApprovalID:      approvalID,
			CreatedAt:       millisISO(nowMillis()),
		}
		s.tasks = append([]Task{task}, s.tasks...)
		if approvalID != nil {
			s.pushOpLocked("admin", "compensation.grant", id, "pending_approval", approvalID)
		}
		out := map[string]any{"id": id}
		if approvalID != nil {
			out["approvalId"] = *approvalID
		}
		return out, nil
	})
}

func (s *Store) MailTaskUpdate(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opMailTaskUpdate, payload, func(m map[string]any) (any, error) {
		t := s.taskByIDLocked(valueString(m, "id"))
		if t == nil {
			return nil, fmt.Errorf("task_not_found")
		}
		if q := valueString(m, "title"); q != "" {
			t.Title = q
		}
		if q := valueString(m, "detail"); q != "" {
			t.Detail = q
		}
		return map[string]any{"success": true}, nil
	})
}

// MailTaskSend is the DGR-005 per-recipient delivery chain: it expands the
// task's receiver range and delivers to every player that has no delivered
// credential yet (re-sends converge — the dedup intercept makes double
// delivery impossible). Fault drills (DGR-001, functionId mail_task.send)
// turn selected candidates into failed rows, which retry_failed targets.
func (s *Store) MailTaskSend(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opMailTaskSend, payload, func(m map[string]any) (any, error) {
		t := s.taskByIDLocked(valueString(m, "id"))
		if t == nil {
			return nil, fmt.Errorf("task_not_found")
		}
		if t.Status == "cancelled" || t.Status == "ended" {
			return nil, fmt.Errorf("task_already_finished")
		}
		targets := s.resolveMailTargetsLocked(t)
		candidates := make([]string, 0, len(targets))
		for _, pid := range targets {
			if row := s.mailRecipientLocked(t.ID, pid); row == nil || row.Status != "delivered" {
				candidates = append(candidates, pid)
			}
		}
		if len(candidates) == 0 {
			return nil, fmt.Errorf("no_sendable_recipients")
		}
		operationID := valueString(m, "operationId")
		delivered, failed, failedIDs := s.deliverMailLocked(t, candidates, string(opMailTaskSend), operationID)
		s.recomputeMailCountsLocked(t)
		s.pushOpLocked("admin", "mail_task.send", t.ID, "success", nil)
		return map[string]any{
			"success": true, "taskId": t.ID, "attempted": len(candidates),
			"delivered": delivered, "failed": failed, "failedIds": failedIDs,
		}, nil
	})
}

// MailTaskRecipients is the DGR-005 read-back contract: one task's
// per-recipient credential rows, newest first, optional status filter.
func (s *Store) MailTaskRecipients(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	taskID := valueString(m, "taskId")
	status := valueString(m, "status")
	filtered := make([]MailRecipient, 0, len(s.mailRecipients))
	for i := len(s.mailRecipients) - 1; i >= 0; i-- {
		r := s.mailRecipients[i]
		if taskID != "" && r.TaskID != taskID {
			continue
		}
		if status != "" && r.Status != status {
			continue
		}
		filtered = append(filtered, r)
	}
	pp := newPageParams(m)
	return encodeJSON(collection(slicePage(filtered, pp), len(filtered), pp))
}

func (s *Store) MailTaskRetryFailed(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opMailTaskRetryFailed, payload, func(m map[string]any) (any, error) {
		t := s.taskByIDLocked(valueString(m, "id"))
		if t == nil {
			return nil, fmt.Errorf("task_not_found")
		}
		// Per-recipient path once credential rows exist: retry targets
		// failed and pending rows only — delivered rows are never re-sent.
		candidates := make([]string, 0)
		for _, r := range s.mailRecipients {
			if r.TaskID == t.ID && (r.Status == "failed" || r.Status == "pending") {
				candidates = append(candidates, r.PlayerID)
			}
		}
		if len(candidates) == 0 {
			if t.FailedCount == 0 {
				return nil, fmt.Errorf("no_failed_targets")
			}
			// Legacy aggregate-only task (seeded before the recipient chain,
			// no rows): keep the numeric retry shape.
			retried := t.FailedCount
			t.SentCount += t.FailedCount
			t.FailedCount = 0
			t.Status = "sent"
			s.pushOpLocked("admin", "mail_task.retry_failed", t.ID, "success", nil)
			return map[string]any{"success": true, "retried": retried}, nil
		}
		if t.Status == "cancelled" || t.Status == "ended" {
			return nil, fmt.Errorf("task_already_finished")
		}
		sort.Strings(candidates)
		operationID := valueString(m, "operationId")
		delivered, failed, failedIDs := s.deliverMailLocked(t, candidates, string(opMailTaskRetryFailed), operationID)
		s.recomputeMailCountsLocked(t)
		s.pushOpLocked("admin", "mail_task.retry_failed", t.ID, "success", nil)
		return map[string]any{
			"success": true, "taskId": t.ID, "retried": len(candidates),
			"delivered": delivered, "failed": failed, "failedIds": failedIDs,
		}, nil
	})
}

func (s *Store) MailTaskCancel(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opMailTaskCancel, payload, func(m map[string]any) (any, error) {
		t := s.taskByIDLocked(valueString(m, "id"))
		if t == nil {
			return nil, fmt.Errorf("task_not_found")
		}
		if t.Status == "sent" || t.Status == "completed" {
			return nil, fmt.Errorf("task_already_finished")
		}
		t.Status = "cancelled"
		s.pushOpLocked("admin", "mail_task.cancel", t.ID, "success", nil)
		return map[string]any{"success": true}, nil
	})
}

// --- report.generate --------------------------------------------------------
//
// The only task-mode executor. It simulates an asynchronous report job: the
// handler returns after delayMs (default ~2s so the result is unknown to the
// caller until the task streams completion), records a run sequence in the
// store (persisted through the backend meta row, so a re-delivered task after
// a restart does not re-hand out a reportId), and fails when `fail` is true.
// It honours context cancellation so a cancelled task stops waiting instead
// of completing late. Unlike the sync mutations it does not run in a write
// transaction — the platform task layer owns task-level idempotency; the run
// counter persistence is this handler's own restart guarantee.
func (s *Store) ReportGenerate(ctx context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	reportRange := strOr(valueString(m, "range"), "daily")
	// Default the delay only when the field is absent; an explicit delayMs=0
	// means "no delay" (tests use this so the scenario suite stays fast).
	delayMs := 2000
	if _, ok := m["delayMs"]; ok {
		delayMs = valueInt(m, "delayMs")
	}
	if delayMs < 0 {
		delayMs = 0
	}
	// Delay first so a cancelled task never records a run (the observable
	// result-unknown window is the time between StartTask and completion).
	// Check cancellation up front: with delayMs=0 the timer is already ready and
	// a select between ctx.Done() and timer.C is random, so a pre-cancelled
	// context could otherwise take the timer branch and record a run.
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("report_generate_cancelled: %w", err)
	}
	timer := time.NewTimer(time.Duration(delayMs) * time.Millisecond)
	select {
	case <-ctx.Done():
		timer.Stop()
		return nil, fmt.Errorf("report_generate_cancelled: %w", ctx.Err())
	case <-timer.C:
	}
	// The window where cancellation and the timer become ready simultaneously is
	// closed: if the timer branch fires while ctx is already cancelled,
	// cancellation takes priority and no run is recorded (the delayMs=0 vs
	// cancel race no longer records randomly, closing the "cancel never
	// records" semantics).
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("report_generate_cancelled: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.reportRunSeq++
	s.meta.ReportRunSeq = s.reportRunSeq
	if err := s.backend.UpdateMeta(s.metaLocked()); err != nil {
		return nil, fmt.Errorf("persist report run counter: %w", err)
	}
	if valueBool(m, "fail") {
		return nil, fmt.Errorf("report_generate_failed: simulated failure for range %s", reportRange)
	}
	id := "report-demo-" + intStr(s.reportRunSeq)
	s.pushOpLocked("admin", "report.generate", id, "success", nil)
	return encodeJSON(map[string]any{
		"success":  true,
		"reportId": id,
		"runSeq":   s.reportRunSeq,
		"rows":     42,
		"range":    reportRange,
	})
}

// --- ban.* ------------------------------------------------------------------

func (s *Store) BanList(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	pp := newPageParams(m)
	filtered := make([]Ban, 0, len(s.bans))
	for _, b := range s.bans {
		if q := valueString(m, "nickname"); q != "" && !strings.Contains(b.Nickname, q) {
			continue
		}
		if q := valueString(m, "status"); q != "" && b.Status != q {
			continue
		}
		if q := valueString(m, "reason"); q != "" && b.Reason != q {
			continue
		}
		filtered = append(filtered, b)
	}
	sortSliceBy(m, filtered)
	return encodeJSON(collection(slicePage(filtered, pp), len(filtered), pp))
}

func (s *Store) BanGet(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	b := s.banByIDLocked(valueString(m, "id"))
	if b == nil {
		return []byte("null"), nil
	}
	return encodeJSON(*b)
}

func (s *Store) BanCreate(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opBanCreate, payload, func(m map[string]any) (any, error) {
		playerID := strings.TrimSpace(valueString(m, "playerId"))
		duration := valueInt(m, "durationHours")
		if playerID == "" {
			return nil, fmt.Errorf("player_id_required")
		}
		if duration <= 0 {
			return nil, fmt.Errorf("duration_must_be_positive")
		}
		player := s.playerByIDLocked(playerID)
		nickname := "玩家" + playerID + "号"
		serverID := strOr(valueString(m, "serverId"), "s1")
		if player != nil {
			nickname = player.Nickname
			serverID = player.ServerID
		}
		id := "ban-demo-" + intStr(len(s.bans)+1)
		now := nowMillis()
		record := Ban{
			ID: id, PlayerID: playerID, Nickname: nickname, ServerID: serverID,
			ApprovalID:    "approval-" + id,
			Reason:        strOr(valueString(m, "reason"), "risk"),
			DurationHours: duration,
			BannedAt:      millisISO(now),
			ExpiresAt:     millisISO(now + int64(duration)*3_600_000),
			Status:        "active", Operator: "admin", Approver: "admin",
		}
		s.bans = append([]Ban{record}, s.bans...)
		s.pushOpLocked("admin", "player.ban", "player "+playerID, "success", &record.ApprovalID)
		return map[string]any{"id": id}, nil
	})
}

func (s *Store) BanUnban(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opBanUnban, payload, func(m map[string]any) (any, error) {
		b := s.banByIDLocked(valueString(m, "id"))
		if b == nil {
			return nil, fmt.Errorf("ban_not_found")
		}
		if b.Status != "active" {
			return nil, fmt.Errorf("ban_not_active")
		}
		b.Status = "lifted"
		s.pushOpLocked("admin", "player.unban", "player "+b.PlayerID, "success", nil)
		return map[string]any{"success": true}, nil
	})
}

func (s *Store) BanExtend(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opBanExtend, payload, func(m map[string]any) (any, error) {
		extra := valueInt(m, "extraHours")
		if extra <= 0 {
			return nil, fmt.Errorf("duration_must_be_positive")
		}
		b := s.banByIDLocked(valueString(m, "id"))
		if b == nil {
			return nil, fmt.Errorf("ban_not_found")
		}
		if b.Status != "active" {
			return nil, fmt.Errorf("ban_not_active")
		}
		b.DurationHours += extra
		expire, err := timeParseRFC3339(b.ExpiresAt)
		if err != nil {
			return nil, fmt.Errorf("invalid_expires_at: %w", err)
		}
		b.ExpiresAt = millisISO(expire + int64(extra)*3_600_000)
		s.pushOpLocked("admin", "ban.extend", b.ID, "success", nil)
		return map[string]any{"success": true, "extraHours": extra}, nil
	})
}

func (s *Store) BanBatchUnban(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opBanBatchUnban, payload, func(m map[string]any) (any, error) {
		ids := stringSlice(toAnySlice(m["ids"]))
		fail := newBatchFailure(s, string(opBanBatchUnban), ids)
		lifted := 0
		for i := range s.bans {
			if contains(ids, s.bans[i].ID) && s.bans[i].Status == "active" {
				if _, skip := fail.fail(s.bans[i].ID); skip {
					continue
				}
				s.bans[i].Status = "lifted"
				lifted++
			}
		}
		s.pushOpLocked("admin", "ban.batch_unban", countLabel(lifted)+" ban(s)", "success", nil)
		return fail.response(map[string]any{"success": true, "lifted": lifted}, lifted), nil
	})
}

// --- order.* ----------------------------------------------------------------

func (s *Store) OrderList(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	pp := newPageParams(m)
	filtered := make([]Order, 0, len(s.orders))
	for _, o := range s.orders {
		if q := valueString(m, "nickname"); q != "" && !strings.Contains(o.Nickname, q) {
			continue
		}
		if q := valueString(m, "channel"); q != "" && o.Channel != q {
			continue
		}
		if q := valueString(m, "reconciliation"); q != "" && o.Reconciliation != q {
			continue
		}
		filtered = append(filtered, o)
	}
	sortSliceBy(m, filtered)
	return encodeJSON(collection(slicePage(filtered, pp), len(filtered), pp))
}

func (s *Store) OrderGet(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	o := s.orderByNoLocked(valueString(m, "orderNo"))
	if o == nil {
		return []byte("null"), nil
	}
	return encodeJSON(*o)
}

func (s *Store) OrderRecredit(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opOrderRecredit, payload, func(m map[string]any) (any, error) {
		o := s.orderByNoLocked(valueString(m, "orderNo"))
		if o == nil {
			return nil, fmt.Errorf("order_not_found")
		}
		if o.GameCredit == "credited" {
			return nil, fmt.Errorf("already_credited")
		}
		if o.GameCredit != "missing" {
			return nil, fmt.Errorf("credit_not_applicable")
		}
		ref := "credit-re-" + o.OrderNo
		now := millisISO(nowMillis())
		o.GameCredit = "credited"
		o.Status = "credited"
		o.Reconciliation = "match"
		o.GameCreditRef = &ref
		o.CreditedAt = &now
		s.pushOpLocked("admin", "order.recredit", o.OrderNo, "success", nil)
		return map[string]any{"success": true, "orderNo": o.OrderNo}, nil
	})
}

// refundableStatus reports whether an order can take more refund: credited
// (fully), partial_refund (remainder only), refunding (interrupted async
// refund resume state). paid orders have no credit to take back.
func refundableStatus(status, gameCredit string) bool {
	if gameCredit != "credited" {
		return false
	}
	switch status {
	case "credited", "partial_refund", "refunding":
		return true
	}
	return false
}

// refundedTotalLocked sums an order's refund credentials.
func refundedTotal(o *Order) int64 {
	total := int64(0)
	for _, r := range o.Refunds {
		total += r.Amount
	}
	return total
}

// OrderRefund refunds an order (DGR-002). amount omitted/zero = full
// remaining; partial refunds park the order in partial_refund and the
// remainder stays refundable. Each execution appends one refund credential
// (refund-<orderNo>-<seq>) and the write chain keys it on operationId:
// replaying the same operationId returns the committed receipt verbatim, a
// different operationId beyond the remaining amount is rejected.
func (s *Store) OrderRefund(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opOrderRefund, payload, func(m map[string]any) (any, error) {
		o := s.orderByNoLocked(valueString(m, "orderNo"))
		if o == nil {
			return nil, fmt.Errorf("order_not_found")
		}
		if !refundableStatus(o.Status, o.GameCredit) {
			return nil, fmt.Errorf("order_not_refundable")
		}
		remaining := o.Amount - refundedTotal(o)
		amount := valueInt64(m, "amount")
		if amount == 0 {
			amount = remaining
		}
		if amount < 0 || amount > remaining {
			return nil, fmt.Errorf("invalid_amount")
		}
		refundID := fmt.Sprintf("refund-%s-%d", o.OrderNo, len(o.Refunds)+1)
		o.Refunds = append(o.Refunds, RefundCredential{
			RefundID:    refundID,
			Amount:      amount,
			Reason:      valueString(m, "reason"),
			RefundedAt:  millisISO(nowMillis()),
			OperationID: valueString(m, "operationId"),
		})
		remaining -= amount
		if remaining == 0 {
			o.Status = "refunded"
		} else {
			o.Status = "partial_refund"
		}
		s.pushOpLocked("admin", "order.refund", o.OrderNo+" "+strconv.FormatInt(amount, 10), "success", nil)
		return map[string]any{
			"success":       true,
			"orderNo":       o.OrderNo,
			"refundId":      refundID,
			"amount":        amount,
			"refundedTotal": o.Amount - remaining,
			"remaining":     remaining,
			"status":        o.Status,
		}, nil
	})
}

// OrderReconcile reads back the full order picture (DGR-002): order row
// (with refund credentials), the credit receipt and a refund summary. Pure
// read under RLock — the GAME-010 audit chain compares platform-side
// credentials against this authoritative view.
func (s *Store) OrderReconcile(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	o := s.orderByNoLocked(valueString(m, "orderNo"))
	if o == nil {
		return []byte("null"), nil
	}
	refunded := refundedTotal(o)
	credit := map[string]any{"gameCredit": o.GameCredit, "gameCreditRef": "", "creditedAt": ""}
	if o.GameCreditRef != nil {
		credit["gameCreditRef"] = *o.GameCreditRef
	}
	if o.CreditedAt != nil {
		credit["creditedAt"] = *o.CreditedAt
	}
	return encodeJSON(map[string]any{
		"order":   *o,
		"refunds": o.Refunds,
		"credit":  credit,
		"summary": map[string]any{
			"orderAmount":    o.Amount,
			"refundedTotal":  refunded,
			"remaining":      o.Amount - refunded,
			"refundCount":    len(o.Refunds),
			"reconciliation": o.Reconciliation,
			"refundable":     refundableStatus(o.Status, o.GameCredit) && o.Amount-refunded > 0,
		},
	})
}

// --- activity.* -------------------------------------------------------------

func (s *Store) ActivityList(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	pp := newPageParams(m)
	filtered := make([]Activity, 0, len(s.activities))
	for _, a := range s.activities {
		if q := valueString(m, "name"); q != "" && !strings.Contains(a.Name, q) {
			continue
		}
		if q := valueString(m, "status"); q != "" && a.Status != q {
			continue
		}
		if q := valueString(m, "type"); q != "" && a.Type != q {
			continue
		}
		filtered = append(filtered, a)
	}
	sortSliceBy(m, filtered)
	return encodeJSON(collection(slicePage(filtered, pp), len(filtered), pp))
}

func (s *Store) ActivityGet(_ context.Context, payload []byte) ([]byte, error) {
	m, err := decodePayload(payload)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	a := s.activityByIDLocked(valueString(m, "id"))
	if a == nil {
		return []byte("null"), nil
	}
	out := make(map[string]any)
	raw, _ := encodeJSON(*a)
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode activity detail: %w", err)
	}
	history := make([]string, 0, len(a.Versions))
	for i := len(a.Versions) - 1; i >= 0; i-- {
		v := a.Versions[i]
		history = append(history, "v"+intStr(v.Version)+" "+v.Note+" · "+v.Operator)
	}
	out["versionHistory"] = strings.Join(history, "；")
	return encodeJSON(out)
}

func (s *Store) ActivityCreate(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opActivityCreate, payload, func(m map[string]any) (any, error) {
		name := strings.TrimSpace(valueString(m, "name"))
		if name == "" {
			return nil, fmt.Errorf("name_required")
		}
		seq := len(s.activities) + 1
		id := "act-demo-" + intStr(seq)
		now := millisISO(nowMillis())
		s.activities = append([]Activity{{
			ID: id, Name: name,
			Type:     strOr(valueString(m, "type"), "login_gift"),
			Timezone: strOr(valueString(m, "timezone"), "Asia/Shanghai"),
			StartAt:  now, EndAt: now, Status: "draft", CurrentVersion: 1,
			Versions: []ActivityVersion{{Version: 1, Note: "初版配置", PublishedAt: now, Operator: "admin"}},
		}}, s.activities...)
		return map[string]any{"id": id}, nil
	})
}

func (s *Store) ActivityPublish(_ context.Context, payload []byte) ([]byte, error) {
	var publishedID string
	var publishedVersion int
	out, err := s.write(opActivityPublish, payload, func(m map[string]any) (any, error) {
		a := s.activityByIDLocked(valueString(m, "id"))
		if a == nil {
			return nil, fmt.Errorf("activity_not_found")
		}
		version := len(a.Versions) + 1
		note := strOr(valueString(m, "note"), "调整奖励数值")
		a.Versions = append(a.Versions, ActivityVersion{
			Version: version, Note: note, PublishedAt: millisISO(nowMillis()), Operator: "admin",
		})
		a.CurrentVersion = version
		a.Status = "published"
		publishedID, publishedVersion = a.ID, version
		s.pushOpLocked("admin", "activity.publish", a.ID, "success", nil)
		return map[string]any{"version": version}, nil
	})
	if err == nil && publishedID != "" {
		s.emitAsync("activity_published", map[string]any{
			"activityId": publishedID, "version": publishedVersion,
		})
	}
	return out, err
}

func (s *Store) ActivityActivate(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opActivityActivate, payload, func(m map[string]any) (any, error) {
		a := s.activityByIDLocked(valueString(m, "id"))
		if a == nil {
			return nil, fmt.Errorf("activity_not_found")
		}
		if a.Status != "published" && a.Status != "rolled_back" {
			return nil, fmt.Errorf("activate_requires_published")
		}
		a.Status = "active"
		s.pushOpLocked("admin", "activity.activate", a.ID, "success", nil)
		return map[string]any{"success": true}, nil
	})
}

func (s *Store) ActivityEnd(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opActivityEnd, payload, func(m map[string]any) (any, error) {
		a := s.activityByIDLocked(valueString(m, "id"))
		if a == nil {
			return nil, fmt.Errorf("activity_not_found")
		}
		if a.Status != "active" && a.Status != "published" {
			return nil, fmt.Errorf("end_requires_active")
		}
		a.Status = "ended"
		s.pushOpLocked("admin", "activity.end", a.ID, "success", nil)
		return map[string]any{"success": true}, nil
	})
}

func (s *Store) ActivityRollback(_ context.Context, payload []byte) ([]byte, error) {
	return s.write(opActivityRollback, payload, func(m map[string]any) (any, error) {
		target := valueInt(m, "targetVersion")
		a := s.activityByIDLocked(valueString(m, "id"))
		if a == nil {
			return nil, fmt.Errorf("activity_not_found")
		}
		exists := false
		for _, v := range a.Versions {
			if v.Version == target {
				exists = true
				break
			}
		}
		if !exists {
			return nil, fmt.Errorf("target_version_not_found")
		}
		a.Status = "rolled_back"
		a.CurrentVersion = target
		s.pushOpLocked("admin", "activity.rollback", a.ID, "success", nil)
		return map[string]any{"success": true, "version": target}, nil
	})
}
