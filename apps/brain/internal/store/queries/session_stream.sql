-- A session's stream: its messages and the events of every run in it, after
-- a sequence number, in order. A message's user is who said it; a run event
-- carries its run's agent and parent, and a finished one the run's output,
-- and its own number in its run, by which a surface it showed is named.
-- name: ListSessionEvents :many
SELECT x.seq, x.at, x.kind, x.run_id, x.payload, x.agent, x.parent_run_id, x.output, x.run_seq
FROM (
    SELECT m.session_seq AS seq, m.received_at AS at, 'message'::text AS kind,
           NULL::uuid AS run_id,
           jsonb_build_object('id', m.id, 'user_id', m.user_id, 'text', m.text, 'asks', m.asks,
               'choice', m.choice,
               -- Written in the message's own transaction, so a reader never
               -- sees the message without its files.
               'files', (SELECT coalesce(jsonb_agg(jsonb_build_object(
                               'id', a.id, 'filename', a.filename,
                               'media_type', a.media_type, 'size', a.size_bytes)
                             ORDER BY a.created_at, a.id), '[]'::jsonb)
                         FROM attachments a WHERE a.message_id = m.id)) AS payload,
           NULL::text AS agent, NULL::uuid AS parent_run_id, NULL::text AS output,
           NULL::integer AS run_seq
    FROM messages m
    WHERE m.session_id = sqlc.arg('session_id')::uuid AND m.session_seq > sqlc.arg('after')::bigint
      AND NOT m.answer
    UNION ALL
    SELECT e.session_seq, e.created_at, e.kind, e.run_id, e.payload,
           r.agent_name, r.parent_run_id, CASE WHEN e.kind = 'finished' THEN r.output END,
           e.seq
    FROM run_events e
    JOIN runs r ON r.id = e.run_id
    WHERE e.session_id = sqlc.arg('session_id')::uuid AND e.session_seq > sqlc.arg('after')::bigint
      -- A script's own calls are the run's record, not the conversation's: it
      -- shows the script as one call, as a channel says one line for it.
      AND NOT (e.kind IN ('tool_call', 'tool_result') AND coalesce(e.payload->>'parent', '') <> '')
) x
ORDER BY x.seq
LIMIT sqlc.arg('page_size');

-- The session a run belongs to, locked: what every write of a run's events,
-- and every ending of a run, takes before anything else.
-- name: LockRunSession :one
SELECT s.id FROM sessions s
JOIN runs r ON r.session_id = s.id
WHERE r.id = $1
FOR UPDATE OF s;

-- A finished event for each of these runs that has ended without one: the run
-- cancelled before a worker took it, the children cancelled or reaped with
-- their parent. One already written is left alone.
-- name: AppendFinishedEvents :exec
INSERT INTO run_events (run_id, seq, kind, payload)
SELECT r.id,
       coalesce((SELECT max(e.seq) FROM run_events e WHERE e.run_id = r.id), 0) + 1,
       'finished',
       jsonb_strip_nulls(jsonb_build_object('status', r.status, 'error', r.error))
FROM runs r
WHERE r.id = ANY(sqlc.arg('ids')::uuid[])
  AND r.status IN ('succeeded', 'failed', 'cancelled')
  AND NOT EXISTS (SELECT 1 FROM run_events e WHERE e.run_id = r.id AND e.kind = 'finished')
ORDER BY r.depth, r.id;

-- A message that asked an agent for an answer: it started a run of that
-- agent, or was steered into one, run_id. It asks the agent by the
-- transcript the run's tree keeps (run_steer_key of its root), so only a run
-- of that agent takes it; asked twice of one agent, it is one ask. Until a
-- run takes it, it is pending.
-- name: MarkMessageAsks :exec
WITH asked AS (
    INSERT INTO message_asks (message_id, transcript)
    SELECT sqlc.arg('message_id')::uuid, run_steer_key(root.transcript, root.id)
    FROM runs r JOIN runs root ON root.id = r.root_run_id
    WHERE r.id = sqlc.arg('run_id')::uuid
    ON CONFLICT (message_id, transcript) DO NOTHING
)
    -- legacy-asks: messages.asks, written for the reads that knew only it.
UPDATE messages SET asks = true WHERE id = sqlc.arg('message_id')::uuid;

