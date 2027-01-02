-- The agent's team is checked by the SELECT: an agent of another team inserts
-- nothing, and the caller gets pgx.ErrNoRows.
-- name: CreateRun :one
INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, user_id, input, token_budget, transcript)
SELECT sqlc.arg('id')::uuid, a.team_id, sqlc.arg('session_id')::uuid, sqlc.arg('id')::uuid,
       a.id, a.name, sqlc.narg('user_id')::uuid, sqlc.arg('input')::text, a.token_budget,
       agent_transcript(sqlc.arg('session_id')::uuid, a.id, false, false, sqlc.narg('user_id')::uuid)
FROM agents a
WHERE a.id = sqlc.arg('agent_id') AND a.team_id = sqlc.arg('team_id')
RETURNING *;

-- The team's hub at the root: its chosen agent, or the built-in orchestrator
-- when none is set. The agent is read in this statement, so a hub deleted a
-- moment before is already the orchestrator. No team, no row.
-- name: CreateHubRun :one
INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, user_id, input, token_budget, hub, transcript)
SELECT sqlc.arg('id')::uuid, t.id, sqlc.arg('session_id')::uuid, sqlc.arg('id')::uuid,
       a.id, coalesce(a.name, 'orchestrator'), sqlc.narg('user_id')::uuid, sqlc.arg('input')::text,
       a.token_budget, true, agent_transcript(sqlc.arg('session_id')::uuid, a.id, true, false, sqlc.narg('user_id')::uuid)
FROM teams t
LEFT JOIN team_settings s ON s.team_id = t.id
LEFT JOIN agents a ON a.id = s.hub_agent_id AND a.team_id = t.id
WHERE t.id = sqlc.arg('team_id')::uuid
RETURNING *;

-- The session rule from ListSessionsByTeam, applied to the run's session.
-- name: GetRunVisible :one
SELECT * FROM runs r
WHERE r.id = sqlc.arg('id') AND r.team_id = sqlc.arg('team_id')
  AND EXISTS (
    SELECT 1 FROM sessions s
    WHERE s.id = r.session_id
      AND (s.kind <> 'direct'
       OR sqlc.arg('moderator')::bool
       OR s.user_id = sqlc.arg('viewer')::uuid));

-- name: GetRun :one
SELECT * FROM runs WHERE id = $1;

-- Queued: take it. Running and already ours, after a takeover: carry on.
-- Anything else (cancelled while queued, finished, someone else's): no row.
-- remaining_seconds is the wall-clock budget left, on the database's clock.
-- name: ClaimRun :one
UPDATE runs SET
    status       = 'running',
    worker       = sqlc.arg('worker')::text,
    heartbeat_at = now(),
    started_at   = coalesce(started_at, now())
WHERE runs.id = sqlc.arg('id')
  AND (status = 'queued' OR (status = 'running' AND worker = sqlc.arg('worker')::text))
RETURNING *,
    extract(epoch FROM started_at
        + make_interval(secs => sqlc.arg('wall_clock_seconds')::float8 + waited_seconds) - now())::float8
        AS remaining_seconds,
    -- As QueuePlace has it; a test holds the two together.
    EXISTS (SELECT 1 FROM sessions s JOIN channels ch ON ch.id = s.channel_id
            WHERE s.id = runs.session_id AND ch.provider = 'device' AND NOT run_fired(runs.id)) AS live;

-- Whether a run goes on, between two of its heartbeats: someone may have asked
-- for it to stop, and a delegate ends with its parent (ReapChildren).
-- name: RunStopAsked :one
SELECT (cancel_requested_at IS NOT NULL)::bool AS asked, (status <> 'running')::bool AS ended
FROM runs WHERE id = sqlc.arg('id')::uuid;

-- No row means this worker no longer holds the run.
-- name: HeartbeatRun :one
UPDATE runs SET heartbeat_at = now()
WHERE id = sqlc.arg('id') AND worker = sqlc.arg('worker')::text AND status = 'running'
RETURNING cancel_requested_at;

-- A run its worker leaves as it stops, held as one it was silent on for
-- stale_seconds already: what finds a dead worker's run (TakeOverStaleRuns,
-- ListOrphanedChildren) finds it at once, rather than after the silence that
-- would tell it from a live one's.
-- name: LetGoOfRun :execrows
UPDATE runs SET heartbeat_at = now() - make_interval(secs => sqlc.arg('stale_seconds')::float8)
WHERE id = sqlc.arg('id')::uuid AND worker = sqlc.arg('worker')::text AND status = 'running';

-- Counted as it is spent, so a resumed run carries on from the same total.
-- spent is what the run's budget counts (run_spent: a cached token as a
-- tenth). A provider counting more cached than it read, or less than none,
-- is held between none and what it read.
-- name: AddRunUsage :one
UPDATE runs SET
    input_tokens        = input_tokens  + sqlc.arg('input_tokens')::bigint,
    output_tokens       = output_tokens + sqlc.arg('output_tokens')::bigint,
    cached_input_tokens = cached_input_tokens + greatest(0,
        least(sqlc.arg('cached_input_tokens')::bigint, sqlc.arg('input_tokens')::bigint))
WHERE id = sqlc.arg('id') AND worker = sqlc.arg('worker')::text AND status = 'running'
RETURNING run_spent(input_tokens, cached_input_tokens, output_tokens)::bigint AS spent;

-- name: FinishRun :execrows
UPDATE runs SET
    status      = sqlc.arg('status')::text,
    output      = sqlc.narg('output'),
    error       = sqlc.narg('error'),
    finished_at = now()
WHERE id = sqlc.arg('id') AND worker = sqlc.arg('worker')::text AND status = 'running';

-- Queued: cancelled now, since no worker holds it. Running: flagged for the
-- worker's next heartbeat. Finished: no row, which the handler answers 409.
-- A queued run can still have children running, left by a worker that
-- stopped mid-delegation; it will never run again to end them, so they are
-- cancelled with it, at any depth. A waiting run holds no worker either, and
-- is cancelled at once as a queued one is, with its children running or
-- waiting beneath it. A running run's children are its own to end.
-- name: RequestRunCancel :one
WITH RECURSIVE below AS (
    SELECT r.id FROM runs r
    WHERE r.parent_run_id = sqlc.arg('id')::uuid
      AND EXISTS (SELECT 1 FROM runs q WHERE q.id = sqlc.arg('id')::uuid AND q.status IN ('queued', 'waiting'))
    UNION ALL
    SELECT r.id FROM runs r JOIN below b ON r.parent_run_id = b.id
), ended AS (
    UPDATE runs SET status = 'cancelled', finished_at = now(),
                    cancel_requested_at = coalesce(cancel_requested_at, now())
    WHERE runs.id IN (SELECT below.id FROM below) AND runs.status IN ('running', 'waiting')
    RETURNING runs.id
)
UPDATE runs SET
    cancel_requested_at = coalesce(cancel_requested_at, now()),
    status      = CASE WHEN status IN ('queued', 'waiting') THEN 'cancelled' ELSE status END,
    finished_at = CASE WHEN status IN ('queued', 'waiting') THEN now() ELSE finished_at END
