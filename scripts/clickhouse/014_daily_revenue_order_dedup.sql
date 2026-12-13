-- DATA-004 (D7 / A6 / A7): rebuild analytics.daily_revenue with order-level
-- dedup on (game_id, env, order_id, canonical_status) and the D7 payment
-- status closed set ('paid' canonical, legacy 'success' folded into 'paid').
--
-- Raw analytics.payments is a plain MergeTree: crash redelivery between Send
-- and XACK (or a producer retry under a fresh nonce) can leave duplicate
-- detail rows. First record per (order_id, canonical_status) wins; a later
-- 'refunded' row for the same order_id books on the refund event's own day.
-- Legacy rows with an empty order_id fall back to a row-content hash so they
-- are not collapsed into a single empty-order bucket.
--
-- STOP the analytics worker before running this migration once:
--   docker exec -i croupier-clickhouse clickhouse-client --multiquery < \
--     scripts/clickhouse/014_daily_revenue_order_dedup.sql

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
    d,
    game_id,
    env,
    currency,
    sumIf(amount_cents, st = 'paid')     AS revenue_cents,
    sumIf(amount_cents, st = 'refunded') AS refunds_cents,
    countIf(st = 'failed')               AS failed,
    toUInt64(1)                          AS version
FROM (
    SELECT
        min(toDate(time)) AS d,
        game_id,
        env,
        if(order_id != '', order_id, concat('__legacy__', toString(cityHash64(user_id, time, amount_cents, status)))) AS dedup_order,
        if(lower(status) = 'success', 'paid', lower(status)) AS st,
        argMax(currency, time) AS currency,
        argMax(amount_cents, time) AS amount_cents
    FROM analytics.payments
    GROUP BY game_id, env, dedup_order, st
)
GROUP BY d, game_id, env, currency;

RENAME TABLE analytics.daily_revenue TO analytics.daily_revenue_old,
             analytics.daily_revenue_new TO analytics.daily_revenue;
DROP TABLE analytics.daily_revenue_old;
