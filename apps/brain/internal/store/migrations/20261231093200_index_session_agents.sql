-- +goose NO TRANSACTION
-- +goose Up
-- Deleting an agent nulls the conversations started with it; without this
-- index that is a scan of every session. An index a CONCURRENTLY build left
-- INVALID is skipped by IF NOT EXISTS and never used: drop it first.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_index i
               WHERE i.indexrelid = to_regclass('sessions_agent_idx') AND NOT i.indisvalid) THEN
        DROP INDEX sessions_agent_idx;
    END IF;
END $$;
-- +goose StatementEnd
CREATE INDEX CONCURRENTLY IF NOT EXISTS sessions_agent_idx ON sessions (agent_id) WHERE agent_id IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS sessions_agent_idx;
