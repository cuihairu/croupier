-- DATA-002 (D4): record the business timezone used to bucket daily_users.
-- Existing rows were bucketed in UTC, so DEFAULT 'UTC' backfills them truthfully.
ALTER TABLE analytics.daily_users
    ADD COLUMN IF NOT EXISTS timezone LowCardinality(String) DEFAULT 'UTC' AFTER new_users;
