package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/analytics/contract"
)

type revRow struct {
	revenue uint64
	refunds uint64
	failed  uint64
	// version is the durable progress version for DATA-021 rows (a Redis INCR
	// counter on the cumulative progress hash, seeded above legacy wall-clock
	// versions). Zero means "no durable version" — the row is either an
	// in-memory-only increment from a hand-built Worker or legacy state; the
	// flush falls back to the wall-clock version for it.
	version uint64
}

func normalizeAggEvent(raw string) string {
	return contract.NormalizeEvent(raw)
}

// parseBusinessTimezones parses ANALYTICS_BUSINESS_TIMEZONES (a JSON object
// mapping "game/env" or "game/*" to an IANA timezone name).
func parseBusinessTimezones(raw string) map[string]string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		slog.Warn("invalid ANALYTICS_BUSINESS_TIMEZONES JSON; using default timezone", "err", err)
		return nil
	}
	return out
}

// locationFor resolves the D4 business timezone for (game, env), falling back
// to the worker default and finally UTC.
func (w *Worker) locationFor(game, env string) *time.Location {
	for _, key := range []string{game + "/" + env, game + "/*"} {
		if tz, ok := w.businessTZ[key]; ok && strings.TrimSpace(tz) != "" {
			if loc, err := contract.ResolveLocation(tz); err == nil {
				return loc
			}
			slog.Warn("invalid business timezone override; falling back", "scope", key, "timezone", tz)
		}
	}
	if loc, err := contract.ResolveLocation(w.defaultTZ); err == nil {
		return loc
	}
	return time.UTC
}

func seenWatermarkKey(game, env string) string {
	return fmt.Sprintf("analytics:seen:%s:%s", game, env)
}

func seenWatermarkInitKey(game, env string) string {
	return fmt.Sprintf("analytics:seen:init:%s:%s", game, env)
}

// bootstrapSeenWatermarks seeds the durable Redis first-seen set (D3) from
// ClickHouse once per (game, env) at worker startup so a user whose first
// event predates this worker is not miscounted as new. Bootstrap failure is
// non-fatal: live SAdd still records new activity, and the new-users HLL
// rebuild derives exact first-seen days from the raw events table.
func (w *Worker) bootstrapSeenWatermarks(ctx context.Context) {
	var scopes []string
	if err := w.ch.Select(ctx, &scopes,
		"SELECT DISTINCT concat(game_id, '|', env) FROM analytics.events WHERE event_time >= ? AND event_time < ?",
		time.Now().UTC().Add(-190*24*time.Hour), time.Now().UTC().Add(time.Minute)); err != nil {
		slog.Warn("first-seen scope discovery failed; continuing with live sets", "err", err)
		return
	}
	for _, scope := range scopes {
		game, env, ok := strings.Cut(scope, "|")
		if !ok || game == "" || env == "" {
			continue
		}
		if w.rdb.Exists(ctx, seenWatermarkInitKey(game, env)).Val() > 0 {
			continue
		}
		var uids []string
		if err := w.ch.Select(ctx, &uids,
			"SELECT DISTINCT user_id FROM analytics.events WHERE game_id = ? AND env = ? AND user_id != ''",
			game, env); err != nil {
			slog.Warn("first-seen watermark bootstrap failed", "game", game, "env", env, "err", err)
			continue
		}
		if len(uids) > 0 {
			members := make([]interface{}, len(uids))
			for i, u := range uids {
				members[i] = u
			}
			if err := w.rdb.SAdd(ctx, seenWatermarkKey(game, env), members...).Err(); err != nil {
				slog.Warn("first-seen watermark seed failed", "game", game, "env", env, "err", err)
				continue
			}
		}
		if err := w.rdb.Set(ctx, seenWatermarkInitKey(game, env), "1", 0).Err(); err != nil {
			slog.Warn("first-seen watermark init marker failed", "err", err)
		}
	}
}

