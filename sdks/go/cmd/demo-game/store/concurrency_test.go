package store_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"

	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/store"
)

// DGR-009: the concurrency acceptance range for PERF/GAME-010. The store is
// single-writer (s.mu from Begin to Commit) and the ledger credential row id
// is "bal-<operationId>-<playerId>", so under -race these storms must come
// out exactly-once: no double credit, no torn ban state, and reads never
// observe a balance outside [before, final].

// runParallel fans n invocations of fn out to goroutines and collects every
// (receipt, error) pair. Failures inside goroutines are reported via t.Error
// on return, not t.Fatal (must not Fatal from a non-test goroutine).
func runParallel(t *testing.T, n int, fn func(i int) (map[string]any, error)) ([]map[string]any, []error) {
	t.Helper()
	type result struct {
		i   int
		out map[string]any
		err error
	}
	ch := make(chan result, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			out, err := fn(i)
			ch <- result{i: i, out: out, err: err}
		}(i)
	}
	wg.Wait()
	close(ch)
	outs := make([]map[string]any, n)
	errs := make([]error, n)
	for r := range ch {
		outs[r.i], errs[r.i] = r.out, r.err
	}
	return outs, errs
}

func rechargeOnce(t *testing.T, s *store.Store, playerID string, amount int, op string) (map[string]any, error) {
	t.Helper()
	return invokeOrder(t, s, s.PlayerRecharge, map[string]any{
		"playerId": playerID, "amount": amount, "operationId": op,
	})
}

// goldBalance reads the live player view (balanceGold) as an int.
func goldBalance(t *testing.T, s *store.Store, playerID string) int {
	t.Helper()
	return asInt(t, mustReadBack(t, s, s.PlayerGet, map[string]any{"id": playerID}), "balanceGold")
}

// TestConcurrentRechargeSameOperationIdChargesOnce: N racing retries of one
// payment under one operationId must credit exactly once — every caller gets
// the identical receipt and exactly one ledger credential row exists.
func TestConcurrentRechargeSameOperationIdChargesOnce(t *testing.T) {
	for name, s := range openStores(t) {
		t.Run(name, func(t *testing.T) {
			if _, err := s.EnsureSeed(1, store.DefaultSeedAnchor.UnixMilli(), false); err != nil {
				t.Fatalf("seed: %v", err)
			}
			const (
				playerID = "20001"
				amount   = 100
				attempts = 24
				op       = "op-race-same"
			)
			before := goldBalance(t, s, playerID)

			receipts, errs := runParallel(t, attempts, func(i int) (map[string]any, error) {
				return rechargeOnce(t, s, playerID, amount, op)
			})
			for i, err := range errs {
				if err != nil {
					t.Fatalf("attempt %d failed: %v", i, err)
				}
			}
			final := goldBalance(t, s, playerID)
			if final != before+amount {
				t.Fatalf("exactly-once violated: balance %d → %d, want %d", before, final, before+amount)
			}

			// Every caller replays the same committed receipt, byte for byte.
			want, _ := json.Marshal(receipts[0])
			for i, r := range receipts {
				got, _ := json.Marshal(r)
				if string(got) != string(want) {
					t.Fatalf("receipt %d differs: %s vs %s", i, got, want)
				}
				if asInt(t, r, "amount") != amount {
					t.Fatalf("receipt %d amount = %d, want %d", i, asInt(t, r, "amount"), amount)
				}
			}

			// Exactly one credential row carries the operation id, and the
			// ledger reconciles to the balance (DATA-004 shape).
			// Full ledger page: the default envelope caps at the default page
			// size, which a 24-payment storm overflows.
			rows := historyOf(t, s, playerID, map[string]any{"current": 1, "pageSize": 500})
			credRows := 0
			sum := 0
			for _, row := range rows {
				sum += asInt(t, row, "change")
				if row["operationId"] == op {
					credRows++
					if asInt(t, row, "change") != amount {
						t.Fatalf("credential row change = %d, want %d", asInt(t, row, "change"), amount)
					}
				}
			}
			if credRows != 1 {
				t.Fatalf("operationId %s produced %d credential rows, want 1", op, credRows)
			}
			if sum != final {
				t.Fatalf("ledger sum %d != balance %d", sum, final)
			}
		})
	}
}

