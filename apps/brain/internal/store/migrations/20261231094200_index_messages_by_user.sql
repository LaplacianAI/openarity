-- When each person last spoke, for a team's people and a channel's senders:
-- their newest messages lead their entry in this index, newest first, with id
-- breaking a tie in time as the lookups do. So a lookup reads only the user's
-- own messages, and stops at the first that is on the channel (or one of the
-- team's) asked about. Without it every message of the team is read to find
-- it. Answers (a tap, a vote) are no saying, so they are left out of the index
-- as the lookups leave them out.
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
               WHERE i.indexrelid = to_regclass('messages_user_spoke_idx') AND NOT i.indisvalid) THEN
        DROP INDEX messages_user_spoke_idx;
    END IF;
END $$;
-- +goose StatementEnd
CREATE INDEX CONCURRENTLY IF NOT EXISTS messages_user_spoke_idx ON messages (user_id, received_at DESC, id DESC) WHERE NOT answer;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS messages_user_spoke_idx;
