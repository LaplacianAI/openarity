-- When each person last spoke, for a team's people: their newest message is
-- the first entry under their user in this index, where without it every
-- message of the team is read to find it.
--
-- Concurrently, because messages takes writes all the time. A concurrent
-- build that fails leaves an INVALID index behind, which IF NOT EXISTS would
-- take as done, so one left by an earlier try is dropped first (as
-- 20261231094100 does).

-- +goose NO TRANSACTION
-- +goose Up
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_index i
               WHERE i.indexrelid = to_regclass('messages_user_received_idx') AND NOT i.indisvalid) THEN
        DROP INDEX messages_user_received_idx;
    END IF;
END $$;
-- +goose StatementEnd
CREATE INDEX CONCURRENTLY IF NOT EXISTS messages_user_received_idx ON messages (user_id, received_at DESC);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS messages_user_received_idx;
