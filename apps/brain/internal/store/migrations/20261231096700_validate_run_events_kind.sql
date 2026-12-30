-- +goose NO TRANSACTION
-- +goose Up
-- What 096600 replaced on run_events, proven beside its writers: it is large.
ALTER TABLE run_events VALIDATE CONSTRAINT run_events_kind_known;

-- +goose Down
-- Nothing to undo: a constraint validated is the constraint.
SELECT 1;
