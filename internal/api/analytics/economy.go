package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/helper"
	"github.com/cuihairu/croupier/internal/svc"
)

// In-game economy accounting (DATA-034), computed on top of the contract in
// docs/design/economy-events-contract.md (DATA-033). Read-only projection
// over the existing analytics pipeline A (props-only queries against
// analytics.events — no economy-typed columns, no worker changes).
//
// Canonical aggregates admit only rows that pass, in order:
//  1. shape validation (contract §3: required fields, non-negative integer
//     amounts, transfer legs distinct) — violations are data-health findings,
//     never coerced;
//  2. authoritative source (§6): source=client rows stay in the raw stream
//     but are excluded here (client_source_excluded);
//  3. currency registration (§4.1): unregistered codes are excluded
//     (unregistered_currency) — the registry is a declaration the game ships
//     (registry file), never derived from observed events;
//  4. transport dedup by event_id (§5.1, earliest row wins);
//  5. business dedup by txn_id / snapshot_id first-record-wins (§5.2/§5.3);
//     duplicates stay visible in health.
//
// Corrections (§5.3) are ordinary legs: both the original and its reversal
// remain; a reversal pointing at an unknown txn_id is an orphan_reversal
// finding while still counted as its own movement. Balance truth is the
// latest authoritative snapshot per (user, currency) (§5.4); the invariant is
// only claimed when both boundary snapshots exist (§5.5) — a zero-flow window
// between matching snapshots is no_flow_data, never "balanced", and missing
// snapshots leave the invariant unverifiable with balances reported only
// where a snapshot actually exists. Missing data is never presented as zero.

// maxEconomyFlowRows / maxEconomySnapshotRows bound the raw event scans (same
// pattern as the session-length distribution). Hitting a cap marks the
// response sampled instead of pretending completeness.
var (
	maxEconomyFlowRows     = 50000
	maxEconomySnapshotRows = 50000
)

// economySnapshotLookbackDays reaches back for the opening snapshot before
// the window start; balances older than this keep the window unverifiable.
const economySnapshotLookbackDays = 90

// maxEconomyPairs caps the per-user inventory and reconciliation lists; the
// overflow count lands in health so truncation is never silent.
const maxEconomyPairs = 1000

// Economy event names (contract §3). Direction is expressed by the event
// kind, not by a signed amount.
const (
	economyEventSource   = "economy.source"
	economyEventSink     = "economy.sink"
	economyEventTransfer = "economy.transfer"
	economyEventSnapshot = "economy.inventory_snapshot"
)

// systemUserPrefix marks system principals (contract §3.4): custody holders
// that are not players. Transfers touching them move custody, never player
// supply, and a system leg never opens a player reconciliation row.
const systemUserPrefix = "system:"

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type EconomyRequest struct {
	GameId   string `form:"gameId"`
	Env      string `form:"env"`
	Days     int    `form:"days"`     // lookback window, default 14, max 90
	Currency string `form:"currency"` // optional canonical-aggregate narrow
	UserId   string `form:"userId"`   // optional inventory/reconciliation narrow
}

type EconomyDayFlow struct {
	Date          string `json:"date"`
	SourceTotal   int64  `json:"sourceTotal"`
	SinkTotal     int64  `json:"sinkTotal"`
	TransferIn    int64  `json:"transferIn"`
	TransferOut   int64  `json:"transferOut"`
	NetFlow       int64  `json:"netFlow"`
	SupplyDelta   int64  `json:"supplyDelta"`
	SourceCount   int64  `json:"sourceCount"`
	SinkCount     int64  `json:"sinkCount"`
	TransferCount int64  `json:"transferCount"`
}

type EconomyReason struct {
	Reason string `json:"reason"`
	Kind   string `json:"kind"`
	Total  int64  `json:"total"`
	Count  int64  `json:"count"`
}

type EconomyCurrencyRollup struct {
	Currency    string           `json:"currency"`
	Days        []EconomyDayFlow `json:"days"`
	Reasons     []EconomyReason  `json:"reasons"`
	SourceTotal int64            `json:"sourceTotal"`
	SinkTotal   int64            `json:"sinkTotal"`
	TransferIn  int64            `json:"transferIn"`
	TransferOut int64            `json:"transferOut"`
	NetFlow     int64            `json:"netFlow"`
	SupplyDelta int64            `json:"supplyDelta"`
}

