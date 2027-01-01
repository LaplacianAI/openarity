-- Conversations with something said that was not read yet, in teams that
-- learn: nobody wrote for long enough and nothing runs in them, and not a
-- schedule's, a watcher's, the builder's or a custom webhook's. A private chat
-- is read only while its person leaves that on, and may keep memories, as a
-- guest may not. since is from when what is said may be read: the latest of
-- the team's switches and the person's. By id after a cursor, so a page that
-- keeps failing does not hide the ones behind it; session_id reads one.
-- name: ListDueReadings :many
SELECT s.id, s.team_id, s.kind, s.user_id,
       coalesce(r.read_to, 0)::bigint AS read_to, coalesce(r.tries, 0)::int AS tries,
       from_then.since::timestamptz AS since
FROM team_settings ts
JOIN teams t ON t.id = ts.team_id AND t.deleted_at IS NULL
JOIN sessions s ON s.team_id = ts.team_id
LEFT JOIN channels c ON c.id = s.channel_id
LEFT JOIN session_readings r ON r.session_id = s.id
LEFT JOIN team_members tm ON s.kind = 'direct' AND tm.team_id = s.team_id AND tm.user_id = s.user_id
CROSS JOIN LATERAL (SELECT greatest(ts.memory_learn_since, tm.memory_learn_since,
                                    CASE WHEN s.kind = 'direct' THEN ts.memory_user_since END) AS since) from_then
WHERE ts.memory AND ts.memory_learn
  AND (sqlc.narg(session_id)::uuid IS NULL OR s.id = sqlc.narg(session_id)::uuid)
  AND s.id > sqlc.arg(after_id)::uuid
  AND NOT s.builder AND s.schedule_id IS NULL AND s.watcher_id IS NULL
  AND c.provider IS DISTINCT FROM 'custom'
  AND (s.kind <> 'direct' OR (ts.memory_user AND tm.memory_learn
       AND EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role = tm.role AND rp.action = sqlc.arg(keeps)::text)))
  AND EXISTS (SELECT 1 FROM messages m
              WHERE m.session_id = s.id AND m.session_seq > coalesce(r.read_to, 0) AND NOT m.answer AND NOT m.notice
                AND m.received_at >= from_then.since)
  AND NOT EXISTS (SELECT 1 FROM messages m
                  WHERE m.session_id = s.id AND NOT m.notice AND m.received_at > now() - make_interval(secs => sqlc.arg(quiet_seconds)::int))
  AND NOT EXISTS (SELECT 1 FROM runs q WHERE q.session_id = s.id AND q.status IN ('queued', 'running'))
ORDER BY s.id
LIMIT sqlc.arg(page_size);

-- What was said in a conversation after a point and up to another, 0 for its
-- end, oldest first, and no earlier than since; each cut to a size, as a person may paste a book.
-- Not what an app told an agent: it stands under its person's name, and they never said it. Nor what
-- agents say of it while nobody else asked for that work (came_of), handed on or carried on by the next
-- run included: it may be what was on their screen. Once a person has said something in it, what comes
-- after is read, as it is where they asked first.
-- name: ListStretch :many
SELECT c.session_seq::bigint AS seq, c.at::timestamptz AS at, c.agent_id, c.agent::text AS agent,
       c.who::text AS who, left(c.text, sqlc.arg(longest)::int)::text AS text, c.mentions::jsonb AS mentions
FROM conversation c
WHERE c.session_id = sqlc.arg(session_id)::uuid AND c.session_seq > sqlc.arg(after)::bigint
  AND (sqlc.arg(up_to)::bigint = 0 OR c.session_seq <= sqlc.arg(up_to)::bigint)
  AND c.at >= sqlc.arg(since)::timestamptz
  AND NOT EXISTS (SELECT 1 FROM messages n WHERE n.id = c.message_id AND n.notice)
  AND NOT EXISTS (
      SELECT 1 FROM runs r
      CROSS JOIN LATERAL (
          SELECT bool_or(m.notice) AS told, bool_or(NOT m.notice AND NOT m.answer AND m.received_at <= c.at) AS asked
          FROM came_of(r.root_run_id) AS came(id)
          JOIN runs t ON t.root_run_id = came.id
          JOIN message_asks a ON a.consumed_by = t.id
          JOIN messages m ON m.id = a.message_id
      ) work
      WHERE r.id = c.run_id AND work.told AND NOT work.asked)