func (w *Worker) touchAgg(ctx context.Context, m map[string]any) {
	// DATA-054: the aggregation side uses the same parser as the detail
	// insert (normalizeTimestamp). The previous inline RFC3339-only parse
	// with a time.Now() fallback put epoch-ts and old events into the
	// processing-time bucket (drifting on every replay) while their raw
	// rows landed at the correct historical event_time.
	t, ok := parseEventTime(asString(m, "ts"))
	if !ok {
		// Explicit invalid disposition: the raw insert rejects the same
		// input (ClickHouse Append parse error -> dead letter), so the
		// event must not aggregate into time-keyed buckets either — a
		// bucket member without an underlying raw row would also break
		// the rebuild-from-raw invariant.
		return
	}
	// Always normalize minute buckets to UTC: the flush side parses the
	// wall-clock strings in the hll key with time.Parse assuming UTC.
	t = t.UTC()
	game := asString(m, "game_id")
	env := asString(m, "env")
	if game == "" || env == "" {
		return
	}
	uid := strings.TrimSpace(asString(m, "user_id"))
	evt := normalizeAggEvent(asString(m, "event"))
	isOnline := contract.IsOnlineEvent(evt)
	isPlayer := contract.IsPlayerEvent(evt)
	// DATA-002 (D1/D9): events without a resolvable account-level user_id are
	// excluded from activity/online metrics and counted under data health.
	if uid == "" {
		if isPlayer || isOnline {
			healthKey := fmt.Sprintf("analytics:health:missing_user_id:%s:%s", game, env)
			if err := w.rdb.HIncrBy(ctx, healthKey, "count", 1).Err(); err != nil {
				slog.Warn("missing user_id health counter failed", "err", err)
			}
		}
		return
	}
	if !isOnline && !isPlayer {
		return
	}

	loc := w.locationFor(game, env)
	day := contract.BusinessDay(t, loc)
	seenAdded := false
	if isPlayer {
		// DATA-002 (D3): first-ever active user in this (game, env) scope.
		// The durable Redis set is seeded from ClickHouse at worker startup
		// (ensureGroups) and healed on rebuild — never queried on the hot path.
		added, err := w.rdb.SAdd(ctx, seenWatermarkKey(game, env), uid).Result()
		if err != nil {
			slog.Warn("first-seen watermark SAdd failed", "err", err)
		}
		seenAdded = added > 0
	}

	w.aggMu.Lock()
	defer w.aggMu.Unlock()
	// minute online (heartbeat or session_start)
	if isOnline {
		min := t.Truncate(time.Minute)
		k := fmt.Sprintf("hll:online:%s:%s:%s", game, env, min.Format("200601021504"))
		// DATA-020: the flush marker is durable, so a kill after the raw
		// event was ACKed but before the aggregate row landed still leaves
		// the next worker a flush obligation. A failed HLL write additionally
		// marks the bucket for rebuild from the persisted raw events.
		w.markAggDirty(ctx, aggDirtyMinutePrefix+k)
		if err := w.agg().PFAdd(ctx, k, uid).Err(); err != nil {
			slog.Warn("minute HLL write failed; marked for rebuild", "key", k, "err", err)
			w.markAggRebuild(ctx, aggRebuildMinutePrefix+k)
		} else {
			_ = w.agg().Expire(ctx, k, 48*time.Hour).Err()
		}
		w.touchedMinutes[k] = struct{}{}
	}
	// DAU (D2: any allowlisted player event, bucketed by D4 business day)
	if isPlayer {
		k := fmt.Sprintf("hll:dau:%s:%s:%s", game, env, day)
		dk := fmt.Sprintf("%s|%s|%s", day, game, env)
		w.markAggDirty(ctx, aggDirtyDayPrefix+dk)
		if err := w.agg().PFAdd(ctx, k, uid).Err(); err != nil {
			slog.Warn("dau HLL write failed; marked for rebuild", "key", k, "err", err)
			w.markAggRebuild(ctx, aggRebuildDayPrefix+"dau:"+dk)
		} else {
			_ = w.agg().Expire(ctx, k, 30*24*time.Hour).Err()
		}
		w.touchedDays[dk] = struct{}{}
	}
	// new users (D3: first-ever active day in scope)
	if seenAdded {
		k := fmt.Sprintf("hll:new:%s:%s:%s", game, env, day)
		dk := fmt.Sprintf("%s|%s|%s", day, game, env)
		w.markAggDirty(ctx, aggDirtyDayPrefix+dk)
		if err := w.agg().PFAdd(ctx, k, uid).Err(); err != nil {
			slog.Warn("new HLL write failed; marked for rebuild", "key", k, "err", err)
			w.markAggRebuild(ctx, aggRebuildDayPrefix+"new:"+dk)
		} else {
			_ = w.agg().Expire(ctx, k, 30*24*time.Hour).Err()
		}
		w.touchedDays[dk] = struct{}{}
	}
}

