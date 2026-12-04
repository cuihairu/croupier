package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The economy fixtures follow docs/design/economy-events-contract.md: the
// §7 ledger sample (opening 120 → +5 +60 +20 +30 transfer −45 sink +45
// reversal → closing 235) plus one row per admission outcome (transport
// duplicate, business duplicate, client source, unregistered currency, the
// four shape violations) so every health bucket is exercised by a real row.

// economyWindow mirrors economyQuery's window computation so fixtures can
// place rows relative to the same boundary.
func economyWindow(days int) time.Time {
	return time.Now().UTC().AddDate(0, 0, -(days - 1)).Truncate(24 * time.Hour)
}

// economyConn dispatches the two economy queries (canonical flow scan,
// snapshot lookback) to separate canned row sets.
type economyConn struct {
	flows     *fakeRows
	snapshots *fakeRows
	queries   []string
	args      [][]any
	queryErr  error
}

func (f *economyConn) Query(_ context.Context, query string, args ...any) (warehouseRows, error) {
	f.queries = append(f.queries, query)
	f.args = append(f.args, args)
	if f.queryErr != nil {
		return nil, f.queryErr
	}
	switch {
	case containsAll(query, "inventory_snapshot"):
		return f.snapshots, nil
	case containsAll(query, "economy.sink"):
		return f.flows, nil
	}
	return nil, errors.New("unexpected economy query")
}

func withEconomyConn(t *testing.T, conn *economyConn) {
	t.Helper()
	orig := warehouseConnect
	warehouseConnect = func() (warehouseConn, error) { return conn, nil }
	t.Cleanup(func() { warehouseConnect = orig })
}

// withEconomyRegistry injects the declared currency set without touching the
// filesystem (var seam), plus the rejected-declaration list the loader
// surfaces for malformed codes.
func withEconomyRegistry(t *testing.T, codes map[string]bool, rejected []string) {
	t.Helper()
	orig := loadEconomyCurrencyRegistry
	loadEconomyCurrencyRegistry = func(_ *svc.ServiceContext, _, _ string) (map[string]bool, []string, error) {
		return codes, rejected, nil
	}
	t.Cleanup(func() { loadEconomyCurrencyRegistry = orig })
}

// economyFlowProps builds a contract §3.6 flow payload; extra overrides keys
// (used to swap currency/source or add transfer/reversal legs).
func economyFlowProps(amount int64, txnID, reason string, extra map[string]any) string {
	payload := map[string]any{
		"currency": "gold",
		"amount":   amount,
		"txn_id":   txnID,
		"reason":   reason,
		"source":   "server",
	}
	for k, v := range extra {
		payload[k] = v
	}
	b, _ := json.Marshal(payload)
	return string(b)
}

func economySnapProps(balance int64, snapshotID string) string {
	b, _ := json.Marshal(map[string]any{
		"currency":    "gold",
		"balance":     balance,
		"snapshot_id": snapshotID,
	})
	return string(b)
}

