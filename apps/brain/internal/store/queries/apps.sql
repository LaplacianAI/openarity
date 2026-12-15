-- MCP Apps: a tool's page kept as a run's call read it, and what the page
-- may do for the conversation's person.

-- A page is kept once: the same bytes are the same page.
-- name: KeepAppPage :exec
INSERT INTO app_pages (team_id, sha256, html, csp)
VALUES (sqlc.arg('team_id'), sqlc.arg('sha256'), sqlc.arg('html'), sqlc.narg('csp'))
ON CONFLICT (team_id, sha256) DO NOTHING;

-- name: GetAppPage :one
SELECT html, csp FROM app_pages
WHERE team_id = sqlc.arg('team_id') AND sha256 = sqlc.arg('sha256');

-- The app event a ref names, <run id>:<seq>, if it is one in this
-- conversation.
-- name: GetAppEvent :one
SELECT e.run_id, e.seq, e.payload
FROM run_events e
WHERE e.run_id = sqlc.arg('run_id') AND e.seq = sqlc.arg('seq')
  AND e.session_id = sqlc.arg('session_id')::uuid AND e.kind = 'app';

-- name: GetMCPToolByName :one
SELECT * FROM mcp_tools
WHERE mcp_server_id = sqlc.arg('mcp_server_id') AND name = sqlc.arg('name');

-- name: HasAppGrant :one
SELECT EXISTS (
    SELECT 1 FROM app_grants
    WHERE session_id = sqlc.arg('session_id') AND mcp_server_id = sqlc.arg('mcp_server_id')
      AND tool = sqlc.arg('tool'));

-- name: GrantApp :exec
INSERT INTO app_grants (session_id, mcp_server_id, tool)
VALUES (sqlc.arg('session_id'), sqlc.arg('mcp_server_id'), sqlc.arg('tool'))
ON CONFLICT (session_id, mcp_server_id, tool) DO NOTHING;
