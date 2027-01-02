-- The window that came with the words a run answers. It is read with them, and
-- is no answer to a look.
-- name: ShowComputer :exec
INSERT INTO looks (run_id, look, state, screen, picture, read)
VALUES (sqlc.arg('run_id')::uuid, '', 'answered', sqlc.arg('screen')::text, sqlc.narg('picture')::bytea, true);

-- The computer a run may work, NULL where it has none.
-- name: RunComputer :one
SELECT device_id FROM runs WHERE id = sqlc.arg('id')::uuid;

-- Whether nobody asked for what a run does just then: a schedule or a watcher
-- began it, or any of the work it carries on (came_of), handed to it as it began
-- or while it was at work, or a message of their app has such work go on
-- (messages.unasked). So a run of its person's own may become one. Asked each
-- time a step goes to a computer, as its person may be away. No row: there is no
-- such run.
-- name: RunUnasked :one
SELECT EXISTS (
    SELECT 1 FROM came_of(r.root_run_id) AS came(id)
    WHERE run_fired(came.id) OR EXISTS (
        SELECT 1 FROM runs t
        JOIN message_asks a ON a.consumed_by = t.id
        JOIN messages m ON m.id = a.message_id AND m.unasked
        WHERE t.root_run_id = came.id)
)::bool AS unasked
FROM runs r
WHERE r.id = sqlc.arg('run_id')::uuid;

-- What a computer says to a look: that its steps still go on, that its person
-- is asked something there first, or the answer, which is given once. No row: it
-- has one, or there is no such look of a run at work on this computer. The
-- run's row is held, so that one that ends meanwhile leaves nothing behind
-- (runs_forget_looks).
-- name: AnswerLook :one
INSERT INTO looks (run_id, look, state, done, problem, screen, picture, moments_at, moments)
SELECT r.id, sqlc.arg('look')::text, sqlc.arg('state')::text, sqlc.arg('done')::text[],
       sqlc.arg('problem')::text, sqlc.narg('screen')::text, sqlc.narg('picture')::bytea,
       coalesce(sqlc.arg('moments_at')::text[], '{}'), coalesce(sqlc.arg('moments')::bytea[], '{}')
FROM runs r
WHERE r.id = sqlc.arg('run_id')::uuid AND r.device_id = sqlc.arg('device_id')::uuid AND r.status = 'running'
  AND EXISTS (SELECT 1 FROM run_events e
              WHERE e.run_id = r.id AND e.kind = 'device' AND e.payload->>'look' = sqlc.arg('look')::text)
FOR SHARE OF r
ON CONFLICT (run_id, look) DO UPDATE
    SET state = EXCLUDED.state, at = now(), done = EXCLUDED.done, problem = EXCLUDED.problem, screen = EXCLUDED.screen,
        picture = EXCLUDED.picture, moments_at = EXCLUDED.moments_at, moments = EXCLUDED.moments
    WHERE looks.state <> 'answered'
RETURNING id;

-- Whether a look of this computer's has its answer, so that the same one sent
-- again after a lost connection is not refused.
-- name: LookAnswered :one
SELECT EXISTS (
    SELECT 1 FROM looks l JOIN runs r ON r.id = l.run_id
    WHERE l.run_id = sqlc.arg('run_id')::uuid AND l.look = sqlc.arg('look')::text
      AND l.state = 'answered' AND r.device_id = sqlc.arg('device_id')::uuid);

-- How a look stands, for the run that waits for it. No row: nothing was said
-- to it yet.
-- name: LookState :one
SELECT state, at FROM looks
WHERE run_id = sqlc.arg('run_id')::uuid AND look = sqlc.arg('look')::text;

-- What of their person's the steps of a run, or of one it began, wait for just now, as
-- the computer says it, for whoever asks how the work goes. It says so again every ten
-- seconds. No row: nothing holds them up, as far as it said.
-- name: WhatHoldsUp :one
SELECT l.problem FROM looks l JOIN runs r ON r.id = l.run_id
WHERE r.root_run_id = sqlc.arg('root_run_id')::uuid AND r.status = 'running'
  AND l.state <> 'answered' AND l.problem <> '' AND l.at > now() - interval '30 seconds'
ORDER BY l.at DESC LIMIT 1;

-- The answers a run has not read, once each: that of the look it waited for,
-- and any that came too late for its own.
-- name: TakeLooks :many
UPDATE looks SET read = true
WHERE run_id = sqlc.arg('run_id')::uuid AND state = 'answered' AND NOT read
RETURNING id, look, at, done, problem, (screen IS NOT NULL)::bool AS shows, (picture IS NOT NULL)::bool AS pictured, moments_at;

-- The answer to the look that a call made, read before or not, for a run taken
-- up again in the middle of it. It is read with this. A provider may give two
-- calls one id: the later one is meant.
-- name: AnswerOfLook :one
UPDATE looks SET read = true
WHERE run_id = sqlc.arg('run_id')::uuid AND state = 'answered' AND look = (
    SELECT e.payload->>'look' FROM run_events e
    WHERE e.run_id = sqlc.arg('run_id')::uuid AND e.kind = 'device' AND e.payload->>'call' = sqlc.arg('call')::text
    ORDER BY e.seq DESC LIMIT 1)
