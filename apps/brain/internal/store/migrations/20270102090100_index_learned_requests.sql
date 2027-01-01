-- +goose NO TRANSACTION
-- +goose Up
-- A fact's repeats, which are counted and lose it when it is deleted; the
-- facts that would change a memory; and the facts read again on every look:
-- those held, waiting or declined. And what the sweep picks up, which is now
-- a run's queued and a found fact's unsorted, in place of the one for the
-- first alone. Built CONCURRENTLY, so writes are never
-- blocked. A failed build leaves an INVALID index that IF NOT EXISTS skips:
-- drop it by hand and migrate again.
CREATE INDEX CONCURRENTLY IF NOT EXISTS memory_requests_same_as_idx
    ON memory_requests (same_as) WHERE same_as IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS memory_requests_changes_idx
    ON memory_requests (changes) WHERE changes IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS memory_requests_found_idx
    ON memory_requests (team_id, user_id, status) WHERE status IN ('held', 'waiting', 'declined');
CREATE INDEX CONCURRENTLY IF NOT EXISTS memory_requests_unstarted_idx
    ON memory_requests (created_at, id) WHERE status IN ('queued', 'unsorted');
DROP INDEX CONCURRENTLY IF EXISTS memory_requests_queued;

-- +goose Down
CREATE INDEX CONCURRENTLY IF NOT EXISTS memory_requests_queued ON memory_requests (created_at) WHERE status = 'queued';
DROP INDEX CONCURRENTLY IF EXISTS memory_requests_unstarted_idx;
DROP INDEX CONCURRENTLY IF EXISTS memory_requests_found_idx;
DROP INDEX CONCURRENTLY IF EXISTS memory_requests_changes_idx;
DROP INDEX CONCURRENTLY IF EXISTS memory_requests_same_as_idx;
