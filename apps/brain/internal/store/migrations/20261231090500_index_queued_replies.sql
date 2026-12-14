-- +goose NO TRANSACTION
-- +goose Up
-- An index a CONCURRENTLY build left INVALID (a deploy stopped mid-build) is
-- skipped by IF NOT EXISTS and never used: drop it first, so this builds it.
-- The drop is not concurrent, so it locks its table briefly, only on that
-- rare path: a DO block cannot run DROP INDEX CONCURRENTLY.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_index i
               WHERE i.indexrelid = to_regclass('replies_one_queued_per_run') AND NOT i.indisvalid) THEN
        DROP INDEX replies_one_queued_per_run;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_index i
               WHERE i.indexrelid = to_regclass('runs_team_working_roots') AND NOT i.indisvalid) THEN
        DROP INDEX runs_team_working_roots;
    END IF;
END $$;
-- +goose StatementEnd

-- One queued line a run: the check that writes it may run twice (a worker
-- stopped between its write and its end), and the second insert does nothing.
-- ON CONFLICT needs it valid.
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS replies_one_queued_per_run
    ON replies (run_id) WHERE kind = 'queued';

-- A run's place in the queue counts its team's root runs queued or running
-- (QueuePlace), on every enqueue: these, not the team's whole history.
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_team_working_roots
    ON runs (team_id) WHERE id = root_run_id AND status IN ('queued', 'running');

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS runs_team_working_roots;
DROP INDEX CONCURRENTLY IF EXISTS replies_one_queued_per_run;