// TestConcurrentRechargeDistinctOperationsSumExactly: N racing independent
// payments (distinct operationIds) must all land — final balance equals
// before + Σamount and each payment owns exactly one credential row.
func TestConcurrentRechargeDistinctOperationsSumExactly(t *testing.T) {
	for name, s := range openStores(t) {
		t.Run(name, func(t *testing.T) {
			if _, err := s.EnsureSeed(1, store.DefaultSeedAnchor.UnixMilli(), false); err != nil {
				t.Fatalf("seed: %v", err)
			}
			const playerID = "20002"
			const attempts = 24
			amounts := make([]int, attempts)
			wantSum := 0
			for i := range amounts {
				amounts[i] = i + 1
				wantSum += amounts[i]
			}
			before := goldBalance(t, s, playerID)

			_, errs := runParallel(t, attempts, func(i int) (map[string]any, error) {
				return rechargeOnce(t, s, playerID, amounts[i], "op-race-distinct-"+intStr(i))
			})
			for i, err := range errs {
				if err != nil {
					t.Fatalf("payment %d failed: %v", i, err)
				}
			}

			final := goldBalance(t, s, playerID)
			if final != before+wantSum {
				t.Fatalf("balance %d → %d, want exactly %d", before, final, before+wantSum)
			}
			rows := historyOf(t, s, playerID, map[string]any{"current": 1, "pageSize": 500})
			seen := map[string]int{}
			sum := 0
			for _, row := range rows {
				op, _ := row["operationId"].(string)
				if idx, ok := indexOfDistinctOp(op); ok {
					seen[op]++
					if asInt(t, row, "change") != amounts[idx] {
						t.Fatalf("credential row for %s has change %d, want %d", op, asInt(t, row, "change"), amounts[idx])
					}
				}
				sum += asInt(t, row, "change")
			}
			if len(seen) != attempts {
				t.Fatalf("%d distinct credential rows, want %d", len(seen), attempts)
			}
			for op, n := range seen {
				if n != 1 {
					t.Fatalf("operationId %s has %d credential rows, want 1", op, n)
				}
			}
			if sum != final {
				t.Fatalf("ledger sum %d != balance %d", sum, final)
			}
		})
	}
}

// indexOfDistinctOp reverses the op id encoding ("op-race-distinct-<i>"):
// the payment with index i carried amounts[i].
func indexOfDistinctOp(op string) (int, bool) {
	const prefix = "op-race-distinct-"
	const maxIndex = 10000 // sanity bound; tests use far fewer
	if len(op) <= len(prefix) {
		return 0, false
	}
	suffix := op[len(prefix):]
	n := 0
	for i := 0; i < len(suffix); i++ {
		if suffix[i] < '0' || suffix[i] > '9' {
			return 0, false
		}
		n = n*10 + int(suffix[i]-'0')
	}
	if n >= maxIndex {
		return 0, false
	}
	return n, true
}

func intStr(n int) string {
	if n == 0 {
		return "0"
	}
	digits := []byte{}
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// TestConcurrentBanUnbanStateDoesNotTear: racing unban/extend attempts on one
// ban row must produce a clean terminal state — exactly one unban succeeds,
// extends only succeed while active, and lifted is terminal.
func TestConcurrentBanUnbanStateDoesNotTear(t *testing.T) {
	s := seededStore(t)
	const playerID = "20001"

	created, err := invokeOrder(t, s, s.BanCreate, map[string]any{
		"playerId": playerID, "durationHours": 24, "reason": "race-drill",
	})
	if err != nil {
		t.Fatalf("ban.create: %v", err)
	}
	banID, _ := created["id"].(string)
	if banID == "" {
		t.Fatalf("ban.create receipt missing id: %v", created)
	}

	const racers = 16
	_, errs := runParallel(t, racers, func(i int) (map[string]any, error) {
		if i%2 == 0 {
			return invokeOrder(t, s, s.BanUnban, map[string]any{"id": banID})
		}
		return invokeOrder(t, s, s.BanExtend, map[string]any{"id": banID, "extraHours": 1})
	})

	unbanOK, extendOK, unbanRejected := 0, 0, 0
	for i, err := range errs {
		if err == nil {
			if i%2 == 0 {
				unbanOK++
			} else {
				extendOK++
			}
			continue
		}
		if i%2 == 0 && err.Error() == "ban_not_active" {
			unbanRejected++
		}
	}
	if unbanOK != 1 {
		t.Fatalf("exactly one unban may win, got %d (rejected %d)", unbanOK, unbanRejected)
	}

	// Every extend success extended the duration by exactly one hour: the
	// final duration must reconcile with the success count.
	view, err := invokeOrder(t, s, s.BanGet, map[string]any{"id": banID})
	if err != nil {
		t.Fatalf("ban.get: %v", err)
	}
	if got := view["status"]; got != "lifted" {
		t.Fatalf("final ban status = %v, want lifted", got)
	}
	if d := asInt(t, view, "durationHours"); d != 24+extendOK {
		t.Fatalf("duration %d != 24 + %d extend successes", d, extendOK)
	}

	// lifted is terminal: a second wave of unbans is uniformly rejected and
	// a fresh read still shows lifted with the unchanged duration.
	_, wave2 := runParallel(t, 8, func(int) (map[string]any, error) {
		return invokeOrder(t, s, s.BanUnban, map[string]any{"id": banID})
	})
	for i, err := range wave2 {
		if err == nil || err.Error() != "ban_not_active" {
			t.Fatalf("wave-2 unban %d = %v, want ban_not_active", i, err)
		}
	}
	after, err := invokeOrder(t, s, s.BanGet, map[string]any{"id": banID})
	if err != nil {
		t.Fatalf("ban.get after wave 2: %v", err)
	}
	if got := after["status"]; got != "lifted" {
		t.Fatalf("ban status changed by rejected wave: %v", got)
	}
	if d := asInt(t, after, "durationHours"); d != 24+extendOK {
		t.Fatalf("duration after wave 2 %d != 24 + %d", d, extendOK)
	}
}

// TestConcurrentReadsStayConsistentUnderWrites: readers polling during a
// write storm never observe a torn or out-of-range balance, and the final
// read equals the exact expected total.
func TestConcurrentReadsStayConsistentUnderWrites(t *testing.T) {
	s := seededStore(t)
	const (
		playerID = "20003"
		writers  = 16
		amount   = 10
	)
	before := goldBalance(t, s, playerID)
	wantFinal := before + writers*amount

	stop := make(chan struct{})
	readErrs := make(chan error, 64)
	observations := make(chan int, 1024)
	var readers sync.WaitGroup
	for r := 0; r < 4; r++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				out, err := s.PlayerGet(context.Background(), []byte(`{"id":"`+playerID+`"}`))
				if err != nil {
					readErrs <- err
					return
				}
				var view map[string]any
				if err := json.Unmarshal(out, &view); err != nil {
					readErrs <- err
					return
				}
				bal, _ := view["balanceGold"].(float64)
				if bal < float64(before) || bal > float64(wantFinal) {
					readErrs <- &tornReadError{observed: int(bal), before: before, final: wantFinal}
					return
				}
				select {
				case observations <- int(bal):
				default:
				}
			}
		}()
	}

	_, errs := runParallel(t, writers, func(i int) (map[string]any, error) {
		return rechargeOnce(t, s, playerID, amount, "op-race-readers-"+intStr(i))
	})
	close(stop)
	readers.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d failed: %v", i, err)
		}
	}
	close(readErrs)
	for err := range readErrs {
		t.Fatalf("concurrent reader: %v", err)
	}
	drained := 0
	for {
		select {
		case <-observations:
			drained++
			continue
		default:
		}
		break
	}
	if drained == 0 {
		t.Fatal("readers made no observations during the storm")
	}
	if got := goldBalance(t, s, playerID); got != wantFinal {
		t.Fatalf("final balance %d, want exactly %d", got, wantFinal)
	}
}