RETURNING done, problem;

-- The model that does the quick steps for a run, before its agent is asked: its
-- channel's, NULL for none.
-- name: FastModelOfRun :one
SELECT c.fast_model
FROM runs r JOIN sessions s ON s.id = r.session_id JOIN channels c ON c.id = s.channel_id
WHERE r.id = sqlc.arg('run_id')::uuid AND r.device_id IS NOT NULL;

-- The window that came with a run's words, if one did, and whether a picture of it did.
-- name: LookWithWords :one
SELECT id, (picture IS NOT NULL)::bool AS pictured FROM looks WHERE run_id = sqlc.arg('run_id')::uuid AND look = '';

-- What a window said, for a run of the same conversation, and whether it is the
-- last the run was told of its computer: a later look may have left the
-- transcript, or have had no window to show, and one of a run that is over is no
-- window of now (EarlierWindows). No row once it is forgotten, NULL
-- where there was none.
-- name: ScreenOfLook :one
SELECT l.screen, (r.finished_at IS NULL AND NOT EXISTS (
    SELECT 1 FROM looks later WHERE later.run_id = l.run_id AND later.read AND later.state = 'answered' AND later.at > l.at
))::bool AS newest
FROM looks l JOIN runs r ON r.id = l.run_id
WHERE l.id = sqlc.arg('id')::uuid AND r.session_id = sqlc.arg('session_id')::uuid;

-- The picture of a window, as ScreenOfLook has its words.
-- name: PictureOfLook :one
SELECT l.picture, (r.finished_at IS NULL AND NOT EXISTS (
    SELECT 1 FROM looks later WHERE later.run_id = l.run_id AND later.read AND later.state = 'answered' AND later.at > l.at
))::bool AS newest
FROM looks l JOIN runs r ON r.id = l.run_id
WHERE l.id = sqlc.arg('id')::uuid AND r.session_id = sqlc.arg('session_id')::uuid;

-- The pictures of times before a look that came with it, as PictureOfLook has
-- that of its window.
-- name: MomentsOfLook :one
SELECT l.moments, (r.finished_at IS NULL AND NOT EXISTS (
    SELECT 1 FROM looks later WHERE later.run_id = l.run_id AND later.read AND later.state = 'answered' AND later.at > l.at
))::bool AS newest
FROM looks l JOIN runs r ON r.id = l.run_id
WHERE l.id = sqlc.arg('id')::uuid AND r.session_id = sqlc.arg('session_id')::uuid;

-- The last look at each of the last windows of a conversation, among those a
-- request names, and the last with a picture where that is another. Not of the
-- window that is in front now, and none where that is not known: what they hold
-- may be needed in that one.
-- name: EarlierWindows :many
WITH seen AS (
    SELECT l.id, l.screen::text AS screen, l.picture, l.at, window_of(l.screen) AS win
    FROM looks l JOIN runs r ON r.id = l.run_id
    JOIN devices d ON d.id = r.device_id AND d.signed_out_at IS NULL
    WHERE r.session_id = sqlc.arg('session_id')::uuid AND l.id = ANY(sqlc.arg('ids')::uuid[])
      AND l.state = 'answered' AND (r.finished_at IS NULL OR r.finished_at > sqlc.arg('after')::timestamptz)
      AND window_of(l.screen) <> (SELECT window_of(f.screen) FROM looks f WHERE f.id = sqlc.arg('front')::uuid)
), last AS (
    SELECT seen.win, max(seen.at) AS seen_at, max(seen.at) FILTER (WHERE seen.picture IS NOT NULL) AS pictured_at
    FROM seen GROUP BY seen.win ORDER BY max(seen.at) DESC LIMIT sqlc.arg('most')::int
)
SELECT seen.id, seen.screen, seen.picture FROM seen JOIN last ON last.win = seen.win
WHERE seen.at IN (last.seen_at, last.pictured_at)
ORDER BY seen.at DESC;

-- Deletes what is kept of windows for the next runs of a chat, once their run is
-- over for long enough. What a run at work was shown stays for as long as it goes on.
-- name: ForgetLooks :execrows
DELETE FROM looks USING runs
WHERE runs.id = looks.run_id AND runs.finished_at < sqlc.arg('before')::timestamptz;

-- The steps a run gave its person's computer in an answer that was cut off as
-- its worker stopped, which its transcript does not have. One that came to its
-- end has its calls after them, the next step, or what the run waits for.
-- name: StepsCutOff :many
SELECT (e.payload->>'do')::text AS step FROM run_events e
WHERE e.run_id = sqlc.arg('run_id')::uuid AND e.kind = 'device' AND e.payload->>'do' IS NOT NULL
  AND e.seq > coalesce((SELECT max(p.seq) FROM run_events p
                        WHERE p.run_id = e.run_id AND p.kind IN ('step', 'tool_call', 'waiting')), 0)
ORDER BY e.seq;
