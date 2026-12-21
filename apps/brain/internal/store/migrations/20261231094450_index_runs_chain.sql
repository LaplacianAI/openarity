-- +goose NO TRANSACTION
-- +goose Up
-- A chain's runs, for its path, its spending and a stop; and deleting a
-- chain nulls the runs that name it, which without this is a scan of every
-- run. Built without holding writes, so a failed build leaves an INVALID
-- index behind: IF NOT EXISTS lets the retry go on after it is dropped by
-- hand (DROP INDEX CONCURRENTLY runs_chain_idx), as runs_bot_idx's says.
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_chain_idx ON runs (chain_id) WHERE chain_id IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS runs_chain_idx;
