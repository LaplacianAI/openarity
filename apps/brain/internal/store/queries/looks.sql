-- The window that came with the words a run answers. It is read with them, and
-- is no answer to a look.
-- name: ShowComputer :exec
INSERT INTO looks (run_id, call_id, state, screen, read)
VALUES (sqlc.arg('run_id')::uuid, '', 'answered', sqlc.arg('screen')::text, true);

-- What a computer says to a look: that its steps still go on, that its person
-- is asked something there first, or the answer, which is given once. No row: it
-- has one, or there is no such look of a run at work on this computer. The
-- run's row is held, so that one that ends meanwhile leaves nothing behind
-- (runs_forget_looks).
-- name: AnswerLook :one
INSERT INTO looks (run_id, call_id, state, done, problem, screen)
SELECT r.id, sqlc.arg('call_id')::text, sqlc.arg('state')::text, sqlc.arg('done')::text[],
       sqlc.arg('problem')::text, sqlc.narg('screen')::text
FROM runs r
WHERE r.id = sqlc.arg('run_id')::uuid AND r.device_id = sqlc.arg('device_id')::uuid AND r.status = 'running'
  AND EXISTS (SELECT 1 FROM run_events e
              WHERE e.run_id = r.id AND e.kind = 'device' AND e.payload->>'look' = sqlc.arg('call_id')::text)
FOR SHARE OF r
ON CONFLICT (run_id, call_id) DO UPDATE
    SET state = EXCLUDED.state, at = now(), done = EXCLUDED.done, problem = EXCLUDED.problem, screen = EXCLUDED.screen
    WHERE looks.state <> 'answered'
RETURNING id;

-- Whether a look of this computer's has its answer, so that the same one sent
-- again after a lost connection is not refused.
-- name: LookAnswered :one
SELECT EXISTS (
    SELECT 1 FROM looks l JOIN runs r ON r.id = l.run_id
    WHERE l.run_id = sqlc.arg('run_id')::uuid AND l.call_id = sqlc.arg('call_id')::text
      AND l.state = 'answered' AND r.device_id = sqlc.arg('device_id')::uuid);

-- How a look stands, for the run that waits for it. No row: nothing was said
-- to it yet.
-- name: LookState :one
SELECT state, at FROM looks
WHERE run_id = sqlc.arg('run_id')::uuid AND call_id = sqlc.arg('call_id')::text;

-- The answers a run has not read, once each: that of the look it waited for,
-- and any that came too late for its own.
-- name: TakeLooks :many
UPDATE looks SET read = true
WHERE run_id = sqlc.arg('run_id')::uuid AND state = 'answered' AND NOT read
RETURNING id, call_id, at, done, problem, (screen IS NOT NULL)::bool AS shows;

-- The answer to one look, read before or not, for a run taken up again in the
-- middle of it. It is read with this.
-- name: AnswerOfLook :one
UPDATE looks SET read = true
WHERE run_id = sqlc.arg('run_id')::uuid AND call_id = sqlc.arg('call_id')::text AND state = 'answered'
RETURNING done, problem;

-- The window that came with a run's words, if one did.
-- name: LookWithWords :one
SELECT id FROM looks WHERE run_id = sqlc.arg('run_id')::uuid AND call_id = '';

-- What a window said, for a run of the same conversation. No row once that is
-- forgotten, NULL where there was none.
-- name: ScreenOfLook :one
SELECT l.screen FROM looks l JOIN runs r ON r.id = l.run_id
WHERE l.id = sqlc.arg('id')::uuid AND r.session_id = sqlc.arg('session_id')::uuid;

-- The steps a run gave its person's computer in an answer that was cut off as
-- its worker stopped, which its transcript does not have. One that came to its
-- end has its calls after them, or the next step.
-- name: StepsCutOff :many
SELECT (e.payload->>'do')::text AS step FROM run_events e
WHERE e.run_id = sqlc.arg('run_id')::uuid AND e.kind = 'device' AND e.payload->>'do' IS NOT NULL
  AND e.seq > coalesce((SELECT max(p.seq) FROM run_events p
                        WHERE p.run_id = e.run_id AND p.kind IN ('step', 'tool_call')), 0)
ORDER BY e.seq;