type EconomyInventoryPoint struct {
	At         string `json:"at"`
	Balance    int64  `json:"balance"`
	SnapshotId string `json:"snapshotId"`
}

type EconomyInventory struct {
	Currency    string                  `json:"currency"`
	UserId      string                  `json:"userId"`
	Balance     int64                   `json:"balance"`
	BalanceAsOf string                  `json:"balanceAsOf"`
	SnapshotId  string                  `json:"snapshotId"`
	History     []EconomyInventoryPoint `json:"history"`
}

// EconomyReconciliation verdicts (contract §5.5): balanced / no_flow_data /
// ledger_discrepancy / unverifiable. Balance fields are nil when no
// authoritative snapshot exists at that boundary — never reported as zero.
type EconomyReconciliation struct {
	UserId          string `json:"userId"`
	Currency        string `json:"currency"`
	Verdict         string `json:"verdict"`
	OpeningBalance  *int64 `json:"openingBalance,omitempty"`
	ClosingBalance  *int64 `json:"closingBalance,omitempty"`
	OpeningAt       string `json:"openingAt,omitempty"`
	ClosingAt       string `json:"closingAt,omitempty"`
	NetFlow         int64  `json:"netFlow"`
	ExpectedClosing *int64 `json:"expectedClosing,omitempty"`
}

type EconomyHealth struct {
	WindowDays              int      `json:"windowDays"`
	ScannedFlows            int64    `json:"scannedFlows"`
	ScannedSnapshots        int64    `json:"scannedSnapshots"`
	Sampled                 bool     `json:"sampled"`
	InvalidRows             int64    `json:"invalidRows"`
	TransportDuplicates     int64    `json:"transportDuplicates"`
	DuplicateTxnIds         int64    `json:"duplicateTxnIds"`
	DuplicateSnapshotIds    int64    `json:"duplicateSnapshotIds"`
	ClientSourceExcluded    int64    `json:"clientSourceExcluded"`
	UnregisteredCurrency    int64    `json:"unregisteredCurrency"`
	OrphanReversals         int64    `json:"orphanReversals"`
	LedgerDiscrepancies     int64    `json:"ledgerDiscrepancies"`
	RegisteredCurrencies    int      `json:"registeredCurrencies"`
	InvalidDeclarations     []string `json:"invalidDeclarations,omitempty"`
	InventoryTruncated      int64    `json:"inventoryTruncated"`
	ReconciliationTruncated int64    `json:"reconciliationTruncated"`
}

type EconomyResponse struct {
	Currencies     []EconomyCurrencyRollup `json:"currencies"`
	Inventory      []EconomyInventory      `json:"inventory"`
	Reconciliation []EconomyReconciliation `json:"reconciliation"`
	Health         EconomyHealth           `json:"health"`
}

// ---------------------------------------------------------------------------
// Registry seam
// ---------------------------------------------------------------------------

// loadEconomyCurrencyRegistry resolves the declared currency set for the
// queried scope from the registry document (helper.ParseEconomyCurrencies).
// Rejected lists declarations ignored for a malformed code (operator-visible
// config problem; the query still runs with the valid remainder). Var seam so
// tests can inject declarations without touching the filesystem.
var loadEconomyCurrencyRegistry = func(svcCtx *svc.ServiceContext, gameID, env string) (map[string]bool, []string, error) {
	if svcCtx == nil {
		return map[string]bool{}, nil, nil
	}
	path := helper.ResolveEconomyCurrenciesPath(svcCtx.Config)
	data, err := helper.ReadEconomyCurrenciesFile(path)
	if err != nil {
		return nil, nil, err
	}
	index, rejected, err := helper.ParseEconomyCurrencies(data)
	if err != nil {
		return nil, nil, err
	}
	return helper.ResolveEconomyCurrencies(index, gameID, env), rejected, nil
}

// ---------------------------------------------------------------------------
// Parsing
// ---------------------------------------------------------------------------

type economyFlowRow struct {
	at         time.Time
	eventID    string
	userID     string
	kind       string
	currency   string
	amount     int64
	txnID      string
	reason     string
	ref        string
	source     string
	reversalOf string
	fromUser   string
	toUser     string
}

type economySnapshotRow struct {
	at         time.Time
	eventID    string
	userID     string
	currency   string
	balance    int64
	snapshotID string
	source     string
}