WHERE runs.id = sqlc.arg('id')::uuid AND runs.status IN ('queued', 'running', 'waiting')
RETURNING *, (SELECT coalesce(array_agg(ended.id), '{}') FROM ended)::uuid[] AS ended_children;

-- name: ListUnstartedRuns :many
SELECT id, attempt FROM runs
WHERE status = 'queued'
  AND created_at < now() - make_interval(secs => sqlc.arg('older_than_seconds')::float8)
ORDER BY created_at
LIMIT 100;

-- One winner per stale run: the row is locked while it is handed back, and
-- the old worker's next heartbeat finds it no longer running and stops.
-- A child is never taken over: only its parent decides what becomes of it.
-- name: TakeOverStaleRuns :many
UPDATE runs SET status = 'queued', worker = NULL, heartbeat_at = NULL
WHERE id IN (
    SELECT id FROM runs
    WHERE status = 'running' AND parent_run_id IS NULL
      AND heartbeat_at < now() - make_interval(secs => sqlc.arg('stale_seconds')::float8)
    ORDER BY heartbeat_at
    LIMIT 20
    FOR UPDATE SKIP LOCKED)
RETURNING id, attempt;

-- Top-level runs only: a delegate's run shows in its parent's trace.
-- name: ListRunsBySession :many
SELECT * FROM runs
WHERE session_id = sqlc.arg('session_id')
  AND id = root_run_id
  AND (NOT sqlc.arg('use_cursor')::bool
   OR (created_at, id) < (sqlc.arg('after_created_at')::timestamptz, sqlc.arg('after_id')::uuid))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg('page_size');

-- A team's run history: root runs only, in sessions the caller can see by the
-- rule GetRunVisible uses. A delegate's run shows in its parent's trace.
-- An empty statuses array is no filter. COALESCE because a nil Go slice
-- arrives as NULL, and cardinality(NULL) is NULL, which would match nothing.
-- name: ListRunsByTeam :many
SELECT * FROM runs r
WHERE r.team_id = sqlc.arg('team_id')
  AND r.id = r.root_run_id
  AND EXISTS (
    SELECT 1 FROM sessions s
    WHERE s.id = r.session_id
      AND (s.kind <> 'direct'
       OR sqlc.arg('moderator')::bool
       OR s.user_id = sqlc.arg('viewer')::uuid))
  AND (COALESCE(cardinality(sqlc.arg('statuses')::text[]), 0) = 0
   OR r.status = ANY(sqlc.arg('statuses')::text[]))
  AND (sqlc.narg('since')::timestamptz IS NULL OR r.created_at >= sqlc.narg('since')::timestamptz)
  AND (NOT sqlc.arg('filter_hub')::bool OR r.hub = sqlc.arg('hub')::bool)
  AND (NOT sqlc.arg('filter_builder')::bool OR r.builder = sqlc.arg('builder')::bool)
  AND (NOT sqlc.arg('use_cursor')::bool
   OR (r.created_at, r.id) < (sqlc.arg('after_created_at')::timestamptz, sqlc.arg('after_id')::uuid))
ORDER BY r.created_at DESC, r.id DESC
LIMIT sqlc.arg('page_size');

-- Whom each of these runs handed work to directly: the agents of its
-- children, each once, in the order it first did. A grandchild belongs to
-- the delegate that started it, not to these. Rides runs_root_idx: every
-- child shares its root's root_run_id, and depth 1 keeps only the direct
-- ones of a root.
-- name: ListRunDelegates :many
SELECT root_run_id, agent_name
FROM runs
WHERE root_run_id = ANY(sqlc.arg('run_ids')::uuid[])
  AND depth = 1
GROUP BY root_run_id, agent_name
ORDER BY root_run_id, min(created_at), agent_name;

-- A child is born running and held by its parent's worker: never queued, so
-- the sweep never starts it as a run of its own. Session, root and user come
-- from the parent; the agent is selected within the team, so another team's
-- agent writes nothing. A background child's report reaches its parent as a
-- note rather than as its call's result.
-- name: StartChildRun :one
INSERT INTO runs (id, team_id, session_id, parent_run_id, root_run_id, parent_tool_call, depth,
                  agent_id, agent_name, user_id, status, input, token_budget,
                  worker, heartbeat_at, started_at, background)
SELECT sqlc.arg('id')::uuid, p.team_id, p.session_id, p.id, p.root_run_id,
       sqlc.arg('parent_tool_call')::text, p.depth + 1,
       a.id, a.name, p.user_id, 'running', sqlc.arg('input')::text, sqlc.arg('token_budget')::bigint,
       sqlc.arg('worker')::text, now(), now(), sqlc.arg('background')::bool
FROM runs p
JOIN agents a ON a.id = sqlc.arg('agent_id')::uuid AND a.team_id = p.team_id
WHERE p.id = sqlc.arg('parent_id')::uuid AND p.team_id = sqlc.arg('team_id')::uuid
RETURNING *;

-- What a tree has spent, for the delegate tool's budget check. Elapsed is on
-- the database's clock, from when the root first started, less the time the
-- tree spent waiting for a person: that time is not the task's. background
-- is how many of the root's background delegates are unfinished, held under
-- the same lock as runs by StartBackgroundChild.
-- name: TreeUsage :one
SELECT count(*)::bigint AS runs,
       count(*) FILTER (WHERE r.background AND r.finished_at IS NULL)::bigint AS background,
       coalesce((SELECT extract(epoch FROM now() - root.started_at) - root.waited_seconds
                 FROM runs root WHERE root.id = sqlc.arg('root_id')::uuid), 0)::float8 AS elapsed_seconds
FROM runs r
WHERE r.root_run_id = sqlc.arg('root_id')::uuid;

-- After a crash the resumed parent carries on the children its worker left
-- (AdoptOrphan); whatever is still running beneath it then fails, at any
-- depth, and its model asks again. A child waiting for a person stopped
-- cleanly and is taken up again by the resume, so it is left; a parent that
-- ends takes its waiting children with it (include_waiting). A resume leaves
-- a background child and all beneath it too (keep_background): it runs on in
-- a goroutine of its own, and carryOn took up one whose worker stopped.
-- name: ReapChildren :many
WITH RECURSIVE below AS (
    SELECT id FROM runs WHERE parent_run_id = sqlc.arg('parent_id')::uuid
                          AND NOT (background AND sqlc.arg('keep_background')::bool)
    UNION ALL
    SELECT r.id FROM runs r JOIN below b ON r.parent_run_id = b.id
)
UPDATE runs SET status = 'failed', error = sqlc.arg('reason')::text, finished_at = now(),
                waiting_since = NULL
