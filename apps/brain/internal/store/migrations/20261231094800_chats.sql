-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A chat is a place several people are in on a channel's platform: a Slack
-- channel or group message, a Telegram group, a WhatsApp group. A Slack
-- thread and a Telegram topic are conversations (sessions) in one. Who is in
-- it is read from the platform by a background job, when an agent works there
-- (wanted) and not before next_read, so no message waits on it.
CREATE TABLE chats (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    team_id      uuid NOT NULL,
    channel_id   uuid NOT NULL,
    provider_ref text NOT NULL,
    -- The bot that last worked there, which the platform is asked as.
    bot_id       uuid REFERENCES bots(id) ON DELETE SET NULL,
    wanted       boolean NOT NULL DEFAULT false,
    next_read    timestamptz NOT NULL DEFAULT now(),
    read_at      timestamptz,
    -- Whether the last read listed everyone: past it, nobody else is here.
    read_all     boolean NOT NULL DEFAULT false,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chats_channel_fkey FOREIGN KEY (channel_id, team_id)
        REFERENCES channels (id, team_id) ON DELETE CASCADE,
    CONSTRAINT chats_ref_length CHECK (char_length(provider_ref) BETWEEN 1 AND 256),
    CONSTRAINT chats_ref_key UNIQUE (channel_id, provider_ref)
);
CREATE INDEX chats_wanted_idx ON chats (next_read) WHERE wanted;
CREATE INDEX chats_bot_idx ON chats (bot_id) WHERE bot_id IS NOT NULL;

-- One person or bot in one chat, known because they wrote there or because
-- the platform listed them. Never an email or a message. On WhatsApp
-- sender_ref can be a phone number, which no agent is shown.
CREATE TABLE chat_people (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    chat_id     uuid NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
    -- Their account, as channel_senders names it.
    sender_ref  text NOT NULL,
    -- What a mention names them by where that is not sender_ref: a Telegram
    -- bot's username, the address a WhatsApp group knows a member by.
    mention_ref text,
    name        text NOT NULL DEFAULT '',
    title       text NOT NULL DEFAULT '',
    is_bot      boolean NOT NULL DEFAULT false,
    -- When they last wrote here, to the hour; null is never.
    wrote_at    timestamptz,
    -- When the platform last said who they are; null is not yet.
    named_at    timestamptz,
    -- When the platform last would not say who they are: asked again a day on.
    unnamed_at  timestamptz,
    left_at     timestamptz,
    -- An account no longer in use, which a platform may still list as a
    -- member: only its writing again brings it back.
    gone        boolean NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chat_people_ref_length CHECK (char_length(sender_ref) BETWEEN 1 AND 256),
    CONSTRAINT chat_people_mention_ref_length CHECK (char_length(mention_ref) BETWEEN 1 AND 256),
    CONSTRAINT chat_people_name_bounded CHECK (char_length(name) <= 64),
    CONSTRAINT chat_people_title_bounded CHECK (char_length(title) <= 200),
    CONSTRAINT chat_people_ref_key UNIQUE (chat_id, sender_ref)
);
CREATE INDEX chat_people_left_idx ON chat_people (left_at) WHERE left_at IS NOT NULL;

-- A person an agent asked in a thread, whose next message there answers it
-- without naming it: once (answered_by is that message), and for a day. The
-- question is the reply of run_id's said event event_seq, a row for each: one
-- that never went out asked nothing, and takes nothing from one before it.
CREATE TABLE asked_people (
    session_id  uuid NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    bot_id      uuid NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
    sender_ref  text NOT NULL,
    run_id      uuid NOT NULL,
    event_seq   integer NOT NULL,
    asked_at    timestamptz NOT NULL DEFAULT now(),
    answered_by text,
    PRIMARY KEY (session_id, bot_id, sender_ref, run_id, event_seq),
    CONSTRAINT asked_people_ref_length CHECK (char_length(sender_ref) BETWEEN 1 AND 256)
);
CREATE INDEX asked_people_bot_idx ON asked_people (bot_id);

-- +goose Down
SET LOCAL lock_timeout = '3s';
DROP TABLE asked_people;
DROP TABLE chat_people;
DROP TABLE chats;