ORDER BY c.session_seq
LIMIT sqlc.arg(page_size);

-- The reading a save or a failure moves, made if there is none, and held
-- until the transaction ends, after the conversation, as deleting one takes
-- the two. No row is a conversation gone.
-- name: HoldReading :one
INSERT INTO session_readings (session_id, team_id)
SELECT s.id, s.team_id FROM sessions s WHERE s.id = sqlc.arg(session_id) FOR KEY SHARE
ON CONFLICT (session_id) DO UPDATE SET updated_at = now()
RETURNING *;

-- name: MoveReading :exec
UPDATE session_readings SET read_to = sqlc.arg(read_to), tries = 0, updated_at = now()
WHERE session_id = sqlc.arg(session_id);

-- A try that failed at a point, counted unless something was read since.
-- name: CountFailedReading :one
INSERT INTO session_readings (session_id, team_id, tries)
SELECT s.id, s.team_id, 1 FROM sessions s WHERE s.id = sqlc.arg(session_id)
ON CONFLICT (session_id) DO UPDATE SET tries = session_readings.tries + 1, updated_at = now()
WHERE session_readings.read_to = sqlc.arg(read_to)
RETURNING tries;

-- What the reader is given of an agent: what it was already told.
-- name: ListReaderAgents :many
SELECT id, name, instructions FROM agents
WHERE team_id = sqlc.arg(team_id) AND id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY name;

-- name: InsertFoundRequest :one
INSERT INTO memory_requests (team_id, session_id, agent_id, user_id, scope, text, outsider, source, status, said_at, guessed)
VALUES (sqlc.arg(team_id), sqlc.arg(session_id), sqlc.narg(agent_id), sqlc.narg(user_id), sqlc.arg(scope), sqlc.arg(text),
        sqlc.arg(outsider), 'extractor', 'unsorted', sqlc.arg(said_at), sqlc.arg(guessed))
RETURNING id;

-- Whether a fact may still be learned: the team learns, and the person it was
-- learned from, when there is one, still lets their chats be read.
-- name: StillLearns :one
SELECT EXISTS (
    SELECT 1 FROM team_settings ts
    JOIN teams t ON t.id = ts.team_id AND t.deleted_at IS NULL
    LEFT JOIN team_members tm ON tm.team_id = ts.team_id AND tm.user_id = sqlc.narg(user_id)::uuid
    WHERE ts.team_id = sqlc.arg(team_id) AND ts.memory AND ts.memory_learn
      AND (sqlc.narg(user_id)::uuid IS NULL OR (ts.memory_user AND coalesce(tm.memory_learn, false)))
)::bool;

-- The facts found before for the same owner and the same person, or nobody's:
-- held, waiting or declined. What waits for one person is never shown beside
-- another's. Newest first, as an owner's memories are.
-- name: ListFoundBefore :many
SELECT r.id, r.status, r.text, r.said_at::timestamptz AS said_at, coalesce(to_char(r.valid_until, 'YYYY-MM-DD'), '')::text AS valid_until
FROM memory_requests r
WHERE r.team_id = sqlc.arg(team_id) AND r.source = 'extractor' AND r.status IN ('held', 'waiting', 'declined')
  AND r.user_id IS NOT DISTINCT FROM sqlc.narg(user_id)::uuid
  AND r.scope = sqlc.arg(scope)
  AND (r.scope <> 'agent' OR r.agent_id = sqlc.narg(agent_id)::uuid)
  AND (r.scope <> 'conversation' OR r.session_id = sqlc.narg(session_id)::uuid)
ORDER BY r.created_at DESC, r.id DESC
LIMIT sqlc.arg(page_size);

-- New memories for an owner that an approver turned down: not suggested
-- again by reading. Newest first.
-- name: ListTurnedDownMemories :many
SELECT id, (after -> 'memory' ->> 'text')::text AS text
FROM improvement_proposals
WHERE team_id = sqlc.arg(team_id) AND status = 'rejected' AND kind = 'memory_new'
  AND after -> 'memory' ->> 'scope' = sqlc.arg(scope)::text
  AND (after -> 'memory' ->> 'agent_id') IS NOT DISTINCT FROM sqlc.narg(agent_id)::uuid::text
  AND (after -> 'memory' ->> 'session_id') IS NOT DISTINCT FROM sqlc.narg(session_id)::uuid::text
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_size);

