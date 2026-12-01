-- A run's script, recorded the first time it starts: when it first started,
-- whether now or before. The no-op update returns the kept row, and waits
-- for one being inserted beside it rather than missing it.
-- name: OpenCodeCell :one
INSERT INTO code_cells (run_id, cell_key, started_at)
VALUES (sqlc.arg('run_id')::uuid, sqlc.arg('cell_key')::text, sqlc.arg('started_at')::timestamptz)
ON CONFLICT (run_id, cell_key) DO UPDATE SET started_at = code_cells.started_at
RETURNING started_at;

-- name: GetCodeCall :one
SELECT * FROM code_calls
WHERE run_id = $1 AND cell_key = $2 AND seq = $3;

-- A call begun. Over a call already recorded it writes nothing, and the
-- caller is told by the count.
-- name: BeginCodeCall :execrows
INSERT INTO code_calls (run_id, cell_key, seq, tool, state)
VALUES ($1, $2, $3, $4, 'started')
ON CONFLICT (run_id, cell_key, seq) DO NOTHING;

-- A call ended, done or asking to wait, over its begun row or without one;
-- never over a call already done, so a record is not wound back.
-- name: EndCodeCall :exec
INSERT INTO code_calls (run_id, cell_key, seq, tool, state, failure)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (run_id, cell_key, seq) DO UPDATE
SET tool = EXCLUDED.tool, state = EXCLUDED.state, failure = EXCLUDED.failure
WHERE code_calls.state <> 'done';

-- A run's script's calls, in order, for the account a run gives the model of
-- a script its worker stopped during.
-- name: ListCodeCellCalls :many
SELECT seq, tool, state, failure
FROM code_calls
WHERE run_id = $1 AND cell_key = $2
ORDER BY seq;