WHERE id IN (SELECT id FROM below)
  AND (status = 'running' OR (sqlc.arg('include_waiting')::bool AND status = 'waiting'))
RETURNING id;

-- A message starts the run that answers its conversation. The message has to
-- be in the run's session: a message from another conversation inserts nothing
-- and the caller gets pgx.ErrNoRows. A run started for steers that arrived too
-- late for the run they were meant for has no message, and passes null.
-- runs_one_writer never refuses it: a message's run starts only when the
-- answerer's run at work (ActiveAgentRun, or ActiveSessionRun for the
-- builder), asked under the session's lock, is none, and a follow-up is made
-- in the transaction that finishes the run before it.
--
-- Who answers, in this order: the builder, in a builder conversation; the
-- agent the conversation was started with; the agent of the bot the message
-- came in on (bot_id, a bot of this conversation's channel, or no run at
-- all); a custom channel's default agent. With none, no run: the hub answers
-- no channel. The gateway's answerer reads the same order to find that
-- agent's run at work.
-- name: CreateChannelRun :one
WITH pick AS (
    SELECT t.id AS team_id, ss.builder, ch.provider, b.id AS bot_id,
           -- The agent that answers: the conversation's, else its bot's, else
           -- a custom channel's default. Every channel names one; the hub
           -- answers none (20261231093650).
           coalesce(ss.agent_id, b.agent_id,
                    CASE WHEN ch.provider = 'custom' THEN ch.default_agent_id END) AS named
    FROM teams t
    JOIN sessions ss ON ss.id = sqlc.arg('session_id')::uuid
    JOIN channels ch ON ch.id = ss.channel_id
    LEFT JOIN bots b ON b.id = sqlc.narg('bot_id')::uuid AND b.channel_id = ch.id
    WHERE t.id = sqlc.arg('team_id')::uuid
      -- A bot named is one of this conversation's channel, or there is no run.
      AND (sqlc.narg('bot_id')::uuid IS NULL OR b.id IS NOT NULL)
      AND (sqlc.narg('message_id')::uuid IS NULL OR EXISTS (
            SELECT 1 FROM messages m
            WHERE m.id = sqlc.narg('message_id')::uuid AND m.session_id = sqlc.arg('session_id')::uuid))
)
INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, user_id, input,
                  token_budget, hub, builder, message_id, reply_to_channel, transcript, bot_id, device_id)
SELECT sqlc.arg('id')::uuid, p.team_id, sqlc.arg('session_id')::uuid, sqlc.arg('id')::uuid,
       CASE WHEN p.builder THEN NULL ELSE a.id END,
       CASE WHEN p.builder THEN 'builder' ELSE a.name END,
       sqlc.narg('user_id')::uuid, sqlc.arg('input')::text,
       CASE WHEN p.builder THEN NULL ELSE a.token_budget END,
       -- Never the hub's: the hub answers no channel (20261231093650).
       false, p.builder,
       sqlc.narg('message_id')::uuid,
       -- A chat read on its stream has its answer there: nothing to post it to.
       NOT read_live(p.provider),
       agent_transcript(sqlc.arg('session_id')::uuid,
                        CASE WHEN p.builder THEN NULL ELSE a.id END, false, p.builder, sqlc.narg('user_id')::uuid),
       p.bot_id, sqlc.narg('device_id')::uuid
FROM pick p
LEFT JOIN agents a ON a.id = p.named AND a.team_id = p.team_id
-- No agent named (a dashboard conversation started before its pick was
-- required, whose team had no hub agent to give it): no run.
WHERE p.builder OR a.id IS NOT NULL
RETURNING *;

-- The top-level run working in this conversation now, of any kind and any
-- agent's. A trigger's conversation and a builder's ask this, not
-- ActiveAgentRun, so they have one working at a time; a channel's message
-- and POST /runs ask per agent, so two agents work in one conversation at
-- once. Read it while holding the
-- session's lock (EnsureSession or LockSession): every path that makes a
-- top-level run terminal takes that lock first, so what this returns cannot
-- finish, and no follow-up can appear, before the caller commits. A trigger's
-- firer holds the trigger's row and the team's trigger lock instead; gateOf
-- in triggers/trigger.go says why that is enough. No run, no row.
-- name: ActiveSessionRun :one
SELECT id FROM runs
WHERE session_id = $1 AND parent_run_id IS NULL AND status IN ('queued', 'running', 'waiting')
ORDER BY created_at DESC, id DESC
LIMIT 1;

-- The top-level run one agent has working in this conversation for people
-- with person's access: each agent keeps a transcript of its own here, one
-- for each level of access (agent_transcript), and a transcript has one
-- writer. Work it has for people who may use more, or less, is not theirs
-- to steer. agent_id names the agent, as a channel's message always does.
-- With none it is the hub of team_id, for an API run (POST /runs) that asks
-- the hub: read as CreateHubRun reads it, the team's chosen agent or else
-- the built-in orchestrator, in a separate statement, so a hub changed
-- between them can send the insert to a transcript whose run is working,
-- which runs_one_writer refuses. Read it under the session's lock, as
-- ActiveSessionRun is. No run, no row.
-- name: ActiveAgentRun :one
SELECT r.id FROM runs r
WHERE r.session_id = sqlc.arg('session_id')::uuid AND r.parent_run_id IS NULL
  AND r.status IN ('queued', 'running', 'waiting')
  AND r.transcript = agent_transcript(sqlc.arg('session_id')::uuid,
        coalesce(sqlc.narg('agent_id')::uuid,
                 (SELECT a.id FROM team_settings s
                  JOIN agents a
                    ON a.id = s.hub_agent_id AND a.team_id = s.team_id
                  WHERE s.team_id = sqlc.arg('team_id')::uuid)),
        sqlc.narg('agent_id')::uuid IS NULL, false, sqlc.narg('person')::uuid)
ORDER BY r.created_at DESC, r.id DESC
LIMIT 1;

-- Every top-level run an agent has working in this conversation, whoever it
-- is for, newest first: what a "stop" there is for, as a stop is anyone's.
-- Not those of chain, which is stopped as one. Read as ActiveAgentRun is.
-- name: AgentRunsAtWork :many
SELECT id FROM runs
WHERE session_id = sqlc.arg('session_id')::uuid AND agent_id = sqlc.arg('agent_id')::uuid
  AND parent_run_id IS NULL AND NOT builder AND status IN ('queued', 'running', 'waiting')
  AND (sqlc.narg('chain')::uuid IS NULL OR chain_id IS DISTINCT FROM sqlc.narg('chain')::uuid)
