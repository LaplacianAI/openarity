-- +goose NO TRANSACTION
-- +goose Up
-- Built without holding writes, so a failed build leaves an INVALID index
-- behind: IF NOT EXISTS lets the retry go on after it is dropped by hand.
--
-- A conversation's replies in order, sent or not: a run's status message is
-- edited only while the reply before the one being sent is its own.
-- replies_session_order holds the pending ones alone.
CREATE INDEX CONCURRENTLY IF NOT EXISTS replies_session_id ON replies (session_id, id);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS replies_session_id;
