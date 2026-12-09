-- +goose NO TRANSACTION
-- +goose Up
-- One answer per surface in a conversation: the first tap is stored. A
-- later one finds it and is told what was chosen; one racing it fails here,
-- and the inbox delivers it again to be told the same.
-- Concurrently, so messages is not locked while it builds; hence its own
-- file. A build that fails part way leaves an INVALID index that IF NOT
-- EXISTS would then skip: drop the index named and migrate again.
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS messages_one_choice_per_surface
    ON messages (session_id, (choice->>'surface')) WHERE choice IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS messages_one_choice_per_surface;
