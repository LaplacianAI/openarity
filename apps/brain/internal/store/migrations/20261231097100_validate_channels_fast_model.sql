-- +goose Up
SET LOCAL lock_timeout = '3s';

ALTER TABLE channels VALIDATE CONSTRAINT channels_fast_model_shaped;

-- +goose Down
-- Nothing to undo: a constraint validated is the constraint.
SELECT 1;
