-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A picture of the window, beside its words, where an app tells no names: a
-- JPEG, as the computer that a run works sent it. NULL is a look without one.
-- It is here and nowhere else, and goes with its look as the run ends
-- (runs_forget_looks).
ALTER TABLE looks ADD COLUMN picture bytea;

-- +goose Down
SET LOCAL lock_timeout = '3s';

ALTER TABLE looks DROP COLUMN picture;