func (w *Worker) flush(ctx context.Context) error {
	if err := w.flushBatches(ctx); err != nil {
		slog.Warn("flush batches", "err", err)
	}
	// Snapshot/sync ownership (DATA-014): inside aggMu, move the shared state wholesale
	// into a local snapshot and clear the shared maps, then release the lock and do the
	// ClickHouse I/O against the snapshot. Writers (touchAgg/commitRevenue) are no longer
	// blocked by a long-held lock; on I/O failure the item is merged back into the shared
	// map (accumulated rather than overwritten if the writer already rebuilt the same key),
	// so failed retries lose no increments. After the snapshot transfer, new writer values
	// land in the shared map and cannot be wrongly deleted by this flush.
	w.aggMu.Lock()
	minSnap := make(map[string]struct{}, len(w.touchedMinutes))
	for k := range w.touchedMinutes {
		minSnap[k] = struct{}{}
	}
	w.touchedMinutes = map[string]struct{}{}
	daySnap := make(map[string]struct{}, len(w.touchedDays))
	for k := range w.touchedDays {
		daySnap[k] = struct{}{}
	}
	w.touchedDays = map[string]struct{}{}
	revSnap := make(map[string]*revRow, len(w.revAgg))
	for k, rv := range w.revAgg {
		revSnap[k] = rv
	}
	w.revAgg = map[string]*revRow{}
	w.aggMu.Unlock()

	// The wall-clock string inside the key is already normalized to UTC (touchAgg); the
	// comparison baseline is UTC too.
	nowMin := time.Now().UTC().Truncate(time.Minute)
	// flush minute_online for minutes earlier than current minute
	for k := range minSnap {
		parts := strings.Split(k, ":") // hll:online:game:env:YYYYMMDDHHmm
		if len(parts) < 5 {
			// An unparseable key is garbage data: drop it (the shared map is already
			// cleared, so it is not written back) to avoid failing retries on every flush.
			// Only I/O failures remerge to preserve the key.
			continue
		}
		ts := parts[len(parts)-1]
		t, err := time.Parse("200601021504", ts)
		if err != nil {
			// Bad time string: not flushable, drop it (original semantics: delete).
			continue
		}
		if !t.Before(nowMin) {
			// Current/future minutes: kept until they become the past, then flushed (original
			// semantics).
			w.remergeTouchedMinute(k)
			continue
		}
		game := parts[2]
		env := parts[3]
		// DATA-020: a bucket whose HLL write failed is rebuilt from the
		// persisted raw events here, before the count is read. On rebuild
		// failure, keep the bucket dirty for the next flush rather than
		// writing a false zero.
		if err := w.ensureHLL(ctx, k, aggRebuildMinutePrefix+k, 48*time.Hour); err != nil {
			slog.Warn("rebuild minute HLL", "key", k, "err", err)
			w.remergeTouchedMinute(k)
			continue
		}
		n, err := w.rdb.PFCount(ctx, k).Result()
		if err != nil {
			slog.Warn("pfcount", "key", k, "err", err)
			w.remergeTouchedMinute(k)
			continue
		}
		if n < 0 {
			n = 0
		}
		ver := uint64(time.Now().Unix())
		batch, err := w.ch.PrepareBatch(ctx, "INSERT INTO analytics.minute_online (m, game_id, env, online, version)")
		if err != nil {
			slog.Warn("ch batch", "err", err)
			w.remergeTouchedMinute(k)
			continue
		}
		if err := batch.Append(t, game, env, uint32(n), ver); err != nil {
			slog.Warn("batch append", "err", err)
			w.remergeTouchedMinute(k)
			continue
		}
		if err := batch.Send(); err != nil {
			slog.Warn("batch send", "err", err)
			w.remergeTouchedMinute(k)
			continue
		}
		// The aggregate row is durable: drop the rebuild obligation. A new
		// event may have re-marked this bucket while the row was being
		// written; re-add it so a crash before the next flush still leaves
		// the obligation durable.
		w.clearAggDirty(ctx, aggDirtyMinutePrefix+k)
		w.aggMu.Lock()
		_, stillTouched := w.touchedMinutes[k]
		w.aggMu.Unlock()
		if stillTouched {
			w.markAggDirty(ctx, aggDirtyMinutePrefix+k)
		}
	}
	// flush daily_users
	for dk := range daySnap {
		sp := strings.Split(dk, "|")
		if len(sp) != 3 {
			// Bad key discarded (original semantics).
			continue
		}
		day, game, env := sp[0], sp[1], sp[2]
		kdau := fmt.Sprintf("hll:dau:%s:%s:%s", game, env, day)
		knew := fmt.Sprintf("hll:new:%s:%s:%s", game, env, day)
		// DATA-020: both daily HLLs are rebuildable from the raw events. If
		// either rebuild fails, keep the day dirty for the next flush instead
		// of persisting a partial/zero daily row.
		if err := w.ensureHLL(ctx, kdau, aggRebuildDayPrefix+"dau:"+dk, 30*24*time.Hour); err != nil {
			slog.Warn("rebuild dau HLL", "key", kdau, "err", err)
			w.remergeTouchedDay(dk)
			continue
		}
		if err := w.ensureHLL(ctx, knew, aggRebuildDayPrefix+"new:"+dk, 30*24*time.Hour); err != nil {
			slog.Warn("rebuild new HLL", "key", knew, "err", err)
			w.remergeTouchedDay(dk)
			continue
		}
		dau, err := w.rdb.PFCount(ctx, kdau).Result()
		if err != nil {
			// A PFCount failure must not overwrite the day's real DAU with 0 (ReplacingMergeTree
			// replaces by version); merge back into the shared map for the next retry (same
			// semantics as minute_online).
			slog.Warn("pfcount dau", "key", kdau, "err", err)
			w.remergeTouchedDay(dk)
			continue
		}
		neu, err := w.rdb.PFCount(ctx, knew).Result()
		if err != nil {
			slog.Warn("pfcount new", "key", knew, "err", err)
			w.remergeTouchedDay(dk)
			continue
		}
		d, _ := time.Parse("2006-01-02", day)
		ver := uint64(time.Now().Unix())
		tzName := w.locationFor(game, env).String()
		batch, err := w.ch.PrepareBatch(ctx, "INSERT INTO analytics.daily_users (d, game_id, env, dau, new_users, timezone, version)")
		if err != nil {
			slog.Warn("ch daily_users", "err", err)
			w.remergeTouchedDay(dk)
			continue
		}
		if err := batch.Append(d, game, env, uint64(max0(dau)), uint64(max0(neu)), tzName, ver); err != nil {
			slog.Warn("daily_users append", "err", err)
			w.remergeTouchedDay(dk)
			continue
		}
		if err := batch.Send(); err != nil {
			slog.Warn("daily_users send", "err", err)
			w.remergeTouchedDay(dk)
			continue
		}
		// The daily_users row is durable: drop the rebuild obligation (both
		// the dau and new HLLs are covered by this one day marker). Re-add if
		// a new event re-marked the day during the flush, same as minutes.
		w.clearAggDirty(ctx, aggDirtyDayPrefix+dk)
		w.aggMu.Lock()
		_, stillTouched := w.touchedDays[dk]
		w.aggMu.Unlock()
		if stillTouched {
			w.markAggDirty(ctx, aggDirtyDayPrefix+dk)
		}
	}
	// flush daily_revenue
	for rk, rv := range revSnap {
		sp := strings.Split(rk, "|")
		if len(sp) != 4 {
			// Bad key kept (original semantics: continue without delete, so a retry can fix
			// it).
			w.remergeRev(rk, rv)
			continue
		}
		day, game, env, currency := sp[0], sp[1], sp[2], sp[3]
		d, _ := time.Parse("2006-01-02", day)
		// DATA-021: the snapshot row is a cumulative total, not an increment.
		// Its durable version (Redis INCR, strictly monotonic per revKey
		// across workers and seeded above legacy wall-clock versions) makes
		// rewriting it idempotent under ReplacingMergeTree FINAL — the same
		// total can be flushed twice (crash between Send and marker clear)
		// without ever double counting. Versionless rows keep the legacy
		// wall-clock version.
		ver := rv.version
		if ver == 0 {
			ver = uint64(time.Now().Unix())
		}
		// DATA-004: currency is part of the row key — one row per
		// (game, env, currency, day), never a cross-currency sum.
		batch, err := w.ch.PrepareBatch(ctx, "INSERT INTO analytics.daily_revenue (d, game_id, env, currency, revenue_cents, refunds_cents, failed, version)")
		if err != nil {
			slog.Warn("ch daily_revenue", "err", err)
			w.remergeRev(rk, rv)
			continue
		}
		if err := batch.Append(d, game, env, currency, rv.revenue, rv.refunds, rv.failed, ver); err != nil {
			slog.Warn("daily_revenue append", "err", err)
			w.remergeRev(rk, rv)
			continue
		}
		if err := batch.Send(); err != nil {
			slog.Warn("daily_revenue send", "err", err)
			w.remergeRev(rk, rv)
			continue
		}
		// The cumulative row is durable: drop the revenue flush obligation.
		// If a payment advanced the same revKey while the row was being
		// written, commitRevenueDurable has already re-marked it and refreshed
		// revAgg (its map entry exists again) — keep both.
		w.aggMu.Lock()
		_, readvanced := w.revAgg[rk]
		w.aggMu.Unlock()
		if !readvanced {
			w.clearRevenueProgress(ctx, rk)
		}
	}
	return nil
}