func TestEconomyLedgerContractSample(t *testing.T) {
	windowStart := economyWindow(3)
	t0 := windowStart
	conn := &economyConn{
		flows: &fakeRows{rows: [][]any{
			{t0.Add(time.Hour), "ev-dup-a", "1001", economyEventSource, economyFlowProps(5, "txn:dup", "test_dup", nil)},
			// Same event_id twice: transport duplicate, earliest row wins.
			{t0.Add(time.Hour), "ev-dup-a", "1001", economyEventSource, economyFlowProps(5, "txn:dup", "test_dup", nil)},
			{t0.Add(2 * time.Hour), "ev-iap", "1001", economyEventSource, economyFlowProps(60, "iap:order-1001", "iap_credit", nil)},
			{t0.Add(3 * time.Hour), "ev-quest", "1001", economyEventSource, economyFlowProps(20, "quest:q-9002", "quest_reward", nil)},
			// System custody → player: transfer leg, supply untouched.
			{t0.Add(4 * time.Hour), "ev-mail", "", economyEventTransfer, economyFlowProps(30, "mail:m-4410", "mail_attachment", map[string]any{"from_user_id": "system:mail", "to_user_id": "1001"})},
			{t0.Add(5 * time.Hour), "ev-shop", "1001", economyEventSink, economyFlowProps(45, "shop:p-7731", "shop_purchase", nil)},
			// Correction (§5.3): reversal leg alongside the original.
			{t0.Add(6 * time.Hour), "ev-refund", "1001", economyEventSource, economyFlowProps(45, "shop:r-7731", "shop_refund", map[string]any{"reversal_of": "shop:p-7731"})},
			// Same txn_id under a new event_id: business duplicate.
			{t0.Add(7 * time.Hour), "ev-txn-dup", "1002", economyEventSource, economyFlowProps(60, "iap:order-1001", "iap_credit", nil)},
			// Client-sourced and unregistered rows stay excluded from canon.
			{t0.Add(7 * time.Hour), "ev-client", "1001", economyEventSource, economyFlowProps(999, "client:c-1", "cheat_credit", map[string]any{"source": "client"})},
			{t0.Add(7 * time.Hour), "ev-unreg", "1001", economyEventSource, economyFlowProps(7, "other:x", "mystery", map[string]any{"currency": "gems"})},
			// Shape violations are health findings, never coerced (§3.6).
			{t0.Add(8 * time.Hour), "ev-neg", "1001", economyEventSink, economyFlowProps(-5, "bad:neg", "bad", nil)},
			{t0.Add(8 * time.Hour), "ev-self", "", economyEventTransfer, economyFlowProps(1, "bad:self", "bad", map[string]any{"from_user_id": "1001", "to_user_id": "1001"})},
			{t0.Add(8 * time.Hour), "ev-notxn", "1001", economyEventSource, economyFlowProps(1, "", "bad", nil)},
			{t0.Add(8 * time.Hour), "ev-src", "1001", economyEventSource, economyFlowProps(1, "bad:src", "bad", map[string]any{"source": "wallet"})},
			{t0.Add(4 * time.Hour), "ev-gift", "1003", economyEventSource, economyFlowProps(10, "gift:1003", "admin_grant", nil)},
		}},
		snapshots: &fakeRows{rows: [][]any{
			{t0.Add(-time.Hour), "ev-s1001-open", "1001", economySnapProps(120, "snap-1001-open")},
			{t0.Add(23 * time.Hour), "ev-s1001-close", "1001", economySnapProps(235, "snap-1001-close")},
			{t0.Add(-time.Hour), "ev-s1002-open", "1002", economySnapProps(50, "snap-1002-open")},
			{t0.Add(23 * time.Hour), "ev-s1002-close", "1002", economySnapProps(50, "snap-1002-close")},
			// Same snapshot_id under two event_ids: first record wins.
			{t0.Add(2 * time.Hour), "ev-s1004-a", "1004", economySnapProps(9, "snap-1004-dup")},
			{t0.Add(3 * time.Hour), "ev-s1004-b", "1004", economySnapProps(99, "snap-1004-dup")},
		}},
	}
	withEconomyConn(t, conn)
	withEconomyRegistry(t, map[string]bool{"gold": true}, nil)

	resp, err := NewService(nil).Economy(warehouseScopeCtx("demo", "prod"), &EconomyRequest{GameId: "demo", Env: "prod", Days: 3})
	require.NoError(t, err)

	// Query shape: scope bound from context, window from days, bounded scans.
	require.Len(t, conn.queries, 2)
	assert.Contains(t, conn.queries[0], "economy.source")
	assert.Contains(t, conn.queries[0], "AND game_id = ?")
	assert.Contains(t, conn.queries[0], "AND env = ?")
	assert.Contains(t, conn.queries[1], "economy.inventory_snapshot")
	require.Len(t, conn.args, 2)
	require.Len(t, conn.args[0], 4)
	assert.Equal(t, windowStart, conn.args[0][0])
	assert.Equal(t, "demo", conn.args[0][1])
	assert.Equal(t, "prod", conn.args[0][2])
	assert.Equal(t, maxEconomyFlowRows, conn.args[0][3])
	require.Len(t, conn.args[1], 4)
	assert.Equal(t, windowStart.AddDate(0, 0, -economySnapshotLookbackDays), conn.args[1][0])

	// Per-currency rollup: 5+60+20+45(source incl. reversal)+10 vs 45 sink,
	// +30 system transfer.
	require.Len(t, resp.Currencies, 1)
	gold := resp.Currencies[0]
	assert.Equal(t, "gold", gold.Currency)
	assert.Equal(t, int64(140), gold.SourceTotal)
	assert.Equal(t, int64(45), gold.SinkTotal)
	assert.Equal(t, int64(30), gold.TransferIn)
	assert.Equal(t, int64(0), gold.TransferOut)
	assert.Equal(t, int64(125), gold.NetFlow)
	assert.Equal(t, int64(95), gold.SupplyDelta) // transfers never move supply
	require.Len(t, gold.Days, 1)
	assert.Equal(t, windowStart.Format("2006-01-02"), gold.Days[0].Date)
	assert.Equal(t, int64(5), gold.Days[0].SourceCount)
	assert.Equal(t, int64(1), gold.Days[0].SinkCount)
	assert.Equal(t, int64(1), gold.Days[0].TransferCount)

	// Reason breakdown: source block sorted by total desc, then sink, then
	// transfer (contract §8 order).
	require.Len(t, gold.Reasons, 7)
	assert.Equal(t, "iap_credit", gold.Reasons[0].Reason)
	assert.Equal(t, int64(60), gold.Reasons[0].Total)
	assert.Equal(t, economyEventSource, gold.Reasons[0].Kind)
	assert.Equal(t, "shop_refund", gold.Reasons[1].Reason)
	assert.Equal(t, "quest_reward", gold.Reasons[2].Reason)
	assert.Equal(t, "admin_grant", gold.Reasons[3].Reason)
	assert.Equal(t, "test_dup", gold.Reasons[4].Reason)
	assert.Equal(t, "shop_purchase", gold.Reasons[5].Reason)
	assert.Equal(t, "mail_attachment", gold.Reasons[6].Reason)

	// Inventory: only pairs with authoritative snapshots; history is
	// in-window only (the opening snapshot is pre-window).
	require.Len(t, resp.Inventory, 3)
	inv1001 := resp.Inventory[0]
	assert.Equal(t, "1001", inv1001.UserId)
	assert.Equal(t, int64(235), inv1001.Balance)
	assert.Equal(t, "snap-1001-close", inv1001.SnapshotId)
	require.Len(t, inv1001.History, 1)
	assert.Equal(t, int64(235), inv1001.History[0].Balance)
	assert.Equal(t, int64(50), resp.Inventory[1].Balance) // 1002
	assert.Equal(t, int64(9), resp.Inventory[2].Balance)  // 1004, first snapshot_id wins over the 99 duplicate

	// Reconciliation verdicts (§5.5): balanced / no_flow_data / unverifiable.
	require.Len(t, resp.Reconciliation, 4)
	byUser := map[string]EconomyReconciliation{}
	for _, r := range resp.Reconciliation {
		byUser[r.UserId] = r
	}
	r1 := byUser["1001"]
	assert.Equal(t, "balanced", r1.Verdict) // 120 + 115 = 235
	assert.Equal(t, int64(115), r1.NetFlow)
	require.NotNil(t, r1.OpeningBalance)
	assert.Equal(t, int64(120), *r1.OpeningBalance)
	require.NotNil(t, r1.ClosingBalance)
	assert.Equal(t, int64(235), *r1.ClosingBalance)
	require.NotNil(t, r1.ExpectedClosing)
	assert.Equal(t, int64(235), *r1.ExpectedClosing)

	r2 := byUser["1002"]
	assert.Equal(t, "no_flow_data", r2.Verdict) // 50 → 50 with zero activity
	assert.Equal(t, int64(0), r2.NetFlow)

	r3 := byUser["1003"]
	assert.Equal(t, "unverifiable", r3.Verdict) // flows, no snapshots
	assert.Equal(t, int64(10), r3.NetFlow)
	assert.Nil(t, r3.OpeningBalance)
	assert.Nil(t, r3.ClosingBalance)

	r4 := byUser["1004"]
	assert.Equal(t, "unverifiable", r4.Verdict) // snapshot only, no opening
	assert.Nil(t, r4.OpeningBalance)
	require.NotNil(t, r4.ClosingBalance)
	assert.Equal(t, int64(9), *r4.ClosingBalance)

	// Health: 15 flow rows scanned, 11 valid, each exclusion bucket counts
	// exactly one row (4+1+1+1+1+1+... sums to the valid rows).
	h := resp.Health
	assert.Equal(t, 3, h.WindowDays)
	assert.Equal(t, int64(15), h.ScannedFlows)
	assert.Equal(t, int64(6), h.ScannedSnapshots)
	assert.False(t, h.Sampled)
	assert.Equal(t, int64(4), h.InvalidRows)
	assert.Equal(t, int64(1), h.TransportDuplicates)
	assert.Equal(t, int64(1), h.DuplicateTxnIds)
	assert.Equal(t, int64(1), h.DuplicateSnapshotIds)
	assert.Equal(t, int64(1), h.ClientSourceExcluded)
	assert.Equal(t, int64(1), h.UnregisteredCurrency)
	assert.Equal(t, int64(0), h.OrphanReversals)
	assert.Equal(t, int64(0), h.LedgerDiscrepancies)
	assert.Equal(t, 1, h.RegisteredCurrencies)
	assert.Empty(t, h.InvalidDeclarations)
}