type tornReadError struct {
	observed, before, final int
}

func (e *tornReadError) Error() string {
	return "torn read: balance " + intStr(e.observed) + " outside [" + intStr(e.before) + "," + intStr(e.final) + "]"
}

// TestCrossConnectionViewMatchesAfterConcurrentWrites: after a concurrent
// storm, a second store handle opening the same sqlite file (fresh
// connections) must see the identical balance and identical credential rows —
// the durable view is exactly the live view.
func TestCrossConnectionViewMatchesAfterConcurrentWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dgr009-cross.db")
	sb, err := store.Open(path)
	if err != nil {
		t.Fatalf("open sqlite backend: %v", err)
	}
	w, err := store.NewStore("demo-game", "demo", sb)
	if err != nil {
		t.Fatalf("new writer store: %v", err)
	}
	if _, err := w.EnsureSeed(1, store.DefaultSeedAnchor.UnixMilli(), false); err != nil {
		t.Fatalf("seed: %v", err)
	}

	const playerID = "20001"
	const writers = 12
	const amount = 25
	_, errs := runParallel(t, writers, func(i int) (map[string]any, error) {
		return rechargeOnce(t, w, playerID, amount, "op-race-cross-"+intStr(i))
	})
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d failed: %v", i, err)
		}
	}

	// Second store: separate handle, fresh DB connections over the same file.
	rb, err := store.Open(path)
	if err != nil {
		t.Fatalf("reopen sqlite backend: %v", err)
	}
	defer func() { _ = rb.Close() }()
	r, err := store.NewStore("demo-game", "demo", rb)
	if err != nil {
		t.Fatalf("new reader store: %v", err)
	}

	liveBalance := goldBalance(t, w, playerID)
	crossBalance := goldBalance(t, r, playerID)
	if crossBalance != liveBalance {
		t.Fatalf("cross-connection balance %d != live %d", crossBalance, liveBalance)
	}
	liveRows := historyOf(t, w, playerID, map[string]any{"current": 1, "pageSize": 500})
	crossRows := historyOf(t, r, playerID, map[string]any{"current": 1, "pageSize": 500})
	if len(crossRows) != len(liveRows) {
		t.Fatalf("cross-connection ledger has %d rows, live has %d", len(crossRows), len(liveRows))
	}
	cred := 0
	for _, row := range crossRows {
		if op, _ := row["operationId"].(string); len(op) > 14 && op[:13] == "op-race-cross" {
			cred++
			if asInt(t, row, "change") != amount {
				t.Fatalf("credential change %v, want %d", row["change"], amount)
			}
		}
	}
	if cred != writers {
		t.Fatalf("%d cross-connection credential rows, want %d", cred, writers)
	}
}
