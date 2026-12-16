-- +goose Up
SET LOCAL lock_timeout = '3s';

-- The bot a run answers through, so a run that follows it (for what arrived
-- as it finished) goes through the same bot, and so that, later, its
-- replies can go out as that bot. NULL is a run that came in through no bot (custom, the
-- dashboard, a schedule) or one from before bots. Deleting the bot nulls it,
-- as a deleted agent nulls a run's: the run's history stays. The second key
-- holds it to the run's own team; a NULL bot satisfies it. Both NOT VALID,
-- proven in the next migration; every row is NULL.
ALTER TABLE runs
    ADD COLUMN bot_id uuid,
    ADD CONSTRAINT runs_bot_fkey FOREIGN KEY (bot_id)
        REFERENCES bots (id) ON DELETE SET NULL NOT VALID,
    ADD CONSTRAINT runs_bot_in_team FOREIGN KEY (bot_id, team_id)
        REFERENCES bots (id, team_id) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';
ALTER TABLE runs DROP COLUMN bot_id;
