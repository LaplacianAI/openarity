-- +goose Up
SET LOCAL lock_timeout = '3s';
-- Not expand then contract, on purpose: this drops channels.answers_in and
-- trigger_word, which a brain from before this release reads and writes on
-- every channel. Do not run this release beside an older brain: stop the
-- brain, the worker and the WhatsApp process, run `brain migrate up`, then
-- start the new image (deployment/README.md, "Upgrading across
-- 20261231093300").
-- No channel is made or changed between the copy and the drop: one made by a
-- brain still on the old code would otherwise lose its settings.
LOCK TABLE channels IN SHARE ROW EXCLUSIVE MODE;

-- A custom or dashboard channel has no bot to keep its settings: refused
-- rather than dropping one that is not the default. The API has refused them
-- since this part.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM channels
               WHERE provider IN ('custom', 'dashboard')
                 AND (answers_in <> 'everywhere' OR trigger_word IS NOT NULL)) THEN
        RAISE EXCEPTION 'a custom or dashboard channel has answers_in or trigger_word set, which it has no bot to keep; clear them first: UPDATE channels SET answers_in = ''everywhere'', trigger_word = NULL WHERE provider IN (''custom'', ''dashboard'')';
    END IF;
END $$;
-- +goose StatementEnd

-- The gateway reads a bot's settings from bots now: copy them once more, for
-- channels made since bots was filled and for settings changed since, then
-- drop them from channels. A custom or dashboard channel has no bot, and
-- answers everything it is sent, as every one of them did before.
INSERT INTO bots (id, team_id, channel_id, name, answers_in, trigger_word, created_at, updated_at)
SELECT c.id, c.team_id, c.id, c.name, c.answers_in, c.trigger_word, c.created_at, c.updated_at
FROM channels c
WHERE c.provider NOT IN ('custom', 'dashboard')
  AND NOT EXISTS (SELECT 1 FROM bots b WHERE b.channel_id = c.id);

-- The channel's copy wins: until this migration nothing but the backfill
-- wrote these columns of bots (the code before it writes channels alone), so
-- a bot's settings are never newer than its channel's.
UPDATE bots b
SET answers_in = c.answers_in, trigger_word = c.trigger_word
FROM channels c
WHERE b.id = c.id
  AND (b.answers_in, b.trigger_word) IS DISTINCT FROM (c.answers_in, c.trigger_word);

ALTER TABLE channels
    DROP COLUMN answers_in,
    DROP COLUMN trigger_word;

-- +goose Down
SET LOCAL lock_timeout = '3s';
LOCK TABLE channels IN SHARE ROW EXCLUSIVE MODE;

-- A channel takes its settings back from its one bot, the one with its id.
-- Any other bot, a channel's second or one made with an id of its own, has
-- no channel to give its settings to, nor has a bot's agent: refused rather
-- than losing either.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM bots WHERE id <> channel_id) THEN
        RAISE EXCEPTION 'a channel holds a bot of its own id no longer; remove the extra bots first';
    END IF;
    IF EXISTS (SELECT 1 FROM bots WHERE agent_id IS NOT NULL) THEN
        RAISE EXCEPTION 'a bot speaks for an agent, which channels cannot keep; clear bots.agent_id first';
    END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE channels
    ADD COLUMN answers_in text NOT NULL DEFAULT 'everywhere',
    ADD COLUMN trigger_word text,
    ADD CONSTRAINT channels_answers_in_known CHECK (answers_in IN ('everywhere', 'groups', 'direct')),
    ADD CONSTRAINT channels_trigger_word_length CHECK (char_length(trigger_word) BETWEEN 1 AND 32);
UPDATE channels c
SET answers_in = b.answers_in, trigger_word = b.trigger_word
FROM bots b
WHERE b.id = c.id;
