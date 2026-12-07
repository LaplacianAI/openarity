-- +goose NO TRANSACTION
-- +goose Up
-- The memory sweep deletes refused and duplicate requests a month after
-- they finished, once an hour; this keeps that from reading the whole table.
-- Built CONCURRENTLY, so writes are never blocked. A failed build leaves an
-- INVALID index that IF NOT EXISTS skips: drop it by hand and migrate again.
CREATE INDEX CONCURRENTLY IF NOT EXISTS memory_requests_settled_idx
    ON memory_requests (finished_at) WHERE status IN ('refused', 'duplicate');

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS memory_requests_settled_idx;
