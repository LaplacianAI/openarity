-- +goose NO TRANSACTION
-- +goose Up
-- A schedule or watcher answering in a chat has run in the chat's own
-- conversation since 20261231094500; its runs from before stayed in its own
-- conversation, so a reply to one of its older posts read nothing of it.
-- This moves them: each own conversation whose chat is open (trigger_chat)
-- gives the chat its runs, with their events, posts, replies, kept files,
-- questions, room waits, chains, hand-overs and any messages.
--
-- What moves is numbered after the chat's newest row, in its own order:
-- history and the stream show it as the newest, each row keeping its time,
-- and no reader's place in the chat moves (*user*, 2026-12-22). Transcripts
-- are not touched: a moved run keeps its key, which the chat's own
-- transcripts never read. The own conversation stays, empty, as the
-- schedule names it. A conversation's memories, grants, bots and builder
-- proposals are its own and stay; an automated conversation keeps none.
--
-- One conversation a transaction, both locked in id order, as a fire or a
-- message takes them. Every move is one statement: a kept file is keyed by
-- its run and conversation together, which holds only at the statement's
-- end. A conversation with a run still at work is left as it is. trigger_moves
-- records what moved, for Down; run again after a failure, Up finds only
-- what it has not moved yet.
CREATE TABLE IF NOT EXISTS trigger_moves (
    kind         text NOT NULL,
    id           uuid NOT NULL,
    from_session uuid NOT NULL,
    to_session   uuid NOT NULL,
    PRIMARY KEY (kind, id)
);

-- +goose StatementBegin
DO $$
DECLARE
    pair record;
    moved bigint;
