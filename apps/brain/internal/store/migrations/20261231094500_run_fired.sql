-- +goose Up
-- Whether a schedule or a watcher started a run: its fire or its check names
-- it, or it is a run a hand-over started (state started) from a tree one
-- did, the chain followed back to its first run. A run a schedule starts in a
-- chat runs in the chat's own conversation, beside the person's runs, so the
-- conversation no longer says what started it. A follow-up of a fired run,
-- which answers what a person wrote meanwhile, is no fire's; nor is a
-- person's run a hand-over steered or woke. A fire or check pruned, or a run
-- or hand-over in the chain deleted, reads as not fired: by then the run has
-- long ended. Every step is one index read (run_id is unique on both tables),
-- and UNION drops a run already reached, so a cycle ends the walk.
-- +goose StatementBegin
CREATE FUNCTION run_fired(run uuid) RETURNS boolean
LANGUAGE sql STABLE AS $$
    WITH RECURSIVE up(id) AS (
        SELECT run
      UNION
        SELECT r.root_run_id FROM up
        JOIN handovers h ON h.run_id = up.id AND h.state = 'started'
        JOIN runs r ON r.id = h.from_run_id
    )
    SELECT EXISTS (SELECT 1 FROM up u
                   WHERE EXISTS (SELECT 1 FROM schedule_fires f WHERE f.run_id = u.id)
                      OR EXISTS (SELECT 1 FROM watcher_checks c WHERE c.run_id = u.id))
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
