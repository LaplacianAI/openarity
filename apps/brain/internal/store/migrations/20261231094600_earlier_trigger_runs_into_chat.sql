-- +goose NO TRANSACTION
-- +goose Up
-- A schedule or watcher answering in a chat has run in the chat's own
-- conversation since 20261231094500; its runs from before stayed in its own,
-- so a reply to one of its older posts read nothing of it. Why it moves them
-- and how they are numbered is in DECISIONS.md.
--
-- Moves, into the chat (trigger_chat): the own conversation's runs with their
--   events, posts, replies, kept files, questions, room waits and memory
--   requests; its messages, chains, hand-overs, conversation memories and
--   memory proposals (the conversation in their JSON too). Numbered after the
--   chat's newest row in their own order; several into one chat land one
--   after another, by own conversation. Transcripts are not touched.
-- Stays: grants, bots and builder proposals, the conversation's own.
-- Skips, leaving it whole, with a notice: a conversation or chat another
--   transaction holds, or whose rows it waits on past 5 s; a chat changed
--   since listing; a run at work; a message waiting for an agent; a move that
--   would leave a row behind. A skipped one is not tried again (a held one
--   is tried once more at the end): its runs stay, named by the schedule's
--   earlier_session_id.
-- Records: what moved, in trigger_moves, which Down reads. trigger_move moves
--   the recorded rows either way, in one statement, as a kept file is keyed
--   by its run and conversation together, checked at the statement's end.
--   Up and Down both survive a stop part-way: what exists is replaced or
--   kept, and what is done is not done again.
CREATE TABLE IF NOT EXISTS trigger_moves (
    kind         text NOT NULL,
    id           uuid NOT NULL,
    from_session uuid NOT NULL,
    to_session   uuid NOT NULL,
    PRIMARY KEY (kind, id)
);

-- Moves the rows recorded as moved from own to chat, which are now in here,
-- to there, numbered after there's newest row. Returns how many rows moved.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION trigger_move(here uuid, there uuid, own uuid, chat uuid) RETURNS bigint
LANGUAGE sql AS $$
    WITH recorded AS (
        SELECT kind, id FROM trigger_moves WHERE from_session = own AND to_session = chat
    ), moved_runs AS (
        SELECT id FROM recorded WHERE kind = 'run'
    ), moved_messages AS (
        SELECT id FROM recorded WHERE kind = 'message'
    ), numbered AS (
        SELECT n.old, s.event_seq + row_number() OVER (ORDER BY n.old) AS new
        FROM (SELECT e.session_seq AS old FROM run_events e
              WHERE e.session_id = here AND e.session_seq IS NOT NULL AND e.run_id IN (SELECT id FROM moved_runs)
              UNION
              SELECT m.session_seq FROM messages m
              WHERE m.session_id = here AND m.session_seq IS NOT NULL AND m.id IN (SELECT id FROM moved_messages)) n
        CROSS JOIN sessions s
        WHERE s.id = there
    ), runs_moved AS (
        UPDATE runs SET session_id = there
        WHERE session_id = here AND id IN (SELECT id FROM moved_runs) RETURNING 1
    ), numbered_events AS (
        UPDATE run_events e SET session_id = there, session_seq = nb.new
        FROM numbered nb
        WHERE e.session_id = here AND e.session_seq = nb.old AND e.run_id IN (SELECT id FROM moved_runs) RETURNING 1
    ), unnumbered_events AS (
        -- From before the stream: no number, and none to move it by.
        UPDATE run_events SET session_id = there
        WHERE session_id = here AND session_seq IS NULL AND run_id IN (SELECT id FROM moved_runs) RETURNING 1
    ), posts_moved AS (
        UPDATE posts p SET session_id = there, session_seq = nb.new
        FROM numbered nb
        WHERE p.session_id = here AND p.session_seq = nb.old AND p.run_id IN (SELECT id FROM moved_runs) RETURNING 1
    ), numbered_messages AS (
        UPDATE messages m SET session_id = there, session_seq = nb.new
        FROM numbered nb
        WHERE m.session_id = here AND m.session_seq = nb.old AND m.id IN (SELECT id FROM moved_messages) RETURNING 1
    ), unnumbered_messages AS (
        UPDATE messages SET session_id = there
        WHERE session_id = here AND session_seq IS NULL AND id IN (SELECT id FROM moved_messages) RETURNING 1
    ), files_moved AS (
        UPDATE attachments SET session_id = there
        WHERE session_id = here
          AND (run_id IN (SELECT id FROM moved_runs) OR message_id IN (SELECT id FROM moved_messages)) RETURNING 1
    ), replies_moved AS (
        UPDATE replies SET session_id = there
        WHERE session_id = here AND run_id IN (SELECT id FROM moved_runs) RETURNING 1
    ), questions_moved AS (
        UPDATE questions SET session_id = there
        WHERE session_id = here AND run_id IN (SELECT id FROM moved_runs) RETURNING 1
    ), waits_moved AS (
        UPDATE room_waits SET session_id = there
        WHERE session_id = here AND run_id IN (SELECT id FROM moved_runs) RETURNING 1
    ), requests_moved AS (
        UPDATE memory_requests SET session_id = there
        WHERE session_id = here AND run_id IN (SELECT id FROM moved_runs) RETURNING 1
    ), chains_moved AS (
        UPDATE chains SET session_id = there
        WHERE session_id = here AND id IN (SELECT id FROM recorded WHERE kind = 'chain') RETURNING 1
    ), handovers_moved AS (
        UPDATE handovers SET session_id = there
        WHERE session_id = here AND id IN (SELECT id FROM recorded WHERE kind = 'handover') RETURNING 1
    ), memories_moved AS (
        UPDATE memories SET session_id = there
        WHERE session_id = here AND id IN (SELECT id FROM recorded WHERE kind = 'memory') RETURNING 1
    ), proposals_moved AS (
        -- A memory proposal names its conversation in its sides as well:
        -- approving it writes where they say.
        UPDATE improvement_proposals SET session_id = there,
            before = CASE WHEN before #>> '{memory,session_id}' = here::text
                          THEN jsonb_set(before, '{memory,session_id}', to_jsonb(there::text)) ELSE before END,
            after = CASE WHEN after #>> '{memory,session_id}' = here::text
                         THEN jsonb_set(after, '{memory,session_id}', to_jsonb(there::text)) ELSE after END
        WHERE session_id = here AND id IN (SELECT id FROM recorded WHERE kind = 'improvement_proposal') RETURNING 1
    ), counter AS (
        UPDATE sessions SET event_seq = event_seq + (SELECT count(*) FROM numbered)
        WHERE id = there RETURNING 1
    )
    SELECT (SELECT count(*) FROM runs_moved) + (SELECT count(*) FROM numbered_events)
         + (SELECT count(*) FROM unnumbered_events) + (SELECT count(*) FROM posts_moved)
         + (SELECT count(*) FROM numbered_messages) + (SELECT count(*) FROM unnumbered_messages)
         + (SELECT count(*) FROM files_moved) + (SELECT count(*) FROM replies_moved)
         + (SELECT count(*) FROM questions_moved) + (SELECT count(*) FROM waits_moved)
         + (SELECT count(*) FROM requests_moved) + (SELECT count(*) FROM chains_moved)
         + (SELECT count(*) FROM handovers_moved) + (SELECT count(*) FROM memories_moved)
         + (SELECT count(*) FROM proposals_moved)