BEGIN
    FOR pair IN
        SELECT own.id AS src, trigger_chat(own.id, coalesce(s.target, w.target)) AS dst
        FROM sessions own
        LEFT JOIN schedules s ON s.id = own.schedule_id
        LEFT JOIN watchers w ON w.id = own.watcher_id
        WHERE (own.schedule_id IS NOT NULL OR own.watcher_id IS NOT NULL)
          AND EXISTS (SELECT 1 FROM runs r WHERE r.session_id = own.id)
          AND trigger_chat(own.id, coalesce(s.target, w.target)) IS NOT NULL
        ORDER BY own.id
    LOOP
        PERFORM set_config('lock_timeout', '3s', true);
        PERFORM 1 FROM sessions WHERE id IN (pair.src, pair.dst) ORDER BY id FOR UPDATE;
        IF EXISTS (SELECT 1 FROM runs r WHERE r.session_id = pair.src
                   AND r.status NOT IN ('succeeded', 'failed', 'cancelled')) THEN
            RAISE NOTICE 'conversation % has a run at work; its runs stay', pair.src;
            COMMIT;
            CONTINUE;
        END IF;

        INSERT INTO trigger_moves (kind, id, from_session, to_session)
        SELECT 'run', id, pair.src, pair.dst FROM runs WHERE session_id = pair.src
        UNION ALL SELECT 'message', id, pair.src, pair.dst FROM messages WHERE session_id = pair.src
        UNION ALL SELECT 'chain', id, pair.src, pair.dst FROM chains WHERE session_id = pair.src
        UNION ALL SELECT 'handover', id, pair.src, pair.dst FROM handovers WHERE session_id = pair.src
        ON CONFLICT DO NOTHING;

        WITH numbered AS (
            SELECT n.old, s.event_seq + row_number() OVER (ORDER BY n.old) AS new
            FROM (SELECT session_seq AS old FROM run_events WHERE session_id = pair.src AND session_seq IS NOT NULL
                  UNION SELECT session_seq FROM messages WHERE session_id = pair.src AND session_seq IS NOT NULL) n,
                 sessions s
            WHERE s.id = pair.dst
        ), r AS (
            UPDATE runs SET session_id = pair.dst WHERE session_id = pair.src RETURNING 1
        ), e AS (
            UPDATE run_events x SET session_id = pair.dst, session_seq = nb.new
            FROM numbered nb WHERE x.session_id = pair.src AND x.session_seq = nb.old RETURNING 1
        ), en AS (
            -- Events from before the stream have no number, and none to move it by.
            UPDATE run_events x SET session_id = pair.dst
            FROM runs o WHERE o.id = x.run_id AND o.session_id = pair.src AND x.session_seq IS NULL RETURNING 1
        ), p AS (
            UPDATE posts x SET session_id = pair.dst, session_seq = nb.new
            FROM numbered nb WHERE x.session_id = pair.src AND x.session_seq = nb.old RETURNING 1
        ), m AS (
            UPDATE messages x SET session_id = pair.dst, session_seq = nb.new
            FROM numbered nb WHERE x.session_id = pair.src AND x.session_seq = nb.old RETURNING 1
        ), mn AS (
            UPDATE messages SET session_id = pair.dst WHERE session_id = pair.src AND session_seq IS NULL RETURNING 1
        ), a AS (
            UPDATE attachments SET session_id = pair.dst WHERE session_id = pair.src RETURNING 1
        ), d AS (
            UPDATE replies SET session_id = pair.dst WHERE session_id = pair.src RETURNING 1
        ), q AS (
            UPDATE questions SET session_id = pair.dst WHERE session_id = pair.src RETURNING 1
        ), w AS (
            UPDATE room_waits SET session_id = pair.dst WHERE session_id = pair.src RETURNING 1
        ), c AS (
            UPDATE chains SET session_id = pair.dst WHERE session_id = pair.src RETURNING 1
        ), h AS (
            UPDATE handovers SET session_id = pair.dst WHERE session_id = pair.src RETURNING 1
        ), counter AS (
            UPDATE sessions SET event_seq = event_seq + (SELECT count(*) FROM numbered)
            WHERE id = pair.dst RETURNING 1
        )
        SELECT (SELECT count(*) FROM r) + (SELECT count(*) FROM e) + (SELECT count(*) FROM en)
             + (SELECT count(*) FROM p) + (SELECT count(*) FROM m) + (SELECT count(*) FROM mn)
             + (SELECT count(*) FROM a) + (SELECT count(*) FROM d) + (SELECT count(*) FROM q)
             + (SELECT count(*) FROM w) + (SELECT count(*) FROM c) + (SELECT count(*) FROM h)
             + (SELECT count(*) FROM counter)
        INTO moved;
        -- Nothing of its runs may stay behind: a row this did not know of
        -- leaves the whole conversation where it was.
        IF EXISTS (SELECT 1 FROM run_events WHERE session_id = pair.src)
           OR EXISTS (SELECT 1 FROM posts WHERE session_id = pair.src)
           OR EXISTS (SELECT 1 FROM replies WHERE session_id = pair.src)
           OR EXISTS (SELECT 1 FROM attachments WHERE session_id = pair.src) THEN
            RAISE EXCEPTION 'conversation % kept rows after its runs moved', pair.src;
        END IF;
        COMMIT;
    END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down
-- What Up moved goes back to its own conversation, numbered after that
-- conversation's newest row, one conversation a transaction; then the record
-- goes. A row added to the chat since, by nobody's run that moved, stays.
-- +goose StatementBegin
DO $$
DECLARE
    pair record;
    moved bigint;
