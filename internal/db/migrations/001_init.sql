-- GatePilot OSS MVP-1 Initial Schema
-- Dual Graph (Asset Graph + Exploration Graph) + Traffic Recorder + Mail + Findings

CREATE TABLE IF NOT EXISTS projects (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    authorized      BOOLEAN NOT NULL DEFAULT FALSE,
    allowed_hosts   JSONB NOT NULL DEFAULT '[]'::jsonb,
    allowed_paths   JSONB NOT NULL DEFAULT '[]'::jsonb,
    max_qps         DOUBLE PRECISION NOT NULL DEFAULT 5.0,
    max_requests    INTEGER NOT NULL DEFAULT 100,
    dye_header      TEXT NOT NULL DEFAULT 'X-GatePilot-Dye',
    dye_value       TEXT NOT NULL DEFAULT 'authorized-eval',
    credential_pref TEXT NOT NULL DEFAULT 'gp_test_',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS asset_nodes (
    id              TEXT PRIMARY KEY,
    project_id      TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    node_type       TEXT NOT NULL, -- entry_point | auth_method | endpoint | defense_control
    name            TEXT NOT NULL,
    metadata        JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS asset_edges (
    id              TEXT PRIMARY KEY,
    project_id      TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    source_node_id  TEXT NOT NULL REFERENCES asset_nodes(id) ON DELETE CASCADE,
    target_node_id  TEXT NOT NULL REFERENCES asset_nodes(id) ON DELETE CASCADE,
    relation        TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS assessment_runs (
    id              TEXT PRIMARY KEY,
    project_id      TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    status          TEXT NOT NULL DEFAULT 'pending', -- pending | running | completed | stopped | failed
    score           INTEGER NOT NULL DEFAULT 0,
    requests_used   INTEGER NOT NULL DEFAULT 0,
    started_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at     TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS exploration_steps (
    id              TEXT PRIMARY KEY,
    run_id          TEXT NOT NULL REFERENCES assessment_runs(id) ON DELETE CASCADE,
    asset_node_id   TEXT NOT NULL DEFAULT '',
    playbook_id     TEXT NOT NULL,
    intent          TEXT NOT NULL,
    outcome         TEXT NOT NULL DEFAULT 'pending', -- pending | blocked | bypassed | error
    summary         TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS traffic_records (
    id              TEXT PRIMARY KEY,
    project_id      TEXT NOT NULL DEFAULT '',
    run_id          TEXT NOT NULL DEFAULT '',
    step_id         TEXT NOT NULL DEFAULT '',
    asset_node_id   TEXT NOT NULL DEFAULT '',
    method          TEXT NOT NULL,
    url             TEXT NOT NULL,
    req_headers     JSONB NOT NULL DEFAULT '{}'::jsonb,
    req_body        TEXT NOT NULL DEFAULT '',
    status_code     INTEGER NOT NULL DEFAULT 0,
    resp_headers    JSONB NOT NULL DEFAULT '{}'::jsonb,
    resp_body       TEXT NOT NULL DEFAULT '',
    duration_ms     BIGINT NOT NULL DEFAULT 0,
    dyed            BOOLEAN NOT NULL DEFAULT FALSE,
    error_message   TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_traffic_records_run_id ON traffic_records(run_id);
CREATE INDEX IF NOT EXISTS idx_traffic_records_created_at ON traffic_records(created_at DESC);

CREATE TABLE IF NOT EXISTS mail_messages (
    id              TEXT PRIMARY KEY,
    run_id          TEXT NOT NULL DEFAULT '',
    recipient       TEXT NOT NULL,
    sender          TEXT NOT NULL DEFAULT '',
    subject         TEXT NOT NULL DEFAULT '',
    body            TEXT NOT NULL DEFAULT '',
    extracted_code  TEXT NOT NULL DEFAULT '',
    extracted_link  TEXT NOT NULL DEFAULT '',
    received_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS findings (
    id              TEXT PRIMARY KEY,
    project_id      TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    run_id          TEXT NOT NULL REFERENCES assessment_runs(id) ON DELETE CASCADE,
    playbook_id     TEXT NOT NULL,
    entry_point     TEXT NOT NULL,
    auth_method     TEXT NOT NULL,
    severity        TEXT NOT NULL, -- critical | high | medium | low | info
    title           TEXT NOT NULL,
    remediation     TEXT NOT NULL DEFAULT '',
    evidence_ids    JSONB NOT NULL DEFAULT '[]'::jsonb,
    retest_status   TEXT NOT NULL DEFAULT 'open', -- open | fixed | regressed
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
