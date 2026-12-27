-- +goose Up
-- The rows already there, checked under a lock that lets them be read and
-- written meanwhile.
SET LOCAL lock_timeout = '3s';
ALTER TABLE schedules VALIDATE CONSTRAINT schedules_paused_reason_known;
ALTER TABLE schedules VALIDATE CONSTRAINT schedules_not_the_hubs;
ALTER TABLE watchers VALIDATE CONSTRAINT watchers_paused_reason_known;
ALTER TABLE watchers VALIDATE CONSTRAINT watchers_not_the_hubs;

-- +goose Down
-- Nothing to undo: a constraint validated is the constraint.
SELECT 1;
