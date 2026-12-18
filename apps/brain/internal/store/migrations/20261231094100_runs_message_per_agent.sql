-- One run per message per agent, where it was one per message: a message in
-- a chat several bots share asks each agent it addresses, and each starts a
-- run of its own for it. A webhook the provider retries still finds the run
-- its first delivery started for that agent, and starts nothing. A run's
-- agent in its conversation is its transcript (agent_transcript), which every
-- run a message starts is given.
--
-- Concurrently, because runs takes writes all the time: the new key is built
-- first, so a message is never without one.
--
-- Down puts back one run per message, and fails, changing nothing, while any
-- message has started two agents' runs: say which with
--   SELECT message_id FROM runs WHERE message_id IS NOT NULL
--   GROUP BY message_id HAVING count(*) > 1;

-- +goose NO TRANSACTION
-- +goose Up
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS runs_message_transcript_key
    ON runs (message_id, transcript) WHERE message_id IS NOT NULL;
DROP INDEX CONCURRENTLY IF EXISTS runs_message_key;

-- +goose Down
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS runs_message_key
    ON runs (message_id) WHERE message_id IS NOT NULL;
DROP INDEX CONCURRENTLY IF EXISTS runs_message_transcript_key;
