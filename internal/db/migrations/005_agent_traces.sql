-- GatePilot: Persistent Non-Worker Agent Execution Traces
-- Stores Planner, MainAgent, Goals, and Retester execution steps separately
-- from worker_traces so agent-to-agent worker inspection stays isolated while
-- operator debugging and post-restart forensics remain lossless.

CREATE TABLE IF NOT EXISTS agent_traces (
    id          BIGSERIAL PRIMARY KEY,
    task_id     TEXT NOT NULL,
    actor_role  TEXT NOT NULL,
    run_ref     TEXT NOT NULL DEFAULT '',
    step_id     TEXT NOT NULL,
    kind        TEXT NOT NULL DEFAULT 'tool_result',
    tool_name   TEXT NOT NULL DEFAULT '',
    is_error    BOOLEAN NOT NULL DEFAULT FALSE,
    arguments   TEXT NOT NULL DEFAULT '',
    summary     TEXT NOT NULL DEFAULT '',
    detail      TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (task_id, actor_role, run_ref, step_id)
);

CREATE INDEX IF NOT EXISTS idx_agent_traces_task_role
    ON agent_traces(task_id, actor_role, id DESC);

CREATE INDEX IF NOT EXISTS idx_agent_traces_task_id
    ON agent_traces(task_id, id DESC);
