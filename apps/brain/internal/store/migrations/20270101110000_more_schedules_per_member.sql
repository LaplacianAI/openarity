-- +goose Up
SET LOCAL lock_timeout = '3s';

-- Five were soon taken by a few daily reminders, and then nobody could watch for
-- anything. Every team is given a settings row, so one at five cannot be told
-- from one that never said, and it moves too; any other number is kept. Nobody
-- may have more than the team has, so a team with fewer than twenty has that many.
ALTER TABLE team_settings ALTER COLUMN schedules_per_member SET DEFAULT 20;
UPDATE team_settings SET schedules_per_member = least(20, schedules_per_team) WHERE schedules_per_member = 5;

-- +goose Down
-- The default alone: which teams were moved is not kept, and twenty is a limit a
-- team could always have.
SET LOCAL lock_timeout = '3s';

ALTER TABLE team_settings ALTER COLUMN schedules_per_member SET DEFAULT 5;