ORDER BY created_at DESC, id DESC;

-- A message for a run that is already working, under the transcript its loop
-- takes steers from before every request: the session's, or a run from before
-- shared transcripts its own id. Every steer query keys a run so, by
-- run_steer_key, as the loop does by transcriptOf (internal/runtime).
-- name: AddSteer :exec
INSERT INTO agent_steers (session, text)
SELECT run_steer_key(r.transcript, r.id), sqlc.arg('text') FROM runs r WHERE r.id = sqlc.arg('run_id')::uuid;

-- A person's message for a tree at work, left for the run doing the work
-- now: down from the root while a run has exactly one running child, so a
-- delegate at work reads it at its next step rather than its root after the
-- delegate returns; the root, when none of the tree runs. Delegates a turn
-- asked for at once, two or more running, leave it with their parent, which
-- reads it once they have all reported, rather than with one of them at
-- random. The caller holds the session's lock, as a run's finish does, so
-- the run it picks cannot end unseen; one that ends before it reads hands the
-- message up (HandSteersUp). Returns the transcript key it was left under;
-- no row, no such root. root_id is the root the caller found for a session it
-- holds (ActiveSessionRun, ActiveAgentRun): the query checks neither its team
-- nor that it is a root, and given another run it steers below that run.
-- The dashboard names the run a waiting message is left for by this same
-- walk (readerOf, session-stream.ts), from the newest working root; a chat
-- message is left for its agent's (ActiveAgentRun), which is that root in a
-- dashboard conversation, as one agent answers one person there. Keep the two in step. A
-- background delegate is never steered: the walk stops at its parent, which
-- reads the message now, as its own delegate reads only its brief. person
-- wrote it, NULL for nobody. passing is
-- that it is for a run at work alone: no run is begun for one that is left
-- unread.
-- name: SteerTree :one
WITH RECURSIVE path AS (
    SELECT sqlc.arg('root_id')::uuid AS id, 0 AS lvl
  UNION ALL
    SELECT c.id, path.lvl + 1
    FROM path
    JOIN runs c ON c.parent_run_id = path.id AND c.status = 'running' AND NOT c.background
    WHERE (SELECT count(*) FROM runs s WHERE s.parent_run_id = path.id AND s.status = 'running') = 1
)
INSERT INTO agent_steers (session, text, passing, user_id)
SELECT run_steer_key(r.transcript, r.id), sqlc.arg('text'), sqlc.arg('passing')::bool, sqlc.narg('person')::uuid FROM runs r
WHERE r.id = (SELECT id FROM path ORDER BY lvl DESC LIMIT 1)
RETURNING session;

-- Steers no run beneath one will read, handed to the run that will: those of
-- every run below from_id, and of from_id itself with with_self, go to to_id;
-- with only_ids, only those runs' (a reap's), the walk still going through
-- the rest. A delegate that ends hands its own and its delegates' to its
-- parent; a root that ends takes its delegates'; a reap hands the reaped
-- runs' to the run carrying on. A message sent to the run doing the work is
-- so never lost to that run ending first, and keeps its place: the steer
-- keeps its id. The key is run_steer_key, as AddSteer's is; a delegate has
-- no transcript of its own, so its key is its id, never its root's.
-- name: HandSteersUp :exec
WITH RECURSIVE below AS (
    SELECT id FROM runs
    WHERE parent_run_id = sqlc.arg('from_id')::uuid
       OR (sqlc.arg('with_self')::bool AND id = sqlc.arg('from_id')::uuid)
    UNION ALL
    SELECT r.id FROM runs r JOIN below b ON r.parent_run_id = b.id
), target AS (
    SELECT run_steer_key(transcript, id) AS session FROM runs WHERE id = sqlc.arg('to_id')::uuid
)
UPDATE agent_steers SET session = (SELECT session FROM target)
WHERE session IN (SELECT run_steer_key(r.transcript, r.id) FROM runs r JOIN below b ON b.id = r.id
                  WHERE sqlc.narg('only_ids')::uuid[] IS NULL OR r.id = ANY(sqlc.narg('only_ids')::uuid[]))
  AND session <> (SELECT session FROM target);

-- A cancelled tree's steers sent up to its cancel, dropped: nobody reads for
-- a run stopped on purpose, and the conversation's next run must not read a
-- message sent to this one. The root's steers are kept under its transcript
-- key, so its own go too. One sent after the cancel was asked for stays, for the run
-- that answers it next; no up_to drops them all.
-- name: DeleteTreeSteers :exec
DELETE FROM agent_steers
WHERE session IN (SELECT run_steer_key(r.transcript, r.id) FROM runs r
                  WHERE r.root_run_id = sqlc.arg('root_id')::uuid)
  AND (sqlc.narg('up_to')::timestamptz IS NULL OR created_at <= sqlc.narg('up_to')::timestamptz);

