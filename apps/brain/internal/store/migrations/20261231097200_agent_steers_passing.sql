-- A steer that is worth something to a run at work alone, as that something is
-- new on a person's screen. The run may end without reading it, and nothing is
-- begun for it then (startFollowUp).

-- +goose Up
SET LOCAL lock_timeout = '3s';

ALTER TABLE agent_steers ADD COLUMN passing boolean NOT NULL DEFAULT false;

-- +goose Down
SET LOCAL lock_timeout = '3s';

ALTER TABLE agent_steers DROP COLUMN passing;
