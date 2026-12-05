package store

import (
	"fmt"
	"sort"

	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/events"
	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/fault"
	"strconv"
	"strings"
	"sync"
)

// Store holds the demo game state in memory and writes every mutation
// through to the Backend inside an exactly-once transaction (see
// idempotency.go). Reads scan the in-memory state under RLock — the demo
// dataset is tiny by construction, so filter/sort/pagination run in Go for
// both backends and the executor logic has a single implementation.
//
// Mutations append/prepend slices and reassign leaf pointer fields; records
// are never mutated in place through shared pointer or slice backings. That
// invariant is what makes the shallow snapshot copies in snapshotLocked
// safe rollback sources.
type Store struct {
	mu      sync.RWMutex
	backend Backend
	gameID  string
	env     string

	// faults is the optional drill controller (package fault); nil = no
	// injection. Attached once at startup via SetFaults.
	faults *fault.Controller

	// emitter is the optional analytics emit hook (package events, DGR-008);
	// nil = analytics disabled. Attached once at startup via SetEmitter.
	emitter *events.Emitter

	servers           []Server
	players           []Player
	tasks             []Task
	bans              []Ban
	orders            []Order
	activities        []Activity
	opRecords         []OpRecord
	mailRecipients    []MailRecipient
	ledger            []BalanceEntry
	identityRedirects []IdentityRedirect
	opLog             []OpLogEntry
	opSeq             int
	reportRunSeq      int
	meta              MetaState
}

// seedServers is static (no mutation contract); re-set on load and seed.
var seedServers = []Server{
	{ID: "s1", Name: "电信一区", Status: "healthy"},
	{ID: "s2", Name: "电信二区", Status: "busy"},
	{ID: "s3", Name: "联通一区", Status: "maintenance"},
}