// parseEconomyFlowProps validates one flow row against the producer contract
// (§3.6): missing required fields, negative amounts, unknown source values
// and self-transfers are data-health findings (invalid rows), not coerced.
func parseEconomyFlowProps(at time.Time, eventID, userID, kind, props string) (*economyFlowRow, bool) {
	var payload struct {
		Currency   *string `json:"currency"`
		Amount     *int64  `json:"amount"`
		TxnID      string  `json:"txn_id"`
		Reason     string  `json:"reason"`
		Ref        string  `json:"ref"`
		Source     string  `json:"source"`
		ReversalOf string  `json:"reversal_of"`
		FromUserID string  `json:"from_user_id"`
		ToUserID   string  `json:"to_user_id"`
	}
	if err := json.Unmarshal([]byte(props), &payload); err != nil {
		return nil, false
	}
	row := &economyFlowRow{
		at: at, eventID: eventID, userID: userID, kind: kind,
		txnID: strings.TrimSpace(payload.TxnID), reason: strings.TrimSpace(payload.Reason),
		ref: payload.Ref, source: strings.TrimSpace(payload.Source),
		reversalOf: strings.TrimSpace(payload.ReversalOf),
		fromUser:   strings.TrimSpace(payload.FromUserID), toUser: strings.TrimSpace(payload.ToUserID),
	}
	if payload.Currency != nil {
		row.currency = strings.TrimSpace(*payload.Currency)
	}
	if payload.Amount != nil {
		row.amount = *payload.Amount
	}
	switch {
	case row.currency == "" || payload.Amount == nil || row.amount < 0:
		return nil, false
	case row.txnID == "" || row.reason == "":
		return nil, false
	case row.source != "server" && row.source != "client":
		return nil, false
	case kind == economyEventTransfer && (row.fromUser == "" || row.toUser == "" || row.fromUser == row.toUser):
		return nil, false
	}
	return row, true
}

// parseEconomySnapshotProps validates one inventory snapshot row (§3.5).
func parseEconomySnapshotProps(at time.Time, eventID, userID, props string) (*economySnapshotRow, bool) {
	var payload struct {
		Currency   *string `json:"currency"`
		Balance    *int64  `json:"balance"`
		SnapshotID string  `json:"snapshot_id"`
		Source     string  `json:"source"`
	}
	if err := json.Unmarshal([]byte(props), &payload); err != nil {
		return nil, false
	}
	row := &economySnapshotRow{
		at: at, eventID: eventID, userID: userID,
		snapshotID: strings.TrimSpace(payload.SnapshotID),
		source:     strings.TrimSpace(payload.Source),
	}
	if payload.Currency != nil {
		row.currency = strings.TrimSpace(*payload.Currency)
	}
	if payload.Balance != nil {
		row.balance = *payload.Balance
	}
	switch {
	case row.currency == "" || payload.Balance == nil || row.balance < 0:
		return nil, false
	case row.snapshotID == "":
		return nil, false
	case payload.Source != "" && payload.Source != "server" && payload.Source != "client":
		return nil, false
	}
	return row, true
}

// ---------------------------------------------------------------------------
// Service method
// ---------------------------------------------------------------------------

// Economy returns the per-currency flow rollups, authoritative inventory
// levels, reconciliation verdicts and ledger data-health findings for the
// window (DATA-034). See the package-level contract notes above for the
// admission pipeline and the missing-data semantics.
func (s *Service) Economy(ctx context.Context, req *EconomyRequest) (*EconomyResponse, error) {
	return economyQuery(ctx, s.svcCtx, req)
}

