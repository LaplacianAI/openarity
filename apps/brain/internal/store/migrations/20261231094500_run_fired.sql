-- +goose Up
-- Whether a schedule or a watcher started a run: its fire or its check names
-- it. A run a schedule starts in a chat runs in the chat's own conversation,
-- beside the person's runs, so the conversation no longer says what started
-- it. A follow-up of a fired run, which answers what a person wrote meanwhile,
-- is no fire's. Both run_id columns are unique, so each is one index read.
-- +goose StatementBegin
CREATE FUNCTION run_fired(run uuid) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT 1 FROM schedule_fires f WHERE f.run_id = run)
        OR EXISTS (SELECT 1 FROM watcher_checks c WHERE c.run_id = run)
$$;
-- +goose StatementEnd

-- The open conversation of the chat a schedule or a watcher answers in, where
-- its runs run: found by its own conversation's channel and ref, as a message
-- arriving there finds it (sessions_open_chat_key). Only for one answering in
-- a chat or a direct conversation, or at the top level of a group that has a
-- conversation of its own (Telegram, WhatsApp); a Slack channel's top level
-- has none, as each post there starts a thread. NULL is none open: its own.
-- +goose StatementBegin
CREATE FUNCTION trigger_chat(own uuid, target text) RETURNS uuid
LANGUAGE sql STABLE AS $$
    SELECT c.id FROM sessions t
    JOIN sessions c ON c.channel_id = t.channel_id AND c.provider_ref = t.provider_ref
                   AND c.status = 'open' AND c.schedule_id IS NULL AND c.watcher_id IS NULL
    WHERE t.id = own AND target IN ('chat', 'direct', 'channel')
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION trigger_chat(uuid, text);
DROP FUNCTION run_fired(uuid);
