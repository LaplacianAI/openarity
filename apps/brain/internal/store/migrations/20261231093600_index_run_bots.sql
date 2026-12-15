-- +goose NO TRANSACTION
-- +goose Up
-- Deleting a bot nulls the runs that name it; without this that is a scan of
-- every run. Built without holding writes, so a failed build leaves an
-- INVALID index behind: IF NOT EXISTS lets the retry go on after it is
-- dropped by hand (DROP INDEX CONCURRENTLY runs_bot_idx), as
-- sessions_schedule_key's says.
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_bot_idx ON runs (bot_id) WHERE bot_id IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS runs_bot_idx;
