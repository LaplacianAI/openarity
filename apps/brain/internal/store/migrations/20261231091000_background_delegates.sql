-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A delegate started in the background: its parent's call answered at once,
-- and its report reaches the parent later, as a note before the parent's next
-- request. Only a delegate is one. told_at is when its parent took its report;
-- NULL while the report is untold, or while it has none yet.
ALTER TABLE runs
    ADD COLUMN background boolean NOT NULL DEFAULT false,
    ADD COLUMN told_at timestamptz,
    ADD CONSTRAINT runs_background_is_a_delegate CHECK (
        NOT background OR parent_run_id IS NOT NULL) NOT VALID,
    ADD CONSTRAINT runs_told_only_background CHECK (
        told_at IS NULL OR background) NOT VALID;

-- A run whose turn ended with background delegates still at work waits for
-- them, and their next report wakes it. NOT VALID, all three proven in the
-- next migration.
ALTER TABLE runs DROP CONSTRAINT runs_waiting_for_known;
ALTER TABLE runs ADD CONSTRAINT runs_waiting_for_known CHECK (
    waiting_for IS NULL OR waiting_for IN ('approval', 'sandbox', 'question', 'delegates')) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';

-- A run parked for its delegates has nothing in the older code to wake it, so
-- the rollback stops, named, for someone to finish or cancel those runs first.
-- +goose StatementBegin
DO $$
DECLARE
    parked text;
BEGIN
    SELECT string_agg(d.id::text, ', ') INTO parked FROM (
        SELECT id FROM runs WHERE waiting_for = 'delegates' ORDER BY id LIMIT 10) d;
    IF parked IS NOT NULL THEN
        RAISE EXCEPTION 'these runs wait for their background delegates (at most 10 shown): %; finish or cancel them, then roll back again', parked;
    END IF;
END $$;
-- +goose StatementEnd

ALTER TABLE runs DROP CONSTRAINT runs_waiting_for_known;
ALTER TABLE runs ADD CONSTRAINT runs_waiting_for_known CHECK (
    waiting_for IS NULL OR waiting_for IN ('approval', 'sandbox', 'question')) NOT VALID;
-- No row waits for delegates now, so it holds; proven again, as it was before.
-- This transaction still holds runs exclusively from the DROP above, so the
-- scan blocks it whole while it runs: accepted on a rollback, which is rare,
-- for a check left proven as the older code expects it.
ALTER TABLE runs VALIDATE CONSTRAINT runs_waiting_for_known;

ALTER TABLE runs
    DROP CONSTRAINT runs_told_only_background,
    DROP CONSTRAINT runs_background_is_a_delegate,
    DROP COLUMN told_at,
    DROP COLUMN background;