$$;
-- +goose StatementEnd

-- +goose StatementBegin
DO $$
DECLARE
    pair record;
    held int;
    moved bigint;
    why text;
    pass int;
BEGIN
    CREATE TEMP TABLE IF NOT EXISTS trigger_held (own uuid PRIMARY KEY);
    -- Pass 1 takes every pair; pass 2 those that were held, once more.
    FOR pass IN 1..2 LOOP
    FOR pair IN
        SELECT t.own, t.target, t.chat FROM (
            SELECT own.id AS own, coalesce(s.target, w.target) AS target,
                   trigger_chat(own.id, coalesce(s.target, w.target)) AS chat
            FROM sessions own
            LEFT JOIN schedules s ON s.id = own.schedule_id
            LEFT JOIN watchers w ON w.id = own.watcher_id
            WHERE (own.schedule_id IS NOT NULL OR own.watcher_id IS NOT NULL)
              AND EXISTS (SELECT 1 FROM runs r WHERE r.session_id = own.id)
              AND (pass = 1 OR own.id IN (SELECT h.own FROM trigger_held h))
        ) t
        WHERE t.chat IS NOT NULL
        ORDER BY t.own
    LOOP
        DELETE FROM trigger_held WHERE own = pair.own;
        why := NULL;
        BEGIN
            PERFORM set_config('lock_timeout', '5s', true);
            SELECT count(*) INTO held FROM (
                SELECT 1 FROM sessions WHERE id IN (pair.own, pair.chat) ORDER BY id FOR UPDATE SKIP LOCKED
            ) l;
            IF held <> 2 THEN
                why := 'it or its chat is held by another transaction';
                INSERT INTO trigger_held VALUES (pair.own) ON CONFLICT DO NOTHING;
            ELSIF trigger_chat(pair.own, pair.target) IS DISTINCT FROM pair.chat THEN
                why := 'its chat changed since it was listed';
            ELSIF EXISTS (SELECT 1 FROM runs WHERE session_id = pair.own
                          AND status NOT IN ('succeeded', 'failed', 'cancelled')) THEN
                why := 'it has a run at work';
            ELSIF EXISTS (SELECT 1 FROM messages m WHERE m.session_id = pair.own AND m.asks
                          AND (EXISTS (SELECT 1 FROM message_asks a WHERE a.message_id = m.id AND a.consumed_by IS NULL)
                               OR (m.consumed_by IS NULL
                                   AND NOT EXISTS (SELECT 1 FROM message_asks a WHERE a.message_id = m.id)))) THEN
                why := 'it has a message waiting for an agent';
            ELSE
                INSERT INTO trigger_moves (kind, id, from_session, to_session)
                SELECT 'run', id, pair.own, pair.chat FROM runs WHERE session_id = pair.own
                UNION ALL SELECT 'message', id, pair.own, pair.chat FROM messages WHERE session_id = pair.own
                UNION ALL SELECT 'chain', id, pair.own, pair.chat FROM chains WHERE session_id = pair.own
                UNION ALL SELECT 'handover', id, pair.own, pair.chat FROM handovers WHERE session_id = pair.own
                UNION ALL SELECT 'memory', id, pair.own, pair.chat FROM memories WHERE session_id = pair.own
                UNION ALL SELECT 'improvement_proposal', id, pair.own, pair.chat
                          FROM improvement_proposals WHERE session_id = pair.own
                ON CONFLICT (kind, id) DO UPDATE
                    SET from_session = excluded.from_session, to_session = excluded.to_session;
                moved := trigger_move(pair.own, pair.chat, pair.own, pair.chat);
                -- A row this did not know of undoes the whole conversation's move.
                IF EXISTS (SELECT 1 FROM runs WHERE session_id = pair.own)
                   OR EXISTS (SELECT 1 FROM run_events WHERE session_id = pair.own)
                   OR EXISTS (SELECT 1 FROM posts WHERE session_id = pair.own)
                   OR EXISTS (SELECT 1 FROM messages WHERE session_id = pair.own)
                   OR EXISTS (SELECT 1 FROM replies WHERE session_id = pair.own)
                   OR EXISTS (SELECT 1 FROM attachments WHERE session_id = pair.own)
                   OR EXISTS (SELECT 1 FROM questions WHERE session_id = pair.own)
                   OR EXISTS (SELECT 1 FROM room_waits WHERE session_id = pair.own)
                   OR EXISTS (SELECT 1 FROM chains WHERE session_id = pair.own)
                   OR EXISTS (SELECT 1 FROM handovers WHERE session_id = pair.own) THEN
                    RAISE EXCEPTION 'left rows' USING ERRCODE = 'TM001';
                END IF;
                RAISE NOTICE 'moved % rows from conversation % into chat %', moved, pair.own, pair.chat;
            END IF;
        EXCEPTION
            WHEN SQLSTATE 'TM001' THEN why := 'moving it would leave a row behind';
            WHEN lock_not_available THEN why := 'its rows were held past 5 s';
        END;
        IF why IS NOT NULL THEN
            RAISE NOTICE 'conversation % stays where it is: %', pair.own, why;
        END IF;
        COMMIT;
    END LOOP;
    END LOOP;
    DROP TABLE trigger_held;