// NewStore builds a store over backend and restores committed state.
func NewStore(gameID, env string, backend Backend) (*Store, error) {
	s := &Store{
		backend: backend,
		gameID:  gameID,
		env:     env,
		servers: append([]Server(nil), seedServers...),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	loaded, err := s.backend.LoadAll()
	if err != nil {
		return err
	}
	s.players = loaded.Players
	s.tasks = loaded.Tasks
	s.bans = loaded.Bans
	s.orders = loaded.Orders
	s.activities = loaded.Activities
	s.mailRecipients = loaded.MailRecipients
	// Reload order mirrors the in-memory prepend order (newest first).
	audit := loaded.Audit
	for i, j := 0, len(audit)-1; i < j; i, j = i+1, j-1 {
		audit[i], audit[j] = audit[j], audit[i]
	}
	s.opRecords = audit
	// Ledger reload keeps chronological (insertion) order: SUM over the slice
	// replays each player's balance top-down.
	s.ledger = loaded.Ledger
	s.identityRedirects = loaded.IdentityRedirects
	s.opLog = loaded.OpLog
	// opSeq invariant: every pushed record op-demo-N is committed (append-only
	// audit), so len == the highest N; the scan below is cheap insurance for
	// hand-edited databases.
	s.opSeq = len(s.opRecords)
	for _, r := range s.opRecords {
		if n, ok := parseOpDemoSeq(r.ID); ok && n > s.opSeq {
			s.opSeq = n
		}
	}
	s.reportRunSeq = loaded.Meta.ReportRunSeq
	s.meta = loaded.Meta
	if err := s.backfillLedger(); err != nil {
		return err
	}
	return s.backfillIdentity()
}

// backfillLedger repairs pre-DGR-003 databases: seeded players carry balances
// but no ledger rows (demo_balance_ledger did not exist yet). One synthetic
// opening row per player — reason "seed.opening", operationId "seed-<n>",
// createdAt = the player's creation time — restores the SUM(change) ==
// balance invariant without touching any balance. Runs once per database;
// fresh seeds write their own opening rows and skip this path.
func (s *Store) backfillLedger() error {
	if !s.meta.Seeded || len(s.ledger) > 0 || len(s.players) == 0 {
		return nil
	}
	seedOpID := "seed-" + intStr(s.meta.SeedN)
	entries := make([]BalanceEntry, 0, len(s.players))
	for _, p := range s.players {
		entries = append(entries, BalanceEntry{
			ID: "bal-" + seedOpID + "-" + p.ID, PlayerID: p.ID, ServerID: p.ServerID,
			Currency: "gold", Change: p.BalanceGold, BalanceAfter: p.BalanceGold,
			Reason: "seed.opening", OperationID: seedOpID, CreatedAt: p.CreatedAt,
		})
	}
	key := IdemKey{GameID: s.gameID, Env: s.env, Op: "ledger.backfill", OperationID: seedOpID}
	res, err := s.backend.BeginOp(key, "ledger-backfill-"+seedOpID)
	if err != nil {
		return err
	}
	if res.Decision == BeginReplay {
		return nil
	}
	set := WriteSet{
		Players: s.players, Tasks: s.tasks, Bans: s.bans, Orders: s.orders,
		Activities: s.activities, Audit: s.opRecords,
		MailRecipients: s.mailRecipients, Ledger: entries, Meta: s.metaLocked(),
	}
	if err := s.backend.CommitOp(key, []byte(`{"backfilled":true}`), set); err != nil {
		_ = s.backend.ReleaseOp(key)
		return fmt.Errorf("ledger backfill commit: %w", err)
	}
	s.ledger = entries
	return nil
}

// backfillIdentity repairs pre-DGR-004 databases: seeded players carry no
// role_id/account_id and demo_identity_redirects is empty. The seed-authored
// identity dataset — per-player account grouping, the 30001 same-number
// pair (s2/s3), the S2→S1 merge redirect rows — is applied once, so legacy
// databases drill the same current/merged/ambiguous resolution states as
// fresh seeds. Runs once per database; fresh seeds write their own rows and
// skip this path.
func (s *Store) backfillIdentity() error {
	if !s.meta.Seeded || len(s.identityRedirects) > 0 || len(s.players) == 0 {
		return nil
	}
	for i := range s.players {
		p := &s.players[i]
		if p.RoleID == "" {
			p.RoleID = p.ID
		}
		if p.AccountID == "" {
			if seq, ok := basePlayerSeq(p.ID); ok {
				p.AccountID = identityAccountID(seq)
			}
		}
	}
	for id, role := range seedRoleOverrides {
		if p := s.playerByIDLocked(id); p != nil {
			p.RoleID = role
		}
	}
	redirects := buildIdentityRedirects(s.players)
	key := IdemKey{GameID: s.gameID, Env: s.env, Op: "identity.backfill", OperationID: "identity-backfill"}
	res, err := s.backend.BeginOp(key, "identity-backfill")
	if err != nil {
		return err
	}
	if res.Decision == BeginReplay {
		s.identityRedirects = redirects
		return nil
	}
	set := WriteSet{
		Players: s.players, Tasks: s.tasks, Bans: s.bans, Orders: s.orders,
		Activities: s.activities, Audit: s.opRecords,
		MailRecipients: s.mailRecipients, Ledger: s.ledger,
		IdentityRedirects: redirects, Meta: s.metaLocked(),
	}
	if err := s.backend.CommitOp(key, []byte(`{"backfilled":true}`), set); err != nil {
		_ = s.backend.ReleaseOp(key)
		return fmt.Errorf("identity backfill commit: %w", err)
	}
	s.identityRedirects = redirects
	return nil
}

// basePlayerSeq recovers a seeded player's sequence number from its fixture
// id (20001..20026); false for anything else — created players keep no
// account mapping.
func basePlayerSeq(id string) (int, bool) {
	n := atoi(id)
	if n < 20001 || n > 20026 {
		return 0, false
	}
	return n - 20000, true
}

func parseOpDemoSeq(id string) (int, bool) {
	rest, ok := strings.CutPrefix(id, "op-demo-")
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(rest)
	if err != nil {
		return 0, false
	}
	return n, true
}

// Close releases the backend.
func (s *Store) Close() error { return s.backend.Close() }

// GameID returns the scope this store serves (idempotency keys include it).
func (s *Store) GameID() string { return s.gameID }

// Env returns the scope environment.
func (s *Store) Env() string { return s.env }

// Seeded reports whether a seed run has committed (used by healthz detail).
func (s *Store) Seeded() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.meta.Seeded
}

// ---------------------------------------------------------------------------
// Lookup helpers (Locked suffix = caller holds s.mu; ported from
// gameops-demo executors.go).
// ---------------------------------------------------------------------------

