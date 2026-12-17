-- +goose Up
SET LOCAL lock_timeout = '3s';

-- The first part of making a channel a connected account that holds bots:
-- the bots table, filled; the account's own columns on channels; and the
-- agent a dashboard conversation is with, on sessions. Only adds: nothing
-- reads any of it until the next part of the release.
--
-- A channel is a connected account on a platform: a Slack workspace, a
-- Telegram account, a WhatsApp number, a custom webhook, the team's
-- dashboard. A bot is one identity in it that speaks for one agent: a Slack
-- app, a Telegram token, a WhatsApp trigger word. Custom and dashboard
-- channels have none: the caller names the agent, or a person picks it.
CREATE TABLE bots (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    team_id      uuid NOT NULL,
    channel_id   uuid NOT NULL,
    -- The agent the bot speaks for. NULL is the team's hub, as every channel
    -- was answered before.
    --
    -- An agent of the bot's own team, held by the key on both columns.
    --
    -- Never deleted from under the bot: NO ACTION, checked at the end of the
    -- statement, so a team's delete, which takes its agents and bots
    -- together, goes through.
    agent_id     uuid,
    name         text NOT NULL,
    -- The bot's own user on the platform (a Slack user id, a Telegram
    -- username), to find its mentions and drop its echoes; NULL until known.
    bot_ref      text,
    answers_in   text NOT NULL DEFAULT 'everywhere',
    trigger_word text,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),

    -- For the keys of the tables that will name the bot a reply or a run went
    -- out through, which hold it to their own team.
    CONSTRAINT bots_id_team_key UNIQUE (id, team_id),
    CONSTRAINT bots_channel_fkey FOREIGN KEY (channel_id, team_id)
        REFERENCES channels (id, team_id) ON DELETE CASCADE,
    CONSTRAINT bots_agent_fkey FOREIGN KEY (agent_id, team_id)
        REFERENCES agents (id, team_id),
    CONSTRAINT bots_name_present CHECK (name <> ''),
    CONSTRAINT bots_ref_present CHECK (bot_ref <> ''),
    CONSTRAINT bots_answers_in_known CHECK (answers_in IN ('everywhere', 'groups', 'direct')),
    CONSTRAINT bots_trigger_word_length CHECK (char_length(trigger_word) BETWEEN 1 AND 32)
);
CREATE INDEX bots_agent_idx ON bots (agent_id) WHERE agent_id IS NOT NULL;
-- One bot per agent in a channel, and one for the hub: NULL is distinct in a
-- unique index, so the hub's bot has a key of its own (Postgres 14 has no
-- NULLS NOT DISTINCT). An ON CONFLICT on either names its predicate.
CREATE UNIQUE INDEX bots_channel_agent_key ON bots (channel_id, agent_id) WHERE agent_id IS NOT NULL;
CREATE UNIQUE INDEX bots_channel_hub_key ON bots (channel_id) WHERE agent_id IS NULL;
-- A trigger word picks one bot, whatever its case. Its leading column also
-- serves the channel's delete, which takes its bots.
CREATE UNIQUE INDEX bots_channel_word_key ON bots (channel_id, lower(trigger_word));

-- Each channel that can have bots gets one, with the channel's own id, so a
-- hook URL and a secret path, both of which carry that id, name the bot as
-- well; the channel's delete tombstones that path, which is the bot's. A
-- hub's bot, as the channel was. The next part of the release copies the
-- settings again, for channels made or changed in between, before it drops
-- them from channels.
INSERT INTO bots (id, team_id, channel_id, name, answers_in, trigger_word, created_at, updated_at)
SELECT id, team_id, id, name, answers_in, trigger_word, created_at, updated_at
FROM channels
WHERE provider NOT IN ('custom', 'dashboard');

-- The account's own id on the platform (a Slack workspace, a WhatsApp
-- phone), learnt once connected: two channels of a team with the same one
-- are one account, offered to combine.
--
-- The agent that answers a custom or dashboard channel when the message
-- names none; NULL is the hub. An agent of the channel's own team, not
-- deleted from under it, as a bot's. NOT VALID, proven in the next
-- migration; every row is NULL.
ALTER TABLE channels
    ADD COLUMN account_ref text,
    ADD COLUMN default_agent_id uuid,
    ADD CONSTRAINT channels_account_ref_present CHECK (account_ref <> '') NOT VALID,
    ADD CONSTRAINT channels_default_agent_fkey FOREIGN KEY (default_agent_id, team_id)
        REFERENCES agents (id, team_id) NOT VALID;
CREATE INDEX channels_default_agent_idx ON channels (default_agent_id)
    WHERE default_agent_id IS NOT NULL;

-- The agent a dashboard conversation is with, chosen when it starts and never
-- changed. A deleted agent leaves it NULL, answered by nobody, rather than
-- refusing the delete for an old conversation: that is the key on the column alone,
-- as Postgres 14 cannot null one column of two on delete. The second key
-- holds it to the conversation's own team, as runs_agent_in_team does a
-- run's; a NULL agent satisfies it. The nulling key is named first, so its
-- action runs before the team key is checked. Both NOT VALID, proven in the
-- next migration; every row is NULL.
ALTER TABLE sessions
    ADD COLUMN agent_id uuid,
    ADD CONSTRAINT sessions_agent_fkey FOREIGN KEY (agent_id)
        REFERENCES agents (id) ON DELETE SET NULL NOT VALID,
    ADD CONSTRAINT sessions_agent_in_team FOREIGN KEY (agent_id, team_id)
        REFERENCES agents (id, team_id) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';
-- Lossless while nothing but this migration has written bots: the next part
-- of the release moves the settings onto bots and has a Down of its own,
-- which must run first.
ALTER TABLE sessions DROP COLUMN agent_id;
DROP INDEX channels_default_agent_idx;
ALTER TABLE channels
    DROP COLUMN default_agent_id,
    DROP COLUMN account_ref;
DROP TABLE bots;
