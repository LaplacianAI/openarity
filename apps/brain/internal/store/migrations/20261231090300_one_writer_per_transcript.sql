-- +goose NO TRANSACTION
-- +goose Up
-- Built without holding writes, so a failed build leaves an INVALID index
-- behind: IF NOT EXISTS lets the retry go on after it is dropped by hand.
--
-- One working top-level run per transcript: a run's transcript has one
-- writer, so a second queued, running or waiting run on it is refused here,
-- whichever path makes it. A delegate has no transcript of its own (NULL),
-- and NULLs never clash.
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS runs_one_writer ON runs (transcript)
WHERE parent_run_id IS NULL AND status IN ('queued', 'running', 'waiting');

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS runs_one_writer;