-- What a run's loop takes before each request (the SDK store's TakeSteers),
-- oldest first, unless the run or any run above it has been asked to cancel:
-- a delegate can be cancelled by itself, so the whole chain up to the root is
-- read, not only the run and its root. A run stopping reads nothing more, so
-- what is sent while it stops waits for the run that answers it after
-- (FinishRunWithEvent's carry-on, or its parent). It takes no session lock:
-- it is one statement, so a cancel's update either comes before the take or
-- after it. passing is that no person said it: an app told of something new
-- (SteerTree).
-- name: TakeSteersUnlessCancelled :many
WITH RECURSIVE chain AS (
    -- The run, then each run above it, up to its root.
    SELECT id, parent_run_id, cancel_requested_at FROM runs WHERE id = sqlc.arg('run_id')::uuid
    UNION ALL
    SELECT r.id, r.parent_run_id, r.cancel_requested_at
    FROM runs r
    JOIN chain c ON r.id = c.parent_run_id
), gone AS (
    DELETE FROM agent_steers
    WHERE session = sqlc.arg('session')::text
      AND NOT EXISTS (SELECT 1 FROM chain WHERE cancel_requested_at IS NOT NULL)
    RETURNING id, text, passing
)
SELECT text, passing FROM gone ORDER BY id;

-- The steers a tree's loops have not yet taken, after the one last answered
-- beside its root (aside.go): read, not taken, so the run each was steered to
-- still reads it. The whole tree's: a message goes to the run doing the work
-- (SteerTree), a delegate as often as the root, and is handed up if that run
-- ends first (HandSteersUp), staying in the tree and so marked or unmarked
-- wherever it went meanwhile. None once the root has been asked to cancel:
-- what is sent then is answered by the run after it, so a side answer would
-- answer it twice. Each comes with its owner, the run that reads it, which a
-- side answer asks is busy.
-- name: UnreadSteers :many
SELECT st.id, st.text,
       -- The run that reads it: the one its key is, by depth first, as a
       -- root's key is the session's and its delegates' their own ids.
       (SELECT r.id FROM runs r
        WHERE r.root_run_id = sqlc.arg('root_id')::uuid AND run_steer_key(r.transcript, r.id) = st.session
        ORDER BY r.depth, r.created_at, r.id
        LIMIT 1)::uuid AS owner
FROM agent_steers st
WHERE st.session IN (SELECT run_steer_key(r.transcript, r.id) FROM runs r WHERE r.root_run_id = sqlc.arg('root_id')::uuid)
  AND st.id > sqlc.arg('after')::bigint
  AND NOT st.passing -- for a run at work alone, so no side answer is owed
  AND NOT EXISTS (SELECT 1 FROM runs c WHERE c.id = sqlc.arg('root_id')::uuid AND c.cancel_requested_at IS NOT NULL)
ORDER BY st.id;

-- Steers about to be answered while their run works, said so where the loop
-- reads them, in one statement before the answer is sent: fewer rows than
-- ids is the loop having taken one meanwhile, which then answers them all,
-- or the root asked to cancel since they were read: the side answer is then
-- dropped, as the run after it answers them.
-- name: AnnotateSteers :execrows
UPDATE agent_steers SET text = text || sqlc.arg('suffix')::text
WHERE id = ANY(sqlc.arg('ids')::bigint[])
  AND session IN (SELECT run_steer_key(r.transcript, r.id) FROM runs r WHERE r.root_run_id = sqlc.arg('root_id')::uuid)
  AND NOT EXISTS (SELECT 1 FROM runs c WHERE c.id = sqlc.arg('root_id')::uuid AND c.cancel_requested_at IS NOT NULL);

-- AnnotateSteers undone, for an answer not sent: only where the text still
-- ends with the suffix. No cancel guard, unlike AnnotateSteers: a cancel
-- between the marks and the sending only flags a running root, and what was
-- marked waits for the run after it, which must read it as it was sent. A
-- message taken or dropped since is no row, so there is nothing to undo.
-- name: UnannotateSteers :execrows
UPDATE agent_steers SET text = left(text, length(text) - length(sqlc.arg('suffix')::text))
WHERE id = ANY(sqlc.arg('ids')::bigint[])
  AND right(text, length(sqlc.arg('suffix')::text)) = sqlc.arg('suffix')::text
  AND session IN (SELECT run_steer_key(r.transcript, r.id) FROM runs r WHERE r.root_run_id = sqlc.arg('root_id')::uuid);

-- Steers written after the run's last request, which nothing will ever read.
-- Deleted as they are returned, oldest first, so they are answered once. Only
-- one top-level run of a transcript works at a time (runs_one_writer), so its
-- transcript's steers are its own.
-- name: TakeLeftoverSteers :many
WITH gone AS (
    DELETE FROM agent_steers
    WHERE session = (SELECT run_steer_key(r.transcript, r.id) FROM runs r WHERE r.id = sqlc.arg('run_id')::uuid)
    RETURNING id, text, created_at, passing, user_id
)
SELECT text, created_at, passing, user_id FROM gone ORDER BY id;

-- Holds whoever a root's end may start a run for, its own person and those who
-- wrote what its tree never read, before its session, in the order of their ids,
-- as a bind locks the users it moves between (holds).
-- name: HoldLateWriters :many
SELECT u.id FROM users u
WHERE u.id IN (SELECT r.user_id FROM runs r WHERE r.id = sqlc.arg('root_id')::uuid
               UNION
               SELECT s.user_id FROM runs r JOIN agent_steers s ON s.session = run_steer_key(r.transcript, r.id)
               WHERE r.root_run_id = sqlc.arg('root_id')::uuid)
ORDER BY u.id
FOR KEY SHARE;

-- When the first of what a run never read was written: what its reply may quote
-- is from before. No row is nothing unread.
-- name: FirstUnread :one
SELECT s.created_at FROM runs r JOIN agent_steers s ON s.session = run_steer_key(r.transcript, r.id)
WHERE r.id = sqlc.arg('run_id')::uuid
ORDER BY s.created_at
LIMIT 1;

-- What people who have left the team since wrote to a run too late is answered
-- by nobody: dropped, with the messages behind it, for the caller to end. Work
-- that was handed on for them goes on, as it does where it begins a run: an
-- agent asked for that (PassHandoversOn says how its steer is known).
-- name: DropStrangersWords :many
WITH p AS (
    SELECT r.id, r.team_id, run_steer_key(r.transcript, r.id) AS key FROM runs r WHERE r.id = sqlc.arg('run_id')::uuid
), strangers AS (
    SELECT DISTINCT u.id FROM p JOIN agent_steers s ON s.session = p.key JOIN users u ON u.id = s.user_id
    WHERE NOT u.is_super_admin
      AND NOT EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = p.team_id AND tm.user_id = u.id)
), dropped AS (
    DELETE FROM agent_steers s USING p, strangers x WHERE s.session = p.key AND s.user_id = x.id
      AND NOT EXISTS (SELECT 1 FROM handovers h WHERE h.run_id = p.id AND h.done_at = s.created_at)
)
SELECT m.id FROM p JOIN message_asks a ON a.transcript = p.key AND a.consumed_by IS NULL
JOIN messages m ON m.id = a.message_id JOIN strangers x ON x.id = m.user_id;