-- A message taken for what it is and not as a run's input: the answer to a
-- question, a decision on a request, a stop. Its answerer is noted as asked
-- and as having it, by the run it went to, so the same message delivered again
-- does nothing again, and whoever waits for what comes of it can follow that
-- run. messages.asks stays as it is: no run takes the message.
-- name: RecordTaken :exec
INSERT INTO message_asks (message_id, transcript, consumed_by)
VALUES (sqlc.arg('message_id')::uuid,
        agent_transcript(sqlc.arg('session_id')::uuid, sqlc.narg('agent_id')::uuid, false, sqlc.arg('builder')::bool,
                         (SELECT m.user_id FROM messages m WHERE m.id = sqlc.arg('message_id')::uuid)),
        sqlc.arg('run_id')::uuid)
ON CONFLICT (message_id, transcript) DO NOTHING;

-- Whether a message already asks whoever answers it on this delivery (the
-- builder, else the agent: the gateway's answererOf), in the transcript that
-- answerer keeps in the session: a second delivery of the message is then
-- the retry it is. A message from before message_asks that asked anyone
-- (asks, or a run took it) and has no row there asked its answerer: a
-- channel had one bot then, so whoever answers it now is who it asked. One
-- row always, false for a message not there.
-- name: MessageAsksAnswerer :one
SELECT (
    EXISTS (
        SELECT 1 FROM message_asks a
        WHERE a.message_id = sqlc.arg('message_id')::uuid
          AND a.transcript = agent_transcript(sqlc.arg('session_id')::uuid, sqlc.narg('agent_id')::uuid,
                                              false, sqlc.arg('builder')::bool,
                                              (SELECT m.user_id FROM messages m WHERE m.id = a.message_id))
    )
    -- legacy-asks: from before message_asks (DECISIONS, message_asks).
    OR EXISTS (
        SELECT 1 FROM messages m
        WHERE m.id = sqlc.arg('message_id')::uuid AND (m.asks OR m.consumed_by IS NOT NULL)
          AND NOT EXISTS (SELECT 1 FROM message_asks a WHERE a.message_id = m.id)
    )
)::bool AS asked;

-- What whoever a message is to was at work on when it was said, and that goes
-- on still, for a "stop": the chain their run is in, or NULL for a run with
-- none; where they are done, a chain they did a part of. The newest of these,
-- which is the run they have at work, if any. What began since is not what a
-- stop sent again was about. Whoever it works for: a stop is anyone's. No
-- row: nothing.
-- name: AtWorkWhenSaid :one
WITH said AS (
    SELECT session_id, received_at, run_agent(sqlc.narg('agent_id')::uuid, false, sqlc.arg('builder')::bool) AS agent
    FROM messages WHERE id = sqlc.arg('message_id')::uuid
), work AS (
    SELECT r.id, r.chain_id FROM said JOIN runs r ON r.session_id = said.session_id
    WHERE r.parent_run_id IS NULL AND r.status IN ('queued', 'running', 'waiting')
    UNION ALL
    SELECT NULL, h.chain_id FROM said JOIN handovers h ON h.session_id = said.session_id
    WHERE h.state = 'pending'
)
SELECT work.chain_id FROM said CROSS JOIN work
JOIN runs r ON (r.id = work.id OR r.chain_id = work.chain_id) AND r.parent_run_id IS NULL
WHERE r.session_id = said.session_id AND run_agent(r.agent_id, r.hub, r.builder) = said.agent AND r.created_at <= said.received_at
ORDER BY r.created_at DESC
LIMIT 1;

-- A typed message the brain read as an answer to a request: kept, so a
-- notice can answer it, and out of the conversation as a tap is.
-- name: MarkMessageAnswer :exec
UPDATE messages SET answer = true WHERE id = $1;

-- A run taking pending messages of its session that ask its agent, oldest
-- first, and saying so in its events: the one given, the oldest one when
-- first_only, or all of them; with up_to, only those received by then (NULL
-- leaves none out). Taking none writes nothing.
--
-- A message asks an agent by the transcript its tree keeps (message_asks):
-- in a chat several bots share, each agent's run takes only what asks it.
-- A message from before message_asks, asking with no row there, is taken by
-- any run of its session, as every message was then. messages.consumed_by
-- keeps the first run to take one, for the reads that knew only that.
-- name: ConsumeMessages :execrows
WITH me AS (
    SELECT r.session_id, run_steer_key(root.transcript, root.id) AS reads
    FROM runs r JOIN runs root ON root.id = r.root_run_id
    WHERE r.id = sqlc.arg('run_id')::uuid
),
pending AS (
    SELECT p.id, p.session_seq FROM messages p, me
    -- legacy-asks: p.asks, which every ask sets too.
    WHERE p.session_id = me.session_id AND p.asks
      AND (sqlc.narg('only')::uuid IS NULL OR p.id = sqlc.narg('only')::uuid)
      AND (sqlc.narg('up_to')::timestamptz IS NULL OR p.received_at <= sqlc.narg('up_to')::timestamptz)
      AND (EXISTS (SELECT 1 FROM message_asks a
                   WHERE a.message_id = p.id AND a.transcript = me.reads AND a.consumed_by IS NULL)
        -- legacy-asks: from before message_asks, asking, untaken, and
        -- asking no one by row. Goes once every message pending at the
        -- deploy that added the table has been taken, with messages.asks
        -- and consumed_by, and with every other legacy-asks branch.
        OR (p.consumed_by IS NULL AND NOT EXISTS (SELECT 1 FROM message_asks a WHERE a.message_id = p.id)))
    ORDER BY p.session_seq
    LIMIT CASE WHEN sqlc.arg('first_only')::bool THEN 1 END
),
-- Each taken once: the update reads consumed_by again under the row's lock,
-- so a run of the same transcript that took it meanwhile keeps it.
asked AS (
    UPDATE message_asks a SET consumed_by = sqlc.arg('run_id')::uuid
    FROM pending, me
    WHERE a.message_id = pending.id AND a.transcript = me.reads AND a.consumed_by IS NULL
    RETURNING a.message_id
),
    -- legacy-asks: messages.consumed_by, the first run to take it.
first AS (
    UPDATE messages m SET consumed_by = coalesce(m.consumed_by, sqlc.arg('run_id')::uuid)
    WHERE m.id IN (SELECT message_id FROM asked)
    RETURNING m.id, m.session_seq
),
    -- legacy-asks: what pending took by the legacy branch.
legacy AS (
    UPDATE messages m SET consumed_by = sqlc.arg('run_id')::uuid
    FROM pending
    WHERE m.id = pending.id AND m.consumed_by IS NULL
      AND NOT EXISTS (SELECT 1 FROM message_asks a WHERE a.message_id = m.id)
    RETURNING m.id, m.session_seq
),
taken AS (
    SELECT id, session_seq FROM first
    UNION ALL
    SELECT id, session_seq FROM legacy
)
INSERT INTO run_events (run_id, seq, kind, payload)
SELECT sqlc.arg('run_id')::uuid,
       coalesce((SELECT max(e.seq) FROM run_events e WHERE e.run_id = sqlc.arg('run_id')::uuid), 0) + 1,
       'consumed',
       jsonb_build_object('message_ids', jsonb_agg(t.id ORDER BY t.session_seq))
FROM taken t
HAVING count(*) > 0;

-- The team's dashboard channel, which every team has one of.
-- name: DashboardChannel :one
SELECT * FROM channels WHERE team_id = $1 AND provider = 'dashboard';

-- A message by the key it was sent with, in a channel.
-- name: GetMessageByExternalID :one
SELECT * FROM messages WHERE channel_id = $1 AND external_id = $2;

-- Sessions in id order, a page at a time, for the backfill.
-- name: ListSessionIDsAfter :many
SELECT id FROM sessions
WHERE id > sqlc.arg('after')::uuid
ORDER BY id
LIMIT sqlc.arg('page_size');

-- Numbers a session's rows from before its stream, in the order they
-- happened, counting down to 0, so they sit before every row numbered since.
-- Only rows with no number are touched: run again, it numbers nothing. Ties
-- in time go by run, then the run's own order, then message id. Hold the
-- session's lock: a row from before the stream can only be one of these, but
-- the numbers must not move under a reader.
-- name: BackfillSessionSeq :one
WITH ordered AS (
    SELECT m.id AS message_id, NULL::uuid AS run_id, NULL::int AS run_seq, m.received_at AS at
    FROM messages m
    WHERE m.session_id = sqlc.arg('session_id')::uuid AND m.session_seq IS NULL
    UNION ALL
    SELECT NULL::uuid, e.run_id, e.seq, e.created_at
    FROM run_events e
    JOIN runs r ON r.id = e.run_id
    WHERE r.session_id = sqlc.arg('session_id')::uuid AND e.session_seq IS NULL
), numbered AS (
    SELECT o.*,
           row_number() OVER (ORDER BY o.at, o.run_id NULLS FIRST, o.run_seq, o.message_id)
               - count(*) OVER () AS n
    FROM ordered o
), lowest AS (
    -- Below what an earlier backfill numbered, should one have: none of
    -- these can have existed then, but the numbers stay unique either way.
    SELECT least(
        coalesce((SELECT min(session_seq) FROM messages WHERE session_id = sqlc.arg('session_id')::uuid), 1),
        coalesce((SELECT min(session_seq) FROM run_events WHERE session_id = sqlc.arg('session_id')::uuid), 1),
        1) - 1 AS top
), messages_done AS (
    UPDATE messages m SET session_seq = nb.n + l.top
    FROM numbered nb, lowest l
    WHERE nb.message_id IS NOT NULL AND m.id = nb.message_id
    RETURNING m.id
), events_done AS (
    UPDATE run_events e SET session_seq = nb.n + l.top, session_id = sqlc.arg('session_id')::uuid
    FROM numbered nb, lowest l
    WHERE nb.run_id IS NOT NULL AND e.run_id = nb.run_id AND e.seq = nb.run_seq
    RETURNING e.run_id
)
SELECT (SELECT count(*) FROM messages_done)::bigint AS messages,
       (SELECT count(*) FROM events_done)::bigint AS events;

-- Who wrote a message, as the conversation view names them, '' for nobody
-- known; the team's agents, one of whom may have that name too and so wins it
-- in a hand_to (Speaker); whom it mentions; and whether the conversation is
-- one several people are in.
-- name: MessageSpeaker :one
SELECT who.name, (s.kind IN ('group', 'thread'))::bool AS shared, m.mentions,
       ARRAY(SELECT a.name FROM agents a WHERE a.team_id = s.team_id)::text[] AS agents
FROM messages m
JOIN sessions s ON s.id = m.session_id
LEFT JOIN users u ON u.id = m.user_id
CROSS JOIN LATERAL (SELECT speaker_name(m.sender_name, u.name, u.issuer, u.subject)::text AS name) who
WHERE m.id = sqlc.arg('message_id')::uuid;

-- A conversation read back: what people wrote and what agents posted,
-- before a sequence number, newest first. A run's steps, a delegate's answer
-- and the brain's own notices are not part of it. Rows the stream never
-- numbered are not read. agent is the posting agent's name, empty for a
-- person; user_id is a person's account, all zeros for a post; who is a person's name, else their account's, else empty, and the
-- agent's name for a post; mentions are how a message's mentions are shown,
-- none for a post.
-- name: ListSessionHistory :many
SELECT coalesce(c.session_seq, 0)::bigint AS seq, c.at::timestamptz AS at,
       c.agent_id, c.agent::text AS agent, coalesce(c.user_id, '00000000-0000-0000-0000-000000000000')::uuid AS user_id, c.who::text AS who, c.text::text AS text,
       (SELECT coalesce(array_agg(a.filename ORDER BY a.created_at, a.id), '{}')
          FROM attachments a WHERE a.message_id = c.message_id)::text[] AS files,
       c.mentions::jsonb AS mentions
FROM conversation c
WHERE c.session_id = sqlc.arg('session_id')::uuid
  AND c.session_seq < sqlc.arg('before')::bigint
ORDER BY c.session_seq DESC
LIMIT sqlc.arg('page_size');

-- What schedules and watchers posted into this chat, newest first, from
-- after up to before: a schedule answering in a chat its maker talked in
-- shares the chat's channel and ref, and one posting at a channel's top level
-- is the root of a thread whose ref is where it landed. Only answers that
-- reached the chat, never what a tool returned, and never a silent run's.
-- name: ListPostedTriggerAnswers :many
WITH here AS (
    SELECT channel_id, provider_ref FROM sessions WHERE id = sqlc.arg('session_id')::uuid
), posted AS (
    SELECT r.id
    FROM here
    JOIN sessions ts ON ts.channel_id = here.channel_id AND ts.provider_ref = here.provider_ref
    JOIN runs r ON r.session_id = ts.id
    WHERE (ts.schedule_id IS NOT NULL OR ts.watcher_id IS NOT NULL)
    UNION
    SELECT rp.run_id
    FROM here
    JOIN replies rp ON rp.channel_id = here.channel_id AND rp.posted_ref = here.provider_ref
)
SELECT r.finished_at::timestamptz AS at, coalesce(sc.name, w.name, '')::text AS name,
       left(r.output, 2000)::text AS text
FROM posted p
JOIN runs r ON r.id = p.id
JOIN sessions ts ON ts.id = r.session_id
LEFT JOIN schedules sc ON sc.id = ts.schedule_id
LEFT JOIN watchers w ON w.id = ts.watcher_id
WHERE (ts.schedule_id IS NOT NULL OR ts.watcher_id IS NOT NULL)
  AND ts.id <> sqlc.arg('session_id')::uuid
  AND r.parent_run_id IS NULL AND r.status = 'succeeded'
  AND coalesce(r.output, '') <> '' AND btrim(r.output, E' \t\r\n') <> '[silent]'
  AND r.finished_at >= sqlc.arg('after')::timestamptz
  AND r.finished_at < sqlc.arg('before')::timestamptz
  AND EXISTS (SELECT 1 FROM replies d WHERE d.run_id = r.id AND d.kind = 'answer' AND d.status = 'sent')
ORDER BY r.finished_at DESC
LIMIT sqlc.arg('page_size');

-- A top-level run's catch-up: what was said in its conversation since its
-- agent last worked there, newest first, at most max_rows rows; total is how many
-- there are, not only those returned. In short, a row is kept when it is in
-- the window and the previous run did not read it: not taken by a run on the
-- transcript, and not posted by a tree whose root is on it.
--
-- The window starts when the previous top-level run on the run's transcript
-- that started (it has a place, transcript_from) was made: its own catch-up
-- read what came before; one cancelled while queued read nothing. It ends
-- when this run was made: what came after reaches it as steers, or the next
-- run's catch-up. Both ends are times, and a row's time is when its
-- transaction began, not when it committed: a row begun before a run was
-- made, and committed after that run's catch-up was read, is in neither that
-- catch-up nor the next. history still reads it.
--
-- Of the window, what the previous run read is in the transcript and left
-- out: messages a run on the transcript took as its input or a steer, and
-- posts of a tree whose root is on it, this run's own on a resume included.
-- A message a cancelled run took stays: the cancel ends what was sent to it
-- unread, so no run answers it, and one it read before it stopped is better
-- shown twice than lost. What it never read stays too: chatter in a group
-- that asked nobody, and other agents' posts while it worked, which a cursor
-- at its last event would have skipped. No previous run: the start. A run
-- with no transcript (made before transcripts were kept) is its own
-- transcript, so no other such run's reads count as its.
--
-- The run's own message is its input. mine is a post by the run's agent,
-- known by run_agent, so the built-in orchestrator's are its own too.
-- name: CatchUp :many
WITH me AS (
    SELECT r.id, r.session_id, r.transcript, coalesce(r.transcript, r.id::text) AS reads,
           r.created_at, r.message_id, run_agent(r.agent_id, r.hub, r.builder) AS agent
    FROM runs r WHERE r.id = sqlc.arg('run_id')::uuid
), prev AS (
    SELECT p.created_at
    FROM me
    JOIN runs p ON p.transcript = me.transcript AND p.parent_run_id IS NULL
               AND p.transcript_from IS NOT NULL
               AND (p.created_at, p.id) < (me.created_at, me.id)
    ORDER BY p.created_at DESC, p.id DESC
    LIMIT 1
)
SELECT c.session_seq::bigint AS seq, c.at::timestamptz AS at,
       c.agent::text AS agent, c.who::text AS who, c.text::text AS text,
       c.mentions::jsonb AS mentions,
       (SELECT coalesce(array_agg(a.filename ORDER BY a.created_at, a.id), '{}')
          FROM attachments a WHERE a.message_id = c.message_id)::text[] AS files,
       (c.run_id IS NOT NULL AND run_agent(pr.agent_id, pr.hub, pr.builder) IS NOT DISTINCT FROM me.agent)::bool AS mine,
       count(*) OVER ()::bigint AS total
FROM me
JOIN conversation c
  -- A value, not the join's column, so the view's indexes on the session
  -- are used and only this conversation's rows are read.
  ON c.session_id = (SELECT r.session_id FROM runs r WHERE r.id = sqlc.arg('run_id')::uuid)
LEFT JOIN runs pr ON pr.id = c.run_id
LEFT JOIN runs root ON root.id = pr.root_run_id
LEFT JOIN messages m ON m.id = c.message_id
LEFT JOIN runs taker ON taker.id = m.consumed_by
WHERE c.session_seq IS NOT NULL
  -- The window's ends are values too, not me's column, so the planner reads
  -- the messages' half as a range on messages_session_received_idx, in a
  -- generic plan as in a custom one, instead of reading every message. Posts
  -- have no such index; theirs is filtered within the session's posts.
  AND c.at >= (SELECT coalesce(max(created_at), '-infinity'::timestamptz) FROM prev)
  AND c.at < (SELECT r.created_at FROM runs r WHERE r.id = sqlc.arg('run_id')::uuid)
  AND (c.message_id IS NULL OR (
        c.message_id IS DISTINCT FROM me.message_id
        AND (taker.id IS NULL OR taker.status = 'cancelled'
             OR coalesce(taker.transcript, taker.id::text) <> me.reads)
        -- Nor what another run of this transcript took, in a chat several
        -- agents share, where the first to take it is another's.
        AND NOT EXISTS (SELECT 1 FROM message_asks a JOIN runs t ON t.id = a.consumed_by
                        WHERE a.message_id = c.message_id AND t.status <> 'cancelled'
                          AND coalesce(t.transcript, t.id::text) = me.reads)))
  AND (c.run_id IS NULL OR coalesce(root.transcript, root.id::text) IS DISTINCT FROM me.reads)
ORDER BY c.session_seq DESC
LIMIT sqlc.arg('max_rows');

-- Who is in a run's conversation lately: the people who wrote and the agents
-- that posted within its newest window stream numbers (sessions.event_seq is
-- the last given out), each kind newest first, at most per_kind of each.
-- Bounded by a range the session's indexes read, so a long conversation
-- costs what a short one does. An agent is known by run_agent, named as its
-- newest post names it; mine is the run's own agent. total is how many of
-- that kind there are.
-- name: Participants :many
WITH me AS (
    SELECT r.session_id, run_agent(r.agent_id, r.hub, r.builder) AS agent
    FROM runs r WHERE r.id = sqlc.arg('run_id')::uuid
), recent AS (
    SELECT c.session_seq, c.at, c.agent, c.who, c.run_id
    FROM conversation c
    WHERE c.session_id = (SELECT r.session_id FROM runs r WHERE r.id = sqlc.arg('run_id')::uuid)
      AND c.session_seq > (SELECT ss.event_seq - sqlc.arg('window')::bigint FROM runs r JOIN sessions ss ON ss.id = r.session_id
                           WHERE r.id = sqlc.arg('run_id')::uuid)
), people AS (
    SELECT 'person'::text AS kind, r.who AS name, false AS mine, max(r.at) AS last
    FROM recent r
    WHERE r.agent = '' AND r.who <> ''
    GROUP BY r.who
), agents AS (
    SELECT DISTINCT ON (k.agent) 'agent'::text AS kind, k.name, k.mine, k.last
    FROM (
        SELECT run_agent(pr.agent_id, pr.hub, pr.builder) AS agent, r.agent AS name,
               run_agent(pr.agent_id, pr.hub, pr.builder) IS NOT DISTINCT FROM me.agent AS mine,
               max(r.at) OVER (PARTITION BY run_agent(pr.agent_id, pr.hub, pr.builder)) AS last, r.at
        FROM me, recent r
        JOIN runs pr ON pr.id = r.run_id
        WHERE r.agent <> ''
    ) k
    WHERE k.agent IS NOT NULL
    ORDER BY k.agent, k.at DESC
), everyone AS (
    SELECT * FROM people UNION ALL SELECT * FROM agents
), ranked AS (
    SELECT e.*, row_number() OVER (PARTITION BY e.kind ORDER BY e.last DESC, e.name) AS n,
           count(*) OVER (PARTITION BY e.kind) AS total
    FROM everyone e
)
SELECT kind::text AS kind, name::text AS name, mine::bool AS mine, total::bigint AS total
FROM ranked
WHERE n <= sqlc.arg('per_kind')::int
ORDER BY kind DESC, last DESC, name;
