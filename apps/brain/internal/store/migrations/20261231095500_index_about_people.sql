-- +goose NO TRANSACTION
-- +goose Up
-- What is known of someone, newest first, and what a deleted person takes with
-- them. Built CONCURRENTLY, so writes are never blocked. A failed build leaves
-- an INVALID index that IF NOT EXISTS skips: drop it by hand and migrate again.
CREATE INDEX CONCURRENTLY IF NOT EXISTS memories_person_idx
    ON memories (person_id, created_at DESC, id DESC) WHERE person_id IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS memory_requests_person_idx
    ON memory_requests (person_id) WHERE person_id IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS memory_requests_person_idx;
DROP INDEX CONCURRENTLY IF EXISTS memories_person_idx;
