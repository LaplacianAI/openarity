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
-- asked again is never refused by its own question. One that somebody else
-- answered than the person asked is not counted: what they wrote may have
-- been no answer, and the run told to ask again.
-- name: CountRunQuestions :one
SELECT count(*) FROM questions q JOIN runs r ON r.id = q.run_id
WHERE q.run_id = sqlc.arg('run_id')::uuid AND q.call_id <> sqlc.arg('call_id')::text
  AND (q.answered_by IS NULL OR q.answered_by IS NOT DISTINCT FROM r.user_id);

-- What a run's tree still asks, oldest first, with who asked: what its
-- root's waiting message lists.
-- name: ListTreePendingQuestions :many
SELECT q.*, r.agent_name, (r.parent_run_id IS NOT NULL)::bool AS delegated
FROM questions q
JOIN runs r ON r.id = q.run_id
WHERE q.root_run_id = $1 AND q.status = 'pending'
ORDER BY q.created_at, q.id;

-- The oldest question still waiting in a conversation that a message of
-- user's there answers: one asked of them, or of somebody whose work they may
-- reach (run_open_to). A question from a schedule or a watcher is its owner's
-- alone, and so is any for a message that is no teammate's answer (theirs_only):
-- a tap. A "stop" is looked up for no question here: it ends them
-- (StopTreeQuestions). Read
-- without a lock: it is answered under its root's session, as the sweep
-- expires it, so the two never deadlock. root_run_id is the run at work that
-- the message is for: its agent's (ActiveAgentRun), or the builder's
-- (ActiveSessionRun). With none, it is whatever agent_id has waiting here:
-- work for people who may use less, which the writer may reach as well, as
-- the agent has no other for them. Another agent's question in the
-- conversation is not this message's to answer. A question waits only while
-- its root does, so an agent with no run at work has none.
-- name: PendingSessionQuestion :one
SELECT q.* FROM questions q
JOIN runs r ON r.id = q.run_id
JOIN runs root ON root.id = q.root_run_id
WHERE q.session_id = sqlc.arg('session_id')::uuid
  AND CASE WHEN sqlc.narg('root_run_id')::uuid IS NULL THEN root.agent_id = sqlc.narg('agent_id')::uuid
           ELSE root.id = sqlc.narg('root_run_id')::uuid END
  AND q.status = 'pending' AND q.expires_at > now()
  AND (r.user_id = sqlc.arg('user_id')::uuid
       OR (NOT sqlc.arg('theirs_only')::bool AND NOT run_fired(root.id)
           AND may_use(run_open_to(root.id), root.team_id, sqlc.arg('user_id')::uuid)))
ORDER BY q.created_at, q.id
LIMIT 1;

-- A "stop" ends all that a run's tree asks, answering nothing: it is anyone's
-- word, the person asked included. What a schedule or a watcher asks is its
-- owner's, and ends by theirs alone.
-- name: StopTreeQuestions :many
UPDATE questions q SET status = 'cancelled', ended_at = now()
FROM runs r
WHERE q.root_run_id = sqlc.arg('root_run_id')::uuid AND r.id = q.run_id AND q.status = 'pending'
  AND (NOT run_fired(q.root_run_id) OR r.user_id = sqlc.arg('user_id')::uuid)
RETURNING q.id;

-- Who can answer what a run's tree asks, and how, for its waiting message to
-- say: whether several people are in the conversation, whether a schedule or a
-- watcher asks, whose owner (asked_of) alone answers, else the level it is open
-- to, and the word its bot is called by, if it has one: the bot that its answer
-- goes through, a channel's first where the run names none (ClaimReplies).
-- name: WhoAnswers :one
SELECT (s.kind IN ('group', 'thread'))::bool AS shared, run_fired(r.id)::bool AS fired, run_open_to(r.id)::text AS open_to,
       named_in(s.id, r.user_id)::text AS asked_of, coalesce(b.trigger_word, '')::text AS trigger_word
FROM runs r JOIN sessions s ON s.id = r.session_id
LEFT JOIN bots b ON b.id = coalesce(r.bot_id, s.channel_id)
WHERE r.id = sqlc.arg('root_run_id')::uuid;

-- The question a run's own agent waits on in the same conversation that the
-- run's person may not answer, the newest: their message began this run, and
-- may have been meant as the answer. No row: none, or nobody wrote.
-- name: QuestionNotTheirs :one
SELECT q.question, run_open_to(root.id)::text AS open_to, named_in(q.session_id, r.user_id)::text AS asked_of,
       named_in(q.session_id, me.user_id)::text AS writer
FROM runs me
JOIN runs root ON root.session_id = me.session_id AND root.agent_id = me.agent_id AND root.id <> me.id
JOIN questions q ON q.root_run_id = root.id AND q.status = 'pending' AND q.expires_at > now()
JOIN runs r ON r.id = q.run_id
WHERE me.id = sqlc.arg('run_id')::uuid AND me.message_id IS NOT NULL
  AND NOT run_fired(root.id) AND NOT may_use(run_open_to(root.id), me.team_id, me.user_id)
ORDER BY q.created_at DESC, q.id DESC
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
-- unanswered since it asked; and of one that somebody else answered than the
-- person asked, both their names.
-- name: ListUntoldQuestions :many
SELECT sqlc.embed(q), (q.answered_by IS NOT NULL AND q.answered_by IS DISTINCT FROM r.user_id)::bool AS by_other,
       named_in(q.session_id, q.answered_by)::text AS answerer, named_in(q.session_id, r.user_id)::text AS asked_of
FROM questions q JOIN runs r ON r.id = q.run_id
WHERE q.run_id = $1 AND q.status <> 'pending' AND q.told_at IS NULL
ORDER BY q.created_at, q.id;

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
