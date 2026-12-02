-- +goose Up
SET LOCAL lock_timeout = '3s';

-- Whether an agent writes scripts that call its tools (code mode): its runs
-- offer run_code and a few tools kept beside it, and reach the rest from a
-- script the worker's code sandbox runs. Off by default; a person grants it,
-- as an agent may not propose it for itself.
ALTER TABLE agents ADD COLUMN code boolean NOT NULL DEFAULT false;

-- +goose Down
SET LOCAL lock_timeout = '3s';

ALTER TABLE agents DROP COLUMN code;
