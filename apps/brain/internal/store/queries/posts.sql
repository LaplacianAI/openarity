-- A post for one of a run's events, written in the transaction that wrote
-- the event: it takes the event's session, number and run, and the run's
-- agent. No row is an event that is not there or not numbered, which the
-- caller takes for an error and rolls back with.
-- name: InsertPost :execrows
INSERT INTO posts (session_id, session_seq, run_id, event_seq, agent_id, agent_name, kind, text)
SELECT e.session_id, e.session_seq, e.run_id, e.seq, r.agent_id, r.agent_name,
       sqlc.arg('kind')::text, sqlc.arg('text')::text
FROM run_events e
JOIN runs r ON r.id = e.run_id
WHERE e.run_id = sqlc.arg('run_id')::uuid AND e.seq = sqlc.arg('event_seq')::integer
  AND e.session_id IS NOT NULL AND e.session_seq IS NOT NULL
ON CONFLICT (run_id, event_seq) DO NOTHING;

-- name: ListSessionPosts :many
SELECT * FROM posts WHERE session_id = $1 ORDER BY session_seq;
