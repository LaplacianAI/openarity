-- name: InsertMemory :one
-- said_of_self is one about whoever said it: their account in the chat is let
-- in as created_by, or was when it was asked for (of_self).
INSERT INTO memories (
    team_id, scope, agent_id, session_id, user_id, person_id,
    text, always, valid_until, replaces, source, from_run_id, created_by, changed_by, said_of_self
) VALUES (
    sqlc.arg(team_id), sqlc.arg(scope), sqlc.narg(agent_id), sqlc.narg(session_id), sqlc.narg(user_id), sqlc.narg(person_id),
    sqlc.arg(text), sqlc.arg(always), sqlc.narg(valid_until), sqlc.narg(replaces),
    sqlc.arg(source), sqlc.narg(from_run_id), sqlc.narg(created_by), sqlc.narg(created_by),
    sqlc.arg(of_self)::bool OR EXISTS (
            SELECT 1 FROM chat_people p JOIN chats c ON c.id = p.chat_id
            JOIN channel_senders cs ON cs.channel_id = c.channel_id AND cs.sender_ref = p.sender_ref
            WHERE p.id = sqlc.narg(person_id)::uuid AND cs.user_id = sqlc.narg(created_by)::uuid)
)
RETURNING *;

-- name: GetMemory :one
SELECT * FROM memories WHERE team_id = $1 AND id = $2;

-- name: LockMemory :one
-- The row a write changes, held until its transaction ends.
SELECT * FROM memories WHERE team_id = $1 AND id = $2 FOR UPDATE;

-- name: SetMemoryStatus :exec
UPDATE memories
SET status = sqlc.arg(status), changed_by = sqlc.narg(changed_by), changed_at = now()
WHERE team_id = sqlc.arg(team_id) AND id = sqlc.arg(id);

-- name: ActiveInChain :many
-- The active rows of this one's chain other than itself: every row reached
-- from its first along replaces, branches included, since restoring an old
-- row and editing it again starts a second branch from it. At most one while
-- the chain is kept whole, read as a list so a broken chain is seen and
-- mended rather than hidden.
WITH RECURSIVE up AS (
    SELECT m.id, m.replaces FROM memories m WHERE m.team_id = sqlc.arg(team_id) AND m.id = sqlc.arg(id)
    UNION
    SELECT m.id, m.replaces FROM memories m JOIN up u ON m.id = u.replaces
), down AS (
    SELECT up.id FROM up WHERE up.replaces IS NULL
    UNION
    SELECT m.id FROM memories m JOIN down d ON m.replaces = d.id
)
SELECT memories.id FROM memories
WHERE memories.team_id = sqlc.arg(team_id)
  AND memories.id IN (SELECT down.id FROM down)
  AND memories.status = 'active'
  AND memories.id <> sqlc.arg(id);

-- name: OwnerMemoryUse :one
-- What one owner holds now, for the limits: its active memories that have
-- not ended, and the bytes of the ones always in the prompt.
SELECT
    count(*)::integer AS active,
    COALESCE(sum(octet_length(text)) FILTER (WHERE always), 0)::integer AS always_bytes
FROM memories
WHERE team_id = sqlc.arg(team_id) AND scope = sqlc.arg(scope)
  AND agent_id IS NOT DISTINCT FROM sqlc.narg(agent_id)
  AND session_id IS NOT DISTINCT FROM sqlc.narg(session_id)
  AND user_id IS NOT DISTINCT FROM sqlc.narg(user_id)
  AND person_id IS NOT DISTINCT FROM sqlc.narg(person_id)
  AND status = 'active'
  AND (valid_until IS NULL OR valid_until >= sqlc.arg(today)::date)
  AND id <> ALL(sqlc.arg(leaving)::uuid[]);

