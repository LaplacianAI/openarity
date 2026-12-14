-- +goose NO TRANSACTION
-- +goose Up
-- One queued line a run: the check that writes it may run twice (a worker
-- stopped between its write and its end), and the second insert does nothing.
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS replies_one_queued_per_run
    ON replies (run_id) WHERE kind = 'queued';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS replies_one_queued_per_run;
