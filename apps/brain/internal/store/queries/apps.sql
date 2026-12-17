-- MCP Apps: a tool's page kept as a run's call read it, and what the page
-- may do for the conversation's person.

-- A page is kept once: the same bytes are the same page. Kept again, its
-- keep (runtime.AppPagesKeep, about 30 days, as read_at lags by up to a
-- day) starts over, written at most once a day however often a run shows
-- it.
-- name: KeepAppPage :exec
INSERT INTO app_pages (team_id, sha256, html)
VALUES (sqlc.arg('team_id'), sqlc.arg('sha256'), sqlc.arg('html'))
ON CONFLICT (team_id, sha256) DO UPDATE SET read_at = now()
WHERE app_pages.read_at < now() - interval '1 day';

-- name: GetAppPage :one
SELECT html FROM app_pages
WHERE team_id = sqlc.arg('team_id') AND sha256 = sqlc.arg('sha256');

-- Whether a page is kept, its keep started over when it was last named
-- more than a day ago: a page in use is never deleted, and reading it
-- writes at most once a day. A client told it has the page asks this alone,
-- so a page the cleanup deleted is not found rather than said to be had.
-- name: TouchAppPage :one
WITH touched AS (
    UPDATE app_pages u SET read_at = now()
    WHERE u.team_id = sqlc.arg('team_id') AND u.sha256 = sqlc.arg('sha256')
      AND u.read_at < now() - interval '1 day'
)
SELECT EXISTS (
    SELECT 1 FROM app_pages p
    WHERE p.team_id = sqlc.arg('team_id') AND p.sha256 = sqlc.arg('sha256'));

-- Pages no event has named since before, a batch at a time. A page kept or
-- read while it waits for its lock is read again and kept.
-- name: DeleteUnreadAppPages :execrows
DELETE FROM app_pages d
WHERE (d.team_id, d.sha256) IN (
    SELECT o.team_id, o.sha256 FROM app_pages o
    WHERE o.read_at < sqlc.arg('before')
    LIMIT sqlc.arg('batch')
    FOR UPDATE SKIP LOCKED)
  AND d.read_at < sqlc.arg('before');

-- The app event a ref names, <run id>:<seq>, if it is one in this
-- conversation.
-- name: GetAppEvent :one
SELECT e.run_id, e.seq, e.payload
FROM run_events e
WHERE e.run_id = sqlc.arg('run_id') AND e.seq = sqlc.arg('seq')
  AND e.session_id = sqlc.arg('session_id')::uuid AND e.kind = 'app';

-- name: HasAppGrant :one
SELECT EXISTS (
    SELECT 1 FROM app_grants
    WHERE session_id = sqlc.arg('session_id') AND mcp_server_id = sqlc.arg('mcp_server_id')
      AND tool = sqlc.arg('tool'));

-- name: GrantApp :exec
INSERT INTO app_grants (session_id, mcp_server_id, tool)
VALUES (sqlc.arg('session_id'), sqlc.arg('mcp_server_id'), sqlc.arg('tool'))
ON CONFLICT (session_id, mcp_server_id, tool) DO NOTHING;
