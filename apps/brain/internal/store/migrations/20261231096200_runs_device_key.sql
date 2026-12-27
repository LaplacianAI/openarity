-- +goose NO TRANSACTION
-- +goose Up
-- What 096100 added to runs and run_events, proven and made quick beside their
-- writers: both are large.
ALTER TABLE runs VALIDATE CONSTRAINT runs_device_fkey;
ALTER TABLE run_events VALIDATE CONSTRAINT run_events_kind_known;

-- What a device's row going (with its person, or its channel) looks up, to
-- empty device_id: without it each would read every run. A build that failed
-- before is dropped first (as 20261231095100 does).
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_index i
               WHERE i.indexrelid = to_regclass('runs_device_idx') AND NOT i.indisvalid) THEN
        DROP INDEX runs_device_idx;
    END IF;
END $$;
-- +goose StatementEnd
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_device_idx
    ON runs (device_id) WHERE device_id IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS runs_device_idx;
