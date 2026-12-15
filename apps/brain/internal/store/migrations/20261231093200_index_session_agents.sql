-- +goose NO TRANSACTION
-- +goose Up
-- Deleting an agent nulls the conversations started with it; without this
-- index that is a scan of every session. Built without holding writes, so a
-- failed build leaves an INVALID index behind: IF NOT EXISTS lets the retry
-- go on after it is dropped by hand (DROP INDEX CONCURRENTLY
-- sessions_agent_idx), as sessions_schedule_key's says.
CREATE INDEX CONCURRENTLY IF NOT EXISTS sessions_agent_idx ON sessions (agent_id) WHERE agent_id IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS sessions_agent_idx;