-- What came too late for a run, from each who wrote it and by their access now:
-- the words of anyone whose transcript is another by now go to that one, with the
-- messages behind them, and never to one that somebody else's access opens. Those
-- of nobody known are the run's person's. They keep when they were written, by
-- which a hand-over's are known, but for a run there that is being cancelled, as
-- its cancel would drop them (DeleteTreeSteers) and they were never sent to it.
-- A row is a transcript, when what went there was written, and the run at work
-- on it, if there is one (runs_one_writer).
-- name: MoveLateWords :many
WITH p AS (
    SELECT * FROM runs r WHERE r.id = sqlc.arg('run_id')::uuid AND r.transcript IS NOT NULL
), going AS (
    SELECT late.id, late.created_at, late.key, w.id AS busy, w.cancel_requested_at IS NOT NULL AS stopping
    FROM (SELECT s.id, s.created_at, p.transcript,
                 agent_transcript(p.session_id, p.agent_id, p.hub, p.builder, coalesce(s.user_id, p.user_id)) AS key
          FROM p JOIN agent_steers s ON s.session = p.transcript AND NOT s.passing) late
    LEFT JOIN runs w ON w.transcript = late.key AND w.parent_run_id IS NULL AND w.status IN ('queued', 'running', 'waiting')
    WHERE late.key <> late.transcript
), moved AS (
    UPDATE agent_steers s SET session = g.key, created_at = CASE WHEN g.stopping THEN clock_timestamp() ELSE s.created_at END
    FROM going g WHERE s.id = g.id
), asked AS (
    UPDATE message_asks a SET transcript = t.key
    FROM (SELECT m.id, p.transcript,
                 agent_transcript(p.session_id, p.agent_id, p.hub, p.builder, coalesce(m.user_id, p.user_id)) AS key
          FROM p JOIN message_asks w ON w.transcript = p.transcript AND w.consumed_by IS NULL
          JOIN messages m ON m.id = w.message_id) t
    WHERE a.message_id = t.id AND a.transcript = t.transcript AND t.key <> t.transcript
      AND NOT EXISTS (SELECT 1 FROM message_asks b WHERE b.message_id = a.message_id AND b.transcript = t.key)
)
SELECT g.key::text AS transcript, w.id AS busy, array_agg(g.created_at ORDER BY g.id)::timestamptz[] AS written
FROM going g LEFT JOIN runs w ON w.id = g.busy
GROUP BY g.key, w.id
ORDER BY min(g.id);

-- The steers kept under a transcript where no run is at work, taken as
-- TakeLeftoverSteers takes a run's.
-- name: TakeSteersOf :many
WITH gone AS (
    DELETE FROM agent_steers WHERE session = sqlc.arg('transcript')::text
    RETURNING id, text, created_at, passing, user_id
)
SELECT text, created_at, passing, user_id FROM gone ORDER BY id;

-- A run started for steers that arrived too late for the run before it: the
-- same kind of run, the same agent and budget, answering where it answered and
-- through the same bot, on the transcript those steers are kept under, for the
-- first who wrote one of them, or the run's person where nobody is known to have.
-- Copied, not chosen again, so the steers sent to one agent are that
-- agent's even if its bot was given to another since. The computer it may work
-- is the one before's, for the same person: words said on another, or with no
-- leave for it, say so themselves, and the app does no step it has no leave for.
-- It is made as the
-- run before it finishes, in that transaction, so the transcript has no other
-- working run for runs_one_writer to refuse it over.
-- name: CreateFollowUpRun :one
INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, user_id, input,
                  token_budget, hub, builder, transcript, reply_to_channel, bot_id, device_id)
SELECT sqlc.arg('id')::uuid, p.team_id, p.session_id, sqlc.arg('id')::uuid, p.agent_id, p.agent_name,
       sqlc.narg('user_id')::uuid, sqlc.arg('input')::text, p.token_budget, p.hub, p.builder,
       sqlc.narg('transcript')::text, p.reply_to_channel, p.bot_id,
       CASE WHEN p.user_id IS NOT DISTINCT FROM sqlc.narg('user_id')::uuid THEN p.device_id END
FROM runs p
WHERE p.id = sqlc.arg('after')::uuid
RETURNING *;

-- A message that the brain answered itself, as a run that is over: a yes to what the run
-- asked_by proposed, and the words for it. Its chat shows it as any answer. It never
-- started (started_at), which tells it from the runs an agent did, and it keeps no
-- transcript of that agent's: the agent's next run finds both in its catch-up.
-- name: CreateTakenRun :one
INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, user_id, input, output,
                  status, finished_at, hub, builder, message_id, reply_to_channel, bot_id)
SELECT sqlc.arg('id')::uuid, p.team_id, p.session_id, sqlc.arg('id')::uuid, p.agent_id, p.agent_name,
       m.user_id, m.text, sqlc.arg('output')::text,
       'succeeded', now(), p.hub, p.builder, m.id, false, p.bot_id
FROM runs p
JOIN messages m ON m.id = sqlc.arg('message_id')::uuid AND m.session_id = p.session_id
WHERE p.id = sqlc.arg('asked_by')::uuid
RETURNING agent_name;

-- Where a run's first message sits in its transcript, written before the
-- message is. Once only: a resumed run keeps the place it was given.
-- name: SetTranscriptFrom :exec
UPDATE runs SET transcript_from = sqlc.arg('position')::int
WHERE id = sqlc.arg('id')::uuid AND transcript_from IS NULL;

-- Whether the builder can run: it runs on the team's model, and only on it,
-- so a channel never starts a run that is bound to fail with ErrNoModel.
-- name: BuilderCanRun :one
SELECT EXISTS (
    SELECT 1 FROM team_settings s WHERE s.team_id = $1 AND s.model_name IS NOT NULL
)::bool AS can_run;

-- Whether someone may do something in a team now: their current role there
-- grants it. A sender was bound to a member at approval, and that member can
-- since have been removed or moved to a role without it; this is asked at the
-- moment of acting, so neither starts a run. Permissions are rows, not a role
-- name in code.
-- name: MemberMay :one
SELECT EXISTS (
    SELECT 1 FROM team_members tm
    JOIN role_permissions rp ON rp.role = tm.role
    WHERE tm.team_id = sqlc.arg('team_id') AND tm.user_id = sqlc.arg('user_id')
      AND rp.action = sqlc.arg('action')::text
)::bool AS may;

-- A run a tool suspended is parked: no worker holds it while it waits for a
-- person. Only the worker that holds it parks it.
-- A delegated run that waits for a person stops where it stands, as its
-- root does, holding nothing, with what it said about it as its output for
-- the agent that asked it: the resume takes it up again.
-- name: ParkChild :execrows
UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_since = now(),
                output = sqlc.narg('said'), waiting_for = sqlc.arg('waiting_for')::text
WHERE id = sqlc.arg('id') AND worker = sqlc.arg('worker')::text AND status = 'running'
  AND parent_run_id IS NOT NULL;

-- A waiting child taken up again by its parent's resume, by this worker:
-- whatever it already did stands, and it carries on from its transcript.
-- name: AdoptChild :one
UPDATE runs SET
    status         = 'running',
    worker         = sqlc.arg('worker')::text,
    heartbeat_at   = now(),
    waited_seconds = waited_seconds + greatest(0, extract(epoch FROM now() - waiting_since))::int,
    waiting_since  = NULL,
    waiting_for    = NULL
WHERE id = sqlc.arg('id')::uuid AND status = 'waiting' AND parent_run_id IS NOT NULL
RETURNING *;

-- A run's children whose worker stopped while they ran: running, and not
-- heartbeating for stale_seconds. Only a resumed parent asks, and it carries
-- them on.
-- name: ListOrphanedChildren :many
SELECT * FROM runs
WHERE parent_run_id = sqlc.arg('parent_id')::uuid AND status = 'running'
  AND heartbeat_at < now() - make_interval(secs => sqlc.arg('stale_seconds')::float8)