func economyQuery(ctx context.Context, svcCtx *svc.ServiceContext, req *EconomyRequest) (*EconomyResponse, error) {
	days := clampDays(req.Days, 14, 90)
	now := time.Now().UTC()
	windowStart := now.AddDate(0, 0, -(days - 1)).Truncate(24 * time.Hour)

	gameID, env, err := warehouseScope(ctx, req.GameId, req.Env)
	if err != nil {
		return nil, err
	}

	registered, rejectedDecls, regErr := loadEconomyCurrencyRegistry(svcCtx, gameID, env)
	if regErr != nil {
		return nil, err
	}

	// Canonical flows inside the window: bounded scan, JSONHas pre-filter
	// spends the row cap on economy-shaped rows.
	flowsQuery := fmt.Sprintf(
		"SELECT event_time, event_id, user_id, event, props_json FROM analytics.events "+
			"WHERE event IN ('%s', '%s', '%s') AND JSONHas(props_json, 'currency') "+
			"AND event_time >= ?%s ORDER BY event_time, event_id LIMIT ?",
		economyEventSource, economyEventSink, economyEventTransfer,
		warehouseScopeSuffix(gameID, env),
	)
	flowsArgs := append([]any{windowStart}, warehouseScopeArgs(gameID, env)...)
	flowsArgs = append(flowsArgs, maxEconomyFlowRows)
	flowRows, err := warehouseQuery(ctx, flowsQuery, flowsArgs...)
	if err != nil {
		return nil, err
	}

	// Snapshots reach back for the opening balance (§5.4 window bounded by
	// two mature snapshots); the row cap is shared with the window scan.
	snapshotSince := windowStart.AddDate(0, 0, -economySnapshotLookbackDays)
	snapshotsQuery := fmt.Sprintf(
		"SELECT event_time, event_id, user_id, props_json FROM analytics.events "+
			"WHERE event = '%s' AND JSONHas(props_json, 'currency') "+
			"AND event_time >= ?%s ORDER BY event_time, event_id LIMIT ?",
		economyEventSnapshot,
		warehouseScopeSuffix(gameID, env),
	)
	snapshotsArgs := append([]any{snapshotSince}, warehouseScopeArgs(gameID, env)...)
	snapshotsArgs = append(snapshotsArgs, maxEconomySnapshotRows)
	snapshotRows, err := warehouseQuery(ctx, snapshotsQuery, snapshotsArgs...)
	if err != nil {
		return nil, err
	}

	health := EconomyHealth{WindowDays: days, RegisteredCurrencies: len(registered)}

	// Scan flows: parse + validate. Rows keep their stored order (earliest
	// first), which is what the dedup passes below rely on.
	flows := make([]economyFlowRow, 0, 64)
	scanFlows := func() error {
		for flowRows.Next() {
			var at time.Time
			var eventID, userID, event, props string
			if err := flowRows.Scan(&at, &eventID, &userID, &event, &props); err != nil {
				return fmt.Errorf("%w: scan economy flow: %v", errWarehouseQuery, err)
			}
			health.ScannedFlows++
			row, ok := parseEconomyFlowProps(at, eventID, userID, event, props)
			if !ok {
				health.InvalidRows++
				continue
			}
			flows = append(flows, *row)
		}
		return nil
	}
	if err := scanFlows(); err != nil {
		_ = flowRows.Close()
		return nil, err
	}
	if err := flowRows.Err(); err != nil {
		_ = flowRows.Close()
		return nil, fmt.Errorf("%w: iterate economy flows: %v", errWarehouseQuery, err)
	}
	if err := flowRows.Close(); err != nil {
		return nil, fmt.Errorf("%w: close economy flow scan: %v", errWarehouseQuery, err)
	}

	// Scan snapshots with the same discipline.
	snapshots := make([]economySnapshotRow, 0, 64)
	scanSnapshots := func() error {
		for snapshotRows.Next() {
			var at time.Time
			var eventID, userID, props string
			if err := snapshotRows.Scan(&at, &eventID, &userID, &props); err != nil {
				return fmt.Errorf("%w: scan economy snapshot: %v", errWarehouseQuery, err)
			}
			health.ScannedSnapshots++
			row, ok := parseEconomySnapshotProps(at, eventID, userID, props)
			if !ok {
				health.InvalidRows++
				continue
			}
			snapshots = append(snapshots, *row)
		}
		return nil
	}
	if err := scanSnapshots(); err != nil {
		_ = snapshotRows.Close()
		return nil, err
	}
	if err := snapshotRows.Err(); err != nil {
		_ = snapshotRows.Close()
		return nil, fmt.Errorf("%w: iterate economy snapshots: %v", errWarehouseQuery, err)
	}
	if err := snapshotRows.Close(); err != nil {
		return nil, fmt.Errorf("%w: close economy snapshot scan: %v", errWarehouseQuery, err)
	}

	health.Sampled = health.ScannedFlows >= int64(maxEconomyFlowRows) || health.ScannedSnapshots >= int64(maxEconomySnapshotRows)

	currencyNarrow := strings.TrimSpace(req.Currency)
	userNarrow := strings.TrimSpace(req.UserId)

	// Canonical admission for flows, in contract order: client source
	// exclusion → currency registration → transport dedup (§5.1) →
	// business dedup (§5.2, first record wins). Each scanned row lands in
	// exactly one bucket, so the health counts sum to the valid rows. A
	// caller narrow (currency) is applied later at assembly — it is a
	// presentation slice, not a health finding. legs keeps only winners, in
	// stored (earliest-first) order.
	var legs []economyFlowRow
	seenEventIDs := make(map[string]bool, len(flows))
	txnWinners := make(map[string]bool)
	for _, row := range flows {
		if row.source != "server" {
			health.ClientSourceExcluded++
			continue
		}
		if !registered[row.currency] {
			health.UnregisteredCurrency++
			continue
		}
		if row.eventID != "" {
			if seenEventIDs[row.eventID] {
				health.TransportDuplicates++
				continue
			}
			seenEventIDs[row.eventID] = true
		}
		if txnWinners[row.txnID] {
			health.DuplicateTxnIds++
			// First record wins: the earlier leg stays authoritative. A
			// duplicate never displaces the winner — corrections chain on
			// the canonical set only.
			continue
		}
		txnWinners[row.txnID] = true
		legs = append(legs, row)
	}

	// Orphan reversals: reversal_of must point at a canonical txn_id (§5.3).
	// The check runs over the final winner set, so a reversal whose target
	// arrived later in the scan still resolves.
	for i := range legs {
		if legs[i].reversalOf != "" && !txnWinners[legs[i].reversalOf] {
			health.OrphanReversals++
		}
	}

	// Per-currency per-business-day rollups (UTC business day; D4's
	// timezone configuration is future work, v1 is UTC).
	type dayAgg struct {
		sourceTotal, sinkTotal, transferIn, transferOut int64
		sourceCount, sinkCount, transferCount           int64
	}
	type reasonKey struct{ currency, kind, reason string }
	type reasonAgg struct{ total, count int64 }
	dayByCurrency := map[string]map[string]*dayAgg{}
	reasons := map[reasonKey]*reasonAgg{}
	// Per (user, currency) net flow over the window for reconciliation.
	userNet := map[string]map[string]int64{}
	addUserNet := func(user, currency string, delta int64) {
		if user == "" || strings.HasPrefix(user, systemUserPrefix) {
			return
		}
		if userNet[user] == nil {
			userNet[user] = map[string]int64{}
		}
		userNet[user][currency] += delta
	}
	for _, row := range legs {
		date := row.at.UTC().Truncate(24 * time.Hour).Format("2006-01-02")
		if dayByCurrency[row.currency] == nil {
			dayByCurrency[row.currency] = map[string]*dayAgg{}
		}
		day := dayByCurrency[row.currency][date]
		if day == nil {
			day = &dayAgg{}
			dayByCurrency[row.currency][date] = day
		}
		switch row.kind {
		case economyEventSource:
			day.sourceTotal += row.amount
			day.sourceCount++
			addUserNet(row.userID, row.currency, row.amount)
		case economyEventSink:
			day.sinkTotal += row.amount
			day.sinkCount++
			addUserNet(row.userID, row.currency, -row.amount)
		case economyEventTransfer:
			// One event, two legs (§3.4): custody moves, player supply
			// unchanged — transfers never enter supplyDelta.
			if !strings.HasPrefix(row.fromUser, systemUserPrefix) {
				day.transferOut += row.amount
				addUserNet(row.fromUser, row.currency, -row.amount)
			}
			if !strings.HasPrefix(row.toUser, systemUserPrefix) {
				day.transferIn += row.amount
				addUserNet(row.toUser, row.currency, row.amount)
			}
			day.transferCount++
		}
		rk := reasonKey{currency: row.currency, kind: row.kind, reason: row.reason}
		if agg := reasons[rk]; agg != nil {
			agg.total += row.amount
			agg.count++
		} else {
			reasons[rk] = &reasonAgg{total: row.amount, count: 1}
		}
	}

	// Canonical snapshots: client-source snapshots are never authoritative
	// (§6); registration and the two dedup keys apply as for flows.
	type snapKey struct{ user, currency string }
	snapshotsByKey := map[snapKey][]economySnapshotRow{}
	seenSnapshotEventIDs := make(map[string]bool, len(snapshots))
	seenSnapshotIDs := make(map[string]bool)
	for _, row := range snapshots {
		if row.source != "" && row.source != "server" {
			health.ClientSourceExcluded++
			continue
		}
		if !registered[row.currency] {
			health.UnregisteredCurrency++
			continue
		}
		if row.eventID != "" {
			if seenSnapshotEventIDs[row.eventID] {
				health.TransportDuplicates++
				continue
			}
			seenSnapshotEventIDs[row.eventID] = true
		}
		if seenSnapshotIDs[row.snapshotID] {
			health.DuplicateSnapshotIds++
			continue
		}
		seenSnapshotIDs[row.snapshotID] = true
		key := snapKey{user: row.userID, currency: row.currency}
		snapshotsByKey[key] = append(snapshotsByKey[key], row)
	}

	// Inventory: only (user, currency) pairs with authoritative snapshots
	// appear at all (the inventory trend section renders only when an authoritative snapshot exists).
	inventoryKeys := make([]snapKey, 0, len(snapshotsByKey))
	for key := range snapshotsByKey {
		if userNarrow != "" && key.user != userNarrow {
			continue
		}
		if currencyNarrow != "" && key.currency != currencyNarrow {
			continue
		}
		inventoryKeys = append(inventoryKeys, key)
	}
	sort.Slice(inventoryKeys, func(i, j int) bool {
		if inventoryKeys[i].currency != inventoryKeys[j].currency {
			return inventoryKeys[i].currency < inventoryKeys[j].currency
		}
		return inventoryKeys[i].user < inventoryKeys[j].user
	})
	inventory := make([]EconomyInventory, 0, len(inventoryKeys))
	var inventoryTruncated int64
	for _, key := range inventoryKeys {
		if int64(len(inventory)) >= maxEconomyPairs {
			inventoryTruncated += int64(len(inventoryKeys) - maxEconomyPairs)
			break
		}
		rows := snapshotsByKey[key]
		latest := rows[len(rows)-1]
		history := make([]EconomyInventoryPoint, 0, len(rows))
		for _, r := range rows {
			if r.at.Before(windowStart) {
				continue
			}
			history = append(history, EconomyInventoryPoint{
				At:         r.at.UTC().Format(time.RFC3339),
				Balance:    r.balance,
				SnapshotId: r.snapshotID,
			})
		}
		inventory = append(inventory, EconomyInventory{
			Currency:    key.currency,
			UserId:      key.user,
			Balance:     latest.balance,
			BalanceAsOf: latest.at.UTC().Format(time.RFC3339),
			SnapshotId:  latest.snapshotID,
			History:     history,
		})
	}

	// Reconciliation set: every (player user, currency) that moved in the
	// window or declared an in-window snapshot, narrowed to the request's
	// currency/user slice before the cap applies.
	reconKeys := make([]snapKey, 0)
	seenRecon := make(map[snapKey]bool)
	matchNarrow := func(key snapKey) bool {
		if userNarrow != "" && key.user != userNarrow {
			return false
		}
		if currencyNarrow != "" && key.currency != currencyNarrow {
			return false
		}
		return true
	}
	for user, byCurrency := range userNet {
		for currency := range byCurrency {
			key := snapKey{user: user, currency: currency}
			if !matchNarrow(key) {
				continue
			}
			if !seenRecon[key] {
				seenRecon[key] = true
				reconKeys = append(reconKeys, key)
			}
		}
	}
	for key := range snapshotsByKey {
		if strings.HasPrefix(key.user, systemUserPrefix) {
			continue
		}
		if _, hasFlow := userNet[key.user][key.currency]; hasFlow {
			continue
		}
		if !matchNarrow(key) {
			continue
		}
		reconKeys = append(reconKeys, key)
	}
	sort.Slice(reconKeys, func(i, j int) bool {
		if reconKeys[i].currency != reconKeys[j].currency {
			return reconKeys[i].currency < reconKeys[j].currency
		}
		return reconKeys[i].user < reconKeys[j].user
	})
	reconciliation := make([]EconomyReconciliation, 0, len(reconKeys))
	var reconciliationTruncated int64
	for _, key := range reconKeys {
		if int64(len(reconciliation)) >= maxEconomyPairs {
			reconciliationTruncated += int64(len(reconKeys) - maxEconomyPairs)
			break
		}
		net := userNet[key.user][key.currency]
		recon := EconomyReconciliation{
			UserId:   key.user,
			Currency: key.currency,
			NetFlow:  net,
		}
		if rows := snapshotsByKey[key]; len(rows) > 0 {
			// Opening = latest snapshot strictly before the window; closing
			// = latest snapshot inside it (§5.4).
			var opening, closing *economySnapshotRow
			for i := range rows {
				if rows[i].at.Before(windowStart) {
					opening = &rows[i]
				} else {
					closing = &rows[i]
				}
			}
			if opening != nil {
				b := opening.balance
				recon.OpeningBalance = &b
				recon.OpeningAt = opening.at.UTC().Format(time.RFC3339)
			}
			if closing != nil {
				b := closing.balance
				recon.ClosingBalance = &b
				recon.ClosingAt = closing.at.UTC().Format(time.RFC3339)
			}
			if opening != nil && closing != nil {
				expected := opening.balance + net
				recon.ExpectedClosing = &expected
				switch {
				case expected != closing.balance:
					recon.Verdict = "ledger_discrepancy"
					health.LedgerDiscrepancies++
				case net == 0:
					// Matching balances with zero flow activity: the numbers
					// hold but the verdict refuses "balanced" (§5.5) — an
					// ingest gap is indistinguishable from a quiet window.
					recon.Verdict = "no_flow_data"
				default:
					recon.Verdict = "balanced"
				}
			} else {
				recon.Verdict = "unverifiable"
			}
		} else {
			// Flows without any snapshot: balances unavailable, invariant
			// unverifiable — never zero, never "balanced" (§5.5).
			recon.Verdict = "unverifiable"
		}
		reconciliation = append(reconciliation, recon)
	}

	// Assemble per-currency rollups (only currencies with canonical flow
	// rows appear; the caller's currency narrow slices the list; window
	// totals fold the per-day aggregates).
	currencies := make([]EconomyCurrencyRollup, 0, len(dayByCurrency))
	for currency, byDay := range dayByCurrency {
		if currencyNarrow != "" && currency != currencyNarrow {
			continue
		}
		dates := make([]string, 0, len(byDay))
		for date := range byDay {
			dates = append(dates, date)
		}
		sort.Strings(dates)
		rollup := EconomyCurrencyRollup{Currency: currency, Days: make([]EconomyDayFlow, 0, len(dates))}
		for _, date := range dates {
			day := byDay[date]
			rollup.Days = append(rollup.Days, EconomyDayFlow{
				Date:          date,
				SourceTotal:   day.sourceTotal,
				SinkTotal:     day.sinkTotal,
				TransferIn:    day.transferIn,
				TransferOut:   day.transferOut,
				NetFlow:       day.sourceTotal - day.sinkTotal + day.transferIn - day.transferOut,
				SupplyDelta:   day.sourceTotal - day.sinkTotal,
				SourceCount:   day.sourceCount,
				SinkCount:     day.sinkCount,
				TransferCount: day.transferCount,
			})
			rollup.SourceTotal += day.sourceTotal
			rollup.SinkTotal += day.sinkTotal
			rollup.TransferIn += day.transferIn
			rollup.TransferOut += day.transferOut
		}
		rollup.NetFlow = rollup.SourceTotal - rollup.SinkTotal + rollup.TransferIn - rollup.TransferOut
		rollup.SupplyDelta = rollup.SourceTotal - rollup.SinkTotal
		for _, kind := range []string{economyEventSource, economyEventSink, economyEventTransfer} {
			// Per-currency reason breakdown, sorted for a stable payload.
			currencyReasons := make([]EconomyReason, 0, 8)
			for rk, agg := range reasons {
				if rk.currency == currency && rk.kind == kind {
					currencyReasons = append(currencyReasons, EconomyReason{Reason: rk.reason, Kind: kind, Total: agg.total, Count: agg.count})
				}
			}
			sort.Slice(currencyReasons, func(i, j int) bool {
				if currencyReasons[i].Total != currencyReasons[j].Total {
					return currencyReasons[i].Total > currencyReasons[j].Total
				}
				return currencyReasons[i].Reason < currencyReasons[j].Reason
			})
			rollup.Reasons = append(rollup.Reasons, currencyReasons...)
		}
		currencies = append(currencies, rollup)
	}
	sort.Slice(currencies, func(i, j int) bool {
		return currencies[i].Currency < currencies[j].Currency
	})

	health.InventoryTruncated = inventoryTruncated
	health.ReconciliationTruncated = reconciliationTruncated
	health.InvalidDeclarations = rejectedDecls

	return &EconomyResponse{
		Currencies:     currencies,
		Inventory:      inventory,
		Reconciliation: reconciliation,
		Health:         health,
	}, nil
}
