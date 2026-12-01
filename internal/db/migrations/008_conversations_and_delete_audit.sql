-- 008: Dedicated task_conversations table (supports preserving conversations when tasks are deleted)
-- and task_delete_audit table for auditable destructive task deletions.

CREATE TABLE IF NOT EXISTS task_conversations (
    id             TEXT PRIMARY KEY,
    task_id        TEXT REFERENCES assessment_runs(id) ON DELETE SET NULL,
    source_task_id TEXT NOT NULL DEFAULT '',
    target_url     TEXT NOT NULL DEFAULT '',
    role           TEXT NOT NULL,
    content        TEXT NOT NULL,
    actions_taken  JSONB NOT NULL DEFAULT '[]'::jsonb,
    detached_at    TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_task_conversations_task_id
    ON task_conversations(task_id, created_at ASC);

CREATE INDEX IF NOT EXISTS idx_task_conversations_source_task_id
    ON task_conversations(source_task_id, created_at ASC);

CREATE INDEX IF NOT EXISTS idx_task_conversations_detached_at
    ON task_conversations(detached_at DESC)
    WHERE detached_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS task_delete_audit (
    id              TEXT PRIMARY KEY,
    task_id         TEXT NOT NULL,
    target_url      TEXT NOT NULL DEFAULT '',
    main_domain     TEXT NOT NULL DEFAULT '',
    previous_status TEXT NOT NULL DEFAULT '',
    options         JSONB NOT NULL DEFAULT '{}'::jsonb,
    counts          JSONB NOT NULL DEFAULT '{}'::jsonb,
    warnings        JSONB NOT NULL DEFAULT '[]'::jsonb,
    status          TEXT NOT NULL DEFAULT 'completed',
    error_message   TEXT NOT NULL DEFAULT '',
    duration_ms     BIGINT NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_task_delete_audit_task_id
    ON task_delete_audit(task_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_task_delete_audit_created_at
    ON task_delete_audit(created_at DESC);