func TestEconomyOrphanReversalCountsAndFlags(t *testing.T) {
	t0 := economyWindow(3)
	conn := &economyConn{
		flows: &fakeRows{rows: [][]any{
			{t0.Add(time.Hour), "ev-orphan", "3001", economyEventSource, economyFlowProps(25, "shop:r-unknown", "shop_refund", map[string]any{"reversal_of": "shop:unknown"})},
		}},
		snapshots: &fakeRows{rows: [][]any{}},
	}
	withEconomyConn(t, conn)
	withEconomyRegistry(t, map[string]bool{"gold": true}, nil)

	resp, err := NewService(nil).Economy(warehouseScopeCtx("demo", "prod"), &EconomyRequest{Days: 3})
	require.NoError(t, err)

	// The reversal is still its own movement (§5.3) but flags as an orphan.
	assert.Equal(t, int64(1), resp.Health.OrphanReversals)
	require.Len(t, resp.Currencies, 1)
	assert.Equal(t, int64(25), resp.Currencies[0].SourceTotal)
	require.Len(t, resp.Reconciliation, 1)
	assert.Equal(t, "unverifiable", resp.Reconciliation[0].Verdict)
	assert.Equal(t, int64(25), resp.Reconciliation[0].NetFlow)
}

func TestEconomyMissingClosingStaysUnverifiable(t *testing.T) {
	t0 := economyWindow(3)
	conn := &economyConn{
		flows: &fakeRows{rows: [][]any{
			{t0.Add(time.Hour), "ev-sink2001", "2001", economyEventSink, economyFlowProps(40, "shop:p-2001", "shop_purchase", nil)},
		}},
		snapshots: &fakeRows{rows: [][]any{
			// Opening only — no closing snapshot inside the window (§5.5).
			{t0.Add(-time.Hour), "ev-s2001-open", "2001", economySnapProps(100, "snap-2001-open")},
		}},
	}
	withEconomyConn(t, conn)
	withEconomyRegistry(t, map[string]bool{"gold": true}, nil)

	resp, err := NewService(nil).Economy(warehouseScopeCtx("demo", "prod"), &EconomyRequest{Days: 3})
	require.NoError(t, err)

	require.Len(t, resp.Reconciliation, 1)
	recon := resp.Reconciliation[0]
	assert.Equal(t, "unverifiable", recon.Verdict)
	require.NotNil(t, recon.OpeningBalance)
	assert.Equal(t, int64(100), *recon.OpeningBalance)
	assert.Nil(t, recon.ClosingBalance) // never reported as zero
	assert.Nil(t, recon.ExpectedClosing)
	assert.Equal(t, int64(-40), recon.NetFlow)
	// Inventory still shows the authoritative opening balance.
	require.Len(t, resp.Inventory, 1)
	assert.Equal(t, int64(100), resp.Inventory[0].Balance)
}

