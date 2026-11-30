-- GatePilot Plan B: Target-Centric Assets & Centralized Findings Schema
-- Idempotent migration: safe to run multiple times on existing databases.

CREATE TABLE IF NOT EXISTS targets (
    id              TEXT PRIMARY KEY,
    main_domain     TEXT NOT NULL UNIQUE,
    company         TEXT NOT NULL DEFAULT '',
    hosts           JSONB NOT NULL DEFAULT '[]'::jsonb,
    first_seen_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_task_id    TEXT NOT NULL DEFAULT '',
    last_score      INTEGER NOT NULL DEFAULT 100,
    last_summary    TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_targets_last_seen_at ON targets(last_seen_at DESC);

CREATE TABLE IF NOT EXISTS task_targets (
    task_id         TEXT NOT NULL,
    target_id       TEXT NOT NULL REFERENCES targets(id) ON DELETE CASCADE,
    main_domain     TEXT NOT NULL,
    host            TEXT NOT NULL DEFAULT '',
    target_url      TEXT NOT NULL DEFAULT '',
    covered_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (task_id, target_id)
);

CREATE INDEX IF NOT EXISTS idx_task_targets_target_id ON task_targets(target_id);
CREATE INDEX IF NOT EXISTS idx_task_targets_main_domain ON task_targets(main_domain);

CREATE TABLE IF NOT EXISTS task_assets (
    task_id         TEXT NOT NULL,
    asset_id        TEXT NOT NULL,
    target_id       TEXT NOT NULL DEFAULT '',
    tested          BOOLEAN NOT NULL DEFAULT FALSE,
    tested_at       TIMESTAMPTZ,
    PRIMARY KEY (task_id, asset_id)
);

CREATE INDEX IF NOT EXISTS idx_task_assets_task_tested ON task_assets(task_id, tested);
CREATE INDEX IF NOT EXISTS idx_task_assets_target_id ON task_assets(target_id);

-- Evolve findings table for centralized fingerprint deduplication and target linkage.
ALTER TABLE findings ADD COLUMN IF NOT EXISTS target_id TEXT REFERENCES targets(id) ON DELETE SET NULL;
ALTER TABLE findings ADD COLUMN IF NOT EXISTS main_domain TEXT NOT NULL DEFAULT '';
ALTER TABLE findings ADD COLUMN IF NOT EXISTS host TEXT NOT NULL DEFAULT '';
ALTER TABLE findings ADD COLUMN IF NOT EXISTS path TEXT NOT NULL DEFAULT '';
ALTER TABLE findings ADD COLUMN IF NOT EXISTS param_name TEXT NOT NULL DEFAULT '';
ALTER TABLE findings ADD COLUMN IF NOT EXISTS vuln_type TEXT NOT NULL DEFAULT '';
ALTER TABLE findings ADD COLUMN IF NOT EXISTS fingerprint TEXT NOT NULL DEFAULT '';
ALTER TABLE findings ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'open';
ALTER TABLE findings ADD COLUMN IF NOT EXISTS summary TEXT NOT NULL DEFAULT '';
ALTER TABLE findings ADD COLUMN IF NOT EXISTS first_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW();
ALTER TABLE findings ADD COLUMN IF NOT EXISTS last_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW();
ALTER TABLE findings ADD COLUMN IF NOT EXISTS verify_count INTEGER NOT NULL DEFAULT 1;
ALTER TABLE findings ADD COLUMN IF NOT EXISTS source_task_id TEXT NOT NULL DEFAULT '';
ALTER TABLE findings ADD COLUMN IF NOT EXISTS last_task_id TEXT NOT NULL DEFAULT '';
ALTER TABLE findings ADD COLUMN IF NOT EXISTS evidence JSONB NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE findings ADD COLUMN IF NOT EXISTS asset_id TEXT NOT NULL DEFAULT '';
ALTER TABLE findings ADD COLUMN IF NOT EXISTS retest_note TEXT NOT NULL DEFAULT '';
ALTER TABLE findings ADD COLUMN IF NOT EXISTS retested_at TIMESTAMPTZ;

CREATE UNIQUE INDEX IF NOT EXISTS idx_findings_fingerprint_unique
    ON findings(fingerprint) WHERE fingerprint <> '';
CREATE INDEX IF NOT EXISTS idx_findings_target_status ON findings(target_id, status);
CREATE INDEX IF NOT EXISTS idx_findings_main_domain ON findings(main_domain);
CREATE INDEX IF NOT EXISTS idx_findings_severity ON findings(severity);

CREATE TABLE IF NOT EXISTS finding_status_history (
    id              TEXT PRIMARY KEY,
    finding_id      TEXT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
    task_id         TEXT NOT NULL DEFAULT '',
    from_status     TEXT NOT NULL DEFAULT '',
    to_status       TEXT NOT NULL,
    reason          TEXT NOT NULL DEFAULT '',
    changed_by      TEXT NOT NULL DEFAULT 'system',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_finding_status_history_finding
    ON finding_status_history(finding_id, created_at DESC);

-- Optional target metadata columns on asset_nodes for fast target-scoped lookup.
ALTER TABLE asset_nodes ADD COLUMN IF NOT EXISTS target_id TEXT NOT NULL DEFAULT '';
ALTER TABLE asset_nodes ADD COLUMN IF NOT EXISTS main_domain TEXT NOT NULL DEFAULT '';
ALTER TABLE asset_nodes ADD COLUMN IF NOT EXISTS host TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_asset_nodes_main_domain ON asset_nodes(main_domain);
