-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A bot may now have an id of its own, not its channel's: what it says goes
-- out with its own credentials, kept at its own secret path,
-- teams/<team>/channels/<bot id>.
--
-- The bot a notice to a sender goes out as: the one they wrote to. NULL is a
-- notice from before, which goes out as the channel's own bot, the one with
-- its id. Deleting the bot nulls it; the second key holds it to the notice's
-- own team. Both NOT VALID, proven in the next migration; every row is NULL.
ALTER TABLE notices
    ADD COLUMN bot_id uuid,
    ADD CONSTRAINT notices_bot_fkey FOREIGN KEY (bot_id)
        REFERENCES bots (id) ON DELETE SET NULL NOT VALID,
    ADD CONSTRAINT notices_bot_in_team FOREIGN KEY (bot_id, team_id)
        REFERENCES bots (id, team_id) NOT VALID;
CREATE INDEX notices_bot_idx ON notices (bot_id) WHERE bot_id IS NOT NULL;

-- A bot's going queues its secret path for the purge sweeper, as a
-- channel's does. A channel's own bot shares its channel's path, which
-- either delete queues once.
-- +goose StatementBegin
CREATE FUNCTION bots_record_deleted_secret() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO deleted_secrets (path, team_id)
    SELECT 'teams/' || team_id || '/channels/' || id, team_id FROM deleted_rows
    ON CONFLICT (path) DO NOTHING;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER bots_tombstone_deleted_secrets
    AFTER DELETE ON bots
    REFERENCING OLD TABLE AS deleted_rows
    FOR EACH STATEMENT
    EXECUTE FUNCTION bots_record_deleted_secret();

-- +goose Down
SET LOCAL lock_timeout = '3s';
DROP TRIGGER bots_tombstone_deleted_secrets ON bots;
DROP FUNCTION bots_record_deleted_secret();
ALTER TABLE notices DROP COLUMN bot_id;
