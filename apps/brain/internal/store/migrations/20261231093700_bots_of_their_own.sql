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

-- The bot a waiting sender wrote to, kept for the notice that lets them in,
-- which goes out as the same bot: a person who wrote to one bot may not be
-- reachable by another. Set only to a bot of the sender's own channel. That
-- scope, for this and notices.bot_id, is kept by the queries (the write
-- checks the channel, and the claims send only as a bot of the message's own
-- channel), not by a key: a composite key with the channel would null the
-- channel too on the bot's delete, as Postgres 14 cannot SET NULL one column.
ALTER TABLE pending_senders
    ADD COLUMN notice_bot_id uuid,
    ADD CONSTRAINT pending_senders_notice_bot_fkey FOREIGN KEY (notice_bot_id)
        REFERENCES bots (id) ON DELETE SET NULL NOT VALID;

-- A bot's going queues its secret path for the purge sweeper, as a
-- channel's does. A channel's own bot shares its channel's path: its going
-- queues that path only when the channel is going too (either delete queues
-- it once), never while the channel lives on, still reading it.
-- +goose StatementBegin
CREATE FUNCTION bots_record_deleted_secret() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO deleted_secrets (path, team_id)
    SELECT 'teams/' || d.team_id || '/channels/' || d.id, d.team_id FROM deleted_rows d
    WHERE d.id <> d.channel_id
       OR NOT EXISTS (SELECT 1 FROM channels c WHERE c.id = d.channel_id)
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
ALTER TABLE pending_senders DROP COLUMN notice_bot_id;
ALTER TABLE notices DROP COLUMN bot_id;