ORDER BY created_at, id;

-- A child whose worker stopped, taken up by its resumed parent's worker. No
-- row: it beat again since it was listed, is no longer running, or is not
-- that parent's.
-- name: AdoptOrphan :one
UPDATE runs SET worker = sqlc.arg('worker')::text, heartbeat_at = now()
WHERE id = sqlc.arg('id')::uuid AND status = 'running' AND parent_run_id = sqlc.arg('parent_id')::uuid
  AND heartbeat_at < now() - make_interval(secs => sqlc.arg('stale_seconds')::float8)
RETURNING *;

-- A run's children that wait for a person, in the order of their rows: when
-- each was inserted, then its id, not always the order the model called them
-- in, as siblings start at once.
-- name: ListWaitingChildren :many
SELECT * FROM runs
WHERE parent_run_id = sqlc.arg('parent_id')::uuid AND status = 'waiting'
ORDER BY created_at, id;

-- Whether a run whose turn has ended is waiting rather than finished: a
-- request it made, or a question it asked, that its model has not been told
-- the answer to, a wait for sandbox room it has not been told the end of, or
-- a child that waits. person is whether any of that is a person's to answer,
-- here or below; question is whether all of a person's part is questions,
-- no approval among it. delegates is whether a background child is still at
-- work, and reported whether one has finished and its report is untold:
-- neither is in awaits, which is what the run waits for as before.
-- name: RunAwaits :one
WITH w AS (
    SELECT EXISTS (SELECT 1 FROM approvals a WHERE a.run_id = sqlc.arg('id')::uuid AND a.told_at IS NULL) AS asked,
           EXISTS (SELECT 1 FROM questions q WHERE q.run_id = sqlc.arg('id')::uuid AND q.told_at IS NULL) AS questioned,
           EXISTS (SELECT 1 FROM room_waits r WHERE r.run_id = sqlc.arg('id')::uuid AND r.told_at IS NULL) AS room,
           EXISTS (SELECT 1 FROM runs c WHERE c.parent_run_id = sqlc.arg('id')::uuid AND c.status = 'waiting') AS child,
           EXISTS (SELECT 1 FROM runs c WHERE c.parent_run_id = sqlc.arg('id')::uuid AND c.status = 'waiting'
                   AND c.waiting_for IS DISTINCT FROM 'sandbox' AND c.waiting_for IS DISTINCT FROM 'question') AS child_approval,
           EXISTS (SELECT 1 FROM runs c WHERE c.parent_run_id = sqlc.arg('id')::uuid AND c.status = 'waiting'
                   AND c.waiting_for = 'question') AS child_question,
           EXISTS (SELECT 1 FROM runs c WHERE c.parent_run_id = sqlc.arg('id')::uuid AND c.background
                   AND c.status = 'running') AS delegates,
           EXISTS (SELECT 1 FROM runs c WHERE c.parent_run_id = sqlc.arg('id')::uuid AND c.background
                   AND c.told_at IS NULL AND c.finished_at IS NOT NULL) AS reported
)
SELECT (asked OR questioned OR room OR child)::bool AS awaits,
       (asked OR questioned OR child_approval OR child_question)::bool AS person,
       (NOT (asked OR child_approval) AND (questioned OR child_question))::bool AS question,
       delegates::bool AS delegates,
       reported::bool AS reported
FROM w;

-- name: ParkRun :execrows
UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_since = now(),
                output = sqlc.narg('said'), waiting_for = sqlc.arg('waiting_for')::text
WHERE id = sqlc.arg('id') AND worker = sqlc.arg('worker')::text AND status = 'running';

-- A run's row, locked against another writer of it until the transaction
-- ends, without holding off a child's reference to it.
-- name: LockRunRow :exec
SELECT 1 FROM runs WHERE id = sqlc.arg('id')::uuid FOR NO KEY UPDATE;

-- A run whose turn ended with a background child still at work parks to wait
-- for it, holding no worker. Not when a background child has finished and its
-- report is untold, as the run reads that instead, nor once none is at work:
-- no row either way, and the caller carries on. A background child waiting
-- in place for a person's approval is at work here: it runs on, beating, and
-- only its call waits. One parked for sandbox room is not: the tree awaits
-- the room (RunAwaits.awaits) and parks for it instead, and the room's end
-- queues the root again (RequeueAnswered). Queries.ParkForDelegatesLocked and
-- Queries.WakeParked each lock the run's row first (LockRunRow), so a park
-- and the wake of a child that finished meanwhile never miss each other.
-- name: ParkForDelegates :execrows
UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_since = now(),
                output = sqlc.narg('said'), waiting_for = 'delegates'
WHERE id = sqlc.arg('id')::uuid AND worker = sqlc.arg('worker')::text AND status = 'running'
  AND EXISTS (SELECT 1 FROM runs c WHERE c.parent_run_id = runs.id AND c.background
              AND c.status = 'running')
  AND NOT EXISTS (SELECT 1 FROM runs c WHERE c.parent_run_id = runs.id AND c.background
                  AND c.told_at IS NULL AND c.finished_at IS NOT NULL);

-- A run parked for its background children is queued again, under its next
-- attempt: one of them finished, or was lost, or a person wrote. The time it
-- waited stays the task's, as its children worked through it. No row: the run
-- is not parked for its children, as one still running reads the report at
-- its next request, and one already woken has nothing to wake. Called through
-- Queries.WakeParked, which locks the row first.
-- name: WakeForReport :one
UPDATE runs SET status = 'queued', attempt = attempt + 1, waiting_since = NULL, waiting_for = NULL
WHERE id = sqlc.arg('id')::uuid AND status = 'waiting' AND waiting_for = 'delegates'
RETURNING id, attempt;

-- The reports of a run's background children that have finished and that it
-- has not been told, each marked told as it is taken, in the order they
-- finished (then by id). A report is taken once, even by two takes at once:
-- the second waits for the first's lock on the row and then finds it told.
-- What a report says, not the child's transcript.
-- name: TakeUntoldReports :many
WITH taken AS (
    UPDATE runs SET told_at = now()
    WHERE parent_run_id = sqlc.arg('parent_id')::uuid AND background AND told_at IS NULL
      AND finished_at IS NOT NULL
    RETURNING id, agent_id, agent_name, parent_tool_call, input, status, output, error,
              finished_at, told_at
)
SELECT id, agent_id, agent_name, parent_tool_call, input, status, output, error,
       finished_at::timestamptz AS finished_at, told_at::timestamptz AS told_at
FROM taken ORDER BY finished_at, id;

