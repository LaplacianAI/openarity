-- A run's question to its person, asked by one of its calls: kept only while
-- the run runs, as a run cancelled or parked meanwhile asks nothing. The same
-- call asked again is the question already kept, unchanged, and not inserted.
-- name: InsertQuestion :one
INSERT INTO questions (team_id, run_id, root_run_id, session_id, call_id, question, expires_at)
SELECT r.team_id, r.id, r.root_run_id, root.session_id, sqlc.arg('call_id')::text, sqlc.arg('question')::text,
       now() + make_interval(secs => sqlc.arg('ttl_seconds')::float8)
FROM runs r
JOIN runs root ON root.id = r.root_run_id
WHERE r.id = sqlc.arg('run_id')::uuid AND r.status = 'running' AND root.session_id IS NOT NULL
ON CONFLICT (run_id, call_id) DO UPDATE SET call_id = EXCLUDED.call_id
RETURNING *, (xmax = 0)::bool AS inserted;

-- How often a run has asked besides this call, for ask's limit: read under
-- the run's session, so two calls at once never both pass it, and a call
-- asked again is never refused by its own question.
-- name: CountRunQuestions :one
SELECT count(*) FROM questions WHERE run_id = sqlc.arg('run_id')::uuid AND call_id <> sqlc.arg('call_id')::text;

-- What a run's tree still asks, oldest first, with who asked: what its
-- root's waiting message lists.
-- name: ListTreePendingQuestions :many
SELECT q.*, r.agent_name, (r.parent_run_id IS NOT NULL)::bool AS delegated
FROM questions q
JOIN runs r ON r.id = q.run_id
WHERE q.root_run_id = $1 AND q.status = 'pending'
ORDER BY q.created_at, q.id;

-- The oldest question still waiting in a conversation for user, which their
-- next message there answers: a run asks the person it runs for, so in a
-- group nobody else's message answers it. A run whose person was deleted
-- asks nobody, and its question only expires. Read without a lock: it is
-- answered under its root's session, as the sweep expires it, so the two
-- never deadlock. root_run_id is the run at work that the message is for:
-- its agent's (ActiveAgentRun), or the builder's (ActiveSessionRun). Another agent's question in the conversation is not this
-- message's to answer. A question waits only while its root does, so an
-- agent with no run at work has none.
-- name: PendingSessionQuestion :one
SELECT q.* FROM questions q
JOIN runs r ON r.id = q.run_id
WHERE q.session_id = sqlc.arg('session_id')::uuid AND r.user_id = sqlc.arg('user_id')::uuid
  AND q.root_run_id = sqlc.arg('root_run_id')::uuid
  AND q.status = 'pending' AND q.expires_at > now()
ORDER BY q.created_at, q.id
LIMIT 1;

-- The oldest question still waiting from a schedule or a watcher of user's
-- that posts where they write: the same channel and chat as the message. Its
-- conversation is the automation's own (one made before a fire ran in its
-- chat's), or the chat's own with another agent at work, so the agent's own
-- root misses it; its owner's next message in the chat answers it, nobody
-- else's. The owner is the run's person, as in a conversation: one posting
-- to a group has no person of its own.
-- name: PendingAutomationQuestion :one
SELECT q.* FROM questions q
JOIN sessions s ON s.id = q.session_id
JOIN runs r ON r.id = q.run_id
WHERE s.channel_id = sqlc.arg('channel_id')::uuid AND s.provider_ref = sqlc.arg('provider_ref')::text
  AND (s.schedule_id IS NOT NULL OR s.watcher_id IS NOT NULL OR run_fired(q.root_run_id))
  AND r.user_id = sqlc.arg('user_id')::uuid
  AND q.status = 'pending' AND q.expires_at > now()
ORDER BY q.created_at, q.id
LIMIT 1;

-- A person's answer to a question still waiting and in time, written under
-- its root's session. No row: it was answered, expired or cancelled
-- meanwhile, or its time is past.
-- name: AnswerQuestion :one
UPDATE questions SET status = 'answered', answer = sqlc.arg('answer')::text,
    answered_by = sqlc.narg('answered_by'), message_id = sqlc.narg('message_id'), ended_at = now()
WHERE id = sqlc.arg('id')::uuid AND status = 'pending' AND expires_at > now()
RETURNING *;

-- One sweep's worth of questions past their time, read without a lock: each
-- is then expired under its root's session, as an answer is written.
-- name: ListDueQuestions :many
SELECT id, root_run_id FROM questions
WHERE status = 'pending' AND expires_at <= now()
ORDER BY expires_at
LIMIT sqlc.arg('batch');

-- name: ExpireQuestion :execrows
UPDATE questions SET status = 'expired', ended_at = now()
WHERE id = $1 AND status = 'pending' AND expires_at <= now();

-- Every question a tree that ended still asks, ended with it: each then
-- says so on the run that asked.
-- name: CancelTreeQuestions :many
UPDATE questions SET status = 'cancelled', ended_at = now()
WHERE root_run_id = $1 AND status = 'pending'
RETURNING id;

-- What a resumed run is told: its questions that were answered or went
-- unanswered since it asked.
-- name: ListUntoldQuestions :many
SELECT * FROM questions
WHERE run_id = $1 AND status <> 'pending' AND told_at IS NULL
ORDER BY created_at, id;

-- name: MarkQuestionsTold :exec
UPDATE questions SET told_at = now()
WHERE id = ANY(sqlc.arg('ids')::uuid[]) AND status <> 'pending' AND told_at IS NULL;

-- How a question ended, on the run that asked: its answer is the person's
-- own words, which the conversation already holds, so the event says only
-- that it was answered and by whom. Written by whoever ended it, with no
-- worker to check, as a decision is.
-- name: AppendAnsweredEvent :exec
INSERT INTO run_events (run_id, seq, kind, payload)
SELECT q.run_id,
       coalesce((SELECT max(e.seq) FROM run_events e WHERE e.run_id = q.run_id), 0) + 1,
       'answered',
       jsonb_build_object('question_id', q.id, 'tool_call_id', q.call_id, 'status', q.status)
         || CASE WHEN q.answered_by IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('by', q.answered_by) END
FROM questions q
WHERE q.id = $1;
