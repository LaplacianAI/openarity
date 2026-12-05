-- The run a memory request came from, which a memory it makes names.
-- name: GetMemoryRequestRun :one
SELECT run_id FROM memory_requests WHERE id = $1 AND team_id = $2;
