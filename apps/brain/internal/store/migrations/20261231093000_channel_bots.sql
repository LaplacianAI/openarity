-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A channel is a connected account on a platform: a Slack workspace, a
-- Telegram account, a WhatsApp number, a custom webhook, the team's
-- dashboard. It holds bots, each one identity there that speaks for one
-- agent: a Slack app, a Telegram token, a WhatsApp trigger word. Custom and
-- dashboard channels have none: the agent comes with the message or is
-- picked.
--
-- This migration only adds. Each channel that can have bots gets one, with
-- the channel's own id, so a hook URL and a secret path, both of which carry
-- that id, name the bot as well as the channel. Nothing reads bots yet: the
-- gateway moves to them in the next part of the release, which copies the
-- bot settings again for any channel made in between and then drops
-- answers_in and trigger_word from channels.
CREATE TABLE bots (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    team_id      uuid NOT NULL,
    channel_id   uuid NOT NULL,
    -- The agent it speaks for; NULL is the team's hub, as every channel was
    -- answered before. An agent of the bot's own team, never deleted from
    -- under it: NO ACTION, checked at the end of the statement, so a team's
    -- delete, which takes its agents and bots together, goes through.
    agent_id     uuid,
    name         text NOT NULL,
    -- The bot's own user on the platform (a Slack user id, a Telegram
    -- username), to find its mentions and drop its echoes; NULL until known.
    bot_ref      text,
    answers_in   text NOT NULL DEFAULT 'everywhere',
    trigger_word text,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),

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
CREATE INDEX bots_channel_idx ON bots (channel_id);
CREATE INDEX bots_agent_idx ON bots (agent_id) WHERE agent_id IS NOT NULL;
-- One bot per agent in a channel, and a trigger word picks one bot.
CREATE UNIQUE INDEX bots_channel_agent_key ON bots (channel_id, agent_id);
CREATE UNIQUE INDEX bots_channel_word_key ON bots (channel_id, lower(trigger_word));

INSERT INTO bots (id, team_id, channel_id, name, answers_in, trigger_word, created_at, updated_at)
SELECT id, team_id, id, name, answers_in, trigger_word, created_at, updated_at
FROM channels
WHERE provider NOT IN ('custom', 'dashboard');

-- The account's own id on the platform (a Slack workspace, a WhatsApp
-- phone), learnt once connected; two channels of a team with the same one
-- are one account, offered to combine. The agent that answers a custom or
-- dashboard channel when the message names none; NULL is the hub.
ALTER TABLE channels
    ADD COLUMN account_ref text,
    ADD COLUMN default_agent_id uuid,
    ADD CONSTRAINT channels_account_ref_present CHECK (account_ref <> ''),
    ADD CONSTRAINT channels_default_agent_fkey FOREIGN KEY (default_agent_id, team_id)
        REFERENCES agents (id, team_id);
CREATE INDEX channels_default_agent_idx ON channels (default_agent_id)
    WHERE default_agent_id IS NOT NULL;

-- The agent a dashboard conversation is with, chosen when it starts and never
-- changed. A deleted agent leaves it NULL, the hub's, rather than refusing
-- the delete for an old conversation. The key is on the column alone, as
-- Postgres 14 cannot null one column of two on delete: the insert reads the
-- agent from the conversation's team. NOT VALID, proven in the next
-- migration; every row is NULL.
ALTER TABLE sessions
    ADD COLUMN agent_id uuid,
    ADD CONSTRAINT sessions_agent_fkey FOREIGN KEY (agent_id)
        REFERENCES agents (id) ON DELETE SET NULL NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';
ALTER TABLE sessions DROP COLUMN agent_id;
DROP INDEX channels_default_agent_idx;
ALTER TABLE channels
    DROP COLUMN default_agent_id,
    DROP COLUMN account_ref;
-- A channel still holds its bot settings until the next part of the release,
-- so the bots go with nothing to copy back.
DROP TABLE bots;
