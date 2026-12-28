BEGIN;

CREATE TABLE IF NOT EXISTS alert_deliveries (
    id                TEXT PRIMARY KEY,
    dedup_key         TEXT NOT NULL,
    endpoint          TEXT NOT NULL,
    payload           JSONB NOT NULL,
    headers           JSONB NOT NULL DEFAULT '{}'::jsonb,
    status            TEXT NOT NULL CHECK (status IN ('pending', 'running', 'succeeded', 'dead')),
    attempts          INTEGER NOT NULL DEFAULT 0,
    max_attempts      INTEGER NOT NULL CHECK (max_attempts > 0),
    retry_interval_ms BIGINT NOT NULL DEFAULT 1000 CHECK (retry_interval_ms >= 0),
    next_attempt_at   TIMESTAMPTZ NOT NULL,
    last_error        TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at      TIMESTAMPTZ
);

ALTER TABLE alert_deliveries
    ADD COLUMN IF NOT EXISTS retry_interval_ms BIGINT NOT NULL DEFAULT 1000 CHECK (retry_interval_ms >= 0);

CREATE INDEX IF NOT EXISTS alert_deliveries_due_idx
    ON alert_deliveries (next_attempt_at)
    WHERE status IN ('pending', 'running');

CREATE INDEX IF NOT EXISTS alert_deliveries_dedup_idx
    ON alert_deliveries (dedup_key, created_at DESC);

CREATE TABLE IF NOT EXISTS alert_cooldowns (
    dedup_key  TEXT PRIMARY KEY,
    expires_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS alert_cooldowns_expiry_idx ON alert_cooldowns (expires_at);

COMMIT;
