-- Who can use a team's MCP servers, their tools and its sandbox. may_use
-- decides it, here and nowhere else.

-- What someone may have agents use in a team, by level; everyone's is
-- always theirs. person is null for a run with nobody behind it.
-- name: GetToolAccess :one
SELECT may_use('members', sqlc.arg(team_id)::uuid, sqlc.narg(person)::uuid)::bool AS members,
       may_use('admins', sqlc.arg(team_id)::uuid, sqlc.narg(person)::uuid)::bool AS admins;

-- Whether someone may use a server's tool now: asked at each call, so a
-- level or a role changed while a run works holds from its next one. No row
-- is a server gone.
-- name: MayUseServerTool :one
SELECT may_use(coalesce(a.used_by, s.used_by), s.team_id, sqlc.narg(person)::uuid)::bool AS may
FROM mcp_servers s
LEFT JOIN mcp_tool_access a ON a.mcp_server_id = s.id AND a.tool = sqlc.arg(tool)::text
WHERE s.id = sqlc.arg(server_id)::uuid;

-- Whether someone may use the whole of a server: it, and every tool set
-- apart from it, one the server has dropped included. A command server's
-- room, and the files in it, are for whoever may. No row is a server gone.
-- name: MayUseWholeServer :one
SELECT (may_use(s.used_by, s.team_id, sqlc.narg(person)::uuid)
    AND NOT EXISTS (SELECT 1 FROM mcp_tool_access a
        WHERE a.mcp_server_id = s.id AND NOT may_use(a.used_by, s.team_id, sqlc.narg(person)::uuid)))::bool AS may
FROM mcp_servers s
WHERE s.id = sqlc.arg(server_id)::uuid;

-- The team's tools that someone may not use: what the graph leaves out for
-- them, as their agents are not given it.
-- name: ListToolsKeptFrom :many
SELECT t.id FROM mcp_tools t
JOIN mcp_servers s ON s.id = t.mcp_server_id
LEFT JOIN mcp_tool_access a ON a.mcp_server_id = s.id AND a.tool = t.name
WHERE s.team_id = sqlc.arg(team_id)::uuid
  AND NOT may_use(coalesce(a.used_by, s.used_by), s.team_id, sqlc.narg(person)::uuid);

-- name: MayUseSandbox :one
SELECT may_use(coalesce(ts.sandbox_used_by, 'members'), t.id, sqlc.narg(person)::uuid)::bool AS may
FROM teams t LEFT JOIN team_settings ts ON ts.team_id = t.id
WHERE t.id = sqlc.arg(team_id)::uuid;

-- name: GetSandboxUsedBy :one
SELECT coalesce(ts.sandbox_used_by, 'members')::text AS used_by
FROM teams t LEFT JOIN team_settings ts ON ts.team_id = t.id
WHERE t.id = sqlc.arg(team_id)::uuid;

-- name: ListServersUsedBy :many
SELECT s.id, s.name, s.used_by, s.auth_secret_ref, s.oauth_client_secret_ref, s.env,
       (SELECT count(*) FROM mcp_tools t WHERE t.mcp_server_id = s.id)::int AS tools
FROM mcp_servers s WHERE s.team_id = sqlc.arg(team_id) ORDER BY s.name;

-- The tools of a team's servers set apart from them. found is whether the
-- server still has it.
-- name: ListToolsUsedBy :many
SELECT a.mcp_server_id, a.tool, a.used_by,
       EXISTS (SELECT 1 FROM mcp_tools t WHERE t.mcp_server_id = a.mcp_server_id AND t.name = a.tool)::bool AS found
FROM mcp_tool_access a JOIN mcp_servers s ON s.id = a.mcp_server_id
WHERE s.team_id = sqlc.arg(team_id) ORDER BY a.mcp_server_id, a.tool;

-- Not an edit of the server, for the same reason as SetServerTrustHints.
-- name: SetServerUsedBy :execrows
UPDATE mcp_servers SET used_by = sqlc.arg(used_by)
WHERE id = sqlc.arg(id) AND team_id = sqlc.arg(team_id);

-- A tool its server has, or had set apart before: a name never heard of is
-- no row.
-- name: SetToolUsedBy :execrows
INSERT INTO mcp_tool_access (mcp_server_id, tool, used_by)
SELECT s.id, sqlc.arg(tool)::text, sqlc.arg(used_by)::text FROM mcp_servers s
WHERE s.id = sqlc.arg(server_id) AND s.team_id = sqlc.arg(team_id)
  AND (EXISTS (SELECT 1 FROM mcp_tools t WHERE t.mcp_server_id = s.id AND t.name = sqlc.arg(tool)::text)
    OR EXISTS (SELECT 1 FROM mcp_tool_access a WHERE a.mcp_server_id = s.id AND a.tool = sqlc.arg(tool)::text))
ON CONFLICT (mcp_server_id, tool) DO UPDATE SET used_by = EXCLUDED.used_by;

-- Puts a tool back with its server, where it may be already. known is
-- whether the server has it, or had it set apart: a name never heard of
-- changed nothing, and is not to read as done.
-- name: ClearToolUsedBy :one
WITH gone AS (
    DELETE FROM mcp_tool_access a USING mcp_servers s
    WHERE a.mcp_server_id = s.id AND s.id = sqlc.arg(server_id)::uuid AND s.team_id = sqlc.arg(team_id)::uuid
      AND a.tool = sqlc.arg(tool)::text
    RETURNING 1
)
SELECT (EXISTS (SELECT 1 FROM gone)
     OR EXISTS (SELECT 1 FROM mcp_tools t JOIN mcp_servers s ON s.id = t.mcp_server_id
        WHERE s.id = sqlc.arg(server_id)::uuid AND s.team_id = sqlc.arg(team_id)::uuid AND t.name = sqlc.arg(tool)::text))::bool AS known;

-- name: SetSandboxUsedBy :exec
INSERT INTO team_settings (team_id, sandbox_used_by) VALUES (sqlc.arg(team_id), sqlc.arg(used_by))
ON CONFLICT (team_id) DO UPDATE SET sandbox_used_by = EXCLUDED.sandbox_used_by, updated_at = now();

-- The servers kept to admins, or with a tool that is: an admin's to change,
-- with what reaches them. A member may otherwise edit servers, and could
-- point one, or its secret, at a place of their own.
-- name: ListAdminsServers :many
SELECT s.id, s.name, s.auth_secret_ref, s.oauth_client_secret_ref, s.env FROM mcp_servers s
WHERE s.team_id = sqlc.arg(team_id)
  AND (s.used_by = 'admins'
    OR EXISTS (SELECT 1 FROM mcp_tool_access a WHERE a.mcp_server_id = s.id AND a.used_by = 'admins'))
ORDER BY s.name;

-- What a run's agent holds as the run is built, kept with the transcript of
-- its tree: who may read on in it must be able to use all it was ever written
-- with (agent_access). Its root's, as a delegate's report goes there.
-- name: NoteHeldLevels :exec
INSERT INTO transcript_levels (transcript, level, session_id)
SELECT root.transcript, held.level, root.session_id
FROM runs r JOIN runs root ON root.id = r.root_run_id
CROSS JOIN LATERAL (SELECT agent_holds(r.agent_id, r.hub, r.team_id) AS level) held
WHERE r.id = sqlc.arg(run_id)::uuid AND root.transcript IS NOT NULL AND held.level <> 'everyone'
ON CONFLICT (transcript, level) DO NOTHING;