func TestEconomyEmptyRegistryExcludesAndReports(t *testing.T) {
	t0 := economyWindow(3)
	conn := &economyConn{
		flows: &fakeRows{rows: [][]any{
			{t0.Add(time.Hour), "ev-a", "4001", economyEventSource, economyFlowProps(10, "txn:a", "grant", nil)},
			{t0.Add(2 * time.Hour), "ev-b", "4002", economyEventSource, economyFlowProps(20, "txn:b", "grant", nil)},
		}},
		snapshots: &fakeRows{rows: [][]any{}},
	}
	withEconomyConn(t, conn)
	// Undeclared scope + a malformed declaration the loader rejected: the
	// query runs, every code counts unregistered, the config problem is
	// surfaced instead of silently ignored (§4.1).
	withEconomyRegistry(t, map[string]bool{}, []string{"demo/prod: GOLD"})

	resp, err := NewService(nil).Economy(warehouseScopeCtx("demo", "prod"), &EconomyRequest{Days: 3})
	require.NoError(t, err)

	assert.Empty(t, resp.Currencies)
	assert.Empty(t, resp.Inventory)
	assert.Empty(t, resp.Reconciliation)
	assert.Equal(t, int64(2), resp.Health.UnregisteredCurrency)
	assert.Equal(t, 0, resp.Health.RegisteredCurrencies)
	assert.Equal(t, []string{"demo/prod: GOLD"}, resp.Health.InvalidDeclarations)
}

