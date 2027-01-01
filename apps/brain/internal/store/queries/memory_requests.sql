-- The run a memory request came from, which a memory it makes names.
-- name: GetMemoryRequestRun :one
SELECT run_id FROM memory_requests WHERE id = $1 AND team_id = $2;

-- A run's ask to remember something, queued for the memory job.
-- person_user_id is who the one it is about is let in as now.
-- name: InsertMemoryRequest :one
INSERT INTO memory_requests (
    team_id, run_id, session_id, agent_id, user_id, person_id, scope, text, always, correction, outsider, person_user_id
) VALUES (
    sqlc.arg(team_id), sqlc.arg(run_id), sqlc.arg(session_id), sqlc.narg(agent_id), sqlc.narg(user_id),
    sqlc.narg(person_id), sqlc.arg(scope), sqlc.arg(text), sqlc.arg(always), sqlc.arg(correction), sqlc.arg(outsider),
    (SELECT cs.user_id FROM chat_people p JOIN chats c ON c.id = p.chat_id
     JOIN channel_senders cs ON cs.channel_id = c.channel_id AND cs.sender_ref = p.sender_ref
     WHERE p.id = sqlc.narg(person_id)::uuid)
) RETURNING id;

-- How many times a run has asked, against its cap.
-- name: CountRunMemoryRequests :one
SELECT count(*)::int FROM memory_requests WHERE run_id = sqlc.arg(run_id)::uuid;

-- name: GetMemoryRequest :one
SELECT * FROM memory_requests WHERE id = $1;

-- A request not sorted yet, held while it is finished, so two workers finish
-- it once: the second finds it held, or sorted. One a run asked for is queued,
-- and one found by reading is unsorted.
-- name: ClaimMemoryRequest :one
SELECT * FROM memory_requests WHERE id = $1 AND status IN ('queued', 'unsorted') FOR UPDATE SKIP LOCKED;

-- name: FinishMemoryRequest :exec
UPDATE memory_requests
SET status = sqlc.arg(status), memory_id = sqlc.narg(memory_id), proposal_id = sqlc.narg(proposal_id),
    duplicate_of = sqlc.narg(duplicate_of), reason = sqlc.narg(reason), finished_at = now()
WHERE id = sqlc.arg(id) AND status = 'queued';

-- Requests still queued a while after they were asked: a kick that was
-- lost, or a try that ended without finishing. Oldest first, a page after
-- the cursor, so a page of requests the model keeps failing on does not
-- hide the ones behind it.
-- name: ListUnstartedMemoryRequests :many
SELECT id, team_id, created_at FROM memory_requests
WHERE status IN ('queued', 'unsorted') AND created_at < now() - make_interval(secs => sqlc.arg(after_seconds)::int)
  AND (created_at, id) > (sqlc.arg(after_created)::timestamptz, sqlc.arg(after_id)::uuid)
ORDER BY created_at, id
LIMIT sqlc.arg(page_size);

-- Requests refused or found a duplicate a while ago: nothing points at them,
-- and their text is what someone said. A found fact's repeat stays while what
-- it repeats is held, waits or is proposed, as it is counted. Any row held is skipped: the purge
-- never waits on a person forgetting their requests at the same moment, so
-- the two cannot deadlock. A row skipped goes next hour.
-- name: DeleteSettledMemoryRequests :execrows
DELETE FROM memory_requests
WHERE id IN (
    SELECT id FROM memory_requests
    WHERE status IN ('refused', 'duplicate') AND finished_at < now() - make_interval(days => sqlc.arg(after_days)::int)
      AND NOT EXISTS (SELECT 1 FROM memory_requests f
                      WHERE f.id = memory_requests.same_as AND f.status IN ('held', 'waiting', 'proposed'))
    FOR UPDATE SKIP LOCKED
);

