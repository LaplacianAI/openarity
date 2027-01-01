-- A call that goes on behind its run from now on, by the next number the run has.
-- name: BeginBehind :one
INSERT INTO run_behind (run_id, n, call_id, tool, began_at)
SELECT sqlc.arg('run_id')::uuid, coalesce(max(n), 0) + 1, sqlc.arg('call_id')::text, sqlc.arg('tool')::text, sqlc.arg('began_at')::timestamptz
FROM run_behind WHERE run_id = sqlc.arg('run_id')::uuid
RETURNING n;

-- What came of one, for a run that is taken up again before it read that.
-- name: EndBehind :exec
UPDATE run_behind SET ended_at = now(), state = sqlc.arg('state')::text, output = sqlc.arg('output')::text
WHERE run_id = sqlc.arg('run_id')::uuid AND n = sqlc.arg('n')::integer AND ended_at IS NULL;

-- Whether words wait for a run, and which of what goes on behind it its person
-- asked to stop. Read many times a second while a call of it goes on.
-- name: BehindNow :one
SELECT EXISTS (SELECT 1 FROM agent_steers WHERE session = sqlc.arg('session')::text) AS waiting,
       ARRAY(SELECT n FROM run_behind
             WHERE run_id = sqlc.arg('run_id')::uuid AND stop_at IS NOT NULL AND ended_at IS NULL)::integer[] AS stops;

-- What went on behind a run and it has not read, as it is taken up again: over,
-- or, with no state, cut off with the worker that made the call.
-- name: LeftBehind :many
SELECT n, tool, output, state
FROM run_behind
WHERE run_id = sqlc.arg('run_id')::uuid AND told_at IS NULL
ORDER BY n;

-- What the run has read. Its row stays, so that its number is not given again.
-- name: TellBehind :exec
UPDATE run_behind SET told_at = now(), ended_at = coalesce(ended_at, now()), output = ''
WHERE run_id = sqlc.arg('run_id')::uuid AND n = ANY(sqlc.arg('ns')::integer[]) AND told_at IS NULL;

-- Stop one piece of what goes on behind a run at work. No row: it is over, or
-- there is none.
-- name: StopBehind :one
UPDATE run_behind b SET stop_at = coalesce(b.stop_at, now())
FROM runs r
WHERE b.run_id = sqlc.arg('run_id')::uuid AND b.n = sqlc.arg('n')::integer AND b.ended_at IS NULL
  AND r.id = b.run_id AND r.status = 'running'
RETURNING b.n;