func (s *Store) playerByIDLocked(id string) *Player {
	for i := range s.players {
		if s.players[i].ID == id {
			return &s.players[i]
		}
	}
	return nil
}

func (s *Store) taskByIDLocked(id string) *Task {
	for i := range s.tasks {
		if s.tasks[i].ID == id {
			return &s.tasks[i]
		}
	}
	return nil
}

func (s *Store) banByIDLocked(id string) *Ban {
	for i := range s.bans {
		if s.bans[i].ID == id {
			return &s.bans[i]
		}
	}
	return nil
}

func (s *Store) orderByNoLocked(no string) *Order {
	for i := range s.orders {
		if s.orders[i].OrderNo == no {
			return &s.orders[i]
		}
	}
	return nil
}

func (s *Store) activityByIDLocked(id string) *Activity {
	for i := range s.activities {
		if s.activities[i].ID == id {
			return &s.activities[i]
		}
	}
	return nil
}

// pushOpLocked prepends an audit record and returns its operation id.
func (s *Store) pushOpLocked(operator, action, target, result string, approvalID *string) string {
	s.opSeq++
	id := "op-demo-" + intStr(s.opSeq)
	s.opRecords = append([]OpRecord{{
		ID: id, At: millisISO(nowMillis()), Operator: operator, Action: action,
		Target: target, Result: result, OperationID: id, ApprovalID: approvalID,
	}}, s.opRecords...)
	return id
}

// mailRecipientLocked finds one recipient credential row by (task, player);
// nil when no send has touched the pair yet.
func (s *Store) mailRecipientLocked(taskID, playerID string) *MailRecipient {
	for i := range s.mailRecipients {
		if s.mailRecipients[i].TaskID == taskID && s.mailRecipients[i].PlayerID == playerID {
			return &s.mailRecipients[i]
		}
	}
	return nil
}

// ensureMailRecipientLocked creates or transitions one recipient row. A
// delivered row is never rewritten — callers must gate on status first (the
// dedup intercept that keeps retries from double-delivering).
func (s *Store) ensureMailRecipientLocked(taskID, playerID, serverID, status, operationID, failReason string) {
	row := s.mailRecipientLocked(taskID, playerID)
	if row == nil {
		s.mailRecipients = append(s.mailRecipients, MailRecipient{
			ID: "mr-" + taskID + "-" + playerID, TaskID: taskID, PlayerID: playerID,
			ServerID: serverID, Status: status, OperationID: operationID,
			FailReason: failReason,
			SentAt:     ternary(status == "delivered", millisISO(nowMillis()), ""),
			CreatedAt:  millisISO(nowMillis()),
		})
		return
	}
	row.Status = status
	row.OperationID = operationID
	row.FailReason = failReason
	if status == "delivered" {
		row.SentAt = millisISO(nowMillis())
	}
}

// resolveMailTargetsLocked expands a task's receiver range into player ids.
// The "order" range has no player identity on demo order rows and resolves
// to nothing (documented boundary).
func (s *Store) resolveMailTargetsLocked(t *Task) []string {
	ids := make([]string, 0, len(s.players))
	switch t.ReceiverRange {
	case "players":
		ids = append(ids, t.TargetPlayerIDs...)
		if len(ids) == 0 && t.TargetPlayerID != nil && *t.TargetPlayerID != "" {
			ids = append(ids, *t.TargetPlayerID)
		}
	case "server":
		serverID := ""
		if t.TargetServerID != nil {
			serverID = *t.TargetServerID
		}
		for _, p := range s.players {
			if p.ServerID == serverID {
				ids = append(ids, p.ID)
			}
		}
	case "order":
		// Demo order rows carry no player id; the range resolves to nothing.
	default: // "all" and any unrecognized range
		for _, p := range s.players {
			ids = append(ids, p.ID)
		}
	}
	return uniqueStrings(ids)
}

