-- DATA-004: add the currency dimension to analytics.daily_revenue.
-- single-use migration for already-initialized volumes).
--
-- docker-entrypoint-initdb.d only replays on FIRST-TIME volume init, so a
-- volume created before this change keeps the old layout. ORDER BY grows by
-- currency, so the table is rebuilt: create the corrected table, recompute
-- the daily rows FROM THE PAYMENTS DETAIL (which retains each payment's
-- currency), swap via RENAME, then drop the old table.
--
-- The old daily_revenue rows are cross-currency sums and cannot be split
-- after the fact; recomputing from the detail table replaces that broken
-- history with per-currency truth. Days the detail no longer covers (e.g.
-- detail retention shorter than aggregate retention) are lost with the old
-- rows — an accepted tradeoff, noted in docs/analytics/index.md.
--
-- STOP the analytics worker before running this, then run it once:
--   docker exec -i croupier-clickhouse clickhouse-client --multiquery < \
--     scripts/clickhouse/012_daily_revenue_currency.sql
-- (It is NOT idempotent: re-running re-copies rows and may duplicate data.
--  Rebuilt rows carry version 1 — fresh table, no version competition; the
--  worker's seeded versions (seed + 1 and up) supersede them on the next
--  advance of the current day.)

CREATE TABLE IF NOT EXISTS analytics.daily_revenue_new (
    d             Date,
    game_id       LowCardinality(String),
    env           LowCardinality(String),
    currency      LowCardinality(String),
    revenue_cents UInt64,
    refunds_cents UInt64,
    failed        UInt64,
    version       UInt64
) ENGINE = ReplacingMergeTree(version)
ORDER BY (game_id, env, currency, d);

INSERT INTO analytics.daily_revenue_new (d, game_id, env, currency, revenue_cents, refunds_cents, failed, version)
SELECT
    toDate(time)                                             AS d,
    game_id,
    env,
    currency,
    sumIf(amount_cents, lower(status) = 'success')           AS revenue_cents,
    sumIf(amount_cents, lower(status) = 'refunded')          AS refunds_cents,
    countIf(lower(status) = 'failed')                        AS failed,
    toUInt64(1)                                              AS version
FROM analytics.payments
GROUP BY d, game_id, env, currency;

RENAME TABLE analytics.daily_revenue TO analytics.daily_revenue_old,
             analytics.daily_revenue_new TO analytics.daily_revenue;
DROP TABLE analytics.daily_revenue_old;
