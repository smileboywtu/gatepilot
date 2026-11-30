-- GatePilot: Persistent Worker Trace Storage (dual summary + detail columns)
-- Enables restart-safe worker trace inspection, deep keyword search over detail,
-- and summary-only queries without transferring bulky detail payloads.

CREATE TABLE IF NOT EXISTS worker_traces (
    id          BIGSERIAL PRIMARY KEY,
    task_id     TEXT NOT NULL,
    intent_id   TEXT NOT NULL,
    step_id     TEXT NOT NULL,
    worker_id   TEXT NOT NULL DEFAULT '',
    kind        TEXT NOT NULL DEFAULT 'tool_result',
    tool_name   TEXT NOT NULL DEFAULT '',
    is_error    BOOLEAN NOT NULL DEFAULT FALSE,
    arguments   TEXT NOT NULL DEFAULT '',
    summary     TEXT NOT NULL DEFAULT '',
    detail      TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (task_id, intent_id, step_id)
);

CREATE INDEX IF NOT EXISTS idx_worker_traces_task_intent
    ON worker_traces(task_id, intent_id, id ASC);

CREATE INDEX IF NOT EXISTS idx_worker_traces_task_id
    ON worker_traces(task_id, id DESC);
