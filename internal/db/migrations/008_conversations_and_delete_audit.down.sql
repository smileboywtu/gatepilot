-- Rollback for 008_conversations_and_delete_audit.sql
DROP TABLE IF EXISTS task_delete_audit;
DROP TABLE IF EXISTS task_conversations;
DELETE FROM schema_migrations WHERE version = 'migrations/008_conversations_and_delete_audit.sql';
