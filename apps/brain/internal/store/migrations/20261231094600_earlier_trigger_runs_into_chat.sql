-- +goose NO TRANSACTION
-- +goose Up
-- Moves the runs a schedule or watcher made before 20261231094500, still in
-- its own conversation, into the chat it answers in, with what belongs to
-- them, numbered after the chat's newest row. A conversation moves whole or
-- stays whole, with a notice saying why; one that stays is not tried again
-- once Up has finished. Why, what stays and how rows are numbered:
-- DECISIONS.md, "One answering in a chat".
--
-- A conversation a transaction, so Up or Down stopped part-way carries on
-- when run again: trigger_moves records what moved, and Down reads it.
CREATE TABLE IF NOT EXISTS trigger_moves (
    kind         text NOT NULL,
    id           uuid NOT NULL,
    from_session uuid NOT NULL,
    to_session   uuid NOT NULL,
    PRIMARY KEY (kind, id)
);

-- Moves the rows recorded as moved from own to chat: into the chat, or with
-- back into own, numbered after the newest row there. Returns how many. One
-- statement, as a kept file is keyed by its run and conversation together,
-- checked at the statement's end.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION trigger_move(own uuid, chat uuid, back boolean) RETURNS bigint
LANGUAGE plpgsql AS $$
DECLARE
    here uuid := CASE WHEN back THEN chat ELSE own END;
    there uuid := CASE WHEN back THEN own ELSE chat END;
    moved bigint;
BEGIN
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
    INTO moved;
    RETURN moved;
END;
$$;
-- +goose StatementEnd

-- Moves one own conversation into its chat, or leaves it whole and returns
-- why. It waits for a row another transaction holds as long as lock_timeout.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION trigger_move_in(own uuid, answers_in text, chat uuid) RETURNS text
LANGUAGE plpgsql AS $$
DECLARE
    moved bigint;
BEGIN
    PERFORM 1 FROM sessions WHERE id IN (own, chat) ORDER BY id FOR UPDATE;
    IF trigger_chat(own, answers_in) IS DISTINCT FROM chat THEN
        RETURN 'its chat changed since it was listed';
    END IF;
    IF EXISTS (SELECT 1 FROM runs WHERE session_id = own
               AND status NOT IN ('succeeded', 'failed', 'cancelled')) THEN
        RETURN 'it has a run at work';
    END IF;
    IF EXISTS (SELECT 1 FROM messages m WHERE m.session_id = own AND m.asks
               AND (EXISTS (SELECT 1 FROM message_asks a WHERE a.message_id = m.id AND a.consumed_by IS NULL)
                    OR (m.consumed_by IS NULL
                        AND NOT EXISTS (SELECT 1 FROM message_asks a WHERE a.message_id = m.id)))) THEN
        RETURN 'it has a message waiting for an agent';
    END IF;

    INSERT INTO trigger_moves (kind, id, from_session, to_session)
    SELECT 'run', id, own, chat FROM runs WHERE session_id = own
    UNION ALL SELECT 'message', id, own, chat FROM messages WHERE session_id = own
    UNION ALL SELECT 'chain', id, own, chat FROM chains WHERE session_id = own
    UNION ALL SELECT 'handover', id, own, chat FROM handovers WHERE session_id = own
    UNION ALL SELECT 'memory', id, own, chat FROM memories WHERE session_id = own
    UNION ALL SELECT 'improvement_proposal', id, own, chat FROM improvement_proposals WHERE session_id = own
    ON CONFLICT (kind, id) DO UPDATE
        SET from_session = excluded.from_session, to_session = excluded.to_session;
    moved := trigger_move(own, chat, false);

    -- What moves by its run or by its number may miss a row; that undoes the
    -- whole move. Memories and memory proposals are recorded by conversation,
    -- so none is missed, and a memory request may stay: its run was deleted.
    IF EXISTS (SELECT 1 FROM runs WHERE session_id = own)
       OR EXISTS (SELECT 1 FROM run_events WHERE session_id = own)
       OR EXISTS (SELECT 1 FROM posts WHERE session_id = own)
       OR EXISTS (SELECT 1 FROM messages WHERE session_id = own)
       OR EXISTS (SELECT 1 FROM replies WHERE session_id = own)
       OR EXISTS (SELECT 1 FROM attachments WHERE session_id = own)
       OR EXISTS (SELECT 1 FROM questions WHERE session_id = own)
       OR EXISTS (SELECT 1 FROM room_waits WHERE session_id = own)
       OR EXISTS (SELECT 1 FROM chains WHERE session_id = own)
       OR EXISTS (SELECT 1 FROM handovers WHERE session_id = own) THEN
        RAISE EXCEPTION 'left rows' USING ERRCODE = 'TM001';
    END IF;
    RAISE NOTICE 'moved % rows from conversation % into chat %', moved, own, chat;
    RETURN NULL;
EXCEPTION
    WHEN SQLSTATE 'TM001' THEN RETURN 'moving it would leave a row behind';
    WHEN lock_not_available OR deadlock_detected THEN RETURN 'another transaction holds its rows or its chat''s';
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
DO $$
DECLARE
    pair record;
    why text;
BEGIN
    FOR pair IN
        SELECT t.own, t.target, t.chat FROM (
            SELECT own.id AS own, coalesce(s.target, w.target) AS target,
                   trigger_chat(own.id, coalesce(s.target, w.target)) AS chat
            FROM sessions own
            LEFT JOIN schedules s ON s.id = own.schedule_id
            LEFT JOIN watchers w ON w.id = own.watcher_id
            WHERE (own.schedule_id IS NOT NULL OR own.watcher_id IS NOT NULL)
              AND EXISTS (SELECT 1 FROM runs r WHERE r.session_id = own.id)
        ) t
        WHERE t.chat IS NOT NULL
        ORDER BY t.own
    LOOP
        PERFORM set_config('lock_timeout', '5s', true);
        why := trigger_move_in(pair.own, pair.target, pair.chat);
        IF why IS NOT NULL THEN
            RAISE NOTICE 'conversation % stays where it is: %', pair.own, why;
        END IF;
        COMMIT;
    END LOOP;
END $$;
-- +goose StatementEnd

DROP FUNCTION trigger_move_in(uuid, text, uuid);

-- +goose Down
-- Puts back what Up moved, numbered after its own conversation's newest row,
-- each conversation in its own transaction. What the chat gained since stays,
-- and a conversation deleted since, or whose chat was, is forgotten. No run at
-- work can be among them: Up moves finished runs, and a run once finished
-- stays so. Each waits up to 30 s for its rows; one that times out stops
-- Down, which carries on from there when run again.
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
            moved := trigger_move(pair.own, pair.chat, true);
            RAISE NOTICE 'moved % rows back from chat % into conversation %', moved, pair.chat, pair.own;
        END IF;
        DELETE FROM trigger_moves WHERE from_session = pair.own AND to_session = pair.chat;
        COMMIT;
    END LOOP;
END $$;
-- +goose StatementEnd

DROP FUNCTION IF EXISTS trigger_move_in(uuid, text, uuid);
DROP FUNCTION IF EXISTS trigger_move(uuid, uuid, boolean);
DROP TABLE IF EXISTS trigger_moves;
