-- One run per message per agent, where it was one per message: a message in
-- a chat several bots share asks each agent it addresses, and each starts a
-- run of its own for it. A webhook the provider retries still finds the run
-- its first delivery started for that agent, and starts nothing. A run's
-- agent in its conversation is its transcript (agent_transcript), which every
-- run a message starts is given, never NULL: it names the run's agent or the
-- builder.
--
-- Concurrently, because runs takes writes all the time: the new key is built
-- first, so a message is never without one. A concurrent build that fails
-- leaves an INVALID index behind, which IF NOT EXISTS would take as done, so
-- one left by an earlier try is dropped first (as 20261231090300 does).
--
-- Down puts back one run per message, and fails while any message has
-- started two agents' runs. It fails building runs_message_key, which it
-- leaves behind INVALID. In the usual case it is not ready either, never
-- used and never checked on a write (a build that finds duplicates already
-- there stops before it marks the index ready), so runs go on as before; a
-- duplicate written while the index is built can fail it later, ready, and
-- a second agent's run for one message is then refused until Down runs
-- again, which drops it first. Find the messages with
--   SELECT message_id, array_agg(id ORDER BY created_at) FROM runs
--   WHERE message_id IS NOT NULL GROUP BY message_id HAVING count(*) > 1;
-- and, once each is finished, clear the later runs' message_id
--   UPDATE runs SET message_id = NULL WHERE id = ANY(<the later ids>);
-- then migrate down again. Their conversations and answers stay.

-- +goose NO TRANSACTION
-- +goose Up
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_index i
               WHERE i.indexrelid = to_regclass('runs_message_transcript_key') AND NOT i.indisvalid) THEN
        DROP INDEX runs_message_transcript_key;
    END IF;
END $$;
-- +goose StatementEnd
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS runs_message_transcript_key
    ON runs (message_id, transcript) WHERE message_id IS NOT NULL;
DROP INDEX CONCURRENTLY IF EXISTS runs_message_key;

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_index i
               WHERE i.indexrelid = to_regclass('runs_message_key') AND NOT i.indisvalid) THEN
        DROP INDEX runs_message_key;
    END IF;
END $$;
-- +goose StatementEnd
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS runs_message_key
    ON runs (message_id) WHERE message_id IS NOT NULL;
DROP INDEX CONCURRENTLY IF EXISTS runs_message_transcript_key;