-- name: ListMemories :many
-- One owner's memories, newest first.
SELECT * FROM memories
WHERE team_id = sqlc.arg(team_id) AND scope = sqlc.arg(scope)
  AND agent_id IS NOT DISTINCT FROM sqlc.narg(agent_id)
  AND session_id IS NOT DISTINCT FROM sqlc.narg(session_id)
  AND user_id IS NOT DISTINCT FROM sqlc.narg(user_id)
  AND person_id IS NOT DISTINCT FROM sqlc.narg(person_id)
  AND status = ANY(sqlc.arg(statuses)::text[])
  AND (sqlc.narg(q)::text IS NULL OR strpos(lower(text), lower(sqlc.narg(q)::text)) > 0)
  AND (NOT sqlc.arg(use_cursor)::bool
       OR (created_at, id) < (sqlc.arg(after_created_at)::timestamptz, sqlc.arg(after_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_size);

-- name: MemoryHistory :many
-- Every row of a memory's chain, newest first: the rows it replaced, and the
-- rows that replaced it.
WITH RECURSIVE older AS (
    SELECT m.id, m.replaces FROM memories m WHERE m.team_id = sqlc.arg(team_id) AND m.id = sqlc.arg(id)
    UNION
    SELECT m.id, m.replaces FROM memories m JOIN older o ON m.id = o.replaces
), newer AS (
    SELECT m.id FROM memories m WHERE m.team_id = sqlc.arg(team_id) AND m.id = sqlc.arg(id)
    UNION
    SELECT m.id FROM memories m JOIN newer n ON m.replaces = n.id
)
SELECT * FROM memories
WHERE memories.team_id = sqlc.arg(team_id)
  AND memories.id IN (SELECT older.id FROM older UNION SELECT newer.id FROM newer)
ORDER BY memories.created_at DESC, memories.id DESC
LIMIT 200;

-- name: DeleteUserMemory :execrows
DELETE FROM memories WHERE team_id = $1 AND id = $2 AND scope = 'user' AND user_id = $3;

-- A person's requests for a memory of their own, which hold what they
-- said. Deleted before their memories (ForgetUserMemories), in the order a
-- request being finished holds its row and then a memory's: the two in one
-- statement would take them in no set order. And what was found in their
-- private chats, whosever memory it would be, unless they shared it.
-- name: ForgetUserMemoryRequests :exec
DELETE FROM memory_requests
WHERE team_id = $1 AND user_id = $2
  AND (scope = 'user' OR (source = 'extractor' AND status NOT IN ('kept', 'proposed')));

-- A person's own memories. It counts them.
-- name: ForgetUserMemories :execrows
DELETE FROM memories WHERE team_id = $1 AND scope = 'user' AND user_id = $2;

-- name: ListPromptMemories :many
-- A run's always memories: the team's, and its agent's, its conversation's
-- and its person's when the run may have them. Oldest first, so a block reads
-- in the order it was written.
SELECT id, scope, text FROM memories
WHERE team_id = sqlc.arg(team_id) AND status = 'active' AND always
  AND (valid_until IS NULL OR valid_until >= sqlc.arg(today)::date)
  AND (scope = 'team'
    OR (scope = 'agent'        AND agent_id   = sqlc.narg(agent_id))
    OR (scope = 'conversation' AND session_id = sqlc.narg(session_id))
    OR (scope = 'user'         AND user_id    = sqlc.narg(user_id)))
ORDER BY scope, created_at, id;

-- name: ListSearchScopes :many
-- The scopes in which a run has memories to search for beyond those its
-- prompt carries: whether there are any, not how many, so the prompt that
-- says so changes only with the first and the last. One with no vector yet
-- counts, though a search finds it only once it has one.
SELECT DISTINCT scope FROM memories
WHERE team_id = sqlc.arg(team_id) AND status = 'active' AND NOT always
  AND (valid_until IS NULL OR valid_until >= sqlc.arg(today)::date)
  AND (scope = 'team'
    OR (scope = 'agent'        AND agent_id   = sqlc.narg(agent_id))
    OR (scope = 'conversation' AND session_id = sqlc.narg(session_id))
    OR (scope = 'user'         AND user_id    = sqlc.narg(user_id)))
ORDER BY scope;

-- name: ListOwnSearchMemories :many
-- What a run may search of one person's or one conversation's memory, with
-- the vector the model in use made: not an always memory, which its prompt
-- already carries, and not one past its end date. Ranked in Go: an owner
-- keeps at most the team's per-owner limit.
SELECT m.id, m.scope, m.text, e.embedding::real[] AS embedding
FROM memories m JOIN memory_embeddings e ON e.memory_id = m.id
WHERE m.team_id = sqlc.arg(team_id) AND m.status = 'active' AND NOT m.always
  AND (m.valid_until IS NULL OR m.valid_until >= sqlc.arg(today)::date)
  AND e.model = sqlc.arg(model)
  AND ((m.scope = 'conversation' AND m.session_id = sqlc.narg(session_id))
    OR (m.scope = 'user'         AND m.user_id    = sqlc.narg(user_id)));

-- name: ListChatSearchMemories :many
-- What a run may search of what is known of those in its chat now, and of
-- whom: no other chat's, and nobody's who left.
SELECT m.id, shown.name, m.text, e.embedding::real[] AS embedding
FROM chats c
JOIN chat_people p ON p.chat_id = c.id AND p.left_at IS NULL
JOIN memories m ON m.person_id = p.id AND m.team_id = c.team_id
JOIN memory_embeddings e ON e.memory_id = m.id
LEFT JOIN channel_senders cs ON cs.channel_id = c.channel_id AND cs.sender_ref = p.sender_ref
LEFT JOIN users u ON u.id = cs.user_id
CROSS JOIN LATERAL (SELECT chat_name(p.name, p.sender_ref, u.name, u.issuer, u.subject)::text AS name) shown
WHERE c.team_id = sqlc.arg(team_id) AND c.channel_id = sqlc.arg(channel_id) AND c.provider_ref = sqlc.arg(chat)::text
  AND m.status = 'active' AND (m.valid_until IS NULL OR m.valid_until >= sqlc.arg(today)::date)
  AND e.model = sqlc.arg(model);

-- name: ListAboutMemories :many
-- What is known of people in the team's chats, newest first: of everyone, or
-- of the one person someone in a chat is (same_person), or of the accounts let
-- in as one user (user_id), for what they may read of themselves. With where it is
-- known, who said or wrote it, and the agent and conversation it was learned in.
SELECT sqlc.embed(m), shown.name AS person, p.is_bot, c.id AS chat_id, c.name AS chat,
       ch.id AS channel_id, ch.name AS channel, ch.provider,
       coalesce(account_name(w.name, w.issuer, w.subject), w.email, '')::text AS said_by,
       r.agent_name AS learned_by, r.session_id AS learned_in
FROM memories m
JOIN chat_people p ON p.id = m.person_id
JOIN chats c ON c.id = p.chat_id
JOIN channels ch ON ch.id = c.channel_id
LEFT JOIN channel_senders cs ON cs.channel_id = c.channel_id AND cs.sender_ref = p.sender_ref
LEFT JOIN users u ON u.id = cs.user_id
LEFT JOIN users w ON w.id = m.created_by
LEFT JOIN runs r ON r.id = m.from_run_id
CROSS JOIN LATERAL (SELECT chat_name(p.name, p.sender_ref, u.name, u.issuer, u.subject)::text AS name) shown
WHERE m.team_id = sqlc.arg(team_id) AND m.scope = 'about'
  AND (sqlc.narg(person_id)::uuid IS NULL OR (c.channel_id, p.sender_ref) IN (
       SELECT s.channel_id, s.sender_ref FROM same_person s WHERE s.person_id = sqlc.narg(person_id)::uuid AND s.team_id = sqlc.arg(team_id)::uuid))
  AND (sqlc.narg(user_id)::uuid IS NULL OR cs.user_id = sqlc.narg(user_id)::uuid)
  AND m.status = ANY(sqlc.arg(statuses)::text[])
  AND (sqlc.narg(q)::text IS NULL OR strpos(lower(m.text), lower(sqlc.narg(q)::text)) > 0)
  AND (NOT sqlc.arg(use_cursor)::bool
       OR (m.created_at, m.id) < (sqlc.arg(after_created_at)::timestamptz, sqlc.arg(after_id)::uuid))
ORDER BY m.created_at DESC, m.id DESC
LIMIT sqlc.arg(page_size);

-- What is known of someone in a chat, deleted by the user their account is let
-- in as, with every version of it (its whole chain, as ActiveInChain walks it)
-- and what agents asked to be kept that became one: 0 rows for a line that is
-- not of them, or no longer in use.
-- name: DeleteOwnAboutMemory :execrows
WITH RECURSIVE up AS (
    SELECT m.id, m.replaces, m.person_id FROM memories m
    JOIN chat_people p ON p.id = m.person_id
    JOIN chats c ON c.id = p.chat_id
    JOIN channel_senders cs ON cs.channel_id = c.channel_id AND cs.sender_ref = p.sender_ref
    WHERE m.team_id = sqlc.arg(team_id) AND m.id = sqlc.arg(id) AND m.scope = 'about' AND m.status = 'active'
      AND cs.user_id = sqlc.arg(user_id)::uuid
    UNION
    SELECT m.id, m.replaces, m.person_id FROM memories m JOIN up u ON m.id = u.replaces
), gone AS (
    SELECT up.id FROM up WHERE up.replaces IS NULL
    UNION
    SELECT m.id FROM memories m JOIN gone g ON m.replaces = g.id
), asked AS (
    DELETE FROM memory_requests r
    WHERE r.person_id IN (SELECT up.person_id FROM up) AND r.status <> 'queued'
      AND (r.memory_id IN (SELECT gone.id FROM gone) OR r.duplicate_of IN (SELECT gone.id FROM gone))
)
DELETE FROM memories WHERE memories.team_id = sqlc.arg(team_id) AND memories.id IN (SELECT gone.id FROM gone);

-- name: HoldChatPerson :one
-- Someone in one of the team's chats, held so they are not deleted while a
-- memory of them is written, and whether they left it.
SELECT (p.left_at IS NOT NULL)::bool AS gone FROM chat_people p JOIN chats c ON c.id = p.chat_id
WHERE p.id = sqlc.arg(id)::uuid AND c.team_id = sqlc.arg(team_id)::uuid
FOR KEY SHARE OF p;

-- name: TouchMemories :exec
-- When memories were last put in a prompt, at most once a day each.
UPDATE memories SET used_at = now()
WHERE id = ANY(sqlc.arg(ids)::uuid[])
  AND (used_at IS NULL OR used_at < now() - interval '1 day');

-- name: GetMemorySession :one
-- A session's kind and person, for whether it holds conversation memory and
-- whose direct chat it is; and whether a schedule or a watcher runs in it,
-- where nobody is there to ask for their own memory: its own conversation,
-- or, for run_id, a run one started in the chat it answers in.
SELECT id, kind, user_id,
       (schedule_id IS NOT NULL OR watcher_id IS NOT NULL
        OR (sqlc.narg('run_id')::uuid IS NOT NULL AND run_fired(sqlc.narg('run_id')::uuid)))::bool AS automated
FROM sessions WHERE team_id = sqlc.arg('team_id') AND id = sqlc.arg('id');

-- name: LockMemoryOwner :exec
-- One owner's memories changed one write at a time, so two writes that each
-- fit its limits alone cannot both land past them.
SELECT pg_advisory_xact_lock(hashtext('memories'), hashtext(
    sqlc.arg(team_id)::uuid::text || ':' || sqlc.arg(scope)::text || ':' ||
    COALESCE(sqlc.narg(agent_id)::uuid::text, sqlc.narg(session_id)::uuid::text, sqlc.narg(user_id)::uuid::text,
    sqlc.narg(person_id)::uuid::text, '')));

-- name: GetMemoryEmbeddingFingerprint :one
-- What a person's or a conversation's memory was last embedded from, so the
-- projector embeds it again only when the text, the model or its width
-- changed.
SELECT model, content_sha256, cardinality(embedding)::int AS dimensions
FROM memory_embeddings WHERE memory_id = $1;

-- name: UpsertMemoryEmbedding :exec
INSERT INTO memory_embeddings (memory_id, model, content_sha256, embedding)
VALUES (sqlc.arg(memory_id), sqlc.arg(model), sqlc.arg(content_sha256), sqlc.arg(embedding)::real[])
ON CONFLICT (memory_id) DO UPDATE SET
    model = EXCLUDED.model, content_sha256 = EXCLUDED.content_sha256, embedding = EXCLUDED.embedding;

-- name: DeleteMemoryEmbedding :exec
-- Only the team's own: memory_embeddings has no team, so it is read through
-- memories. A memory deleted took its row with it, by cascade.
DELETE FROM memory_embeddings e USING memories m
WHERE e.memory_id = m.id AND m.team_id = sqlc.arg(team_id) AND m.id = sqlc.arg(memory_id);
