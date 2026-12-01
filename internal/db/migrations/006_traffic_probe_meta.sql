ALTER TABLE traffic_records
    ADD COLUMN IF NOT EXISTS probe_meta JSONB NOT NULL DEFAULT '{}'::jsonb;