func TestEconomyNarrowsByCurrencyAndUser(t *testing.T) {
	t0 := economyWindow(3)
	newConn := func() *economyConn {
		return &economyConn{
			flows: &fakeRows{rows: [][]any{
				{t0.Add(time.Hour), "ev-g1", "1001", economyEventSource, economyFlowProps(10, "txn:g1", "grant", nil)},
				{t0.Add(time.Hour), "ev-g2", "1002", economyEventSource, economyFlowProps(5, "txn:g2", "grant", nil)},
				{t0.Add(2 * time.Hour), "ev-m1", "1001", economyEventSource, economyFlowProps(20, "txn:m1", "grant", map[string]any{"currency": "gems"})},
			}},
			snapshots: &fakeRows{rows: [][]any{
				{t0.Add(2 * time.Hour), "ev-s1", "1001", economySnapProps(10, "snap-1001")},
				{t0.Add(2 * time.Hour), "ev-s2", "1002", economySnapProps(5, "snap-1002")},
			}},
		}
	}
	withEconomyRegistry(t, map[string]bool{"gold": true, "gems": true}, nil)

	// Currency narrow: presentation slice only — health still reflects the
	// full scan.
	conn := newConn()
	withEconomyConn(t, conn)
	resp, err := NewService(nil).Economy(warehouseScopeCtx("demo", "prod"), &EconomyRequest{Days: 3, Currency: "gems"})
	require.NoError(t, err)
	require.Len(t, resp.Currencies, 1)
	assert.Equal(t, "gems", resp.Currencies[0].Currency)
	assert.Equal(t, int64(20), resp.Currencies[0].SourceTotal)
	assert.Empty(t, resp.Inventory) // no gems snapshots
	require.Len(t, resp.Reconciliation, 1)
	assert.Equal(t, "1001", resp.Reconciliation[0].UserId)
	assert.Equal(t, "gems", resp.Reconciliation[0].Currency)
	// The narrow slices output, not health: exclusion counts stay at zero
	// (no such rows in this fixture) and do not gain currency-slice noise.
	assert.Equal(t, int64(0), resp.Health.ClientSourceExcluded)
	assert.Equal(t, int64(0), resp.Health.TransportDuplicates)
	assert.Equal(t, int64(0), resp.Health.UnregisteredCurrency)

	// User narrow: inventory/reconciliation slice to the one user; currency
	// rollups stay whole.
	conn2 := newConn()
	withEconomyConn(t, conn2)
	resp2, err := NewService(nil).Economy(warehouseScopeCtx("demo", "prod"), &EconomyRequest{Days: 3, UserId: "1001"})
	require.NoError(t, err)
	require.Len(t, resp2.Currencies, 2) // sorted by code: gems (20) then gold (15 across users)
	assert.Equal(t, "gems", resp2.Currencies[0].Currency)
	assert.Equal(t, int64(20), resp2.Currencies[0].SourceTotal)
	assert.Equal(t, "gold", resp2.Currencies[1].Currency)
	assert.Equal(t, int64(15), resp2.Currencies[1].SourceTotal)
	require.Len(t, resp2.Inventory, 1)
	assert.Equal(t, "1001", resp2.Inventory[0].UserId)
	require.Len(t, resp2.Reconciliation, 2) // 1001 gold + 1001 gems
}

func TestEconomyDisabledAndQueryFailure(t *testing.T) {
	withDisabledWarehouse(t)
	_, err := NewService(nil).Economy(warehouseScopeCtx("demo", "prod"), &EconomyRequest{})
	assert.ErrorIs(t, err, errWarehouseDisabled)

	conn := &economyConn{queryErr: errors.New("dial refused")}
	withEconomyConn(t, conn)
	_, err = NewService(nil).Economy(warehouseScopeCtx("demo", "prod"), &EconomyRequest{})
	require.Error(t, err)
	assert.ErrorIs(t, err, errWarehouseQuery)
}

func TestEconomyHandlerDisabledMaps503(t *testing.T) {
	gin.SetMode(gin.TestMode)
	withDisabledWarehouse(t)
	h := NewHandler(NewService(nil), config.SSEConfig{})

	c, rec := newFacadeContext(http.MethodGet, "/api/v1/analytics/warehouse/economy?gameId=demo&days=3", "")
	withWarehouseScope(c, "demo", "prod")
	h.Economy(c)
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Contains(t, rec.Body.String(), "分析仓库未启用")
}