-- What sorting a request reads: the team's settings for memory, its model
-- and its zone. A team that never saved its settings has memory's defaults,
-- which the caller passes.
-- name: GetMemorySortSettings :one
SELECT coalesce(ts.memory, true)::bool AS memory, coalesce(ts.memory_user, true)::bool AS memory_user,
       coalesce(ts.memory_max_chars, sqlc.arg(default_max_chars)::int)::int AS max_chars,
       coalesce(ts.memory_max_per_owner, sqlc.arg(default_max_per_owner)::int)::int AS max_per_owner,
       coalesce(ts.timezone, 'UTC')::text AS timezone,
       ts.model_name, ts.model_max_tokens, ts.model_temperature,
       ts.judge_model_name, ts.judge_model_max_tokens, ts.judge_model_temperature
FROM teams t LEFT JOIN team_settings ts ON ts.team_id = t.id
WHERE t.id = sqlc.arg(team_id);

-- An owner's memories that hold today, which a request is compared with:
-- one that has ended is neither shown to the model nor counted, as the
-- owner's limit does not count it. Newest first, so a list cut short keeps
-- what was said last.
-- name: ListOwnerActiveMemories :many
SELECT id, text, always, coalesce(to_char(valid_until, 'YYYY-MM-DD'), '')::text AS valid_until FROM memories
WHERE team_id = sqlc.arg(team_id) AND scope = sqlc.arg(scope) AND status = 'active'
  AND agent_id IS NOT DISTINCT FROM sqlc.narg(agent_id)
  AND session_id IS NOT DISTINCT FROM sqlc.narg(session_id)
  AND user_id IS NOT DISTINCT FROM sqlc.narg(user_id)
  AND person_id IS NOT DISTINCT FROM sqlc.narg(person_id)
  AND (valid_until IS NULL OR valid_until >= sqlc.arg(today)::date)
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_size);

-- New memories proposed for an owner and waiting for approval, which a
-- request may say the same as. One whose last day has passed is left out,
-- as an ended memory is above: approved, it would not be kept. Newest
-- first.
-- name: ListOwnerWaitingMemories :many
SELECT id, (after -> 'memory' ->> 'text')::text AS text,
       coalesce((after -> 'memory' ->> 'always')::bool, false)::bool AS always,
       coalesce(after -> 'memory' ->> 'valid_until', '')::text AS valid_until
FROM improvement_proposals
WHERE team_id = sqlc.arg(team_id) AND status = 'waiting' AND kind = 'memory_new'
  AND after -> 'memory' ->> 'scope' = sqlc.arg(scope)::text
  AND (after -> 'memory' ->> 'agent_id') IS NOT DISTINCT FROM sqlc.narg(agent_id)::uuid::text
  AND (after -> 'memory' ->> 'session_id') IS NOT DISTINCT FROM sqlc.narg(session_id)::uuid::text
  AND coalesce(nullif(after -> 'memory' ->> 'valid_until', '')::date >= sqlc.arg(today)::date, true)
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_size);

-- Whom a request is about, as the model sorting it is told: their name, and
-- the account they are here, to tell who speaks of themselves.
-- name: GetAboutPerson :one
SELECT shown.name, p.is_bot, cs.user_id
FROM chat_people p
JOIN chats c ON c.id = p.chat_id
LEFT JOIN channel_senders cs ON cs.channel_id = c.channel_id AND cs.sender_ref = p.sender_ref
LEFT JOIN users u ON u.id = cs.user_id
CROSS JOIN LATERAL (SELECT chat_name(p.name, p.sender_ref, u.name, u.issuer, u.subject)::text AS name) shown
WHERE p.id = sqlc.arg(id)::uuid AND c.team_id = sqlc.arg(team_id)::uuid;

-- What the run was asked, for making a request clear on its own, and by whom:
-- '' for an account with no name, never its email or its address.
-- name: GetMemoryRequestInput :one
SELECT r.input, coalesce(account_name(u.name, u.issuer, u.subject), '')::text AS speaker
FROM runs r LEFT JOIN users u ON u.id = r.user_id
WHERE r.id = $1;