// remergeTouchedMinute merges a minute_online key whose flush failed back into the
// shared map; if the writer already rebuilt the same key, it is kept (the writer keeps
// accumulating the new value, the snapshot item is stale, so it does not overwrite).
func (w *Worker) remergeTouchedMinute(k string) {
	w.aggMu.Lock()
	defer w.aggMu.Unlock()
	if _, ok := w.touchedMinutes[k]; ok {
		return
	}
	w.touchedMinutes[k] = struct{}{}
}

// remergeTouchedDay merges a daily_users key whose flush failed back into the shared
// map (same semantics as remergeTouchedMinute).
func (w *Worker) remergeTouchedDay(k string) {
	w.aggMu.Lock()
	defer w.aggMu.Unlock()
	if _, ok := w.touchedDays[k]; ok {
		return
	}
	w.touchedDays[k] = struct{}{}
}

// remergeRev merges a daily_revenue snapshot whose flush failed back into the
// shared map. For legacy increment rows (versionless) the values are
// accumulated (not overwritten), so failed retries lose no increments.
// DATA-021 rows are cumulative totals, not increments — adding them would
// double count — so between two versioned rows the higher version is the
// newer truth and replaces wholesale, and a stale snapshot whose total is
// already contained in the newer one is dropped.
func (w *Worker) remergeRev(k string, rv *revRow) {
	w.aggMu.Lock()
	defer w.aggMu.Unlock()
	cur := w.revAgg[k]
	if cur == nil {
		w.revAgg[k] = rv
		return
	}
	if rv.version > 0 && cur.version > 0 {
		if rv.version > cur.version {
			w.revAgg[k] = rv
		}
		return
	}
	cur.revenue += rv.revenue
	cur.refunds += rv.refunds
	cur.failed += rv.failed
}

func max0(n int64) int64 {
	if n < 0 {
		return 0
	}
	return n
}
