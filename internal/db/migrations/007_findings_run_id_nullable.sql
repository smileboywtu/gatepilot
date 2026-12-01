-- 007: Allow findings to outlive deleted assessment_runs so Target Workspace findings
-- are preserved unless explicitly deleted.
DO $$
DECLARE
    fk_name TEXT;
BEGIN
    SELECT con.conname INTO fk_name
    FROM pg_constraint con
    JOIN pg_class rel ON rel.oid = con.conrelid
    JOIN pg_namespace nsp ON nsp.oid = rel.relnamespace
    JOIN pg_attribute att ON att.attrelid = rel.oid AND att.attnum = ANY(con.conkey)
    WHERE nsp.nspname = current_schema()
      AND rel.relname = 'findings'
      AND con.contype = 'f'
      AND att.attname = 'run_id'
    LIMIT 1;

    IF fk_name IS NOT NULL THEN
        EXECUTE format('ALTER TABLE findings DROP CONSTRAINT %I', fk_name);
    END IF;
END $$;

ALTER TABLE findings ALTER COLUMN run_id DROP NOT NULL;

ALTER TABLE findings
    ADD CONSTRAINT findings_run_id_fkey
    FOREIGN KEY (run_id) REFERENCES assessment_runs(id) ON DELETE SET NULL;