-- A fact found before, held until the transaction ends. Taken after its
-- owner's memories are locked, as a request being finished takes one.
-- name: LockFoundRequest :one
SELECT * FROM memory_requests
WHERE id = sqlc.arg(id) AND team_id = sqlc.arg(team_id) AND source = 'extractor' FOR UPDATE;

-- name: SettleFoundRequest :exec
UPDATE memory_requests
SET status = sqlc.arg(status), text = sqlc.arg(text), valid_until = sqlc.narg(valid_until), changes = sqlc.narg(changes),
    same_as = sqlc.narg(same_as), memory_id = sqlc.narg(memory_id), proposal_id = sqlc.narg(proposal_id),
    duplicate_of = sqlc.narg(duplicate_of), reason = sqlc.narg(reason),
    outsider = outsider OR sqlc.arg(outsider)::bool, finished_at = now()
WHERE id = sqlc.arg(id) AND source = 'extractor';

-- The repeats of a fact counted for the one that takes its place.
-- name: MoveRepeats :exec
UPDATE memory_requests SET same_as = sqlc.arg(to_id)::uuid WHERE same_as = sqlc.arg(from_id)::uuid;

-- What waits for a person's yes, newest said first: how often it came up, when
-- last, the memory it would replace, and the agent it would be for.
-- name: ListWaitingFacts :many
SELECT r.id, r.scope, r.agent_id, coalesce(a.name, '')::text AS agent, r.session_id, r.text, r.valid_until,
       r.changes, coalesce(m.text, '')::text AS changes_text,
       seen.times, seen.last_at, r.created_at
FROM memory_requests r
LEFT JOIN agents a ON a.id = r.agent_id AND r.scope = 'agent'
LEFT JOIN memories m ON m.id = r.changes AND m.status = 'active'
CROSS JOIN LATERAL (
    SELECT (1 + count(d.id))::int AS times, greatest(r.said_at, max(d.said_at))::timestamptz AS last_at
    FROM memory_requests d WHERE d.same_as = r.id
) seen
WHERE r.team_id = sqlc.arg(team_id) AND r.user_id = sqlc.arg(user_id)::uuid
  AND r.source = 'extractor' AND r.status = 'waiting'
  AND (NOT sqlc.arg(use_cursor)::bool
       OR (r.created_at, r.id) < (sqlc.arg(after_created_at)::timestamptz, sqlc.arg(after_id)::uuid))
ORDER BY r.created_at DESC, r.id DESC
LIMIT sqlc.arg(page_size);

-- Guesses nobody repeated for a while; and, of what nobody kept, what was said
-- in a conversation deleted since, and in no other there still is. One held by
-- a finish is skipped, as in DeleteSettledMemoryRequests.
-- name: DeleteLapsedFacts :execrows
DELETE FROM memory_requests
WHERE id IN (
    SELECT r.id FROM memory_requests r
    WHERE r.source = 'extractor'
      AND ((r.status = 'held'
            AND greatest(r.said_at, (SELECT max(d.said_at) FROM memory_requests d WHERE d.same_as = r.id))
                < now() - make_interval(days => sqlc.arg(after_days)::int))
        OR (r.status IN ('unsorted', 'held', 'waiting', 'declined') AND r.session_id IS NULL
            AND NOT EXISTS (SELECT 1 FROM memory_requests d WHERE d.same_as = r.id AND d.session_id IS NOT NULL)))
    FOR UPDATE OF r SKIP LOCKED
);

-- Whether the caller's private chats can be read at all, which takes the
-- team's three switches and a role that keeps memories; and their own switch.
-- name: GetLearning :one
SELECT (EXISTS (SELECT 1 FROM team_settings ts
                WHERE ts.team_id = tm.team_id AND ts.memory AND ts.memory_user AND ts.memory_learn)
        AND EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role = tm.role AND rp.action = sqlc.arg(keeps)::text))::bool AS team,
       tm.memory_learn AS mine
FROM team_members tm WHERE tm.team_id = sqlc.arg(team_id) AND tm.user_id = sqlc.arg(user_id);

-- Turned back on, what was said while it was off is never read.
-- name: SetMyLearning :execrows
UPDATE team_members
SET memory_learn = sqlc.arg(mine),
    memory_learn_since = CASE WHEN sqlc.arg(mine)::bool AND NOT memory_learn THEN now() ELSE memory_learn_since END
WHERE team_id = sqlc.arg(team_id) AND user_id = sqlc.arg(user_id);
