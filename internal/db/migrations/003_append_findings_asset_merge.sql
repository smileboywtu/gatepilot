-- GatePilot Route A+: Append-Only Findings by ID + Lossless Asset Node Merge
-- Idempotent migration (003): does not modify 002_target_centric.sql.

-- 1. Downgrade fingerprint from UNIQUE constraint to a regular non-unique index
--    so findings are appended idempotently by ID across tasks (zero write-time merge/overwrite).
DROP INDEX IF EXISTS idx_findings_fingerprint_unique;
CREATE INDEX IF NOT EXISTS idx_findings_fingerprint
    ON findings(fingerprint) WHERE fingerprint <> '';

-- 2. Track first_seen_at / last_seen_at on asset_nodes for lossless multi-task asset evolution.
ALTER TABLE asset_nodes ADD COLUMN IF NOT EXISTS first_seen_at TIMESTAMPTZ;
ALTER TABLE asset_nodes ADD COLUMN IF NOT EXISTS last_seen_at TIMESTAMPTZ;

UPDATE asset_nodes SET first_seen_at = created_at WHERE first_seen_at IS NULL;
UPDATE asset_nodes SET last_seen_at = created_at WHERE last_seen_at IS NULL;

ALTER TABLE asset_nodes ALTER COLUMN first_seen_at SET DEFAULT NOW();
ALTER TABLE asset_nodes ALTER COLUMN last_seen_at SET DEFAULT NOW();
ALTER TABLE asset_nodes ALTER COLUMN first_seen_at SET NOT NULL;
ALTER TABLE asset_nodes ALTER COLUMN last_seen_at SET NOT NULL;

CREATE INDEX IF NOT EXISTS idx_asset_nodes_last_seen_at ON asset_nodes(last_seen_at DESC);
