-- +goose NO TRANSACTION
-- +goose Up
-- Deleting a bot nulls the notices and waiting senders that name it; without
-- these that is a scan of each. Built without holding writes, so a failed
-- build leaves an INVALID index behind: IF NOT EXISTS lets the retry go on
-- after it is dropped by hand (DROP INDEX CONCURRENTLY <name>), as
-- runs_bot_idx's says.
CREATE INDEX CONCURRENTLY IF NOT EXISTS notices_bot_idx ON notices (bot_id) WHERE bot_id IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS pending_senders_notice_bot_idx
    ON pending_senders (notice_bot_id) WHERE notice_bot_id IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS pending_senders_notice_bot_idx;
DROP INDEX CONCURRENTLY IF EXISTS notices_bot_idx;
