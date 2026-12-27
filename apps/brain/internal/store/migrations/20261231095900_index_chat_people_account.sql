-- +goose NO TRANSACTION
-- +goose Up
-- The chats one account is in, its first first: read for every row of a list
-- of who is in the team's chats. A concurrent build that fails leaves an
-- INVALID index behind, which IF NOT EXISTS would take as done, so one left by
-- an earlier try is dropped first (as 20261231095100 does).
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_index i
               WHERE i.indexrelid = to_regclass('chat_people_account_idx') AND NOT i.indisvalid) THEN
        DROP INDEX chat_people_account_idx;
    END IF;
END $$;
-- +goose StatementEnd
CREATE INDEX CONCURRENTLY IF NOT EXISTS chat_people_account_idx
    ON chat_people (sender_ref, created_at, id);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS chat_people_account_idx;
