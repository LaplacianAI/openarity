-- +goose Up
SET LOCAL lock_timeout = '3s';

-- Whom a message asks: one row per agent it asks, by the transcript that
-- agent keeps in the conversation (run_steer_key of its run's root), and the
-- run of that agent that took it. A message stored once in a chat several
-- bots share asks each agent it addresses, and each agent's run takes only
-- what asks it.
--
-- messages.asks and messages.consumed_by are still written as before: asks
-- once any agent is asked, consumed_by by the first run to take it. Rows
-- from before this table carry only those, so every read takes a message
-- consumed by either, and a rollback is a revert of code alone.
--
-- A new table, so its indexes are built here: nothing is in it to scan.
CREATE TABLE message_asks (
    message_id  uuid NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    transcript  text NOT NULL,
    consumed_by uuid REFERENCES runs(id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (message_id, transcript),
    CONSTRAINT message_asks_transcript_present CHECK (transcript <> '')
);
-- What a transcript's next run takes.
CREATE INDEX message_asks_pending_idx ON message_asks (transcript) WHERE consumed_by IS NULL;
-- For a run's delete, which nulls what it took, and what a tree read.
CREATE INDEX message_asks_consumed_by_idx ON message_asks (consumed_by) WHERE consumed_by IS NOT NULL;

-- +goose Down
SET LOCAL lock_timeout = '3s';

DROP TABLE message_asks;
