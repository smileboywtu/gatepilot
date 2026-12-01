-- Rollback for 007_findings_run_id_nullable.sql
-- Fails fast if any detached findings (run_id IS NULL) exist; caller must either
-- delete detached findings or attach them to a valid assessment_runs row first.
DO $$
DECLARE
    orphan_cnt BIGINT;
BEGIN
    SELECT COUNT(*) INTO orphan_cnt FROM findings WHERE run_id IS NULL;
    IF orphan_cnt > 0 THEN
        RAISE EXCEPTION 'cannot rollback 007: % findings have NULL run_id (delete or rebind them first)', orphan_cnt;
    END IF;
END $$;

ALTER TABLE findings DROP CONSTRAINT IF EXISTS findings_run_id_fkey;
ALTER TABLE findings ALTER COLUMN run_id SET NOT NULL;
ALTER TABLE findings
    ADD CONSTRAINT findings_run_id_fkey
    FOREIGN KEY (run_id) REFERENCES assessment_runs(id) ON DELETE CASCADE;

DELETE FROM schema_migrations WHERE version = 'migrations/007_findings_run_id_nullable.sql';