// deliverMailLocked runs one per-recipient send pass over candidates: fault
// injection decides failed rows, everything else delivers. Candidates must
// exclude players with a delivered credential (dedup intercept).
func (s *Store) deliverMailLocked(t *Task, candidates []string, functionID, operationID string) (int, int, []string) {
	fail := newBatchFailure(s, functionID, candidates)
	delivered, failed := 0, 0
	failedIDs := make([]string, 0, len(candidates))
	for _, pid := range candidates {
		serverID := ""
		if p := s.playerByIDLocked(pid); p != nil {
			serverID = p.ServerID
		} else {
			// Target snapshot drifted (player deleted): record a failed row
			// instead of silently dropping the recipient.
			s.ensureMailRecipientLocked(t.ID, pid, serverID, "failed", operationID, "player_missing")
			failed++
			failedIDs = append(failedIDs, pid)
			continue
		}
		if reason, skip := fail.fail(pid); skip {
			s.ensureMailRecipientLocked(t.ID, pid, serverID, "failed", operationID, reason)
			failed++
			failedIDs = append(failedIDs, pid)
			continue
		}
		s.ensureMailRecipientLocked(t.ID, pid, serverID, "delivered", operationID, "")
		delivered++
	}
	sort.Strings(failedIDs)
	return delivered, failed, failedIDs
}

// recomputeMailCountsLocked derives the aggregate counters from the
// per-recipient credential rows, so the task row and the rows always agree.
func (s *Store) recomputeMailCountsLocked(t *Task) {
	delivered, failed := 0, 0
	for _, r := range s.mailRecipients {
		if r.TaskID != t.ID {
			continue
		}
		switch r.Status {
		case "delivered":
			delivered++
		case "failed":
			failed++
		}
	}
	t.SentCount = delivered
	t.FailedCount = failed
	if delivered+failed > 0 {
		t.Status = ternary(failed > 0, "partial_failed", "sent")
	}
}

// identityRedirectLocked finds one merge redirect by the pre-merge role
// number; serverID narrows to one old server when non-empty. nil = no
// redirect covers the identity.
func (s *Store) identityRedirectLocked(oldRoleID, serverID string) *IdentityRedirect {
	for i := range s.identityRedirects {
		r := &s.identityRedirects[i]
		if r.OldRoleID != oldRoleID {
			continue
		}
		if serverID != "" && r.OldServerID != serverID {
			continue
		}
		return r
	}
	return nil
}

// appendLedgerLocked records one balance movement in the append-only ledger
// (DGR-003). Caller holds the write lock and has already applied the change
// to the player. Entry ids embed the owning operationId and player id, which
// keeps them unique per operation and stable across replays.
func (s *Store) appendLedgerLocked(p *Player, change int64, reason, operationID string) {
	s.ledger = append(s.ledger, BalanceEntry{
		ID:           "bal-" + operationID + "-" + p.ID,
		PlayerID:     p.ID,
		ServerID:     p.ServerID,
		Currency:     "gold",
		Change:       change,
		BalanceAfter: p.BalanceGold,
		Reason:       reason,
		OperationID:  operationID,
		CreatedAt:    millisISO(nowMillis()),
	})
}

// ---------------------------------------------------------------------------
// Snapshot / restore (rollback sources for write transactions).
// ---------------------------------------------------------------------------

func (s *Store) snapshotLocked() snapshot {
	return snapshot{
		players:           cloneSlice(s.players),
		tasks:             cloneSlice(s.tasks),
		bans:              cloneSlice(s.bans),
		orders:            cloneSlice(s.orders),
		activities:        cloneSlice(s.activities),
		opRecords:         cloneSlice(s.opRecords),
		mailRecipients:    cloneSlice(s.mailRecipients),
		ledger:            cloneSlice(s.ledger),
		identityRedirects: cloneSlice(s.identityRedirects),
		opLog:             cloneSlice(s.opLog),
		opSeq:             s.opSeq,
	}
}

func (s *Store) restoreLocked(snap snapshot) {
	s.players = snap.players
	s.tasks = snap.tasks
	s.bans = snap.bans
	s.orders = snap.orders
	s.activities = snap.activities
	s.opRecords = snap.opRecords
	s.mailRecipients = snap.mailRecipients
	s.ledger = snap.ledger
	s.identityRedirects = snap.identityRedirects
	s.opLog = snap.opLog
	s.opSeq = snap.opSeq
}

// cloneSlice is a shallow copy: records carry value leaves plus pointer/
// slice fields that mutation sites only ever reassign or append (never write
// through) — see the Store type comment for the invariant.
func cloneSlice[T any](in []T) []T {
	if in == nil {
		return nil
	}
	out := make([]T, len(in))
	copy(out, in)
	return out
}
