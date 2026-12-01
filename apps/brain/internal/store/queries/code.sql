-- A run's script, recorded the first time it starts: when it first started,
-- whether now or before.
-- name: OpenCodeCell :one
WITH opened AS (
    INSERT INTO code_cells (run_id, cell_key, started_at)
    VALUES (sqlc.arg('run_id')::uuid, sqlc.arg('cell_key')::text, sqlc.arg('started_at')::timestamptz)
    ON CONFLICT (run_id, cell_key) DO NOTHING
    RETURNING started_at
)
SELECT started_at FROM opened
UNION ALL
SELECT started_at FROM code_cells
WHERE run_id = sqlc.arg('run_id')::uuid AND cell_key = sqlc.arg('cell_key')::text
LIMIT 1;

-- name: GetCodeCall :one
SELECT * FROM code_calls
WHERE run_id = $1 AND cell_key = $2 AND seq = $3;

-- A call begun: a new row, or over one that asked to wait. Over a call that
-- ended it writes nothing, so a record is never wound back.
-- name: BeginCodeCall :exec
INSERT INTO code_calls (run_id, cell_key, seq, tool, args, state)
VALUES ($1, $2, $3, $4, $5, 'started')
ON CONFLICT (run_id, cell_key, seq) DO UPDATE
SET tool = EXCLUDED.tool, args = EXCLUDED.args, state = 'started', output = '', failure = '', files = 0
WHERE code_calls.state = 'suspended';

-- A call ended, done or asking to wait, over its begun row or without one.
-- name: EndCodeCall :exec
INSERT INTO code_calls (run_id, cell_key, seq, tool, args, state, output, failure, files)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (run_id, cell_key, seq) DO UPDATE
SET tool = EXCLUDED.tool, args = EXCLUDED.args, state = EXCLUDED.state,
    output = EXCLUDED.output, failure = EXCLUDED.failure, files = EXCLUDED.files;

-- The calls of a transcript's script, in order, for the account a run gives
-- the model of a script its worker stopped during. The transcript is a top
-- level run's session transcript, or a delegate's own id; a key two runs of
-- it share is the latest run's.
-- name: ListCodeCellCalls :many
WITH cell AS (
    SELECT c.run_id
    FROM code_cells c
    JOIN runs r ON r.id = c.run_id
    WHERE c.cell_key = sqlc.arg('cell_key')::text
      AND COALESCE(r.transcript, r.id::text) = sqlc.arg('transcript')::text
    ORDER BY c.started_at DESC
    LIMIT 1
)
SELECT k.seq, k.tool, k.args, k.state, k.failure
FROM code_calls k
JOIN cell ON cell.run_id = k.run_id
WHERE k.cell_key = sqlc.arg('cell_key')::text
ORDER BY k.seq;
