-- +goose Up
SET LOCAL lock_timeout = '3s';

-- Five were soon taken by a few daily reminders, and then nobody could watch for
-- anything. A team that has saved settings keeps the number it has.
ALTER TABLE team_settings ALTER COLUMN schedules_per_member SET DEFAULT 20;

-- +goose Down
SET LOCAL lock_timeout = '3s';

ALTER TABLE team_settings ALTER COLUMN schedules_per_member SET DEFAULT 5;