END $$;
-- +goose StatementEnd

-- +goose Down
-- What Up moved goes back to its own conversation, numbered after that one's
-- newest row, a conversation a transaction; rows the chat gained since stay.
-- A pair whose own conversation or chat has gone is forgotten. Each waits up
-- to 30 s for its conversations: one that times out stops Down, and Down run
-- again carries on, as a pair done is no longer recorded.
-- +goose StatementBegin
DO $$
DECLARE
    pair record;
    moved bigint;
BEGIN
    IF to_regclass('trigger_moves') IS NULL THEN
        RETURN;
    END IF;
    FOR pair IN SELECT DISTINCT from_session AS own, to_session AS chat FROM trigger_moves ORDER BY 1, 2 LOOP
        PERFORM set_config('lock_timeout', '30s', true);
        IF (SELECT count(*) FROM sessions WHERE id IN (pair.own, pair.chat)) = 2 THEN
            PERFORM 1 FROM sessions WHERE id IN (pair.own, pair.chat) ORDER BY id FOR UPDATE;
            moved := trigger_move(pair.chat, pair.own, pair.own, pair.chat);
            RAISE NOTICE 'moved % rows back from chat % into conversation %', moved, pair.chat, pair.own;
        END IF;
        DELETE FROM trigger_moves WHERE from_session = pair.own AND to_session = pair.chat;
        COMMIT;
    END LOOP;
END $$;
-- +goose StatementEnd

DROP FUNCTION IF EXISTS trigger_move(uuid, uuid, uuid, uuid);
DROP TABLE IF EXISTS trigger_moves;