BEGIN
    FOR pair IN SELECT DISTINCT to_session AS src, from_session AS dst FROM trigger_moves ORDER BY 1, 2 LOOP
        PERFORM set_config('lock_timeout', '3s', true);
        PERFORM 1 FROM sessions WHERE id IN (pair.src, pair.dst) ORDER BY id FOR UPDATE;

        WITH moved_runs AS (
            SELECT id FROM trigger_moves WHERE kind = 'run' AND from_session = pair.dst AND to_session = pair.src
        ), moved_messages AS (
            SELECT id FROM trigger_moves WHERE kind = 'message' AND from_session = pair.dst AND to_session = pair.src
        ), numbered AS (
            SELECT n.old, s.event_seq + row_number() OVER (ORDER BY n.old) AS new
            FROM (SELECT session_seq AS old FROM run_events
                  WHERE session_id = pair.src AND session_seq IS NOT NULL AND run_id IN (SELECT id FROM moved_runs)
                  UNION SELECT session_seq FROM messages
                  WHERE session_id = pair.src AND session_seq IS NOT NULL AND id IN (SELECT id FROM moved_messages)) n,
                 sessions s
            WHERE s.id = pair.dst
        ), r AS (
            UPDATE runs SET session_id = pair.dst WHERE session_id = pair.src AND id IN (SELECT id FROM moved_runs) RETURNING 1
        ), e AS (
            UPDATE run_events x SET session_id = pair.dst, session_seq = nb.new
            FROM numbered nb WHERE x.session_id = pair.src AND x.session_seq = nb.old AND x.run_id IN (SELECT id FROM moved_runs) RETURNING 1
        ), en AS (
            UPDATE run_events SET session_id = pair.dst
            WHERE session_id = pair.src AND session_seq IS NULL AND run_id IN (SELECT id FROM moved_runs) RETURNING 1
        ), p AS (
            UPDATE posts x SET session_id = pair.dst, session_seq = nb.new
            FROM numbered nb WHERE x.session_id = pair.src AND x.session_seq = nb.old AND x.run_id IN (SELECT id FROM moved_runs) RETURNING 1
        ), m AS (
            UPDATE messages x SET session_id = pair.dst, session_seq = nb.new
            FROM numbered nb WHERE x.session_id = pair.src AND x.session_seq = nb.old AND x.id IN (SELECT id FROM moved_messages) RETURNING 1
        ), mn AS (
            UPDATE messages SET session_id = pair.dst
            WHERE session_id = pair.src AND session_seq IS NULL AND id IN (SELECT id FROM moved_messages) RETURNING 1
        ), a AS (
            UPDATE attachments SET session_id = pair.dst
            WHERE session_id = pair.src AND (run_id IN (SELECT id FROM moved_runs) OR message_id IN (SELECT id FROM moved_messages)) RETURNING 1
        ), d AS (
            UPDATE replies SET session_id = pair.dst WHERE session_id = pair.src AND run_id IN (SELECT id FROM moved_runs) RETURNING 1
        ), q AS (
            UPDATE questions SET session_id = pair.dst WHERE session_id = pair.src AND run_id IN (SELECT id FROM moved_runs) RETURNING 1
        ), w AS (
            UPDATE room_waits SET session_id = pair.dst WHERE session_id = pair.src AND run_id IN (SELECT id FROM moved_runs) RETURNING 1
        ), c AS (
            UPDATE chains SET session_id = pair.dst WHERE session_id = pair.src
              AND id IN (SELECT id FROM trigger_moves WHERE kind = 'chain' AND from_session = pair.dst) RETURNING 1
        ), h AS (
            UPDATE handovers SET session_id = pair.dst WHERE session_id = pair.src
              AND id IN (SELECT id FROM trigger_moves WHERE kind = 'handover' AND from_session = pair.dst) RETURNING 1
        ), counter AS (
            UPDATE sessions SET event_seq = event_seq + (SELECT count(*) FROM numbered) WHERE id = pair.dst RETURNING 1
        )
        SELECT (SELECT count(*) FROM r) + (SELECT count(*) FROM e) + (SELECT count(*) FROM en)
             + (SELECT count(*) FROM p) + (SELECT count(*) FROM m) + (SELECT count(*) FROM mn)
             + (SELECT count(*) FROM a) + (SELECT count(*) FROM d) + (SELECT count(*) FROM q)
             + (SELECT count(*) FROM w) + (SELECT count(*) FROM c) + (SELECT count(*) FROM h)
             + (SELECT count(*) FROM counter)
        INTO moved;
        DELETE FROM trigger_moves WHERE to_session = pair.src AND from_session = pair.dst;
        COMMIT;
    END LOOP;
END $$;
-- +goose StatementEnd

DROP TABLE trigger_moves;