-- Reports taken and then not passed on, given back to be taken again: only
-- parent_id's own, and only those it took.
-- name: UntellReports :exec
UPDATE runs SET told_at = NULL
WHERE parent_run_id = sqlc.arg('parent_id')::uuid AND id = ANY(sqlc.arg('ids')::uuid[])
  AND background;

-- Runs parked for their background children that nothing else will wake:
--   1. one has finished with its report untold, as when the process died
--      between the finish and its wake;
--   2. none is unfinished, or it has none at all, which no park leaves but a
--      resume sets right;
--   3. one has stopped beating for stale_seconds, its worker gone.
-- A child waiting (for sandbox room) is unfinished and beats no more, and
-- that wait's wake wakes the root. The sweep wakes each, and its resume reads
-- the reports or carries the child on; a run woken meanwhile is not woken
-- again (Queries.WakeParked's ok is false), and fine.
-- name: ListParkedWithLostDelegates :many
SELECT p.id FROM runs p
WHERE p.status = 'waiting' AND p.waiting_for = 'delegates'
  AND (
    EXISTS (SELECT 1 FROM runs c WHERE c.parent_run_id = p.id AND c.background
            AND c.told_at IS NULL AND c.finished_at IS NOT NULL)
    OR NOT EXISTS (SELECT 1 FROM runs c WHERE c.parent_run_id = p.id AND c.background
                   AND c.finished_at IS NULL)
    OR EXISTS (SELECT 1 FROM runs c WHERE c.parent_run_id = p.id AND c.background
               AND c.status = 'running'
               AND c.heartbeat_at < now() - make_interval(secs => sqlc.arg('stale_seconds')::float8))
  )
ORDER BY p.id;

-- A parked run whose tree waits on nothing more (no person to answer, no
-- question still asked, no room still waited for) is queued again, under its
-- next attempt: a finished DBOS workflow id never runs again, so each resume
-- is a workflow of its own. The time spent waiting for a person is not the
-- run's. A root parked for its background children is woken too, with no
-- guard against it: a background child parked for sandbox room has no other
-- wake than this one on its root, whose resume carries the child on and parks
-- again if it must. That wait stays the task's, as WakeForReport keeps it.
-- name: RequeueAnswered :one
UPDATE runs SET
    status         = 'queued',
    attempt        = attempt + 1,
    waited_seconds = waited_seconds + CASE WHEN waiting_for = 'delegates' THEN 0
                         ELSE greatest(0, extract(epoch FROM now() - waiting_since))::int END,
    waiting_since  = NULL,
    waiting_for    = NULL
WHERE runs.id = $1 AND runs.status = 'waiting'
  AND NOT EXISTS (SELECT 1 FROM approvals a WHERE a.root_run_id = runs.id AND a.status = 'pending')
  AND NOT EXISTS (SELECT 1 FROM room_waits w WHERE w.root_run_id = runs.id AND w.ended IS NULL)
  AND NOT EXISTS (SELECT 1 FROM questions q WHERE q.root_run_id = runs.id AND q.status = 'pending')
RETURNING runs.id, runs.attempt;

-- The run's session, when nothing else in it is queued or running: the
-- session's workspace may stop. Null for a run with no session, or one whose
-- session is still in use.
--
-- name: IdleSessionOf :one
SELECT r.session_id::uuid AS session_id, r.team_id FROM runs r
WHERE r.id = $1
  AND r.session_id IS NOT NULL
  AND NOT EXISTS (
      SELECT 1 FROM runs o
      WHERE o.session_id = r.session_id AND o.id <> r.id AND o.status IN ('queued', 'running'));

-- name: SessionIsIdle :one
SELECT NOT EXISTS (
    SELECT 1 FROM runs WHERE session_id = sqlc.arg('session_id')::uuid AND status IN ('queued', 'running')) AS idle;

-- The run that wrote what a conversation's transcript holds at position: the
-- latest to take its place there at or before it. A run that never started
-- has no place, and one that started after it is past it.
-- name: TranscriptRunAt :one
SELECT id FROM runs
WHERE transcript = sqlc.arg('transcript')::text
  AND transcript_from <= sqlc.arg('position')::int
ORDER BY transcript_from DESC, created_at DESC, id DESC
LIMIT 1;

-- Where a run goes in the run queue (runtime.place): how many root runs its
-- team has queued or running besides it, so a team with nothing going is
-- taken before another team's fifth, and whether it may say it is waiting
-- (a run a person's message started, answering a channel), so its queued
-- check is queued only then. A run waiting on a person holds no slot and is
-- not counted. No row for a run that is not there.
-- name: QueuePlace :one
SELECT (SELECT count(*) FROM runs o
        WHERE o.team_id = r.team_id AND o.id = o.root_run_id AND o.id <> r.id
          AND o.status IN ('queued', 'running'))::bigint AS load,
       -- InsertQueuedReply's own rule, so a check is queued only where its
       -- line could be written: a custom channel needs a reply URL.
       coalesce(r.reply_to_channel AND r.message_id IS NOT NULL
                AND (ch.provider <> 'custom' OR ch.reply_url IS NOT NULL), false)::bool AS says,
       -- It answers someone at their computer, who hears it as it is written.
       -- For what a schedule or a watcher began there nobody waits.
       (coalesce(ch.provider = 'device', false) AND NOT run_fired(r.id))::bool AS live
FROM runs r
JOIN sessions s ON s.id = r.session_id
LEFT JOIN channels ch ON ch.id = s.channel_id
WHERE r.id = sqlc.arg('run_id')::uuid;

-- The background delegate a run works under: the run itself when it is one,
-- else the nearest above it that is. No row: the run is not in the
-- background. A run in the background asks a person in place, under this
-- run rather than its root (runtime/gate.go), and asks no questions.
-- name: BackgroundRunOf :one
WITH RECURSIVE up AS (
    SELECT id, parent_run_id, background, 0 AS lvl FROM runs WHERE id = sqlc.arg('id')::uuid
    UNION ALL
    SELECT r.id, r.parent_run_id, r.background, up.lvl + 1
    FROM runs r JOIN up ON r.id = up.parent_run_id
)
SELECT id FROM up WHERE background ORDER BY lvl LIMIT 1;

-- Whether a message waits for the run reading this transcript.
-- name: HasSteers :one
SELECT EXISTS (SELECT 1 FROM agent_steers WHERE session = sqlc.arg('session')::text) AS waiting;

-- Whether one waits that is more than an app's word of something new (passing).
-- name: HasWords :one
SELECT EXISTS (SELECT 1 FROM agent_steers WHERE session = sqlc.arg('session')::text AND NOT passing) AS waiting;

-- Whom a run is for, NULL for nobody: what is handed on is for them still.
-- name: PersonOfRun :one
SELECT user_id FROM runs WHERE id = sqlc.arg('id')::uuid;
